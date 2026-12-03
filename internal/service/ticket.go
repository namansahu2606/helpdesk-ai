package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
)

// Paging limits for ticket lists.
const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)

// Errors returned by TicketService.
var (
	// ErrTicketNotFound is also returned when a customer asks for someone
	// else's ticket, so customers cannot probe which ticket IDs exist.
	ErrTicketNotFound   = apperr.NotFound("Ticket not found")
	ErrTicketClosed     = apperr.Conflict("Ticket is closed")
	ErrCustomersOnly    = apperr.Forbidden("Only customers can raise tickets")
	ErrStaffOnly        = apperr.Forbidden("Only staff can do this")
	ErrInternalForStaff = apperr.Forbidden("Only staff can add internal notes")
	ErrCustomerPatch    = apperr.Forbidden("Customers can only close their own tickets")
	ErrBadAssignee      = apperr.Validation("Request body is invalid", map[string]string{"assignee_id": "must be a staff member or admin"})
)

// TicketStore is the ticket storage TicketService needs.
type TicketStore interface {
	Create(ctx context.Context, t model.Ticket) (model.Ticket, error)
	FindByID(ctx context.Context, id uint) (model.Ticket, error)
	FindWithMessages(ctx context.Context, id uint) (model.Ticket, error)
	List(ctx context.Context, f repository.TicketFilter) ([]model.Ticket, int64, error)
	Save(ctx context.Context, t model.Ticket) (model.Ticket, error)
	AddMessage(ctx context.Context, m model.Message, t model.Ticket) (model.Message, error)
}

// UserFinder looks users up by ID (to check an assignee is staff).
type UserFinder interface {
	FindByID(ctx context.Context, id uint) (model.User, error)
}

// TriageQueue accepts tickets for background AI triage. The triage worker
// pool implements it. Enqueue must never block; when the queue is full it
// returns false and the ticket is picked up later from the database, where
// it is already stored with triage_status = pending.
type TriageQueue interface {
	Enqueue(ticketID uint) bool
}

// TicketService holds the ticket and conversation rules.
type TicketService struct {
	tickets TicketStore
	users   UserFinder
	queue   TriageQueue
	now     func() time.Time
}

// NewTicketService returns a TicketService. queue may be nil, in which case
// new tickets simply stay pending until a pool picks them up.
func NewTicketService(tickets TicketStore, users UserFinder, queue TriageQueue) *TicketService {
	return &TicketService{tickets: tickets, users: users, queue: queue, now: time.Now}
}

// ListParams are the query parameters of GET /tickets.
type ListParams struct {
	Status   string
	Priority string
	Category string
	// Assignee is "me", "unassigned" or empty (staff only).
	Assignee string
	Page     int
	Limit    int
}

// TicketPage is one page of a ticket list.
type TicketPage struct {
	Items []model.Ticket
	Page  int
	Limit int
	Total int64
}

// Create raises a new ticket for the calling customer and queues it for
// triage. The request does not wait for the agent.
func (s *TicketService) Create(ctx context.Context, u CurrentUser, subject, body string) (model.Ticket, error) {
	if u.Role != model.RoleCustomer {
		return model.Ticket{}, ErrCustomersOnly
	}
	subject, body = strings.TrimSpace(subject), strings.TrimSpace(body)
	details := map[string]string{}
	if n := utf8.RuneCountInString(subject); n < 3 || n > 200 {
		details["subject"] = "must be 3-200 characters"
	}
	if n := utf8.RuneCountInString(body); n < 10 || n > 10000 {
		details["body"] = "must be 10-10000 characters"
	}
	if len(details) > 0 {
		return model.Ticket{}, apperr.Validation("Request body is invalid", details)
	}

	t, err := s.tickets.Create(ctx, model.Ticket{
		Subject:      subject,
		Body:         body,
		Status:       model.StatusOpen,
		Priority:     model.PriorityMedium,
		Category:     model.CategoryOther,
		CustomerID:   u.ID,
		TriageStatus: model.TriagePending,
	})
	if err != nil {
		return model.Ticket{}, err
	}
	// Saved as pending first, queued second: if the process stops now, the
	// ticket is still found and queued again at the next startup.
	if s.queue != nil {
		s.queue.Enqueue(t.ID)
	}
	return t, nil
}

