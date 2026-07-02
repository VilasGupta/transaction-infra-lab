package middleware

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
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

// Handler returns a Gin middleware that records http_requests_total,
// http_request_duration_seconds, and http_errors_total for every request.
// Uses c.FullPath() for the path label so metrics are grouped by route
// template (e.g. /api/v1/accounts/:accountId) rather than raw URL.
func (m *MetricsMiddleware) Handler() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		status := strconv.Itoa(c.Writer.Status())
		path := c.FullPath()
		method := c.Request.Method

		m.requestsTotal.WithLabelValues(method, path, status).Inc()
		m.requestDuration.WithLabelValues(method, path).Observe(time.Since(start).Seconds())

		if c.Writer.Status() >= 400 {
			m.errorsTotal.WithLabelValues(method, path, status).Inc()
		}
	}
}
