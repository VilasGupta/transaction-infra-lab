# Transaction Infra Lab

## What this is
A Go + MySQL REST API (accounts & transactions) being incrementally enhanced with cloud-native infrastructure as a learning exercise.

## Current state
- **Phase 1 (Structured Logging) — DONE**: Switched from `log` to `log/slog` with JSON output. Added request-logging middleware at `internal/middleware/logging.go`.
- **Phase 2 (Prometheus Metrics) — DONE**: `/metrics` endpoint, custom metrics (`http_requests_total`, `http_request_duration_seconds`, `http_errors_total`), metrics middleware at `internal/middleware/metrics.go`.
- **Phase 3 (GitHub Actions CI/CD) — NEXT**

## Full roadmap (phases 3-10)
3. GitHub Actions CI/CD
4. Kubernetes manifests (raw YAML, deploy to `kind`)
5. Helm chart
6. Terraform
7. ArgoCD GitOps
8. OpenTelemetry + Jaeger tracing
9. Prometheus + Grafana dashboards
10. PostgreSQL migration (optional)

## Key decisions
- Stay with **MySQL** (no PostgreSQL switch until optional Phase 10)
- **Gin** as the HTTP framework (`gin.New()`, not `gin.Default()`)
- Routes versioned under `/api/v1`; infrastructure routes (`/health`, `/metrics`, `/swagger`) at root
- Each phase is interactive and educational — explain concepts before implementing

## Tech stack
- Go 1.26, **Gin** HTTP framework
- MySQL 8.0
- Docker + Docker Compose
- `log/slog` for structured logging
- `shopspring/decimal` for money
- `testify` for tests

## Commands
```bash
docker compose up --build    # run the app
go test ./...                # run all tests
go build ./...               # verify compilation
```

## Project structure
```
cmd/server/main.go           — entry point, config, DB setup, middleware chain
internal/handler/             — HTTP handlers (account, transaction)
internal/middleware/           — logging middleware (metrics middleware coming next)
internal/store/               — Store interface + MySQL implementation
internal/model/               — domain types, business logic (ApplySign)
internal/migrate/             — embedded SQL migrations
```

## User preferences
- Interactive, step-by-step teaching style
- Explain concepts before writing code
- No co-authored-by lines in commits

## Production standards — always apply these
This project is a learning exercise for production microservice patterns. Every implementation decision must match what you would do in a real production service, not a shortcut or scrappy version. Specifically:
- **Dependency injection over globals** — pass dependencies explicitly (loggers, registries, configs); avoid package-level state where a production service would inject it
- **Explicit error handling** — no swallowed errors, always propagate with context (`fmt.Errorf("...: %w", err)`)
- **Graceful shutdown** — all goroutines and resources must be tied to a context that is cancelled on SIGINT/SIGTERM
- **Structured logging** — always use `slog` with key-value pairs, never `fmt.Println` or bare `log`
- **Configuration via environment** — no hardcoded values outside of defaults in `loadConfig()`
- **Testability** — new code must be testable; use interfaces and injection so unit tests don't hit real infrastructure
- If a shortcut is tempting, explain the production approach and implement that instead
