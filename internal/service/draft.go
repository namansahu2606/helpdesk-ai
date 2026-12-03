package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

// Errors returned by DraftService.
var (
	ErrNoDraft          = apperr.NotFound("This ticket has no AI draft to review")
	ErrDraftReviewed    = apperr.Conflict("This draft was already reviewed")
	ErrTriageInProgress = apperr.Conflict("Triage is already queued or running for this ticket")
)

// DraftStore is the storage DraftService needs.
type DraftStore interface {
	Latest(ctx context.Context, ticketID uint) (model.AIDraft, error)
	Approve(ctx context.Context, draftID uint, fn repository.ApproveFunc) (model.Message, error)
	Reject(ctx context.Context, draftID, reviewerID uint, reason string, at time.Time) (model.AIDraft, error)
	Requeue(ctx context.Context, ticketID uint) error
}

// DraftService is the human half of "the AI suggests; a person decides":
// staff read the agent's draft and approve, reject or re-run it. Customers
// never see drafts.
type DraftService struct {
	drafts  DraftStore
	tickets TicketStore
	queue   TriageQueue
	now     func() time.Time
}

// NewDraftService returns a DraftService. queue may be nil (re-runs then
// stay pending until the next startup).
func NewDraftService(drafts DraftStore, tickets TicketStore, queue TriageQueue) *DraftService {
	return &DraftService{drafts: drafts, tickets: tickets, queue: queue, now: time.Now}
}

// DraftView is the triage state of a ticket and its latest draft, if any.
type DraftView struct {
	TicketID     uint           `json:"ticket_id"`
	TriageStatus string         `json:"triage_status"`
	TriageError  *string        `json:"triage_error,omitempty"`
	Draft        *model.AIDraft `json:"draft"`
}

// Approval is the body of an approve request. Each field overrides the
// agent's suggestion when set.
type Approval struct {
	Reply    *string
	Category *string
	Priority *string
}

// Get returns the ticket's triage state and newest draft.
func (s *DraftService) Get(ctx context.Context, u CurrentUser, ticketID uint) (DraftView, error) {
	t, err := s.staffTicket(ctx, u, ticketID)
	if err != nil {
		return DraftView{}, err
	}
	v := DraftView{TicketID: t.ID, TriageStatus: t.TriageStatus, TriageError: t.TriageError}
	d, err := s.drafts.Latest(ctx, ticketID)
	switch {
	case err == nil:
		v.Draft = &d
	case !errors.Is(err, repository.ErrNotFound):
		return DraftView{}, err
	}
	return v, nil
}

// Approve posts the draft (or the staff member's edit of it) as the staff
// member's reply and applies the suggested category and priority. Posting
// the message, updating the ticket and marking the draft approved happen in
// one transaction.
func (s *DraftService) Approve(ctx context.Context, u CurrentUser, ticketID uint, a Approval) (model.Message, error) {
	details := map[string]string{}
	if a.Reply != nil {
		trimmed := strings.TrimSpace(*a.Reply)
		a.Reply = &trimmed
		if n := utf8.RuneCountInString(trimmed); n < 1 || n > 10000 {
			details["reply"] = "must be 1-10000 characters"
		}
	}
	if a.Category != nil {
		checkEnum(details, "category", *a.Category, model.Categories)
	}
	if a.Priority != nil {
		checkEnum(details, "priority", *a.Priority, model.Priorities)
	}
	if len(details) > 0 {
		return model.Message{}, apperr.Validation("Request body is invalid", details)
	}

	draft, err := s.latestPending(ctx, u, ticketID)
	if err != nil {
		return model.Message{}, err
	}

	now := s.now()
	msg, err := s.drafts.Approve(ctx, draft.ID, func(d *model.AIDraft, t *model.Ticket) (model.Message, error) {
		// Checked again on the locked rows: another staff member may have
		// reviewed the draft or closed the ticket a moment ago.
		if d.Status != model.DraftPendingReview {
			return model.Message{}, ErrDraftReviewed
		}
		if t.Status == model.StatusClosed {
			return model.Message{}, ErrTicketClosed
		}

		reply, category, priority := d.Reply, d.SuggestedCategory, d.SuggestedPriority
		if a.Reply != nil {
			reply = *a.Reply
		}
		if a.Category != nil {
			category = *a.Category
		}
		if a.Priority != nil {
			priority = *a.Priority
		}

		t.Category, t.Priority, t.UpdatedAt = category, priority, now
		markStaffReply(t, now)
		d.Status, d.ReviewedBy, d.ReviewedAt = model.DraftApproved, &u.ID, &now
		return model.Message{TicketID: t.ID, AuthorID: u.ID, Body: reply}, nil
	})
	if errors.Is(err, repository.ErrNotFound) {
		return model.Message{}, ErrNoDraft
	}
	return msg, err
}

// Reject discards the latest draft, with an optional reason for the team.
func (s *DraftService) Reject(ctx context.Context, u CurrentUser, ticketID uint, reason string) (model.AIDraft, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > 1000 {
		return model.AIDraft{}, apperr.Validation("Request body is invalid", map[string]string{"reason": "must be at most 1000 characters"})
	}
	draft, err := s.latestPending(ctx, u, ticketID)
	if err != nil {
		return model.AIDraft{}, err
	}
	d, err := s.drafts.Reject(ctx, draft.ID, u.ID, reason, s.now())
	if errors.Is(err, repository.ErrConflict) {
		return model.AIDraft{}, ErrDraftReviewed
	}
	return d, err
}

// Rerun sets the ticket back to pending and queues it. It returns whether
// the queue accepted it right away; if not, the ticket is still pending and
// is picked up at the next startup.
func (s *DraftService) Rerun(ctx context.Context, u CurrentUser, ticketID uint) (bool, error) {
	t, err := s.staffTicket(ctx, u, ticketID)
	if err != nil {
		return false, err
	}
	if t.Status == model.StatusClosed {
		return false, ErrTicketClosed
	}
	if err := s.drafts.Requeue(ctx, ticketID); err != nil {
		if errors.Is(err, repository.ErrConflict) {
			return false, ErrTriageInProgress
		}
		return false, err
	}
	if s.queue == nil {
		return false, nil
	}
	return s.queue.Enqueue(ticketID), nil
}

// staffTicket checks the caller is staff (customers get 403 whether or not
// the ticket is theirs) and loads the ticket (404 if missing).
func (s *DraftService) staffTicket(ctx context.Context, u CurrentUser, ticketID uint) (model.Ticket, error) {
	if !u.IsStaff() {
		return model.Ticket{}, ErrStaffOnly
	}
	t, err := s.tickets.FindByID(ctx, ticketID)
	if errors.Is(err, repository.ErrNotFound) {
		return model.Ticket{}, ErrTicketNotFound
	}
	return t, err
}

// latestPending returns the newest draft if it still waits for review.
func (s *DraftService) latestPending(ctx context.Context, u CurrentUser, ticketID uint) (model.AIDraft, error) {
	if _, err := s.staffTicket(ctx, u, ticketID); err != nil {
		return model.AIDraft{}, err
	}
	d, err := s.drafts.Latest(ctx, ticketID)
	if errors.Is(err, repository.ErrNotFound) {
		return model.AIDraft{}, ErrNoDraft
	}
	if err != nil {
		return model.AIDraft{}, err
	}
	if d.Status != model.DraftPendingReview {
		return model.AIDraft{}, ErrDraftReviewed
	}
	return d, nil
}
