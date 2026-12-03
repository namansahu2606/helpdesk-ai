package logger

import (
	"testing"

	"go.uber.org/zap/zapcore"
)

func TestNew(t *testing.T) {
	for _, tc := range []struct {
		env, level string
		want       zapcore.Level
	}{
		{"development", "", zapcore.InfoLevel},
		{"development", "debug", zapcore.DebugLevel},
		{EnvProduction, "warn", zapcore.WarnLevel},
	} {
		log, err := New(tc.env, tc.level)
		if err != nil {
			t.Fatal(err)
		}
		if !log.Core().Enabled(tc.want) || (tc.want > zapcore.DebugLevel && log.Core().Enabled(tc.want-1)) {
			t.Errorf("%s/%q: wrong level", tc.env, tc.level)
		}
	}
	if _, err := New("development", "loud"); err == nil {
		t.Error("bad level accepted")
	}
}
