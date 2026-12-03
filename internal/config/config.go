// Package config loads the application settings from environment variables
// (and a local .env file in development) into a single validated Config.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// minJWTSecretLength is the shortest HS256 secret we accept. Shorter secrets
// can be brute-forced offline from a single captured token.
const minJWTSecretLength = 32

// Config holds every setting the API needs. It is built once at startup and
// passed down explicitly; nothing reads environment variables after that.
type Config struct {
	AppEnv      string
	Port        string
	LogLevel    string
	DatabaseURL string
	JWTSecret   string

	// LLMBaseURL, LLMAPIKey and LLMModel select any OpenAI-compatible chat
	// API: a local Ollama server or a hosted provider.
	LLMBaseURL    string
	LLMAPIKey     string
	LLMModel      string
	TriageWorkers int
	// TriageTimeout is the budget for one ticket's whole agent run. 90s
	// suits a GPU or a hosted model; CPU-only machines need minutes.
	TriageTimeout time.Duration

	// CORSOrigins are browser origins allowed to call the API (comma
	// separated in CORS_ALLOWED_ORIGINS). Empty: no cross-origin access.
	CORSOrigins []string
	// RateLimit and AuthRateLimit are requests per minute per client IP,
	// for the whole API and for login/register/refresh respectively.
	RateLimit     int
	AuthRateLimit int
}

// Load reads .env (if present) and the environment, applies defaults and
// validates the result. All problems are reported together so a broken
// deployment can be fixed in one go.
func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	cfg := Config{
		AppEnv:      getenv("APP_ENV", "development"),
		Port:        getenv("PORT", "8080"),
		LogLevel:    getenv("LOG_LEVEL", "info"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		JWTSecret:   os.Getenv("JWT_SECRET"),

		LLMBaseURL: strings.TrimRight(getenv("LLM_BASE_URL", "http://localhost:11434/v1"), "/"),
		LLMAPIKey:  os.Getenv("LLM_API_KEY"),
		LLMModel:   getenv("LLM_MODEL", "llama3.1:8b"),
	}

	var problems []error
	workers, err := strconv.Atoi(getenv("TRIAGE_WORKERS", "2"))
	if err != nil {
		problems = append(problems, fmt.Errorf("TRIAGE_WORKERS must be a number, got %q", os.Getenv("TRIAGE_WORKERS")))
	}
	cfg.TriageWorkers = workers

	cfg.CORSOrigins = splitList(os.Getenv("CORS_ALLOWED_ORIGINS"))
	cfg.RateLimit, problems = intSetting("RATE_LIMIT_PER_MINUTE", "100", problems)
	cfg.AuthRateLimit, problems = intSetting("AUTH_RATE_LIMIT_PER_MINUTE", "10", problems)

	timeout, err := time.ParseDuration(getenv("TRIAGE_TIMEOUT", "90s"))
	if err != nil {
		problems = append(problems, fmt.Errorf("TRIAGE_TIMEOUT must be a duration like 90s or 5m, got %q", os.Getenv("TRIAGE_TIMEOUT")))
	}
	cfg.TriageTimeout = timeout

	if err := errors.Join(append(problems, cfg.validate())...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	var problems []error

	if !slices.Contains([]string{"development", "production"}, c.AppEnv) {
		problems = append(problems, fmt.Errorf("APP_ENV must be development or production, got %q", c.AppEnv))
	}
	if port, err := strconv.Atoi(c.Port); err != nil || port < 1 || port > 65535 {
		problems = append(problems, fmt.Errorf("PORT must be a number between 1 and 65535, got %q", c.Port))
	}
	if !slices.Contains([]string{"debug", "info", "warn", "error"}, c.LogLevel) {
		problems = append(problems, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error, got %q", c.LogLevel))
	}
	if c.DatabaseURL == "" {
		problems = append(problems, errors.New("DATABASE_URL is required"))
	}
	switch {
	case c.JWTSecret == "":
		problems = append(problems, errors.New("JWT_SECRET is required"))
	case len(c.JWTSecret) < minJWTSecretLength:
		problems = append(problems, fmt.Errorf("JWT_SECRET is too weak: use at least %d characters", minJWTSecretLength))
	}
	if u, err := url.Parse(c.LLMBaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		problems = append(problems, fmt.Errorf("LLM_BASE_URL must be an http(s) URL, got %q", c.LLMBaseURL))
	}
	if c.LLMModel == "" {
		problems = append(problems, errors.New("LLM_MODEL is required"))
	}
	if c.TriageWorkers < 1 || c.TriageWorkers > 16 {
		problems = append(problems, fmt.Errorf("TRIAGE_WORKERS must be between 1 and 16, got %d", c.TriageWorkers))
	}
	if c.TriageTimeout < 10*time.Second || c.TriageTimeout > 30*time.Minute {
		problems = append(problems, fmt.Errorf("TRIAGE_TIMEOUT must be between 10s and 30m, got %s", c.TriageTimeout))
	}

	for _, origin := range c.CORSOrigins {
		if u, err := url.Parse(origin); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") {
			problems = append(problems, fmt.Errorf("CORS_ALLOWED_ORIGINS: %q must be an origin like https://app.example.com (no wildcards or paths)", origin))
		}
	}
	if c.RateLimit < 1 || c.AuthRateLimit < 1 {
		problems = append(problems, errors.New("RATE_LIMIT_PER_MINUTE and AUTH_RATE_LIMIT_PER_MINUTE must be at least 1"))
	}

	return errors.Join(problems...)
}

// intSetting reads a whole-number setting, recording a problem if it is
// not a number.
func intSetting(key, fallback string, problems []error) (int, []error) {
	n, err := strconv.Atoi(getenv(key, fallback))
	if err != nil {
		problems = append(problems, fmt.Errorf("%s must be a number, got %q", key, os.Getenv(key)))
	}
	return n, problems
}

// splitList splits a comma-separated value, dropping blanks.
func splitList(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, strings.TrimRight(part, "/"))
		}
	}
	return out
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
