package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func probe(t *testing.T, checks HealthChecks, path string) (int, ReadyResponse) {
	t.Helper()
	r := NewRouter(RouterConfig{Health: checks})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	var res ReadyResponse
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	return w.Code, res
}

func TestHealthProbes(t *testing.T) {
	ok := func(context.Context) error { return nil }
	down := func(context.Context) error { return errors.New("dial tcp 10.0.0.5:5432: user=helpdesk refused") }

	if code, _ := probe(t, HealthChecks{Database: down}, "/healthz"); code != http.StatusOK {
		t.Errorf("healthz with database down = %d; liveness must not depend on it", code)
	}

	code, res := probe(t, HealthChecks{Database: ok, LLM: ok}, "/readyz")
	if code != http.StatusOK || res.Status != "ready" || res.Checks["database"] != "ok" || res.Checks["llm"] != "ok" {
		t.Errorf("ready = %d %+v", code, res)
	}

	// The model being down is reported but does not make the API unready.
	code, res = probe(t, HealthChecks{Database: ok, LLM: down}, "/readyz")
	if code != http.StatusOK || res.Checks["llm"] != "unreachable" {
		t.Errorf("llm down = %d %+v", code, res)
	}

	code, res = probe(t, HealthChecks{Database: down, LLM: ok}, "/readyz")
	if code != http.StatusServiceUnavailable || res.Status != "unavailable" || res.Checks["database"] != "unreachable" {
		t.Errorf("database down = %d %+v", code, res)
	}
}

func TestReadyzTimesOut(t *testing.T) {
	hang := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	code, _ := probe(t, HealthChecks{Database: hang}, "/readyz")
	if code != http.StatusServiceUnavailable {
		t.Errorf("hung database = %d, want 503 after the probe timeout", code)
	}
}

func TestRateLimitsInRouter(t *testing.T) {
	app := newTestApp(t)
	app.router = NewRouter(RouterConfig{Auth: app.auth, RateLimit: 100, AuthRateLimit: 2,
		Health: HealthChecks{Database: func(context.Context) error { return nil }}})

	login := `{"email":"nobody@example.com","password":"wrong-password"}`
	for i := 0; i < 2; i++ {
		if w := app.do(t, "POST", "/api/v1/auth/login", "", login); w.Code != http.StatusUnauthorized {
			t.Fatalf("login %d = %d", i, w.Code)
		}
	}
	w := app.do(t, "POST", "/api/v1/auth/login", "", login)
	if w.Code != http.StatusTooManyRequests || errorCode(t, w) != "RATE_LIMITED" || w.Header().Get("Retry-After") == "" {
		t.Errorf("third login = %d %s", w.Code, w.Body)
	}
	// Spoofed forwarding headers do not give a fresh IP.
	req := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec := httptest.NewRecorder()
	app.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("X-Forwarded-For bypassed the limit: %d", rec.Code)
	}
	// Probes are never limited.
	for i := 0; i < 5; i++ {
		if w := app.do(t, "GET", "/readyz", "", ""); w.Code != http.StatusOK {
			t.Fatalf("readyz = %d", w.Code)
		}
	}
}
