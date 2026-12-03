package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/testdb"
)

func TestUserRepo(t *testing.T) {
	db := testdb.Open(t, "repository_test")
	ctx := context.Background()
	repo := NewUserRepo(db)

	u, err := repo.Create(ctx, model.User{Name: "Asha", Email: "asha@example.com", PasswordHash: "h", Role: model.RoleCustomer})
	if err != nil {
		t.Fatal(err)
	}
	// The unique index is what really prevents duplicates, even when two
	// registrations race past the service's check.
	if _, err := repo.Create(ctx, model.User{Name: "Asha 2", Email: "asha@example.com", PasswordHash: "h", Role: model.RoleCustomer}); !errors.Is(err, ErrDuplicate) {
		t.Errorf("duplicate email = %v, want ErrDuplicate", err)
	}
	if got, err := repo.FindByEmail(ctx, "asha@example.com"); err != nil || got.ID != u.ID {
		t.Errorf("find by email = %+v, %v", got, err)
	}
	if _, err := repo.FindByID(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing user = %v", err)
	}
	if err := repo.SetRole(ctx, u.ID, model.RoleStaff); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetRole(ctx, 999, model.RoleStaff); !errors.Is(err, ErrNotFound) {
		t.Errorf("set role on missing user = %v", err)
	}
	if list, _ := repo.List(ctx); len(list) != 1 || list[0].Role != model.RoleStaff {
		t.Errorf("list = %+v", list)
	}

	// A refresh token works exactly once.
	tok := model.RefreshToken{UserID: u.ID, TokenHash: "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90", ExpiresAt: time.Now().Add(time.Hour)}
	if err := repo.SaveRefreshToken(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.ConsumeRefreshToken(ctx, tok.TokenHash); err != nil || got.UserID != u.ID {
		t.Fatalf("consume = %+v, %v", got, err)
	}
	if _, err := repo.ConsumeRefreshToken(ctx, tok.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Errorf("second consume = %v, want ErrNotFound", err)
	}
	_ = repo.SaveRefreshToken(ctx, tok)
	if err := repo.DeleteRefreshToken(ctx, tok.TokenHash); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ConsumeRefreshToken(ctx, tok.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Errorf("consume after delete = %v", err)
	}
}

func TestTicketListFiltersAndOrder(t *testing.T) {
	db := testdb.Open(t, "repository_test")
	ctx := context.Background()
	users, tickets := NewUserRepo(db), NewTicketRepo(db)
	asha, _ := users.Create(ctx, model.User{Name: "Asha", Email: "asha@example.com", PasswordHash: "h", Role: model.RoleCustomer})
	kiran, _ := users.Create(ctx, model.User{Name: "Kiran", Email: "kiran@example.com", PasswordHash: "h", Role: model.RoleCustomer})
	ravi, _ := users.Create(ctx, model.User{Name: "Ravi", Email: "ravi@example.com", PasswordHash: "h", Role: model.RoleStaff})

	base := time.Now().Add(-time.Hour)
	add := func(customer uint, priority, category string, assignee *uint, minutes int) model.Ticket {
		tk, err := tickets.Create(ctx, model.Ticket{Subject: "s", Body: "b", Status: model.StatusOpen, Priority: priority,
			Category: category, CustomerID: customer, AssigneeID: assignee, TriageStatus: model.TriageDone,
			CreatedAt: base.Add(time.Duration(minutes) * time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	low := add(asha.ID, "low", "billing", nil, 0)
	urgent := add(kiran.ID, "urgent", "technical", &ravi.ID, 10)
	highOld := add(asha.ID, "high", "billing", nil, 5)
	highNew := add(asha.ID, "high", "account", &ravi.ID, 20)

	ids := func(f TicketFilter) []uint {
		list, _, err := tickets.List(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]uint, len(list))
		for i, tk := range list {
			out[i] = tk.ID
		}
		return out
	}
	same := func(name string, got []uint, want ...model.Ticket) {
		t.Helper()
		ok := len(got) == len(want)
		for i := range want {
			ok = ok && got[i] == want[i].ID
		}
		if !ok {
			t.Errorf("%s = %v", name, got)
		}
	}

	same("queue order", ids(TicketFilter{QueueOrder: true, Limit: 10}), urgent, highOld, highNew, low)
	same("customer, newest first", ids(TicketFilter{CustomerID: asha.ID, Limit: 10}), highNew, highOld, low)
	same("category", ids(TicketFilter{Category: "billing", QueueOrder: true, Limit: 10}), highOld, low)
	same("priority", ids(TicketFilter{Priority: "high", QueueOrder: true, Limit: 10}), highOld, highNew)
	same("assignee", ids(TicketFilter{AssigneeID: ravi.ID, QueueOrder: true, Limit: 10}), urgent, highNew)
	same("unassigned", ids(TicketFilter{Unassigned: true, QueueOrder: true, Limit: 10}), highOld, low)
	same("status", ids(TicketFilter{Status: model.StatusClosed, Limit: 10}))

	page, total, _ := tickets.List(ctx, TicketFilter{QueueOrder: true, Limit: 2, Offset: 2})
	if total != 4 || len(page) != 2 || page[0].ID != highNew.ID {
		t.Errorf("page 2 = %d items of %d", len(page), total)
	}

	withMsgs, err := tickets.FindWithMessages(ctx, low.ID)
	if err != nil || len(withMsgs.Messages) != 0 {
		t.Errorf("find with messages = %+v, %v", withMsgs, err)
	}
	if _, err := tickets.FindWithMessages(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing ticket = %v", err)
	}
}

func TestKBRepoCRUD(t *testing.T) {
	db := testdb.Open(t, "repository_test")
	ctx := context.Background()
	kb := NewKBRepo(db)

	a, err := kb.Create(ctx, model.KBArticle{Title: "Refund policy", Body: "Refunds take 5 days.", UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := kb.Update(ctx, model.KBArticle{ID: a.ID, Title: "Refunds", Body: "Refunds take 3 days."})
	if err != nil || updated.Title != "Refunds" || !updated.UpdatedAt.After(a.UpdatedAt) {
		t.Errorf("update = %+v, %v", updated, err)
	}
	if _, err := kb.Update(ctx, model.KBArticle{ID: 999, Title: "x", Body: "y"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update missing = %v", err)
	}
	if list, _ := kb.List(ctx); len(list) != 1 {
		t.Errorf("list = %+v", list)
	}
	if err := kb.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := kb.Delete(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice = %v", err)
	}
	if _, err := kb.FindByID(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("find deleted = %v", err)
	}
}

func TestStatsRepo(t *testing.T) {
	db, drafts, tk, staff := draftSetup(t)
	ctx := context.Background()

	empty, err := NewStatsRepo(db).Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if empty.TicketsByStatus["open"] != 1 || empty.TicketsByStatus["closed"] != 0 || empty.TriageByStatus["pending"] != 1 ||
		empty.DraftsByStatus["approved"] != 0 || empty.FirstReplies != 0 {
		t.Errorf("empty stats = %+v", empty)
	}

	// One superseded draft, one approved after a 30-minute wait.
	_ = drafts.SaveDraft(ctx, model.AIDraft{TicketID: tk.ID, SuggestedCategory: "account", SuggestedPriority: "high", Reply: "r", Steps: 3, DurationMS: 1000})
	_ = drafts.SaveDraft(ctx, model.AIDraft{TicketID: tk.ID, SuggestedCategory: "account", SuggestedPriority: "high", Reply: "r", Steps: 5, DurationMS: 3000})
	d, _ := drafts.Latest(ctx, tk.ID)
	replied := tk.CreatedAt.Add(30 * time.Minute)
	if _, err := drafts.Approve(ctx, d.ID, func(d *model.AIDraft, t *model.Ticket) (model.Message, error) {
		t.Status, t.FirstReplyAt = model.StatusWaitingCustomer, &replied
		d.Status, d.ReviewedBy, d.ReviewedAt = model.DraftApproved, &staff.ID, &replied
		return model.Message{TicketID: t.ID, AuthorID: staff.ID, Body: d.Reply}, nil
	}); err != nil {
		t.Fatal(err)
	}

	s, err := NewStatsRepo(db).Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.TicketsByStatus["waiting_customer"] != 1 || s.TriageByStatus["done"] != 1 || s.FirstReplies != 1 ||
		s.AvgFirstReplySeconds < 1799 || s.AvgFirstReplySeconds > 1801 {
		t.Errorf("stats = %+v", s)
	}
	// The superseded draft is rejected but was never reviewed.
	if s.DraftsByStatus["rejected"] != 1 || s.DraftsApproved != 1 || s.DraftsRejected != 0 || s.AvgSteps != 4 || s.AvgDurationMS != 2000 {
		t.Errorf("draft stats = %+v", s)
	}
}
