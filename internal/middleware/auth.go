package middleware

import (
	"context"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
)

// Authenticator turns an access token into the current user.
// service.AuthService implements it.
type Authenticator interface {
	Authenticate(ctx context.Context, rawToken string) (service.CurrentUser, error)
}

// Auth requires the header "Authorization: Bearer <token>" (exactly one
// space) and stores the caller for handlers to read with CurrentUser.
func Auth(auth Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok || token == "" || strings.ContainsAny(token, " \t") {
			c.Error(service.ErrMissingToken)
			c.Abort()
			return
		}
		user, err := auth.Authenticate(c.Request.Context(), token)
		if err != nil {
			c.Error(err)
			c.Abort()
			return
		}
		c.Set(ctxCurrentUser, user)
		c.Next()
	}
}

// RequireRole lets the request through only if the caller has one of roles.
// It must run after Auth.
func RequireRole(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !slices.Contains(roles, CurrentUser(c).Role) {
			c.Error(apperr.Forbidden("This action requires one of these roles: " + strings.Join(roles, ", ")))
			c.Abort()
			return
		}
		c.Next()
	}
}
