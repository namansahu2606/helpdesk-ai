package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func init() { gin.SetMode(gin.TestMode) }

// newEngine is the production middleware order with an observed logger,
// so tests can read what was logged.
func newEngine(extra ...gin.HandlerFunc) (*gin.Engine, *observer.ObservedLogs) {
	core, logs := observer.New(zap.DebugLevel)
	log := zap.New(core)
	r := gin.New()
	r.Use(RequestID(), RequestLogger(log, "/healthz"), Recovery(log), ErrorHandler(log), SecurityHeaders())
	r.Use(extra...)
	return r, logs
}

func serve(r *gin.Engine, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestRequestID(t *testing.T) {
	r, logs := newEngine()
	r.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, RequestIDFrom(c)) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set(HeaderRequestID, "trace-123.abc_DEF")
	w := serve(r, req)
	if w.Header().Get(HeaderRequestID) != "trace-123.abc_DEF" || w.Body.String() != "trace-123.abc_DEF" {
		t.Errorf("client ID not kept: %q", w.Header().Get(HeaderRequestID))
	}

	for _, bad := range []string{"", "has space", "new\nline", strings.Repeat("a", 65)} {
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set(HeaderRequestID, bad)
		id := serve(r, req).Header().Get(HeaderRequestID)
		if id == bad || len(id) != 32 {
			t.Errorf("ID %q was not replaced (got %q)", bad, id)
		}
	}

	entry := logs.FilterMessage("request").All()[0]
	if entry.ContextMap()["request_id"] != "trace-123.abc_DEF" || entry.ContextMap()["status"] != int64(200) {
		t.Errorf("log fields = %v", entry.ContextMap())
	}
}

func TestLogLevels(t *testing.T) {
	r, logs := newEngine()
	r.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/bad", func(c *gin.Context) { c.Status(http.StatusNotFound) })
	r.GET("/boom", func(c *gin.Context) { c.Status(http.StatusBadGateway) })
	for _, p := range []string{"/healthz", "/bad", "/boom"} {
		serve(r, httptest.NewRequest("GET", p, nil))
	}
	got := map[string]string{}
	for _, e := range logs.FilterMessage("request").All() {
		got[e.ContextMap()["path"].(string)] = e.Level.String()
	}
	if got["/healthz"] != "debug" || got["/bad"] != "warn" || got["/boom"] != "error" {
		t.Errorf("levels = %v", got)
	}
}

