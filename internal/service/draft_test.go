package service

import (
	"context"
	"testing"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

// fakeDraftStore keeps drafts in memory on top of a fakeTicketStore, and
// runs Approve's callback on copies so a returned error changes nothing,
// like the real transaction.
type fakeDraftStore struct {
	tickets *fakeTicketStore
	drafts  []model.AIDraft
}

func (f *fakeDraftStore) add(d model.AIDraft) model.AIDraft {
	d.ID = uint(len(f.drafts) + 1)
	if d.Status == "" {
		d.Status = model.DraftPendingReview
	}
	f.drafts = append(f.drafts, d)
	return d
}

func (f *fakeDraftStore) Latest(_ context.Context, ticketID uint) (model.AIDraft, error) {
	for i := len(f.drafts) - 1; i >= 0; i-- {
		if f.drafts[i].TicketID == ticketID {
			return f.drafts[i], nil
		}
	}
	return model.AIDraft{}, repository.ErrNotFound
}

func (f *fakeDraftStore) Approve(ctx context.Context, draftID uint, fn repository.ApproveFunc) (model.Message, error) {
	d := f.drafts[draftID-1]
	t, err := f.tickets.FindByID(ctx, d.TicketID)
	if err != nil {
		return model.Message{}, err
	}
	m, err := fn(&d, &t)
	if err != nil {
		return model.Message{}, err
	}
	m, err = f.tickets.AddMessage(ctx, m, t)
	f.drafts[draftID-1] = d
	return m, err
}

func (f *fakeDraftStore) Reject(_ context.Context, draftID, reviewerID uint, reason string, at time.Time) (model.AIDraft, error) {
	d := &f.drafts[draftID-1]
	if d.Status != model.DraftPendingReview {
		return model.AIDraft{}, repository.ErrConflict
	}
	d.Status, d.ReviewedBy, d.ReviewedAt, d.RejectReason = model.DraftRejected, &reviewerID, &at, reason
	return *d, nil
}

func (f *fakeDraftStore) Requeue(ctx context.Context, ticketID uint) error {
	t, err := f.tickets.FindByID(ctx, ticketID)
	if err != nil {
		return err
	}
	if t.TriageStatus == model.TriagePending {
		return repository.ErrConflict
	}
	t.TriageStatus, t.TriageError = model.TriagePending, nil
	_, err = f.tickets.Save(ctx, t)
	return err
}

type draftFixture struct {
	*ticketFixture
	drafts *fakeDraftStore
	svc    *DraftService
	ticket model.Ticket
	draft  model.AIDraft
}

// newDraftFixture is Asha's triaged ticket with one draft waiting for
// review.
func newDraftFixture(t *testing.T) *draftFixture {
	t.Helper()
	tf := newTicketFixture(t)
	tk := tf.raise(t, asha)
	tk.TriageStatus = model.TriageDone
	tf.tickets.tickets[tk.ID] = tk

	f := &draftFixture{ticketFixture: tf, drafts: &fakeDraftStore{tickets: tf.tickets}, ticket: tk}
	f.draft = f.drafts.add(model.AIDraft{TicketID: tk.ID, SuggestedCategory: model.CategoryAccount,
		SuggestedPriority: model.PriorityHigh, Reply: "Hi Asha, reset emails can land in spam.", Summary: "Reset email missing"})
	f.svc = NewDraftService(f.drafts, tf.tickets, tf.queue)
	f.svc.now = func() time.Time { return f.now }
	return f
}

func TestDraftsAreStaffOnly(t *testing.T) {
	f := newDraftFixture(t)
	ctx := context.Background()
	// Customers get 403 even on their own ticket.
	if _, err := f.svc.Get(ctx, asha, f.ticket.ID); errCode(err) != apperr.CodeForbidden {
		t.Errorf("get err = %v", err)
	}
	if _, err := f.svc.Approve(ctx, asha, f.ticket.ID, Approval{}); errCode(err) != apperr.CodeForbidden {
		t.Errorf("approve err = %v", err)
	}
	if _, err := f.svc.Reject(ctx, asha, f.ticket.ID, ""); errCode(err) != apperr.CodeForbidden {
		t.Errorf("reject err = %v", err)
	}
	if _, err := f.svc.Rerun(ctx, asha, f.ticket.ID); errCode(err) != apperr.CodeForbidden {
		t.Errorf("rerun err = %v", err)
	}
	if _, err := f.svc.Get(ctx, ravi, 99); errCode(err) != apperr.CodeNotFound {
		t.Errorf("missing ticket err = %v", err)
	}

	v, err := f.svc.Get(ctx, ravi, f.ticket.ID)
	if err != nil || v.Draft == nil || v.Draft.ID != f.draft.ID || v.TriageStatus != model.TriageDone {
		t.Errorf("staff get = %+v, %v", v, err)
	}
}

func TestApprovePostsReplyAndAppliesSuggestion(t *testing.T) {
	f := newDraftFixture(t)
	ctx := context.Background()

	m, err := f.svc.Approve(ctx, ravi, f.ticket.ID, Approval{})
	if err != nil {
		t.Fatal(err)
	}
	if m.AuthorID != ravi.ID || m.Body != f.draft.Reply || m.Internal {
		t.Errorf("message = %+v", m)
	}
	tk := f.tickets.tickets[f.ticket.ID]
	if tk.Status != model.StatusWaitingCustomer || tk.Category != model.CategoryAccount ||
		tk.Priority != model.PriorityHigh || tk.FirstReplyAt == nil || !tk.FirstReplyAt.Equal(fixedNow) {
		t.Errorf("ticket = %+v", tk)
	}
	d := f.drafts.drafts[0]
	if d.Status != model.DraftApproved || *d.ReviewedBy != ravi.ID || d.ReviewedAt == nil {
		t.Errorf("draft = %+v", d)
	}

	// The same draft cannot be approved or rejected twice.
	if _, err := f.svc.Approve(ctx, meera, f.ticket.ID, Approval{}); errCode(err) != apperr.CodeConflict {
		t.Errorf("second approve err = %v", err)
	}
	if _, err := f.svc.Reject(ctx, meera, f.ticket.ID, ""); errCode(err) != apperr.CodeConflict {
		t.Errorf("reject after approve err = %v", err)
	}
}

func TestApproveWithEdits(t *testing.T) {
	f := newDraftFixture(t)
	edited, cat, prio := "  Hi Asha, please check your spam folder.  ", model.CategoryTechnical, model.PriorityLow
	m, err := f.svc.Approve(context.Background(), ravi, f.ticket.ID, Approval{Reply: &edited, Category: &cat, Priority: &prio})
	if err != nil {
		t.Fatal(err)
	}
	tk := f.tickets.tickets[f.ticket.ID]
	if m.Body != "Hi Asha, please check your spam folder." || tk.Category != cat || tk.Priority != prio {
		t.Errorf("message %q, ticket %s/%s", m.Body, tk.Category, tk.Priority)
	}
}

func TestApproveValidationAndClosedTicket(t *testing.T) {
	f := newDraftFixture(t)
	ctx := context.Background()
	empty, badCat := "  ", "payments"
	_, err := f.svc.Approve(ctx, ravi, f.ticket.ID, Approval{Reply: &empty, Category: &badCat})
	if errCode(err) != apperr.CodeValidationFailed {
		t.Fatalf("err = %v", err)
	}
	if d := err.(*apperr.Error).Details; d["reply"] == "" || d["category"] == "" {
		t.Errorf("details = %v", d)
	}

	f.setStatus(f.ticket.ID, model.StatusClosed)
	if _, err := f.svc.Approve(ctx, ravi, f.ticket.ID, Approval{}); errCode(err) != apperr.CodeConflict {
		t.Errorf("approve on closed ticket err = %v", err)
	}
	// Nothing changed: the draft still waits and no message was posted.
	if f.drafts.drafts[0].Status != model.DraftPendingReview || len(f.tickets.messages) != 0 {
		t.Errorf("rolled back state: draft %s, %d messages", f.drafts.drafts[0].Status, len(f.tickets.messages))
	}
}

func TestReject(t *testing.T) {
	f := newDraftFixture(t)
	ctx := context.Background()
	d, err := f.svc.Reject(ctx, ravi, f.ticket.ID, " Wrong product ")
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != model.DraftRejected || d.RejectReason != "Wrong product" || *d.ReviewedBy != ravi.ID {
		t.Errorf("draft = %+v", d)
	}
	// Rejecting posts nothing and leaves the ticket alone.
	if len(f.tickets.messages) != 0 || f.tickets.tickets[f.ticket.ID].Status != model.StatusOpen {
		t.Error("reject changed the ticket")
	}
	if _, err := f.svc.Reject(ctx, ravi, f.ticket.ID, ""); errCode(err) != apperr.CodeConflict {
		t.Errorf("second reject err = %v", err)
	}
	long := make([]byte, 1001)
	for i := range long {
		long[i] = 'x'
	}
	if _, err := f.svc.Reject(ctx, ravi, f.ticket.ID, string(long)); errCode(err) != apperr.CodeValidationFailed {
		t.Errorf("long reason err = %v", err)
	}
}

func TestNoDraftYet(t *testing.T) {
	f := newDraftFixture(t)
	other := f.raise(t, kiran)
	v, err := f.svc.Get(context.Background(), ravi, other.ID)
	if err != nil || v.Draft != nil || v.TriageStatus != model.TriagePending {
		t.Errorf("view = %+v, err = %v", v, err)
	}
	if _, err := f.svc.Approve(context.Background(), ravi, other.ID, Approval{}); errCode(err) != apperr.CodeNotFound {
		t.Errorf("approve without draft err = %v", err)
	}
}

func TestRerun(t *testing.T) {
	f := newDraftFixture(t)
	ctx := context.Background()
	f.queue.ids = nil

	queued, err := f.svc.Rerun(ctx, ravi, f.ticket.ID)
	if err != nil || !queued {
		t.Fatalf("rerun = %v, %v", queued, err)
	}
	if f.tickets.tickets[f.ticket.ID].TriageStatus != model.TriagePending || len(f.queue.ids) != 1 {
		t.Errorf("ticket not pending or not queued: %v", f.queue.ids)
	}
	// A second click while it is pending is refused, not queued twice.
	if _, err := f.svc.Rerun(ctx, ravi, f.ticket.ID); errCode(err) != apperr.CodeConflict {
		t.Errorf("second rerun err = %v", err)
	}
	if len(f.queue.ids) != 1 {
		t.Errorf("queued %d times", len(f.queue.ids))
	}

	f.setStatus(f.ticket.ID, model.StatusClosed)
	if _, err := f.svc.Rerun(ctx, ravi, f.ticket.ID); errCode(err) != apperr.CodeConflict {
		t.Errorf("rerun on closed ticket err = %v", err)
	}

	noQueue := NewDraftService(f.drafts, f.tickets, nil)
	other := f.raise(t, kiran)
	tk := f.tickets.tickets[other.ID]
	tk.TriageStatus = model.TriageFailed
	f.tickets.tickets[other.ID] = tk
	if queued, err := noQueue.Rerun(ctx, ravi, other.ID); err != nil || queued {
		t.Errorf("rerun without queue = %v, %v", queued, err)
	}
}