// List returns the caller's view of the tickets: customers see only their
// own, newest first; staff see the whole queue, most urgent first, and can
// filter it.
func (s *TicketService) List(ctx context.Context, u CurrentUser, p ListParams) (TicketPage, error) {
	details := map[string]string{}
	checkEnum(details, "status", p.Status, model.Statuses)
	checkEnum(details, "priority", p.Priority, model.Priorities)
	checkEnum(details, "category", p.Category, model.Categories)
	if p.Assignee != "" && p.Assignee != "me" && p.Assignee != "unassigned" {
		details["assignee"] = "must be me or unassigned"
	}
	if p.Page == 0 {
		p.Page = 1
	}
	if p.Limit == 0 {
		p.Limit = DefaultPageSize
	}
	if p.Page < 1 {
		details["page"] = "must be 1 or more"
	}
	if p.Limit < 1 || p.Limit > MaxPageSize {
		details["limit"] = fmt.Sprintf("must be 1-%d", MaxPageSize)
	}
	if len(details) > 0 {
		return TicketPage{}, apperr.Validation("Query is invalid", details)
	}

	f := repository.TicketFilter{
		Status:   p.Status,
		Priority: p.Priority,
		Category: p.Category,
		Limit:    p.Limit,
		Offset:   (p.Page - 1) * p.Limit,
	}
	if u.IsStaff() {
		f.QueueOrder = true
		switch p.Assignee {
		case "me":
			f.AssigneeID = u.ID
		case "unassigned":
			f.Unassigned = true
		}
	} else {
		// Customers are always scoped to their own tickets, whatever
		// filters they send.
		f.CustomerID = u.ID
	}

	items, total, err := s.tickets.List(ctx, f)
	if err != nil {
		return TicketPage{}, err
	}
	return TicketPage{Items: items, Page: p.Page, Limit: p.Limit, Total: total}, nil
}

// Get returns a ticket with its conversation. For customers it returns 404
// for other customers' tickets and removes internal notes; the handler then
// renders a customer DTO that leaves out staff-only fields.
func (s *TicketService) Get(ctx context.Context, u CurrentUser, id uint) (model.Ticket, error) {
	t, err := s.tickets.FindWithMessages(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return model.Ticket{}, ErrTicketNotFound
	}
	if err != nil {
		return model.Ticket{}, err
	}
	if !u.IsStaff() {
		if t.CustomerID != u.ID {
			return model.Ticket{}, ErrTicketNotFound
		}
		t.Messages = withoutInternal(t.Messages)
	}
	return t, nil
}

// Reply adds a message to a ticket and applies the status rules:
//
//   - a staff reply sets waiting_customer and, the first time, first_reply_at;
//   - an internal note changes nothing the customer can see;
//   - a customer reply reopens a resolved ticket, and moves a ticket that was
//     waiting for the customer back to in_progress;
//   - nobody can reply on a closed ticket.
func (s *TicketService) Reply(ctx context.Context, u CurrentUser, ticketID uint, body string, internal bool) (model.Message, error) {
	body = strings.TrimSpace(body)
	if n := utf8.RuneCountInString(body); n < 1 || n > 10000 {
		return model.Message{}, apperr.Validation("Request body is invalid", map[string]string{"body": "must be 1-10000 characters"})
	}
	if internal && !u.IsStaff() {
		return model.Message{}, ErrInternalForStaff
	}

	t, err := s.loadForCaller(ctx, u, ticketID)
	if err != nil {
		return model.Message{}, err
	}
	if t.Status == model.StatusClosed {
		return model.Message{}, ErrTicketClosed
	}

	now := s.now()
	switch {
	case internal:
		// Notes are invisible to the customer, so the ticket state stays.
	case u.IsStaff():
		markStaffReply(&t, now)
	default:
		switch t.Status {
		case model.StatusResolved:
			t.Status = model.StatusOpen
			t.ResolvedAt = nil
		case model.StatusWaitingCustomer:
			t.Status = model.StatusInProgress
		}
	}
	t.UpdatedAt = now

	return s.tickets.AddMessage(ctx, model.Message{
		TicketID: t.ID,
		AuthorID: u.ID,
		Body:     body,
		Internal: internal,
	}, t)
}

