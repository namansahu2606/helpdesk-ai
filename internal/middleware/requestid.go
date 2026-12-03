package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"

	"github.com/gin-gonic/gin"
)

// HeaderRequestID is the header that carries the request ID in both
// directions.
const HeaderRequestID = "X-Request-ID"

// validRequestID limits client-supplied IDs to a safe charset and length, so
// a client cannot inject newlines or huge values into the logs.
var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// RequestID gives every request an ID: the client's X-Request-ID if it is
// well-formed (so IDs can be traced across services), otherwise a new random
// one. The ID is returned in the response header and added to every log line
// for the request. Register it before RequestLogger.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(HeaderRequestID)
		if !validRequestID.MatchString(id) {
			id = newRequestID()
		}
		c.Set(ctxRequestID, id)
		c.Header(HeaderRequestID, id)
		c.Next()
	}
}

func newRequestID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "unavailable"
	}
	return hex.EncodeToString(b)
}
