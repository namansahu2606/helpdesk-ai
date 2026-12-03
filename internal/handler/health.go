package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// probeTimeout bounds each readiness check, so a hung database cannot hang
// the probe itself.
const probeTimeout = 2 * time.Second

// HealthChecks are the dependencies /readyz looks at. Either may be nil.
type HealthChecks struct {
	// Database must answer for the API to be ready.
	Database func(ctx context.Context) error
	// LLM is reported but never makes the API unready: without the model
	// everything still works except triage, which fails and can be re-run.
	LLM func(ctx context.Context) error
}

// ReadyResponse is the body of /readyz.
type ReadyResponse struct {
	Status string            `json:"status"` // "ready" or "unavailable"
	Checks map[string]string `json:"checks"` // "ok" or a short reason
}

// Healthz is the liveness probe: the process is up and serving HTTP. It
// checks nothing else, so a database outage does not get the API
// restarted in a loop.
func Healthz(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Readyz is the readiness probe: 200 when the database answers, 503 when
// it does not, so a load balancer stops sending traffic until it is back.
func Readyz(checks HealthChecks) gin.HandlerFunc {
	return func(c *gin.Context) {
		res := ReadyResponse{Status: "ready", Checks: map[string]string{}}
		status := http.StatusOK

		run := func(name string, check func(context.Context) error) error {
			ctx, cancel := context.WithTimeout(c.Request.Context(), probeTimeout)
			defer cancel()
			err := check(ctx)
			res.Checks[name] = "ok"
			if err != nil {
				// A short, fixed message: driver errors can include host
				// names and user names that do not belong in a public
				// response.
				res.Checks[name] = "unreachable"
			}
			return err
		}

		if checks.Database != nil {
			if err := run("database", checks.Database); err != nil {
				res.Status, status = "unavailable", http.StatusServiceUnavailable
			}
		}
		if checks.LLM != nil {
			_ = run("llm", checks.LLM)
		}
		c.JSON(status, res)
	}
}
