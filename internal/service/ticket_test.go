package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
)

var (
	asha  = CurrentUser{ID: 1, Role: model.RoleCustomer}
	kiran = CurrentUser{ID: 2, Role: model.RoleCustomer}
	ravi  = CurrentUser{ID: 3, Role: model.RoleStaff}
	meera = CurrentUser{ID: 4, Role: model.RoleAdmin}
)

// ticketFixture is a TicketService over fresh fakes, with users 1-4 above
// and a fixed clock.
type ticketFixture struct {
	svc     *TicketService
	tickets *fakeTicketStore
	queue   *fakeQueue
	now     time.Time
}

func newTicketFixture(t *testing.T) *ticketFixture {
	t.Helper()
	users := newFakeUserStore()
	for _, u := range []model.User{
		{Email: "asha@example.com", Role: model.RoleCustomer},
		{Email: "kiran@example.com", Role: model.RoleCustomer},
		{Email: "ravi@example.com", Role: model.RoleStaff},
		{Email: "meera@example.com", Role: model.RoleAdmin},
	} {
		if _, err := users.Create(context.Background(), u); err != nil {
			t.Fatal(err)
		}
	}
	f := &ticketFixture{tickets: newFakeTicketStore(), queue: &fakeQueue{}, now: fixedNow}
	f.svc = NewTicketService(f.tickets, users, f.queue)
	f.svc.now = func() time.Time { return f.now }
	return f
}

func (f *ticketFixture) raise(t *testing.T, u CurrentUser) model.Ticket {
	t.Helper()
	tk, err := f.svc.Create(context.Background(), u, "Password reset", "Password reset email never arrives.")
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func (f *ticketFixture) setStatus(id uint, status string) {
	tk := f.tickets.tickets[id]
	tk.Status = status
	f.tickets.tickets[id] = tk
}

func TestCreateTicket(t *testing.T) {
	tests := []struct {
		name          string
		user          CurrentUser
		subject, body string
		wantErr       error
		wantCode      string
	}{
		{"customer raises a ticket", asha, "Password reset", "Password reset email never arrives.", nil, ""},
		{"staff cannot raise tickets", ravi, "Password reset", "Password reset email never arrives.", ErrCustomersOnly, ""},
		{"admin cannot raise tickets", meera, "Password reset", "Password reset email never arrives.", ErrCustomersOnly, ""},
		{"subject too short", asha, " a ", "Password reset email never arrives.", nil, apperr.CodeValidationFailed},
		{"body too short", asha, "Password reset", "help", nil, apperr.CodeValidationFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTicketFixture(t)
			tk, err := f.svc.Create(context.Background(), tt.user, tt.subject, tt.body)
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			case tt.wantCode != "":
				if errCode(err) != tt.wantCode {
					t.Fatalf("err = %v, want %s", err, tt.wantCode)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				if tk.CustomerID != asha.ID || tk.Status != model.StatusOpen || tk.TriageStatus != model.TriagePending {
					t.Errorf("ticket = %+v; want Asha's, open and pending triage", tk)
				}
				if len(f.queue.ids) != 1 || f.queue.ids[0] != tk.ID {
					t.Errorf("queued %v, want [%d]", f.queue.ids, tk.ID)
				}
				return
			}
			if len(f.tickets.tickets) != 0 || len(f.queue.ids) != 0 {
				t.Error("ticket stored or queued despite the error")
			}
		})
	}
}

func TestCreateWithoutQueueStillSaves(t *testing.T) {
	f := newTicketFixture(t)
	f.svc.queue = nil
	if tk := f.raise(t, asha); tk.TriageStatus != model.TriagePending {
		t.Errorf("triage status = %q, want pending so Resume picks it up", tk.TriageStatus)
	}
}

