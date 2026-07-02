package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const RequestIDKey = "request_id"
const RequestIDHeader = "X-Request-ID"

// RequestID is a Gin middleware that generates a UUID for every request,
// stores it in gin.Context under RequestIDKey, and echoes it in the
// X-Request-ID response header. If the client sends an X-Request-ID header
// it is reused, enabling end-to-end tracing across services.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(RequestIDHeader)
		if id == "" {
			id = uuid.NewString()
		}
		c.Set(RequestIDKey, id)
		c.Header(RequestIDHeader, id)
		c.Next()
	}
}