// TicketUpdate is a partial update from PATCH /tickets/:id. Nil fields are
// left unchanged. SetAssignee distinguishes "assignee_id": null (unassign)
// from a missing field.
type TicketUpdate struct {
	Status      *string
	Priority    *string
	Category    *string
	SetAssignee bool
	AssigneeID  *uint
}

// Update changes a ticket's status, priority, category or assignee. Staff
// may change all of them; a customer may only close their own ticket.
func (s *TicketService) Update(ctx context.Context, u CurrentUser, id uint, up TicketUpdate) (model.Ticket, error) {
	t, err := s.loadForCaller(ctx, u, id)
	if err != nil {
		return model.Ticket{}, err
	}
	if !u.IsStaff() {
		onlyClosing := up.Status != nil && *up.Status == model.StatusClosed &&
			up.Priority == nil && up.Category == nil && !up.SetAssignee
		if !onlyClosing {
			return model.Ticket{}, ErrCustomerPatch
		}
	}

	details := map[string]string{}
	if up.Status != nil {
		checkEnum(details, "status", *up.Status, model.Statuses)
	}
	if up.Priority != nil {
		checkEnum(details, "priority", *up.Priority, model.Priorities)
	}
	if up.Category != nil {
		checkEnum(details, "category", *up.Category, model.Categories)
	}
	if len(details) > 0 {
		return model.Ticket{}, apperr.Validation("Request body is invalid", details)
	}
	if t.Status == model.StatusClosed {
		return model.Ticket{}, ErrTicketClosed
	}

	if up.SetAssignee && up.AssigneeID != nil {
		assignee, err := s.users.FindByID(ctx, *up.AssigneeID)
		if errors.Is(err, repository.ErrNotFound) || (err == nil && !(CurrentUser{Role: assignee.Role}).IsStaff()) {
			return model.Ticket{}, ErrBadAssignee
		}
		if err != nil {
			return model.Ticket{}, err
		}
	}

	now := s.now()
	if up.Status != nil {
		setStatus(&t, *up.Status, now)
	}
	if up.Priority != nil {
		t.Priority = *up.Priority
	}
	if up.Category != nil {
		t.Category = *up.Category
	}
	if up.SetAssignee {
		t.AssigneeID = up.AssigneeID
	}
	t.UpdatedAt = now
	return s.tickets.Save(ctx, t)
}

// loadForCaller loads a ticket the caller may act on: any ticket for staff,
// only their own for customers (404 otherwise).
func (s *TicketService) loadForCaller(ctx context.Context, u CurrentUser, id uint) (model.Ticket, error) {
	t, err := s.tickets.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return model.Ticket{}, ErrTicketNotFound
	}
	if err != nil {
		return model.Ticket{}, err
	}
	if !u.IsStaff() && t.CustomerID != u.ID {
		return model.Ticket{}, ErrTicketNotFound
	}
	return t, nil
}

// markStaffReply applies what a public staff reply does to a ticket. It is
// shared with draft approval, which posts the reply as the staff member.
func markStaffReply(t *model.Ticket, now time.Time) {
	setStatus(t, model.StatusWaitingCustomer, now)
	if t.FirstReplyAt == nil {
		t.FirstReplyAt = &now
	}
}

// setStatus moves a ticket to status, keeping resolved_at in step: it is set
// when a ticket is resolved and cleared when it is reopened.
func setStatus(t *model.Ticket, status string, now time.Time) {
	if t.Status == status {
		return
	}
	t.Status = status
	if status == model.StatusResolved {
		t.ResolvedAt = &now
	} else if status != model.StatusClosed {
		t.ResolvedAt = nil
	}
}

func withoutInternal(msgs []model.Message) []model.Message {
	out := make([]model.Message, 0, len(msgs))
	for _, m := range msgs {
		if !m.Internal {
			out = append(out, m)
		}
	}
	return out
}

// checkEnum records a validation message when value is set but not allowed.
func checkEnum(details map[string]string, field, value string, allowed []string) {
	if value != "" && !slices.Contains(allowed, value) {
		details[field] = "must be one of: " + strings.Join(allowed, ", ")
	}
}