func TestListScopesCustomersAndOrdersTheQueue(t *testing.T) {
	f := newTicketFixture(t)
	f.raise(t, asha)
	f.raise(t, kiran)
	ctx := context.Background()

	page, err := f.svc.List(ctx, asha, ListParams{Assignee: "me"})
	if err != nil || page.Total != 1 || page.Items[0].CustomerID != asha.ID {
		t.Fatalf("customer list = %+v, %v; want only Asha's ticket", page, err)
	}
	if f.tickets.lastFilter.CustomerID != asha.ID || f.tickets.lastFilter.QueueOrder || f.tickets.lastFilter.AssigneeID != 0 {
		t.Errorf("customer filter = %+v", f.tickets.lastFilter)
	}

	page, err = f.svc.List(ctx, ravi, ListParams{Assignee: "me", Page: 2, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	lf := f.tickets.lastFilter
	if lf.CustomerID != 0 || !lf.QueueOrder || lf.AssigneeID != ravi.ID || lf.Limit != 5 || lf.Offset != 5 {
		t.Errorf("staff filter = %+v", lf)
	}
	if page.Page != 2 || page.Limit != 5 {
		t.Errorf("page = %+v", page)
	}

	if _, err := f.svc.List(ctx, meera, ListParams{Assignee: "unassigned"}); err != nil || !f.tickets.lastFilter.Unassigned {
		t.Errorf("unassigned filter = %+v, %v", f.tickets.lastFilter, err)
	}
	if page, _ := f.svc.List(ctx, ravi, ListParams{}); page.Limit != DefaultPageSize || page.Page != 1 {
		t.Errorf("defaults = %+v", page)
	}

	for _, bad := range []ListParams{
		{Status: "pending"}, {Priority: "critical"}, {Category: "sales"},
		{Assignee: "bob"}, {Page: -1}, {Limit: MaxPageSize + 1},
	} {
		if _, err := f.svc.List(ctx, ravi, bad); errCode(err) != apperr.CodeValidationFailed {
			t.Errorf("List(%+v) err = %v, want validation error", bad, err)
		}
	}
}

func TestGetHidesOtherCustomersAndInternalNotes(t *testing.T) {
	f := newTicketFixture(t)
	tk := f.raise(t, asha)
	ctx := context.Background()
	if _, err := f.svc.Reply(ctx, ravi, tk.ID, "Checking with the mail team.", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Reply(ctx, ravi, tk.ID, "Hi Asha, please check spam.", false); err != nil {
		t.Fatal(err)
	}

	got, err := f.svc.Get(ctx, asha, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Internal {
		t.Errorf("customer sees %+v; want only the public reply", got.Messages)
	}

	staffView, err := f.svc.Get(ctx, ravi, tk.ID)
	if err != nil || len(staffView.Messages) != 2 {
		t.Errorf("staff sees %d messages, %v; want both", len(staffView.Messages), err)
	}

	if _, err := f.svc.Get(ctx, kiran, tk.ID); !errors.Is(err, ErrTicketNotFound) {
		t.Errorf("other customer err = %v, want 404 so ticket IDs cannot be probed", err)
	}
	if _, err := f.svc.Get(ctx, ravi, 999); !errors.Is(err, ErrTicketNotFound) {
		t.Errorf("missing ticket err = %v", err)
	}
}

func TestReplyStatusRules(t *testing.T) {
	tests := []struct {
		name       string
		from       string
		by         CurrentUser
		internal   bool
		wantStatus string
		wantErr    error
	}{
		{"staff reply asks the customer", model.StatusOpen, ravi, false, model.StatusWaitingCustomer, nil},
		{"admin reply works like staff", model.StatusInProgress, meera, false, model.StatusWaitingCustomer, nil},
		{"internal note changes nothing", model.StatusOpen, ravi, true, model.StatusOpen, nil},
		{"customer answers a question", model.StatusWaitingCustomer, asha, false, model.StatusInProgress, nil},
		{"customer reply reopens a resolved ticket", model.StatusResolved, asha, false, model.StatusOpen, nil},
		{"customer reply on an open ticket", model.StatusOpen, asha, false, model.StatusOpen, nil},
		{"no replies on a closed ticket", model.StatusClosed, asha, false, model.StatusClosed, ErrTicketClosed},
		{"no staff replies on a closed ticket", model.StatusClosed, ravi, false, model.StatusClosed, ErrTicketClosed},
		{"customers cannot write internal notes", model.StatusOpen, asha, true, model.StatusOpen, ErrInternalForStaff},
		{"other customers cannot reply", model.StatusOpen, kiran, false, model.StatusOpen, ErrTicketNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTicketFixture(t)
			tk := f.raise(t, asha)
			f.setStatus(tk.ID, tt.from)
			if tt.from == model.StatusResolved {
				stored := f.tickets.tickets[tk.ID]
				stored.ResolvedAt = &f.now
				f.tickets.tickets[tk.ID] = stored
			}

			_, err := f.svc.Reply(context.Background(), tt.by, tk.ID, "Some reply text", tt.internal)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			got := f.tickets.tickets[tk.ID]
			if got.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", got.Status, tt.wantStatus)
			}
			if tt.wantErr != nil && len(f.tickets.messages) != 0 {
				t.Error("message stored despite the error")
			}
			if tt.from == model.StatusResolved && tt.wantErr == nil && got.ResolvedAt != nil {
				t.Error("resolved_at not cleared when the ticket was reopened")
			}
		})
	}
}

func TestFirstReplyAtIsSetOnce(t *testing.T) {
	f := newTicketFixture(t)
	tk := f.raise(t, asha)
	ctx := context.Background()

	if _, err := f.svc.Reply(ctx, ravi, tk.ID, "Internal only", true); err != nil {
		t.Fatal(err)
	}
	if f.tickets.tickets[tk.ID].FirstReplyAt != nil {
		t.Fatal("an internal note counted as the first reply")
	}
	if _, err := f.svc.Reply(ctx, ravi, tk.ID, "First answer", false); err != nil {
		t.Fatal(err)
	}
	first := *f.tickets.tickets[tk.ID].FirstReplyAt

	f.now = f.now.Add(time.Hour)
	if _, err := f.svc.Reply(ctx, ravi, tk.ID, "Second answer", false); err != nil {
		t.Fatal(err)
	}
	if got := *f.tickets.tickets[tk.ID].FirstReplyAt; !got.Equal(first) {
		t.Errorf("first_reply_at moved from %v to %v", first, got)
	}
}

func TestReplyValidation(t *testing.T) {
	f := newTicketFixture(t)
	tk := f.raise(t, asha)
	if _, err := f.svc.Reply(context.Background(), asha, tk.ID, "   ", false); errCode(err) != apperr.CodeValidationFailed {
		t.Errorf("blank reply err = %v", err)
	}
	if _, err := f.svc.Reply(context.Background(), ravi, 999, "Hello", false); !errors.Is(err, ErrTicketNotFound) {
		t.Errorf("missing ticket err = %v", err)
	}
}

func TestUpdateTicket(t *testing.T) {
	str := func(s string) *string { return &s }
	id := func(u uint) *uint { return &u }
	tests := []struct {
		name     string
		by       CurrentUser
		from     string
		up       TicketUpdate
		wantErr  error
		wantCode string
		check    func(t *testing.T, got model.Ticket)
	}{
		{"staff sets priority and category", ravi, model.StatusOpen,
			TicketUpdate{Priority: str("high"), Category: str("account")}, nil, "",
			func(t *testing.T, got model.Ticket) {
				if got.Priority != "high" || got.Category != "account" {
					t.Errorf("got %+v", got)
				}
			}},
		{"staff assigns to staff", ravi, model.StatusOpen,
			TicketUpdate{SetAssignee: true, AssigneeID: id(ravi.ID)}, nil, "",
			func(t *testing.T, got model.Ticket) {
				if got.AssigneeID == nil || *got.AssigneeID != ravi.ID {
					t.Errorf("assignee = %v", got.AssigneeID)
				}
			}},
		{"admin unassigns", meera, model.StatusOpen,
			TicketUpdate{SetAssignee: true}, nil, "",
			func(t *testing.T, got model.Ticket) {
				if got.AssigneeID != nil {
					t.Errorf("assignee = %v, want nil", *got.AssigneeID)
				}
			}},
		{"cannot assign to a customer", ravi, model.StatusOpen,
			TicketUpdate{SetAssignee: true, AssigneeID: id(kiran.ID)}, ErrBadAssignee, "", nil},
		{"cannot assign to an unknown user", ravi, model.StatusOpen,
			TicketUpdate{SetAssignee: true, AssigneeID: id(99)}, ErrBadAssignee, "", nil},
		{"staff resolves: resolved_at set", ravi, model.StatusInProgress,
			TicketUpdate{Status: str(model.StatusResolved)}, nil, "",
			func(t *testing.T, got model.Ticket) {
				if got.Status != model.StatusResolved || got.ResolvedAt == nil {
					t.Errorf("got %+v", got)
				}
			}},
		{"customer closes own ticket", asha, model.StatusResolved,
			TicketUpdate{Status: str(model.StatusClosed)}, nil, "",
			func(t *testing.T, got model.Ticket) {
				if got.Status != model.StatusClosed {
					t.Errorf("status = %q", got.Status)
				}
			}},
		{"customer cannot change priority", asha, model.StatusOpen,
			TicketUpdate{Priority: str("urgent")}, ErrCustomerPatch, "", nil},
		{"customer cannot resolve", asha, model.StatusOpen,
			TicketUpdate{Status: str(model.StatusResolved)}, ErrCustomerPatch, "", nil},
		{"customer cannot close with extra fields", asha, model.StatusOpen,
			TicketUpdate{Status: str(model.StatusClosed), Category: str("billing")}, ErrCustomerPatch, "", nil},
		{"other customer gets 404", kiran, model.StatusOpen,
			TicketUpdate{Status: str(model.StatusClosed)}, ErrTicketNotFound, "", nil},
		{"closed tickets are final", ravi, model.StatusClosed,
			TicketUpdate{Status: str(model.StatusOpen)}, ErrTicketClosed, "", nil},
		{"unknown status", ravi, model.StatusOpen,
			TicketUpdate{Status: str("pending")}, nil, apperr.CodeValidationFailed, nil},
		{"unknown priority", ravi, model.StatusOpen,
			TicketUpdate{Priority: str("critical")}, nil, apperr.CodeValidationFailed, nil},
		{"unknown category", ravi, model.StatusOpen,
			TicketUpdate{Category: str("sales")}, nil, apperr.CodeValidationFailed, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newTicketFixture(t)
			tk := f.raise(t, asha)
			f.setStatus(tk.ID, tt.from)
			before := f.tickets.tickets[tk.ID]

			got, err := f.svc.Update(context.Background(), tt.by, tk.ID, tt.up)

			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			case tt.wantCode != "":
				if errCode(err) != tt.wantCode {
					t.Fatalf("err = %v, want %s", err, tt.wantCode)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				tt.check(t, got)
				return
			}
			if after := f.tickets.tickets[tk.ID]; after.Status != before.Status || after.Priority != before.Priority {
				t.Error("ticket changed despite the error")
			}
		})
	}
}

func TestReopeningClearsResolvedAt(t *testing.T) {
	f := newTicketFixture(t)
	tk := f.raise(t, asha)
	str := func(s string) *string { return &s }
	ctx := context.Background()
	if _, err := f.svc.Update(ctx, ravi, tk.ID, TicketUpdate{Status: str(model.StatusResolved)}); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.Update(ctx, ravi, tk.ID, TicketUpdate{Status: str(model.StatusInProgress)})
	if err != nil || got.ResolvedAt != nil {
		t.Errorf("reopened = %+v, %v; want resolved_at cleared", got, err)
	}
}
