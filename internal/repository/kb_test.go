package repository

import (
	"context"
	"testing"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/testdb"
)

func TestSimilarResolved(t *testing.T) {
	db := testdb.Open(t, "repository_test")
	ctx := context.Background()
	users, tickets := NewUserRepo(db), NewTicketRepo(db)

	customer, err := users.Create(ctx, model.User{Name: "Asha", Email: "asha@example.com", PasswordHash: "x", Role: model.RoleCustomer})
	if err != nil {
		t.Fatal(err)
	}
	staff, err := users.Create(ctx, model.User{Name: "Ravi", Email: "ravi@example.com", PasswordHash: "x", Role: model.RoleStaff})
	if err != nil {
		t.Fatal(err)
	}

	add := func(subject, body, status string) model.Ticket {
		tk, err := tickets.Create(ctx, model.Ticket{Subject: subject, Body: body, Status: status, CustomerID: customer.ID})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	best := add("Charged twice", "I was charged twice, please refund the duplicate charge.", model.StatusResolved)
	other := add("Invoice question", "Is a refund possible for last month?", model.StatusClosed)
	add("Charged twice again", "Another duplicate charge and refund request.", model.StatusOpen)
	add("Login broken", "Cannot sign in.", model.StatusResolved)

	for _, m := range []model.Message{
		{TicketID: best.ID, AuthorID: staff.ID, Body: "Card looks fraudulent", Internal: true},
		{TicketID: best.ID, AuthorID: staff.ID, Body: "We refunded the duplicate charge."},
	} {
		if _, err := tickets.AddMessage(ctx, m, best); err != nil {
			t.Fatal(err)
		}
	}

	got, err := tickets.SimilarResolved(ctx, "duplicate refund", 5)
	if err != nil {
		t.Fatal(err)
	}
	// Only resolved and closed tickets, best match first; the open ticket
	// and the unrelated one are left out.
	if len(got) != 2 || got[0].ID != best.ID || got[1].ID != other.ID {
		t.Fatalf("got %d tickets: %+v", len(got), got)
	}
	if len(got[0].Messages) != 1 || got[0].Messages[0].Internal {
		t.Errorf("messages = %+v, want only the public reply", got[0].Messages)
	}

	if got, _ := tickets.SimilarResolved(ctx, "duplicate refund", 1); len(got) != 1 {
		t.Errorf("limit ignored: %d results", len(got))
	}
	if got, err := tickets.SimilarResolved(ctx, "') OR 1=1 --", 5); err != nil || len(got) != 0 {
		t.Errorf("injection-looking query = %v, %v", got, err)
	}
}
