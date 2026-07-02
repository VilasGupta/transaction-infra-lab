package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestLoggingMiddleware(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		path       string
		routePath  string
		statusCode int
		wantStatus int
	}{
		{
			name:       "logs 200 for successful request",
			method:     "GET",
			path:       "/health",
			routePath:  "/health",
			statusCode: http.StatusOK,
			wantStatus: 200,
		},
		{
			name:       "logs 201 for created",
			method:     "POST",
			path:       "/accounts",
			routePath:  "/accounts",
			statusCode: http.StatusCreated,
			wantStatus: 201,
		},
		{
			name:       "logs 404 for not found",
			method:     "GET",
			path:       "/accounts/999",
			routePath:  "/accounts/:id",
			statusCode: http.StatusNotFound,
			wantStatus: 404,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, nil))

			r := gin.New()
			r.Use(RequestID())
			r.Use(Logging(logger))
			r.Handle(tt.method, tt.routePath, func(c *gin.Context) {
				c.Status(tt.statusCode)
			})

			req := httptest.NewRequest(tt.method, tt.path, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)

			var logEntry map[string]any
			err := json.Unmarshal(buf.Bytes(), &logEntry)
			require.NoError(t, err, "log output should be valid JSON")

			assert.Equal(t, "request completed", logEntry["msg"])
			assert.Equal(t, tt.method, logEntry["method"])
			assert.Equal(t, tt.routePath, logEntry["path"])
			assert.Equal(t, float64(tt.wantStatus), logEntry["status"])
			assert.Contains(t, logEntry, "duration_ms")
			assert.Contains(t, logEntry, "remote")
			assert.Contains(t, logEntry, "request_id")
		})
	}
}

func TestLoggerFrom(t *testing.T) {
	t.Run("returns injected logger", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))

		r := gin.New()
		r.Use(RequestID())
		r.Use(Logging(logger))
		r.GET("/test", func(c *gin.Context) {
			log := LoggerFrom(c.Request.Context())
			log.Info("inside handler")
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)

		// Two log lines: "inside handler" then "request completed"
		lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
		require.Len(t, lines, 2)

		var handlerLog map[string]any
		require.NoError(t, json.Unmarshal(lines[0], &handlerLog))
		assert.Equal(t, "inside handler", handlerLog["msg"])
		assert.Contains(t, handlerLog, "request_id")
	})

	t.Run("falls back to slog.Default() when no logger in context", func(t *testing.T) {
		r := gin.New()
		r.GET("/test", func(c *gin.Context) {
			log := LoggerFrom(c.Request.Context())
			assert.Equal(t, slog.Default(), log)
			c.Status(http.StatusOK)
		})

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})
}
