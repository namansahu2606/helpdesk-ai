// Package apperr defines the errors the API shows to clients. Services return
// them for expected failures (bad input, missing rights, unknown IDs); the
// error middleware turns them into the single JSON error shape. Any other
// error is treated as unexpected, logged, and answered with a generic 500.
package apperr

import "net/http"

// Machine-readable error codes. Clients should branch on these, not on the
// human-readable message.
const (
	CodeValidationFailed   = "VALIDATION_FAILED"
	CodeInvalidJSON        = "INVALID_JSON"
	CodeUnauthorized       = "UNAUTHORIZED"
	CodeInvalidCredentials = "INVALID_CREDENTIALS"
	CodeForbidden          = "FORBIDDEN"
	CodeNotFound           = "NOT_FOUND"
	CodeConflict           = "CONFLICT"
	CodeRateLimited        = "RATE_LIMITED"
	CodeInternal           = "INTERNAL"
)

// Error is an expected, client-facing error.
type Error struct {
	Code    string
	Message string
	// Details maps a field name to what is wrong with it. Only set for
	// validation errors.
	Details map[string]string
}

func (e *Error) Error() string {
	return e.Code + ": " + e.Message
}

// HTTPStatus maps the error code to the HTTP status sent to the client.
func (e *Error) HTTPStatus() int {
	switch e.Code {
	case CodeValidationFailed, CodeInvalidJSON:
		return http.StatusBadRequest
	case CodeUnauthorized, CodeInvalidCredentials:
		return http.StatusUnauthorized
	case CodeForbidden:
		return http.StatusForbidden
	case CodeNotFound:
		return http.StatusNotFound
	case CodeConflict:
		return http.StatusConflict
	case CodeRateLimited:
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// Validation reports invalid input, with one message per offending field.
func Validation(message string, details map[string]string) *Error {
	return &Error{Code: CodeValidationFailed, Message: message, Details: details}
}

// InvalidJSON reports a request body that is not valid JSON.
func InvalidJSON(message string) *Error {
	return &Error{Code: CodeInvalidJSON, Message: message}
}

// Unauthorized reports a missing, invalid or expired credential.
func Unauthorized(message string) *Error {
	return &Error{Code: CodeUnauthorized, Message: message}
}

// Forbidden reports a caller who is logged in but not allowed to do this.
func Forbidden(message string) *Error {
	return &Error{Code: CodeForbidden, Message: message}
}

// NotFound reports a resource that does not exist, or that the caller may
// not know exists.
func NotFound(message string) *Error {
	return &Error{Code: CodeNotFound, Message: message}
}

// Conflict reports a request that clashes with the current state, such as a
// duplicate email.
func Conflict(message string) *Error {
	return &Error{Code: CodeConflict, Message: message}
}

// RateLimited reports a client that sent too many requests.
func RateLimited(message string) *Error {
	return &Error{Code: CodeRateLimited, Message: message}
}

// Body is the JSON shape of every error response:
//
//	{"code": "VALIDATION_FAILED", "message": "Request body is invalid",
//	 "details": {"email": "must be a valid email address"}}
type Body struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Details map[string]string `json:"details,omitempty"`
}
