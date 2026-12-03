package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const (
	testSecret   = "test-secret-that-is-at-least-32-characters"
	testPassword = "correct-horse"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

// testApp is the real router on top of the real repositories and a clean
// test database, plus the users created for the test.
type testApp struct {
	router *gin.Engine
	auth   *service.AuthService
	tokens map[string]string
	ids    map[string]uint
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	return newTestAppWith(t, openTestDB(t), nil)
}

// newTestAppWith builds the app on db with the given triage queue (nil: new
// tickets just stay pending).
func newTestAppWith(t *testing.T, db *gorm.DB, queue service.TriageQueue) *testApp {
	t.Helper()
	users := repository.NewUserRepo(db)
	tickets := repository.NewTicketRepo(db)
	auth := service.NewAuthService(users, testSecret, bcrypt.MinCost)
	return &testApp{
		router: NewRouter(RouterConfig{
			Auth:    auth,
			Users:   service.NewUserService(users),
			Tickets: service.NewTicketService(tickets, users, queue),
			KB:      service.NewKBService(repository.NewKBRepo(db)),
			Drafts:  service.NewDraftService(repository.NewDraftRepo(db), tickets, queue),
			Stats:   service.NewStatsService(repository.NewStatsRepo(db)),
		}),
		auth:   auth,
		tokens: map[string]string{},
		ids:    map[string]uint{},
	}
}

// addUser creates a user with the given role directly (the public API can
// only create customers) and logs in through the API.
func (a *testApp) addUser(t *testing.T, name, role string) {
	t.Helper()
	email := strings.ToLower(name) + "@example.com"
	u, err := a.auth.CreateUser(context.Background(), name, email, testPassword, role)
	if err != nil {
		t.Fatal(err)
	}
	var res TokenResponse
	a.decode(t, a.do(t, "POST", "/api/v1/auth/login", "", `{"email":"`+email+`","password":"`+testPassword+`"}`), http.StatusOK, &res)
	a.tokens[name] = res.AccessToken
	a.ids[name] = u.ID
}

// do sends a request as the named user ("" for anonymous).
func (a *testApp) do(t *testing.T, method, path, as, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if as != "" {
		req.Header.Set("Authorization", "Bearer "+a.tokens[as])
	}
	w := httptest.NewRecorder()
	a.router.ServeHTTP(w, req)
	return w
}

func (a *testApp) decode(t *testing.T, w *httptest.ResponseRecorder, wantStatus int, v any) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d; body %s", w.Code, wantStatus, w.Body)
	}
	if v != nil {
		if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
			t.Fatalf("decode %s: %v", w.Body, err)
		}
	}
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body apperr.Body
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("not an error body: %s", w.Body)
	}
	return body.Code
}

func TestRegisterAlwaysCreatesACustomer(t *testing.T) {
	app := newTestApp(t)
	var u model.User
	app.decode(t, app.do(t, "POST", "/api/v1/auth/register", "",
		`{"name":"Asha","email":"asha@example.com","password":"correct-horse","role":"admin"}`), http.StatusCreated, &u)
	if u.Role != model.RoleCustomer {
		t.Errorf("role = %q, want customer even when the body asks for admin", u.Role)
	}
	if w := app.do(t, "POST", "/api/v1/auth/register", "", `{"name":"Asha 2","email":"ASHA@example.com","password":"correct-horse"}`); w.Code != http.StatusConflict {
		t.Errorf("duplicate email = %d, want 409", w.Code)
	}
	w := app.do(t, "POST", "/api/v1/auth/register", "", `{"name":"A","email":"nope","password":"x"}`)
	var body apperr.Body
	app.decode(t, w, http.StatusBadRequest, &body)
	for _, field := range []string{"name", "email", "password"} {
		if body.Details[field] == "" {
			t.Errorf("no validation message for %s: %+v", field, body.Details)
		}
	}
	if w := app.do(t, "POST", "/api/v1/auth/register", "", `{"name":`); errorCode(t, w) != apperr.CodeInvalidJSON {
		t.Errorf("broken JSON = %s", w.Body)
	}
}

