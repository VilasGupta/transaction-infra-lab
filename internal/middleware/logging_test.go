package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoggingMiddleware(t *testing.T) {
	tests := []struct {
		name       string
		handler    http.HandlerFunc
		method     string
		path       string
		wantStatus int
	}{
		{
			name: "logs 200 for successful request",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte("ok"))
			},
			method:     "GET",
			path:       "/health",
			wantStatus: 200,
		},
		{
			name: "logs 201 for created",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusCreated)
				w.Write([]byte(`{"id":1}`))
			},
			method:     "POST",
			path:       "/accounts",
			wantStatus: 201,
		},
		{
			name: "logs 404 for not found",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNotFound)
			},
			method:     "GET",
			path:       "/accounts/999",
			wantStatus: 404,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Write logs to a buffer so we can inspect them
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, nil))

			// Build the middleware chain: Logging -> test handler
			middleware := Logging(logger)
			wrapped := middleware(tt.handler)

			// Fire a test request
			req := httptest.NewRequest(tt.method, tt.path, nil)
			rec := httptest.NewRecorder()
			wrapped.ServeHTTP(rec, req)

			// Verify the handler's response passed through
			assert.Equal(t, tt.wantStatus, rec.Code)

			// Verify the log line was written with correct fields
			var logEntry map[string]any
			err := json.Unmarshal(buf.Bytes(), &logEntry)
			require.NoError(t, err, "log output should be valid JSON")

			assert.Equal(t, "request completed", logEntry["msg"])
			assert.Equal(t, tt.method, logEntry["method"])
			assert.Equal(t, tt.path, logEntry["path"])
			assert.Equal(t, float64(tt.wantStatus), logEntry["status"])
			assert.Contains(t, logEntry, "duration_ms")
			assert.Contains(t, logEntry, "remote")
		})
	}
}
