// Package logger builds the zap logger used across the application.
package logger

import (
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// EnvProduction selects JSON output; any other environment gets readable
// console output for local development.
const EnvProduction = "production"

// New returns a zap logger for the given environment and minimum level.
// An empty level means info, so it can also build a logger before the
// configuration has been validated.
func New(env, level string) (*zap.Logger, error) {
	lvl := zapcore.InfoLevel
	if level != "" {
		parsed, err := zapcore.ParseLevel(level)
		if err != nil {
			return nil, err
		}
		lvl = parsed
	}

	cfg := zap.NewDevelopmentConfig()
	if env == EnvProduction {
		cfg = zap.NewProductionConfig()
	}
	cfg.Level = zap.NewAtomicLevelAt(lvl)
	cfg.EncoderConfig.EncodeTime = zapcore.ISO8601TimeEncoder
	// zap's development preset adds a stack trace to every warning, which
	// would dump a stack for each 4xx response. Stack traces are added
	// explicitly where they help (recovered panics).
	cfg.DisableStacktrace = true
	return cfg.Build()
}
