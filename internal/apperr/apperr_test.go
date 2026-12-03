package apperr

import (
	"net/http"
	"testing"
)

func TestHTTPStatus(t *testing.T) {
	for err, want := range map[*Error]int{
		Validation("bad", map[string]string{"x": "y"}): http.StatusBadRequest,
		InvalidJSON("bad"):                    http.StatusBadRequest,
		Unauthorized("who"):                   http.StatusUnauthorized,
		{Code: CodeInvalidCredentials}:        http.StatusUnauthorized,
		Forbidden("no"):                       http.StatusForbidden,
		NotFound("gone"):                      http.StatusNotFound,
		Conflict("again"):                     http.StatusConflict,
		RateLimited("slow down"):              http.StatusTooManyRequests,
		{Code: CodeInternal, Message: "oops"}: http.StatusInternalServerError,
	} {
		if got := err.HTTPStatus(); got != want {
			t.Errorf("%s = %d, want %d", err.Code, got, want)
		}
	}
	if got := NotFound("Ticket not found").Error(); got != "NOT_FOUND: Ticket not found" {
		t.Errorf("Error() = %q", got)
	}
}
