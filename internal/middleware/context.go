// Package middleware holds the Gin middleware: request IDs, request logging,
// panic recovery, error rendering, authentication and role checks.
package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
)

// Keys under which middleware stores values in the Gin context.
const (
	ctxRequestID   = "request_id"
	ctxCurrentUser = "current_user"
)

// CurrentUser returns the authenticated caller set by Auth. Handlers behind
// Auth can rely on it; elsewhere it returns the zero value (ID 0).
func CurrentUser(c *gin.Context) service.CurrentUser {
	if u, ok := c.Get(ctxCurrentUser); ok {
		if cu, ok := u.(service.CurrentUser); ok {
			return cu
		}
	}
	return service.CurrentUser{}
}

// RequestIDFrom returns the request ID set by the RequestID middleware.
func RequestIDFrom(c *gin.Context) string {
	return c.GetString(ctxRequestID)
}
