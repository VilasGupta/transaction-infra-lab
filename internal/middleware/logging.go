package middleware

import (
	"context"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
)

type contextKey string

const loggerContextKey contextKey = "logger"

// LoggerFrom retrieves the request-scoped logger from ctx.
// Falls back to slog.Default() if none was set, so callers never get a nil logger.
func LoggerFrom(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(loggerContextKey).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

// Logging returns a Gin middleware that:
//  1. Attaches a child logger (with request_id) to the request context so all
//     downstream layers (handlers, store) can call LoggerFrom(ctx) without
//     knowing about HTTP or request IDs.
//  2. Logs a summary line after the request completes.
func Logging(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()

		reqID, _ := c.Get(RequestIDKey)
		reqLogger := logger.With("request_id", reqID)

		// Attach the child logger to the request context before calling downstream handlers
		c.Request = c.Request.WithContext(
			context.WithValue(c.Request.Context(), loggerContextKey, reqLogger),
		)

		c.Next()

		reqLogger.Info("request completed",
			"method", c.Request.Method,
			"path", c.FullPath(),
			"status", c.Writer.Status(),
			"duration_ms", time.Since(start).Milliseconds(),
			"remote", c.ClientIP(),
		)
	}
}
