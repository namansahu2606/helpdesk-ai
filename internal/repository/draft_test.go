package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/testdb"
	"gorm.io/gorm"
)

// draftSetup is a clean database with one customer, one staff member and
// one pending ticket.
func draftSetup(t *testing.T) (*gorm.DB, *DraftRepo, model.Ticket, model.User) {
	t.Helper()
	db := testdb.Open(t, "repository_test")
	ctx := context.Background()
	users := NewUserRepo(db)
	customer, err := users.Create(ctx, model.User{Name: "Asha", Email: "asha@example.com", PasswordHash: "x", Role: model.RoleCustomer})
	if err != nil {
		t.Fatal(err)
	}
	staff, err := users.Create(ctx, model.User{Name: "Ravi", Email: "ravi@example.com", PasswordHash: "x", Role: model.RoleStaff})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := NewTicketRepo(db).Create(ctx, model.Ticket{Subject: "Reset", Body: "Reset email missing", Status: model.StatusOpen,
		Priority: model.PriorityMedium, Category: model.CategoryOther, CustomerID: customer.ID, TriageStatus: model.TriagePending})
	if err != nil {
		t.Fatal(err)
	}
	return db, NewDraftRepo(db), tk, staff
}

func draftFor(ticketID uint) model.AIDraft {
	return model.AIDraft{TicketID: ticketID, SuggestedCategory: "account", SuggestedPriority: "high", Reply: "Check spam.", Summary: "s"}
}

func TestSaveDraftSupersedesOlderDraft(t *testing.T) {
	_, repo, tk, _ := draftSetup(t)
	ctx := context.Background()

	if ids, _ := repo.PendingIDs(ctx); len(ids) != 1 || ids[0] != tk.ID {
		t.Fatalf("pending = %v", ids)
	}
	if err := repo.SaveDraft(ctx, draftFor(tk.ID)); err != nil {
		t.Fatal(err)
	}
	first, _ := repo.Latest(ctx, tk.ID)
	if err := repo.SaveDraft(ctx, draftFor(tk.ID)); err != nil {
		t.Fatal(err)
	}
	latest, _ := repo.Latest(ctx, tk.ID)
	if latest.ID == first.ID || latest.Status != model.DraftPendingReview {
		t.Errorf("latest = %+v", latest)
	}

	var old model.AIDraft
	repo.db.First(&old, first.ID)
	if old.Status != model.DraftRejected || old.RejectReason != model.SupersededReason || old.ReviewedAt != nil {
		t.Errorf("old draft = %+v", old)
	}
	got, _ := repo.Ticket(ctx, tk.ID)
	if got.TriageStatus != model.TriageDone || got.TriageError != nil {
		t.Errorf("ticket triage = %s", got.TriageStatus)
	}
	if ids, _ := repo.PendingIDs(ctx); len(ids) != 0 {
		t.Errorf("still pending: %v", ids)
	}
}

