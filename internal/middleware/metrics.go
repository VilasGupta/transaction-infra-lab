package middleware

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// MetricsMiddleware holds the registered metrics and exposes the middleware handler.
// Constructed via NewMetrics and injected into the server — no package-level state.
type MetricsMiddleware struct {
	requestsTotal   *prometheus.CounterVec
	requestDuration *prometheus.HistogramVec
	errorsTotal     *prometheus.CounterVec
}

// NewMetrics creates and registers the three HTTP metrics against the provided registry.
// In production pass prometheus.DefaultRegisterer; in tests pass prometheus.NewRegistry().
// Panics if a metric name is already registered — this is a programming error, not a runtime one.
func NewMetrics(reg prometheus.Registerer) *MetricsMiddleware {
	factory := promauto.With(reg)

	return &MetricsMiddleware{
		requestsTotal: factory.NewCounterVec(
			prometheus.CounterOpts{
				Name: "http_requests_total",
				Help: "Total number of HTTP requests by method, path, and status code.",
			},
			[]string{"method", "path", "status"},
		),
		requestDuration: factory.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "http_request_duration_seconds",
				Help:    "HTTP request latency in seconds by method and path.",
				Buckets: prometheus.DefBuckets,
			},
			[]string{"method", "path"},
		),
		errorsTotal: factory.NewCounterVec(
			prometheus.CounterOpts{
				Name: "http_errors_total",
				Help: "Total number of HTTP error responses (status >= 400) by method, path, and status code.",
			},
			[]string{"method", "path", "status"},
		),
	}
}

// Handler returns a middleware that records http_requests_total, http_request_duration_seconds,
// and http_errors_total for every request. It follows the same func(http.Handler) http.Handler
// pattern as Logging and reuses the responseWriter wrapper from logging.go.
func (m *MetricsMiddleware) Handler() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}

			next.ServeHTTP(wrapped, r)

			status := strconv.Itoa(wrapped.statusCode)
			method := r.Method
			path := r.URL.Path

			m.requestsTotal.WithLabelValues(method, path, status).Inc()
			m.requestDuration.WithLabelValues(method, path).Observe(time.Since(start).Seconds())

			if wrapped.statusCode >= 400 {
				m.errorsTotal.WithLabelValues(method, path, status).Inc()
			}
		})
	}
}
