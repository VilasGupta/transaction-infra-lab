# Transaction Infra Lab

## What this is
A Go + MySQL REST API (accounts & transactions) being incrementally enhanced with cloud-native infrastructure as a learning exercise.

## Current state
- **Phase 1 (Structured Logging) — DONE**: Switched from `log` to `log/slog` with JSON output. Added request-logging middleware at `internal/middleware/logging.go`.
- **Phase 2 (Prometheus Metrics) — NEXT**: Add `/metrics` endpoint, custom metrics (`http_requests_total`, `http_request_duration_seconds`, `http_errors_total`), and a metrics middleware using the same `func(http.Handler) http.Handler` pattern.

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
- Stay with **stdlib net/http** (no Gin/Fiber)
- Each phase is interactive and educational — explain concepts before implementing

## Tech stack
- Go 1.26, stdlib `net/http` router
- MySQL 8.0
- Docker + Docker Compose
- `log/slog` for structured logging
- `shopspring/decimal` for money
- `testify` for tests (31 tests total)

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