func TestErrorHandlerAndRecovery(t *testing.T) {
	r, logs := newEngine()
	r.GET("/app", func(c *gin.Context) { _ = c.Error(apperr.NotFound("Nope")) })
	r.GET("/plain", func(c *gin.Context) { _ = c.Error(errors.New("database password=secret refused")) })
	r.GET("/panic", func(c *gin.Context) { panic("boom") })

	w := serve(r, httptest.NewRequest("GET", "/app", nil))
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"code":"NOT_FOUND"`) {
		t.Errorf("app error = %d %s", w.Code, w.Body)
	}
	// Unknown errors become a generic 500: internal details never reach
	// the client, only the log.
	for _, p := range []string{"/plain", "/panic"} {
		w := serve(r, httptest.NewRequest("GET", p, nil))
		if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "secret") || !strings.Contains(w.Body.String(), "INTERNAL") {
			t.Errorf("%s = %d %s", p, w.Code, w.Body)
		}
	}
	if logs.FilterMessage("unexpected error").Len() != 1 || logs.FilterMessage("panic recovered").Len() != 1 {
		t.Error("internal errors were not logged")
	}
}

func TestSecurityHeaders(t *testing.T) {
	r, _ := newEngine()
	r.GET("/x", func(c *gin.Context) { c.Status(http.StatusOK) })
	w := serve(r, httptest.NewRequest("GET", "/x", nil))
	for h, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Cache-Control":          "no-store",
		"Referrer-Policy":        "no-referrer",
	} {
		if got := w.Header().Get(h); got != want {
			t.Errorf("%s = %q, want %q", h, got, want)
		}
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Error("CSP missing")
	}
}

func TestCORS(t *testing.T) {
	r, _ := newEngine(CORS([]string{"https://app.example.com"}))
	r.GET("/x", func(c *gin.Context) { c.Status(http.StatusOK) })

	pre := httptest.NewRequest("OPTIONS", "/x", nil)
	pre.Header.Set("Origin", "https://app.example.com")
	pre.Header.Set("Access-Control-Request-Method", "PATCH")
	pre.Header.Set("Access-Control-Request-Headers", "Authorization")
	w := serve(r, pre)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" ||
		!strings.Contains(w.Header().Get("Access-Control-Allow-Methods"), "PATCH") {
		t.Errorf("preflight = %d %v", w.Code, w.Header())
	}

	evil := httptest.NewRequest("GET", "/x", nil)
	evil.Header.Set("Origin", "https://evil.example.com")
	w = serve(r, evil)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("unknown origin allowed: %v", w.Header())
	}
}

func TestRateLimiter(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	l := NewRateLimiter(2, time.Minute)
	l.now = func() time.Time { return now }

	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("1st refused")
	}
	now = now.Add(10 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("2nd refused")
	}
	ok, retry := l.Allow("a")
	if ok || retry != 50*time.Second {
		t.Fatalf("3rd = %v, retry %v; want refused, 50s", ok, retry)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Error("another client was limited")
	}

	// The window slides: the first request expires after a minute.
	now = now.Add(51 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Error("not allowed after the window moved")
	}
	// Idle clients are forgotten.
	now = now.Add(5 * time.Minute)
	l.Allow("c")
	if _, kept := l.hits["b"]; kept {
		t.Error("idle client not swept")
	}
}

func TestRateLimitMiddleware(t *testing.T) {
	r, _ := newEngine(NewRateLimiter(1, time.Minute).Middleware())
	r.GET("/x", func(c *gin.Context) { c.Status(http.StatusOK) })

	if w := serve(r, httptest.NewRequest("GET", "/x", nil)); w.Code != http.StatusOK {
		t.Fatalf("first = %d", w.Code)
	}
	w := serve(r, httptest.NewRequest("GET", "/x", nil))
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" ||
		!strings.Contains(w.Body.String(), "RATE_LIMITED") {
		t.Errorf("second = %d %v %s", w.Code, w.Header(), w.Body)
	}
}

type fakeAuth struct{ user service.CurrentUser }

func (f fakeAuth) Authenticate(_ context.Context, token string) (service.CurrentUser, error) {
	if token != "good" {
		return service.CurrentUser{}, service.ErrInvalidToken
	}
	return f.user, nil
}

func TestAuthAndRequireRole(t *testing.T) {
	r, logs := newEngine(Auth(fakeAuth{service.CurrentUser{ID: 7, Role: model.RoleStaff}}))
	r.GET("/staff", RequireRole(model.RoleStaff), func(c *gin.Context) { c.String(http.StatusOK, "%d", CurrentUser(c).ID) })
	r.GET("/admin", RequireRole(model.RoleAdmin), func(c *gin.Context) { c.Status(http.StatusOK) })

	call := func(path, header string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		return serve(r, req)
	}
	if w := call("/staff", "Bearer good"); w.Code != http.StatusOK || w.Body.String() != "7" {
		t.Errorf("staff = %d %s", w.Code, w.Body)
	}
	if w := call("/admin", "Bearer good"); w.Code != http.StatusForbidden {
		t.Errorf("admin route = %d, want 403", w.Code)
	}
	for _, h := range []string{"", "Bearer bad", "Basic good", "Bearer "} {
		if w := call("/staff", h); w.Code != http.StatusUnauthorized {
			t.Errorf("%q = %d, want 401", h, w.Code)
		}
	}
	// The request log names the authenticated user.
	for _, e := range logs.FilterMessage("request").All() {
		if e.ContextMap()["status"] == int64(200) && e.ContextMap()["user_id"] != uint64(7) {
			t.Errorf("user not logged: %v", e.ContextMap())
		}
	}
}