func TestLoginRefreshLogoutMe(t *testing.T) {
	app := newTestApp(t)
	app.addUser(t, "Asha", model.RoleCustomer)

	if w := app.do(t, "POST", "/api/v1/auth/login", "", `{"email":"asha@example.com","password":"wrong-horse"}`); errorCode(t, w) != apperr.CodeInvalidCredentials {
		t.Errorf("wrong password = %s", w.Body)
	}

	var login TokenResponse
	app.decode(t, app.do(t, "POST", "/api/v1/auth/login", "", `{"email":"asha@example.com","password":"correct-horse"}`), http.StatusOK, &login)
	if login.TokenType != "Bearer" || login.ExpiresIn != 900 || login.RefreshToken == "" {
		t.Errorf("login = %+v", login)
	}

	body := `{"refresh_token":"` + login.RefreshToken + `"}`
	var refreshed TokenResponse
	app.decode(t, app.do(t, "POST", "/api/v1/auth/refresh", "", body), http.StatusOK, &refreshed)
	if w := app.do(t, "POST", "/api/v1/auth/refresh", "", body); w.Code != http.StatusUnauthorized {
		t.Errorf("reused refresh token = %d, want 401", w.Code)
	}
	if w := app.do(t, "POST", "/api/v1/auth/refresh", "", `{}`); w.Code != http.StatusBadRequest {
		t.Errorf("missing refresh token = %d, want 400", w.Code)
	}

	app.tokens["Asha"] = refreshed.AccessToken
	var me model.User
	app.decode(t, app.do(t, "GET", "/api/v1/auth/me", "Asha", ""), http.StatusOK, &me)
	if me.Email != "asha@example.com" || strings.Contains(app.do(t, "GET", "/api/v1/auth/me", "Asha", "").Body.String(), "password") {
		t.Errorf("me = %+v", me)
	}

	if w := app.do(t, "POST", "/api/v1/auth/logout", "", `{"refresh_token":"`+refreshed.RefreshToken+`"}`); w.Code != http.StatusNoContent {
		t.Errorf("logout = %d", w.Code)
	}
	if w := app.do(t, "POST", "/api/v1/auth/refresh", "", `{"refresh_token":"`+refreshed.RefreshToken+`"}`); w.Code != http.StatusUnauthorized {
		t.Errorf("refresh after logout = %d, want 401", w.Code)
	}
}

func TestAuthHeaderRules(t *testing.T) {
	app := newTestApp(t)
	app.addUser(t, "Asha", model.RoleCustomer)
	for _, header := range []string{"", "Token abc", "Bearer", "Bearer  " + app.tokens["Asha"], "Bearer not.a.jwt"} {
		req := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		w := httptest.NewRecorder()
		app.router.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized || errorCode(t, w) != apperr.CodeUnauthorized {
			t.Errorf("Authorization %q = %d %s, want 401 UNAUTHORIZED", header, w.Code, w.Body)
		}
		if w.Header().Get("X-Request-ID") == "" {
			t.Error("response has no X-Request-ID")
		}
	}
}

func TestOnlyAdminsManageRoles(t *testing.T) {
	app := newTestApp(t)
	app.addUser(t, "Meera", model.RoleAdmin)
	app.addUser(t, "Ravi", model.RoleStaff)
	app.addUser(t, "Asha", model.RoleCustomer)

	for _, as := range []string{"Ravi", "Asha"} {
		if w := app.do(t, "GET", "/api/v1/admin/users", as, ""); w.Code != http.StatusForbidden {
			t.Errorf("%s list users = %d, want 403", as, w.Code)
		}
		if w := app.do(t, "PATCH", "/api/v1/admin/users/3/role", as, `{"role":"staff"}`); w.Code != http.StatusForbidden {
			t.Errorf("%s change role = %d, want 403", as, w.Code)
		}
	}
	if w := app.do(t, "GET", "/api/v1/admin/users", "", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("anonymous list users = %d, want 401", w.Code)
	}

	var list []model.User
	app.decode(t, app.do(t, "GET", "/api/v1/admin/users", "Meera", ""), http.StatusOK, &list)
	if len(list) != 3 {
		t.Errorf("users = %d, want 3", len(list))
	}

	var promoted model.User
	app.decode(t, app.do(t, "PATCH", "/api/v1/admin/users/3/role", "Meera", `{"role":"staff"}`), http.StatusOK, &promoted)
	if promoted.Role != model.RoleStaff {
		t.Errorf("role = %q, want staff", promoted.Role)
	}
	var me model.User
	app.decode(t, app.do(t, "GET", "/api/v1/auth/me", "Asha", ""), http.StatusOK, &me)
	if me.Role != model.RoleStaff {
		t.Errorf("Asha's existing token sees role %q; the new role should apply at once", me.Role)
	}

	cases := []struct {
		path, body string
		want       int
	}{
		{"/api/v1/admin/users/1/role", `{"role":"customer"}`, http.StatusForbidden},
		{"/api/v1/admin/users/99/role", `{"role":"staff"}`, http.StatusNotFound},
		{"/api/v1/admin/users/abc/role", `{"role":"staff"}`, http.StatusBadRequest},
		{"/api/v1/admin/users/2/role", `{"role":"owner"}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		if w := app.do(t, "PATCH", c.path, "Meera", c.body); w.Code != c.want {
			t.Errorf("PATCH %s %s = %d, want %d", c.path, c.body, w.Code, c.want)
		}
	}
}