func TestMarkFailedAndRequeue(t *testing.T) {
	_, repo, tk, _ := draftSetup(t)
	ctx := context.Background()

	if err := repo.Requeue(ctx, tk.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("requeue a pending ticket = %v, want ErrConflict", err)
	}
	if err := repo.MarkFailed(ctx, tk.ID, "model timed out"); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.Ticket(ctx, tk.ID)
	if got.TriageStatus != model.TriageFailed || got.TriageError == nil || *got.TriageError != "model timed out" {
		t.Errorf("ticket = %+v", got)
	}
	if err := repo.Requeue(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.Ticket(ctx, tk.ID)
	if got.TriageStatus != model.TriagePending || got.TriageError != nil {
		t.Errorf("after requeue = %+v", got)
	}
	if _, err := repo.Latest(ctx, tk.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("latest without drafts = %v", err)
	}
}

func TestApproveIsAllOrNothing(t *testing.T) {
	db, repo, tk, staff := draftSetup(t)
	ctx := context.Background()
	if err := repo.SaveDraft(ctx, draftFor(tk.ID)); err != nil {
		t.Fatal(err)
	}
	d, _ := repo.Latest(ctx, tk.ID)

	// fn changes everything, then fails: nothing may be stored.
	boom := errors.New("boom")
	_, err := repo.Approve(ctx, d.ID, func(d *model.AIDraft, t *model.Ticket) (model.Message, error) {
		t.Status, d.Status = model.StatusWaitingCustomer, model.DraftApproved
		return model.Message{}, boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	// A message insert that fails (unknown author) rolls back the rest.
	_, err = repo.Approve(ctx, d.ID, func(d *model.AIDraft, t *model.Ticket) (model.Message, error) {
		t.Status, d.Status = model.StatusWaitingCustomer, model.DraftApproved
		return model.Message{TicketID: t.ID, AuthorID: 9999, Body: "x"}, nil
	})
	if err == nil {
		t.Fatal("expected a foreign key error")
	}

	var msgs int64
	db.Model(&model.Message{}).Count(&msgs)
	cur, _ := repo.Latest(ctx, tk.ID)
	got, _ := repo.Ticket(ctx, tk.ID)
	if msgs != 0 || cur.Status != model.DraftPendingReview || got.Status != model.StatusOpen {
		t.Fatalf("partial approval stored: %d messages, draft %s, ticket %s", msgs, cur.Status, got.Status)
	}

	now := time.Now()
	m, err := repo.Approve(ctx, d.ID, func(d *model.AIDraft, t *model.Ticket) (model.Message, error) {
		t.Status, t.FirstReplyAt = model.StatusWaitingCustomer, &now
		d.Status, d.ReviewedBy, d.ReviewedAt = model.DraftApproved, &staff.ID, &now
		return model.Message{TicketID: t.ID, AuthorID: staff.ID, Body: d.Reply}, nil
	})
	if err != nil || m.ID == 0 {
		t.Fatalf("approve = %+v, %v", m, err)
	}
	cur, _ = repo.Latest(ctx, tk.ID)
	got, _ = repo.Ticket(ctx, tk.ID)
	if cur.Status != model.DraftApproved || got.Status != model.StatusWaitingCustomer || got.FirstReplyAt == nil {
		t.Errorf("draft %s, ticket %+v", cur.Status, got)
	}
	// Approving keeps the triage state the worker set.
	if got.TriageStatus != model.TriageDone {
		t.Errorf("triage status = %s", got.TriageStatus)
	}

	if _, err := repo.Approve(ctx, 9999, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("approve missing draft = %v", err)
	}
}

func TestRejectOnlyOnce(t *testing.T) {
	_, repo, tk, staff := draftSetup(t)
	ctx := context.Background()
	_ = repo.SaveDraft(ctx, draftFor(tk.ID))
	d, _ := repo.Latest(ctx, tk.ID)

	got, err := repo.Reject(ctx, d.ID, staff.ID, "wrong", time.Now())
	if err != nil || got.Status != model.DraftRejected || got.RejectReason != "wrong" || *got.ReviewedBy != staff.ID {
		t.Fatalf("reject = %+v, %v", got, err)
	}
	if _, err := repo.Reject(ctx, d.ID, staff.ID, "again", time.Now()); !errors.Is(err, ErrConflict) {
		t.Errorf("second reject = %v, want ErrConflict", err)
	}
}

func TestTicketSaveKeepsTriageState(t *testing.T) {
	_, repo, tk, _ := draftSetup(t)
	ctx := context.Background()
	tickets := NewTicketRepo(repo.db)

	// A staff edit loaded the ticket while triage was pending...
	stale, _ := tickets.FindByID(ctx, tk.ID)
	// ...the worker then finished...
	if err := repo.SaveDraft(ctx, draftFor(tk.ID)); err != nil {
		t.Fatal(err)
	}
	// ...and the edit is saved afterwards with the stale triage_status.
	stale.Priority = model.PriorityUrgent
	if _, err := tickets.Save(ctx, stale); err != nil {
		t.Fatal(err)
	}
	got, _ := tickets.FindByID(ctx, tk.ID)
	if got.Priority != model.PriorityUrgent || got.TriageStatus != model.TriageDone {
		t.Errorf("priority %s, triage %s: the edit must not undo the finished triage", got.Priority, got.TriageStatus)
	}
}
