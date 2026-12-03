package middleware

import (
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// SecurityHeaders sets headers that are cheap insurance for a JSON API:
// browsers must not sniff content types, frame the responses or cache
// them (they carry tickets and tokens), and HTTPS is enforced once a TLS
// proxy is in front.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// The API serves no HTML, so nothing needs to load from anywhere.
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		c.Next()
	}
}

// CORS allows browser front ends on the given origins to call the API.
// With no origins configured the middleware is not installed at all, so
// browsers block every cross-origin call (curl and Postman are not
// affected). Wildcards are never used: tokens travel in the Authorization
// header, and only known front ends should be able to send it.
func CORS(origins []string) gin.HandlerFunc {
	return cors.New(cors.Config{
		AllowOrigins:  origins,
		AllowMethods:  []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:  []string{"Authorization", "Content-Type", HeaderRequestID},
		ExposeHeaders: []string{HeaderRequestID, "Retry-After"},
		MaxAge:        12 * time.Hour,
	})
}
