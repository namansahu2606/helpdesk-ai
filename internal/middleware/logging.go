package middleware

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// RequestLogger writes one structured line per request after it finishes.
// The query string, headers and bodies are never logged: they can contain
// tokens, passwords and customers' ticket text. Requests to quietPaths
// (health probes) are logged at debug level so they do not flood the logs.
func RequestLogger(log *zap.Logger, quietPaths ...string) gin.HandlerFunc {
	quiet := map[string]bool{}
	for _, p := range quietPaths {
		quiet[p] = true
	}
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		status := c.Writer.Status()
		fields := []zap.Field{
			zap.String("request_id", RequestIDFrom(c)),
			zap.String("method", c.Request.Method),
			zap.String("path", c.Request.URL.Path),
			zap.Int("status", status),
			zap.Duration("latency", time.Since(start)),
			zap.String("client_ip", c.ClientIP()),
		}
		if u := CurrentUser(c); u.ID != 0 {
			fields = append(fields, zap.Uint("user_id", u.ID), zap.String("role", u.Role))
		}

		level := zapcore.InfoLevel
		switch {
		case status >= http.StatusInternalServerError:
			level = zapcore.ErrorLevel
		case status >= http.StatusBadRequest:
			level = zapcore.WarnLevel
		case quiet[c.Request.URL.Path]:
			level = zapcore.DebugLevel
		}
		log.Log(level, "request", fields...)
	}
}

// RequestLog returns log with the request's ID, method and path attached,
// for handlers and middleware that log something about a request.
func RequestLog(c *gin.Context, log *zap.Logger) *zap.Logger {
	return log.With(
		zap.String("request_id", RequestIDFrom(c)),
		zap.String("method", c.Request.Method),
		zap.String("path", c.Request.URL.Path),
	)
}
