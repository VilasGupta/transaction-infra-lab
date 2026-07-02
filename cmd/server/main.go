package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	httpSwagger "github.com/swaggo/http-swagger/v2"

	_ "github.com/VilasGupta/transaction-infra-lab/docs"
	"github.com/VilasGupta/transaction-infra-lab/internal/handler"
	"github.com/VilasGupta/transaction-infra-lab/internal/middleware"
	"github.com/VilasGupta/transaction-infra-lab/internal/migrate"
	"github.com/VilasGupta/transaction-infra-lab/internal/store"
)

// @title Transaction Service API
// @version 1.0
// @description REST API for managing cardholder accounts and financial transactions.

// @host localhost:3000
// @BasePath /
func main() {
	// Set up structured JSON logger — every log line is machine-parseable
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// Load configuration from environment variables
	cfg := loadConfig()

	// Build MySQL DSN; parseTime=true so driver scans DATETIME into time.Time
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true",
		cfg.dbUser, cfg.dbPass, cfg.dbHost, cfg.dbPort, cfg.dbName)

	// Connect to MySQL with retry
	db, err := openDB(dsn)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	// Run schema migrations on startup
	if err := migrate.Run(db); err != nil {
		slog.Error("failed to run migrations", "error", err)
		os.Exit(1)
	}

	// Wire up store and handlers
	s := store.NewMySQLStore(db)
	h := handler.New(s)

	// Set up metrics against the default registry; panics on duplicate metric name (programming error)
	metrics := middleware.NewMetrics(prometheus.DefaultRegisterer)

	// Start background cron jobs; cancelled on graceful shutdown below
	jobsCtx, cancelJobs := context.WithCancel(context.Background())
	go runPurgeDeletedAccountsJob(jobsCtx, s, 1*time.Hour)

	// Register routes
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}`))
	})
	// Serve metrics from the same registry we registered against
	mux.Handle("GET /metrics", promhttp.HandlerFor(prometheus.DefaultGatherer, promhttp.HandlerOpts{}))
	mux.Handle("GET /swagger/", httpSwagger.WrapHandler)
	mux.HandleFunc("POST /accounts", h.CreateAccount)
	mux.HandleFunc("GET /accounts/{accountId}", h.GetAccount)
	mux.HandleFunc("DELETE /accounts/{accountId}", h.DeleteAccount)
	mux.HandleFunc("PATCH /accounts/{accountId}", h.PatchAccount)
	mux.HandleFunc("GET /accounts/{accountId}/statement", h.AccountStatement)
	mux.HandleFunc("POST /transactions", h.CreateTransaction)
	mux.HandleFunc("POST /transfer", h.Transfer)

	srv := &http.Server{
		Addr:         ":" + cfg.serverPort,
		Handler:      middleware.Logging(logger)(metrics.Handler()(mux)),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Start server in a goroutine so we can listen for shutdown signals
	go func() {
		slog.Info("server listening", "port", cfg.serverPort)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server error", "error", err)
			os.Exit(1)
		}
	}()

	// Block until SIGINT or SIGTERM is received
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	// Stop background jobs before shutting down the server
	cancelJobs()

	// Graceful shutdown: allow in-flight requests up to 15s to complete
	slog.Info("shutting down server")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("server forced to shutdown", "error", err)
		os.Exit(1)
	}
	slog.Info("server stopped")
}

type config struct {
	dbHost     string
	dbPort     string
	dbUser     string
	dbPass     string
	dbName     string
	serverPort string
}

// loadConfig reads server and database settings from environment variables, falling back to defaults.
func loadConfig() config {
	return config{
		dbHost:     envOrDefault("DB_HOST", "localhost"),
		dbPort:     envOrDefault("DB_PORT", "3308"),
		dbUser:     envOrDefault("DB_USER", "root"),
		dbPass:     envOrDefault("DB_PASSWORD", ""),
		dbName:     envOrDefault("DB_NAME", "transactions"),
		serverPort: envOrDefault("SERVER_PORT", "8080"),
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// openDB opens a MySQL connection pool and retries Ping up to 10 times with incremental backoff.
func openDB(dsn string) (*sql.DB, error) {
	// sql.Open only validates the DSN; it doesn't establish a connection
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}

	// Configure connection pool limits
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(time.Hour)

	// Retry Ping with incremental backoff (useful when waiting for Docker MySQL to start)
	for i := range 10 {
		if err = db.Ping(); err == nil {
			return db, nil
		}

		wait := time.Duration(i+1) * time.Second
		slog.Warn("db not ready, retrying", "wait", wait.String(), "attempt", i+1)
		time.Sleep(wait)
	}

	db.Close()
	return nil, fmt.Errorf("database not reachable after 10 attempts: %w", err)
}

// runPurgeDeletedAccountsJob periodically removes soft-deleted accounts that have no
// transaction history. It runs until ctx is cancelled (on graceful shutdown).
func runPurgeDeletedAccountsJob(ctx context.Context, s store.Store, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := s.PurgeDeletedAccounts(ctx)
			if err != nil {
				slog.Error("purge deleted accounts job failed", "error", err)
				continue
			}
			if n > 0 {
				slog.Info("purged deleted accounts", "count", n)
			}
		}
	}
}
