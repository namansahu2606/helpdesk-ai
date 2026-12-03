package handler

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
)

func (a *testApp) addArticle(t *testing.T, title, body string) model.KBArticle {
	t.Helper()
	var art model.KBArticle
	a.decode(t, a.do(t, "POST", "/api/v1/kb", "Meera", fmt.Sprintf(`{"title":%q,"body":%q}`, title, body)), http.StatusCreated, &art)
	return art
}

func TestKBRoles(t *testing.T) {
	app := newTicketApp(t)
	art := app.addArticle(t, "Resetting your password", "Use the Forgot password link on the login page.")
	path := fmt.Sprintf("/api/v1/kb/%d", art.ID)

	// Customers cannot see the knowledge base at all.
	for method, p := range map[string]string{"GET": "/api/v1/kb", "POST": "/api/v1/kb"} {
		if w := app.do(t, method, p, "Asha", `{"title":"abc","body":"0123456789"}`); w.Code != http.StatusForbidden {
			t.Errorf("customer %s %s = %d, want 403", method, p, w.Code)
		}
	}
	if w := app.do(t, "GET", path, "Asha", ""); w.Code != http.StatusForbidden {
		t.Errorf("customer get = %d, want 403", w.Code)
	}
	if w := app.do(t, "GET", "/api/v1/kb", "", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("anonymous list = %d, want 401", w.Code)
	}

	// Staff can read but not write.
	var got model.KBArticle
	app.decode(t, app.do(t, "GET", path, "Ravi", ""), http.StatusOK, &got)
	if got.Title != art.Title {
		t.Errorf("staff get = %+v", got)
	}
	for _, req := range []struct{ method, path string }{{"POST", "/api/v1/kb"}, {"PUT", path}, {"DELETE", path}} {
		w := app.do(t, req.method, req.path, "Ravi", `{"title":"Changed","body":"Changed body text."}`)
		if w.Code != http.StatusForbidden || errorCode(t, w) != apperr.CodeForbidden {
			t.Errorf("staff %s %s = %d, want 403", req.method, req.path, w.Code)
		}
	}
}

func TestKBAdminCRUD(t *testing.T) {
	app := newTicketApp(t)
	art := app.addArticle(t, "Refund policy", "Refunds are issued within 5 business days.")

	var updated model.KBArticle
	app.decode(t, app.do(t, "PUT", fmt.Sprintf("/api/v1/kb/%d", art.ID), "Meera",
		`{"title":"Refund policy","body":"Refunds are issued within 3 business days."}`), http.StatusOK, &updated)
	if updated.Body != "Refunds are issued within 3 business days." || updated.UpdatedAt.Before(art.UpdatedAt) {
		t.Errorf("updated = %+v", updated)
	}

	if w := app.do(t, "POST", "/api/v1/kb", "Meera", `{"title":"x","body":"short"}`); w.Code != http.StatusBadRequest {
		t.Errorf("invalid article = %d, want 400", w.Code)
	}
	if w := app.do(t, "PUT", "/api/v1/kb/999", "Meera", `{"title":"Missing","body":"Nothing to update here."}`); w.Code != http.StatusNotFound {
		t.Errorf("update missing = %d, want 404", w.Code)
	}

	if w := app.do(t, "DELETE", fmt.Sprintf("/api/v1/kb/%d", art.ID), "Meera", ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", w.Code)
	}
	if w := app.do(t, "GET", fmt.Sprintf("/api/v1/kb/%d", art.ID), "Ravi", ""); w.Code != http.StatusNotFound {
		t.Errorf("get deleted = %d, want 404", w.Code)
	}
	if w := app.do(t, "DELETE", fmt.Sprintf("/api/v1/kb/%d", art.ID), "Meera", ""); w.Code != http.StatusNotFound {
		t.Errorf("delete twice = %d, want 404", w.Code)
	}
}

func TestKBFullTextSearch(t *testing.T) {
	app := newTicketApp(t)
	app.addArticle(t, "Resetting your password", "Use the Forgot password link on the login page.")
	app.addArticle(t, "Refund policy", "Duplicate charges are refunded within 5 business days. Refunds go to the original card.")
	app.addArticle(t, "Billing cycles", "Invoices are sent monthly. Ask support about a refund.")

	search := func(q string) []string {
		var arts []model.KBArticle
		app.decode(t, app.do(t, "GET", "/api/v1/kb?q="+q, "Ravi", ""), http.StatusOK, &arts)
		titles := make([]string, len(arts))
		for i, a := range arts {
			titles[i] = a.Title
		}
		return titles
	}

	// Stemming: "reset" finds "Resetting".
	if got := search("reset"); len(got) != 1 || got[0] != "Resetting your password" {
		t.Errorf("reset = %v", got)
	}
	// Ranking: the article about refunds comes before the one mentioning them.
	if got := search("refund"); len(got) != 2 || got[0] != "Refund policy" {
		t.Errorf("refund = %v", got)
	}
	// Operators and quotes are plain text, never SQL or tsquery syntax.
	if got := search("%27%20OR%201%3D1%20--%20%26%7C%21"); len(got) != 0 {
		t.Errorf("injection-looking query = %v", got)
	}
	if got := search(""); len(got) != 3 {
		t.Errorf("empty q should list all, got %v", got)
	}
}
