package config

import (
	"strings"
	"testing"
	"time"
)

// setEnv sets every setting Load reads, so a developer's real environment
// or .env cannot change the result. godotenv never overrides variables
// that are already set, even to "".
func setEnv(t *testing.T, overrides map[string]string) {
	t.Helper()
	env := map[string]string{
		"APP_ENV": "", "PORT": "", "LOG_LEVEL": "",
		"DATABASE_URL": "postgres://localhost/helpdesk",
		"JWT_SECRET":   "a-test-secret-that-is-long-enough-123",
		"LLM_BASE_URL": "", "LLM_API_KEY": "", "LLM_MODEL": "",
		"TRIAGE_WORKERS": "", "TRIAGE_TIMEOUT": "",
		"CORS_ALLOWED_ORIGINS": "", "RATE_LIMIT_PER_MINUTE": "", "AUTH_RATE_LIMIT_PER_MINUTE": "",
	}
	for k, v := range overrides {
		env[k] = v
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
}

func TestDefaults(t *testing.T) {
	setEnv(t, nil)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppEnv != "development" || cfg.Port != "8080" || cfg.LogLevel != "info" ||
		cfg.LLMBaseURL != "http://localhost:11434/v1" || cfg.LLMModel != "llama3.1:8b" ||
		cfg.TriageWorkers != 2 || cfg.TriageTimeout != 90*time.Second ||
		cfg.RateLimit != 100 || cfg.AuthRateLimit != 10 || len(cfg.CORSOrigins) != 0 {
		t.Errorf("defaults = %+v", cfg)
	}
}

func TestOverrides(t *testing.T) {
	setEnv(t, map[string]string{
		"APP_ENV": "production", "PORT": "9000", "LOG_LEVEL": "debug",
		"LLM_BASE_URL": "https://api.example.com/v1/", "LLM_MODEL": "gpt-test",
		"TRIAGE_WORKERS": "4", "TRIAGE_TIMEOUT": "5m",
		"CORS_ALLOWED_ORIGINS":  " https://app.example.com/ , http://localhost:3000 ,",
		"RATE_LIMIT_PER_MINUTE": "50", "AUTH_RATE_LIMIT_PER_MINUTE": "3",
	})
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLMBaseURL != "https://api.example.com/v1" || cfg.TriageWorkers != 4 || cfg.TriageTimeout != 5*time.Minute ||
		strings.Join(cfg.CORSOrigins, ",") != "https://app.example.com,http://localhost:3000" ||
		cfg.RateLimit != 50 || cfg.AuthRateLimit != 3 {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestValidationReportsEveryProblem(t *testing.T) {
	setEnv(t, map[string]string{
		"APP_ENV": "staging", "PORT": "99999", "LOG_LEVEL": "loud",
		"DATABASE_URL": "", "JWT_SECRET": "short",
		"LLM_BASE_URL": "ftp://x", "TRIAGE_WORKERS": "50", "TRIAGE_TIMEOUT": "1s",
		"CORS_ALLOWED_ORIGINS": "*,https://ok.example.com/path", "RATE_LIMIT_PER_MINUTE": "0",
	})
	_, err := Load()
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"APP_ENV", "PORT", "LOG_LEVEL", "DATABASE_URL", "JWT_SECRET is too weak",
		"LLM_BASE_URL", "TRIAGE_WORKERS", "TRIAGE_TIMEOUT", `"*"`, "/path", "RATE_LIMIT_PER_MINUTE"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s:\n%v", want, err)
		}
	}
}

func TestUnparsableNumbers(t *testing.T) {
	setEnv(t, map[string]string{"TRIAGE_WORKERS": "two", "TRIAGE_TIMEOUT": "soon", "AUTH_RATE_LIMIT_PER_MINUTE": "x", "JWT_SECRET": ""})
	_, err := Load()
	for _, want := range []string{"TRIAGE_WORKERS must be a number", "TRIAGE_TIMEOUT must be a duration", "AUTH_RATE_LIMIT_PER_MINUTE must be a number", "JWT_SECRET is required"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}
