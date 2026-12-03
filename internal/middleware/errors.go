package middleware

import (
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
	"go.uber.org/zap"
)

// ErrorHandler renders the last error a handler added with c.Error. Expected
// errors (*apperr.Error) are sent as they are; anything else is logged with
// the request ID and answered with a generic 500, so internal details such as
// SQL errors never reach the client.
func ErrorHandler(log *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		if len(c.Errors) == 0 || c.Writer.Written() {
			return
		}
		err := c.Errors.Last().Err

		var appErr *apperr.Error
		if errors.As(err, &appErr) {
			c.AbortWithStatusJSON(appErr.HTTPStatus(), apperr.Body{
				Code:    appErr.Code,
				Message: appErr.Message,
				Details: appErr.Details,
			})
			return
		}
		RequestLog(c, log).Error("unexpected error", zap.Error(err))
		c.AbortWithStatusJSON(http.StatusInternalServerError, internalError())
	}
}

// Recovery turns a panic into a logged error and a JSON 500 instead of a
// dropped connection.
func Recovery(log *zap.Logger) gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, recovered any) {
		RequestLog(c, log).Error("panic recovered", zap.Any("panic", recovered), zap.Stack("stack"))
		c.AbortWithStatusJSON(http.StatusInternalServerError, internalError())
	})
}

func internalError() apperr.Body {
	return apperr.Body{Code: apperr.CodeInternal, Message: "Something went wrong"}
}
