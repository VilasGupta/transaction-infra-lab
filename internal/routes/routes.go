package routes

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	httpSwagger "github.com/swaggo/http-swagger/v2"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"

	"github.com/VilasGupta/transaction-infra-lab/internal/handler"
	"github.com/VilasGupta/transaction-infra-lab/internal/middleware"
)

// Setup builds and returns a configured Gin engine with all middleware and routes registered.
// Infrastructure routes (/health, /metrics, /swagger) are at the root.
// API routes are versioned under /api/v1.
func Setup(h *handler.Handler, m *middleware.MetricsMiddleware, logger *slog.Logger) *gin.Engine {
	router := gin.New()

	// otelgin automatically creates a span for every request and propagates
	// the trace context so child spans (DB calls etc) attach to the same trace.
	router.Use(otelgin.Middleware("transaction-infra-lab"))
	router.Use(middleware.RequestID())
	router.Use(middleware.Logging(logger))
	router.Use(m.Handler())

	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	router.GET("/metrics", gin.WrapH(promhttp.HandlerFor(prometheus.DefaultGatherer, promhttp.HandlerOpts{})))
	router.GET("/swagger/*any", gin.WrapH(httpSwagger.WrapHandler))

	v1 := router.Group("/api/v1")
	{
		v1.POST("/accounts", h.CreateAccount)
		v1.GET("/accounts/:accountId", h.GetAccount)
		v1.DELETE("/accounts/:accountId", h.DeleteAccount)
		v1.PATCH("/accounts/:accountId", h.PatchAccount)
		v1.GET("/accounts/:accountId/statement", h.AccountStatement)
		v1.POST("/transactions", h.CreateTransaction)
		v1.POST("/transfer", h.Transfer)
	}

	return router
}
