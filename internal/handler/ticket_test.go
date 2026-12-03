package handler

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/namansahu2606/helpdesk-ai/internal/model"
)

// newTicketApp is a test app with the cast from the brief: Asha and Kiran
// (customers), Ravi (staff) and Meera (admin).
func newTicketApp(t *testing.T) *testApp {
	t.Helper()
	app := newTestApp(t)
	app.addUser(t, "Asha", model.RoleCustomer)
	app.addUser(t, "Kiran", model.RoleCustomer)
	app.addUser(t, "Ravi", model.RoleStaff)
	app.addUser(t, "Meera", model.RoleAdmin)
	return app
}

func (a *testApp) raise(t *testing.T, as, subject string) CustomerTicket {
	t.Helper()
	var tk CustomerTicket
	a.decode(t, a.do(t, "POST", "/api/v1/tickets", as,
		`{"subject":"`+subject+`","body":"Password reset email never arrives."}`), http.StatusCreated, &tk)
	return tk
}

func ticketPath(id uint, rest string) string {
	return fmt.Sprintf("/api/v1/tickets/%d%s", id, rest)
}

func TestRaiseTicket(t *testing.T) {
	app := newTicketApp(t)

	w := app.do(t, "POST", "/api/v1/tickets", "Asha", `{"subject":"Password reset","body":"Password reset email never arrives."}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("customer raise = %d %s", w.Code, w.Body)
	}
	for _, hidden := range []string{"priority", "assignee_id", "triage_status", "customer_id"} {
		if strings.Contains(w.Body.String(), `"`+hidden+`"`) {
			t.Errorf("customer response contains staff-only field %q: %s", hidden, w.Body)
		}
	}

	for _, as := range []string{"Ravi", "Meera"} {
		if w := app.do(t, "POST", "/api/v1/tickets", as, `{"subject":"Password reset","body":"Password reset email never arrives."}`); w.Code != http.StatusForbidden {
			t.Errorf("%s raise = %d, want 403", as, w.Code)
		}
	}
	if w := app.do(t, "POST", "/api/v1/tickets", "", `{"subject":"x","body":"y"}`); w.Code != http.StatusUnauthorized {
		t.Errorf("anonymous raise = %d, want 401", w.Code)
	}
	if w := app.do(t, "POST", "/api/v1/tickets", "Asha", `{"subject":"Hi","body":"short"}`); w.Code != http.StatusBadRequest {
		t.Errorf("invalid ticket = %d, want 400", w.Code)
	}
}

func TestCustomersOnlySeeTheirOwnTickets(t *testing.T) {
	app := newTicketApp(t)
	ashas := app.raise(t, "Asha", "Asha ticket")
	app.raise(t, "Kiran", "Kiran ticket")

	var page struct {
		Items []CustomerTicket `json:"items"`
		Total int64            `json:"total"`
	}
	app.decode(t, app.do(t, "GET", "/api/v1/tickets", "Asha", ""), http.StatusOK, &page)
	if page.Total != 1 || page.Items[0].ID != ashas.ID {
		t.Errorf("Asha's list = %+v, want only her ticket", page)
	}

	for _, req := range []struct{ method, path, body string }{
		{"GET", ticketPath(ashas.ID, ""), ""},
		{"POST", ticketPath(ashas.ID, "/messages"), `{"body":"Me too"}`},
		{"PATCH", ticketPath(ashas.ID, ""), `{"status":"closed"}`},
		{"GET", ticketPath(9999, ""), ""},
	} {
		if w := app.do(t, req.method, req.path, "Kiran", req.body); w.Code != http.StatusNotFound {
			t.Errorf("Kiran %s %s = %d, want 404 (not 403, so IDs cannot be probed)", req.method, req.path, w.Code)
		}
	}
}

func TestInternalNotesAreHiddenFromCustomers(t *testing.T) {
	app := newTicketApp(t)
	tk := app.raise(t, "Asha", "Password reset")

	if w := app.do(t, "POST", ticketPath(tk.ID, "/messages"), "Ravi", `{"body":"SECRET-NOTE: mail provider is down","internal":true}`); w.Code != http.StatusCreated {
		t.Fatalf("internal note = %d %s", w.Code, w.Body)
	}
	if w := app.do(t, "POST", ticketPath(tk.ID, "/messages"), "Ravi", `{"body":"Hi Asha, please check your spam folder."}`); w.Code != http.StatusCreated {
		t.Fatalf("reply = %d", w.Code)
	}
	if w := app.do(t, "POST", ticketPath(tk.ID, "/messages"), "Asha", `{"body":"Trying to sneak a note","internal":true}`); w.Code != http.StatusForbidden {
		t.Errorf("customer internal note = %d, want 403", w.Code)
	}

	w := app.do(t, "GET", ticketPath(tk.ID, ""), "Asha", "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "SECRET-NOTE") || strings.Contains(w.Body.String(), `"internal"`) {
		t.Errorf("customer view leaks the note: %s", w.Body)
	}
	var view CustomerTicket
	app.decode(t, w, http.StatusOK, &view)
	if len(view.Messages) != 1 || view.Messages[0].From != "support" || view.Status != model.StatusWaitingCustomer {
		t.Errorf("customer view = %+v", view)
	}

	var staff model.Ticket
	app.decode(t, app.do(t, "GET", ticketPath(tk.ID, ""), "Ravi", ""), http.StatusOK, &staff)
	if len(staff.Messages) != 2 || !staff.Messages[0].Internal || staff.FirstReplyAt == nil {
		t.Errorf("staff view = %+v", staff)
	}
}

func TestStaffQueueSortsByPriorityAndFilters(t *testing.T) {
	app := newTicketApp(t)
	ids := map[string]uint{}
	for _, p := range []string{"low", "urgent", "medium", "high"} {
		tk := app.raise(t, "Asha", "Ticket "+p)
		ids[p] = tk.ID
		if w := app.do(t, "PATCH", ticketPath(tk.ID, ""), "Ravi", `{"priority":"`+p+`"}`); w.Code != http.StatusOK {
			t.Fatalf("set priority = %d %s", w.Code, w.Body)
		}
	}
	app.do(t, "PATCH", ticketPath(ids["high"], ""), "Ravi", fmt.Sprintf(`{"assignee_id":%d,"category":"account"}`, app.ids["Ravi"]))

	list := func(as, query string) ([]model.Ticket, int64) {
		t.Helper()
		var page struct {
			Items []model.Ticket `json:"items"`
			Total int64          `json:"total"`
		}
		app.decode(t, app.do(t, "GET", "/api/v1/tickets"+query, as, ""), http.StatusOK, &page)
		return page.Items, page.Total
	}

	queue, total := list("Ravi", "")
	var order []string
	for _, tk := range queue {
		order = append(order, tk.Priority)
	}
	if total != 4 || strings.Join(order, ",") != "urgent,high,medium,low" {
		t.Errorf("queue order = %v (total %d), want urgent,high,medium,low", order, total)
	}

	cases := []struct {
		query string
		want  []uint
	}{
		{"?priority=urgent", []uint{ids["urgent"]}},
		{"?assignee=me", []uint{ids["high"]}},
		{"?category=account", []uint{ids["high"]}},
		{"?status=open&limit=2&page=2", []uint{ids["medium"], ids["low"]}},
	}
	for _, c := range cases {
		got, _ := list("Meera", c.query)
		if c.query == "?assignee=me" {
			got, _ = list("Ravi", c.query)
		}
		var gotIDs []uint
		for _, tk := range got {
			gotIDs = append(gotIDs, tk.ID)
		}
		if fmt.Sprint(gotIDs) != fmt.Sprint(c.want) {
			t.Errorf("%s = %v, want %v", c.query, gotIDs, c.want)
		}
	}
	if _, total := list("Ravi", "?assignee=unassigned"); total != 3 {
		t.Errorf("unassigned total = %d, want 3", total)
	}
	for _, q := range []string{"?status=pending", "?limit=500", "?page=abc"} {
		if w := app.do(t, "GET", "/api/v1/tickets"+q, "Ravi", ""); w.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400", q, w.Code)
		}
	}
}

func TestStatusRulesThroughTheAPI(t *testing.T) {
	app := newTicketApp(t)
	tk := app.raise(t, "Asha", "Password reset")
	status := func() string {
		var v CustomerTicket
		app.decode(t, app.do(t, "GET", ticketPath(tk.ID, ""), "Asha", ""), http.StatusOK, &v)
		return v.Status
	}

	steps := []struct {
		name, method, path, as, body string
		wantCode                     int
		wantStatus                   string
	}{
		{"staff picks it up", "PATCH", "", "Ravi", `{"status":"in_progress"}`, 200, "in_progress"},
		{"staff replies", "POST", "/messages", "Ravi", `{"body":"Please check spam."}`, 201, "waiting_customer"},
		{"customer answers", "POST", "/messages", "Asha", `{"body":"That worked, thanks!"}`, 201, "in_progress"},
		{"staff resolves", "PATCH", "", "Ravi", `{"status":"resolved"}`, 200, "resolved"},
		{"customer reopens by replying", "POST", "/messages", "Asha", `{"body":"It broke again"}`, 201, "open"},
		{"customer cannot change priority", "PATCH", "", "Asha", `{"priority":"urgent"}`, 403, "open"},
		{"customer closes their ticket", "PATCH", "", "Asha", `{"status":"closed"}`, 200, "closed"},
		{"no replies once closed", "POST", "/messages", "Asha", `{"body":"Hello?"}`, 409, "closed"},
		{"staff cannot reopen a closed ticket", "PATCH", "", "Ravi", `{"status":"open"}`, 409, "closed"},
	}
	for _, s := range steps {
		w := app.do(t, s.method, ticketPath(tk.ID, s.path), s.as, s.body)
		if w.Code != s.wantCode {
			t.Fatalf("%s: %d %s, want %d", s.name, w.Code, w.Body, s.wantCode)
		}
		if got := status(); got != s.wantStatus {
			t.Fatalf("%s: status %q, want %q", s.name, got, s.wantStatus)
		}
	}
}

func TestPatchAssigneeAndValidation(t *testing.T) {
	app := newTicketApp(t)
	tk := app.raise(t, "Asha", "Password reset")

	var got model.Ticket
	app.decode(t, app.do(t, "PATCH", ticketPath(tk.ID, ""), "Meera", fmt.Sprintf(`{"assignee_id":%d}`, app.ids["Ravi"])), http.StatusOK, &got)
	if got.AssigneeID == nil || *got.AssigneeID != app.ids["Ravi"] {
		t.Fatalf("assignee = %v", got.AssigneeID)
	}
	app.decode(t, app.do(t, "PATCH", ticketPath(tk.ID, ""), "Ravi", `{"status":"in_progress"}`), http.StatusOK, &got)
	if got.AssigneeID == nil {
		t.Error("a missing assignee_id field must leave the assignee unchanged")
	}
	app.decode(t, app.do(t, "PATCH", ticketPath(tk.ID, ""), "Ravi", `{"assignee_id":null}`), http.StatusOK, &got)
	if got.AssigneeID != nil {
		t.Error("assignee_id null must unassign")
	}

	for _, body := range []string{
		fmt.Sprintf(`{"assignee_id":%d}`, app.ids["Kiran"]),
		`{"assignee_id":"ravi"}`,
		`{}`,
		`{"category":"sales"}`,
	} {
		if w := app.do(t, "PATCH", ticketPath(tk.ID, ""), "Ravi", body); w.Code != http.StatusBadRequest {
			t.Errorf("PATCH %s = %d, want 400", body, w.Code)
		}
	}
	if w := app.do(t, "GET", "/api/v1/tickets/abc", "Ravi", ""); w.Code != http.StatusBadRequest {
		t.Errorf("bad id = %d, want 400", w.Code)
	}
}
