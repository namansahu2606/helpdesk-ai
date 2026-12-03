// Package handler holds the Gin handlers, the request and response DTOs and
// the router. Handlers only translate HTTP to service calls and back; every
// rule lives in the service layer.
package handler

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
)

var registerOnce sync.Once

// useJSONFieldNames makes validation errors report the JSON field name
// ("refresh_token") instead of the Go field name ("RefreshToken").
func useJSONFieldNames() {
	registerOnce.Do(func() {
		v, ok := binding.Validator.Engine().(*validator.Validate)
		if !ok {
			return
		}
		v.RegisterTagNameFunc(func(f reflect.StructField) string {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				return f.Name
			}
			return name
		})
	})
}

// bindJSON decodes and validates the body into dst, returning a client-facing
// error when it is not valid JSON or breaks a binding rule.
func bindJSON(c *gin.Context, dst any) error {
	err := c.ShouldBindJSON(dst)
	if err == nil {
		return nil
	}
	var ve validator.ValidationErrors
	if errors.As(err, &ve) {
		return apperr.Validation("Request body is invalid", validationDetails(ve))
	}
	return apperr.InvalidJSON("Request body is not valid JSON")
}

// validationDetails turns validator errors into one readable message per
// field.
func validationDetails(ve validator.ValidationErrors) map[string]string {
	out := map[string]string{}
	for _, fe := range ve {
		switch fe.Tag() {
		case "required":
			out[fe.Field()] = "is required"
		case "min":
			out[fe.Field()] = "must be at least " + fe.Param() + " characters"
		case "max":
			out[fe.Field()] = "must be at most " + fe.Param() + " characters"
		case "oneof":
			out[fe.Field()] = "must be one of: " + fe.Param()
		case "email":
			out[fe.Field()] = "must be a valid email address"
		default:
			out[fe.Field()] = "is invalid"
		}
	}
	return out
}

// pathID reads a positive integer ID from the URL path.
func pathID(c *gin.Context, name string) (uint, error) {
	id, err := strconv.ParseUint(c.Param(name), 10, 64)
	if err != nil || id == 0 {
		return 0, apperr.Validation("Path is invalid", map[string]string{name: "must be a positive integer"})
	}
	return uint(id), nil
}

// bindOptionalJSON is bindJSON for endpoints whose body may be left out
// entirely (approve and reject): an empty body means "no changes".
func bindOptionalJSON(c *gin.Context, dst any) error {
	if c.Request.ContentLength == 0 {
		return nil
	}
	return bindJSON(c, dst)
}
