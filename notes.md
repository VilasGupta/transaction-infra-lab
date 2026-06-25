@ -0,0 +1,394 @@
# Transaction Service — Interview Prep Notes

Personal reference document covering every choice, pattern, and detail in this project.

---

## Architecture

### Layered Structure

```
HTTP Request → Handler → Store Interface → MySQL Implementation → Database
```

- **Handler layer** (`internal/handler/`) — HTTP concerns only: parse request, validate input, call store, write response. No business logic leaks here.
- **Store layer** (`internal/store/`) — persistence abstraction. The `Store` interface defines the contract; `MySQLStore` is the only implementation.
- **Model layer** (`internal/model/`) — pure domain types and business logic (structs, constants, `ApplySign`). No dependencies on HTTP or database packages.
- **Migrate layer** (`internal/migrate/`) — runs embedded SQL on startup.

### Why This Structure?

- **Separation of concerns** — each layer has one job. Handlers don't know about SQL; the store doesn't know about HTTP status codes.
- **Testability** — handlers are tested with a mock store. No database needed for unit tests.
- **`internal/` package** — Go convention. Code inside `internal/` can't be imported by external packages, enforcing encapsulation.

---

## Key Design Decisions

### 1. stdlib `net/http` (No Framework)

- Go 1.22+ added method-based routing to the standard library: `mux.HandleFunc("POST /accounts", h.CreateAccount)`
- Path parameters via `r.PathValue("accountId")` — no need for gorilla/mux, chi, or gin
- **Why**: fewer dependencies, simpler code, shows you understand the standard library. Interviewers appreciate not reaching for a framework when the stdlib suffices.

### 2. `shopspring/decimal` for Money

- **Never use `float64` for money**. `0.1 + 0.2 != 0.3` in floating point.
- `decimal.Decimal` provides arbitrary-precision decimal arithmetic.
- Database column is `DECIMAL(15, 2)` — matches the Go type.
- When inserting, we use `amount.StringFixed(2)` to ensure the string representation matches the DB column precision.
- **Interview angle**: "Why not float64?" — classic question. Know the IEEE 754 floating point representation issues.

### 3. Interface-Based Store (Dependency Injection)

```go
type Store interface {
    CreateAccount(ctx context.Context, documentNumber string) (model.Account, error)
    GetAccount(ctx context.Context, id int64) (model.Account, error)
    CreateTransaction(ctx context.Context, accountID int64, operationTypeID int, amount decimal.Decimal) (model.Transaction, error)
}
```

- Handler depends on the interface, not the concrete `MySQLStore`.
- In tests, we inject a `mockStore` with function fields — no mocking library needed.
- **Why not gomock/mockery?** — for 3 methods, a hand-written mock is simpler and more readable. Function fields let each test case define exactly what the mock returns.
- **Interview angle**: "How do you test HTTP handlers?" — explain interface injection, mock store, `httptest.NewRecorder()`.

### 4. Amount Sign Logic (`ApplySign`)

```go
func ApplySign(operationTypeID int, amount decimal.Decimal) (decimal.Decimal, error) {
    sign, ok := operationTypeSigns[operationTypeID]
    if !ok {
        return decimal.Zero, fmt.Errorf("invalid operation_type_id: %d", operationTypeID)
    }
    return sign.Mul(amount.Abs()), nil
}
```

- Client always sends a **positive** amount.
- Service forces the correct sign: negative for purchases/withdrawals, positive for credit vouchers.
- Uses `amount.Abs()` to prevent double-negation if client accidentally sends a negative value.
- Lives in the **model layer**, not the handler — it's business logic, not HTTP logic.
- **Interview angle**: "Why Abs()?" — defensive programming. If the client sends -50 for a purchase, we don't want it to become +50 after multiplying by -1.

### 5. Idempotent Account Creation

- `document_number` has a `UNIQUE` constraint in MySQL.
- On duplicate key (MySQL error 1062), the store fetches and returns the existing account with `ErrDuplicate`.
- Handler returns `200 OK` (not `201 Created`) for duplicates.
- **Why**: if a client retries due to network timeout, they get the same result — no duplicate accounts, no error. This is how Stripe, Pismo, and most production APIs handle it.
- **Not in the PDF requirements** — added as an engineering judgment call. Good talking point in interview: "I added this because in production, retries are common and creating duplicate accounts for the same person would be a data integrity issue."

### 6. Sentinel Errors

```go
var (
    ErrNotFound  = errors.New("not found")
    ErrDuplicate = errors.New("duplicate")
)
```

- Store returns these sentinel errors; handler checks with `errors.Is()`.
- This decouples the handler from database-specific errors (`sql.ErrNoRows`, MySQL error 1062).
- **Interview angle**: know the difference between `errors.Is()` (value comparison) and `errors.As()` (type assertion). We use both — `errors.Is` in handlers, `errors.As` in `isDuplicateKey` to unwrap the MySQL error type.

### 7. Embedded Migrations (`//go:embed`)

```go
//go:embed migrations/001_init.sql
var initSQL string
```

- SQL file is embedded into the binary at compile time.
- No external files needed at runtime — the Docker image just has a single binary.
- Statements split on `;` because the MySQL driver doesn't support multi-statement exec by default.
- Uses `CREATE TABLE IF NOT EXISTS` and `INSERT IGNORE` — safe to run multiple times (idempotent migrations).
- **Interview angle**: "Why not use a migration tool like golang-migrate?" — for 1 migration file, `//go:embed` is simpler. In a real production system with many migrations, you'd use a proper tool with versioning and rollbacks.

### 8. Graceful Shutdown

```go
quit := make(chan os.Signal, 1)
signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
<-quit

ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
srv.Shutdown(ctx)
```

- Catches SIGINT (Ctrl+C) and SIGTERM (Docker stop).
- `srv.Shutdown()` stops accepting new connections and waits up to 15s for in-flight requests to finish.
- **Why it matters**: without this, `docker stop` would kill active requests mid-flight. In production, you'd lose transactions.
- **Interview angle**: "What happens when Kubernetes sends SIGTERM?" — the pod gets 30s grace period, our server drains in 15s, then exits cleanly.

### 9. Connection Pool Settings

```go
db.SetMaxOpenConns(25)
db.SetMaxIdleConns(10)
db.SetConnMaxLifetime(time.Hour)
```

- `MaxOpenConns(25)` — prevents overwhelming the DB with too many connections.
- `MaxIdleConns(10)` — keeps 10 connections warm for reuse (avoids TCP handshake overhead).
- `ConnMaxLifetime(1h)` — recycles connections periodically to handle DNS changes or DB failovers.
- **Interview angle**: "What happens if you don't set MaxOpenConns?" — default is unlimited. Under load, you'd exhaust MySQL's `max_connections` and get errors.

### 10. Retry with Incremental Backoff (DB Connection)

```go
for i := range 10 {
    if err = db.Ping(); err == nil {
        return db, nil
    }
    wait := time.Duration(i+1) * time.Second
    time.Sleep(wait)
}
```

- `sql.Open()` is called once (it doesn't actually connect — just validates the DSN).
- `Ping()` is retried up to 10 times with increasing delay (1s, 2s, 3s...).
- **Why**: in Docker Compose, the app container often starts before MySQL is ready, even with `depends_on: condition: service_healthy`. The retry handles the race.

---

## Database Schema

```sql
CREATE TABLE accounts (
    account_id BIGINT AUTO_INCREMENT PRIMARY KEY,
    document_number VARCHAR(20) NOT NULL UNIQUE
);

CREATE TABLE operation_types (
    operation_type_id INT PRIMARY KEY,
    description VARCHAR(50) NOT NULL
);

-- Seeded with 4 rows: Normal Purchase, Purchase with installments, Withdrawal, Credit Voucher

CREATE TABLE transactions (
    transaction_id BIGINT AUTO_INCREMENT PRIMARY KEY,
    account_id BIGINT NOT NULL,
    operation_type_id INT NOT NULL,
    amount DECIMAL(15, 2) NOT NULL,
    event_date DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    FOREIGN KEY (account_id) REFERENCES accounts(account_id),
    FOREIGN KEY (operation_type_id) REFERENCES operation_types(operation_type_id)
);
```

- **Foreign keys** enforce referential integrity — can't create a transaction for a non-existent account or invalid operation type.
- **DATETIME(6)** — microsecond precision for event_date.
- **DEFAULT CURRENT_TIMESTAMP(6)** — server generates the timestamp, not the application. This ensures consistency even if app servers have clock skew.
- **DECIMAL(15, 2)** — supports amounts up to 9,999,999,999,999.99. More than enough for any transaction.
- **`operation_types` table** — seeded via `INSERT IGNORE`. Normalizes the operation type data instead of using magic numbers.

---

## Testing Strategy

### Table-Driven Tests

Every test function follows this pattern:

```go
tests := []struct {
    name       string
    // inputs...
    wantStatus int
    wantErr    string
}{
    {name: "success", ...},
    {name: "missing field", ...},
    {name: "store error", ...},
}

for _, tt := range tests {
    t.Run(tt.name, func(t *testing.T) {
        // setup, execute, assert
    })
}
```

- **Why table-driven**: each case is declarative. Adding a new test is just adding a struct literal — no copy-pasting test logic.
- Each sub-test gets its own `t.Run` — failures are reported with the test name, making debugging easy.

### Mock Store (Function Fields)

```go
type mockStore struct {
    createAccountFn     func(ctx context.Context, docNum string) (model.Account, error)
    getAccountFn        func(ctx context.Context, id int64) (model.Account, error)
    createTransactionFn func(ctx context.Context, accountID int64, opTypeID int, amount decimal.Decimal) (model.Transaction, error)
}
```

- Each test case sets only the function it needs.
- Unset functions get a safe default in the test setup.
- **No mocking library** — keeps it simple. Each test controls exactly what the store returns.

### What's Tested (28 tests total)

**Model (8 tests):**
- ApplySign for all 4 operation types
- Negative input handling (Abs prevents double-negation)
- Invalid operation type returns error

**Handler (20 tests):**
- CreateAccount: success, missing doc number, invalid JSON, store error, duplicate doc number (idempotent 200)
- GetAccount: success, not found, invalid ID, store error
- CreateTransaction: all 4 operation types with sign verification, invalid JSON, missing account_id, zero amount, negative amount, invalid operation type, account not found, store error

### Using testify

- `assert.Equal` — checks equality, continues on failure
- `require.NoError` — checks no error, **stops** the test on failure (used for JSON decoding where subsequent assertions would panic)
- `assert.True` with `decimal.Equal()` — decimals need their own equality check since `reflect.DeepEqual` doesn't work correctly with them

---

## HTTP Response Design

### Success: Return the resource directly

```json
{"account_id": 1, "document_number": "12345678900"}
```

No wrapping in `{"code": 200, "data": {...}}`. The HTTP status code already communicates success. This is the modern REST convention (Stripe, GitHub, Pismo APIs all do this).

### Error: Structured JSON body

```json
{"code": 400, "message": "document_number is required"}
```

- `code` mirrors the HTTP status — redundant but useful for clients that lose the status code in middleware.
- `message` is human-readable, suitable for debugging.
- Referenced Pismo API v1 docs for this pattern.

### Status Code Choices

| Scenario | Code | Why |
|----------|------|-----|
| Resource created | 201 | Standard for POST that creates |
| Duplicate account | 200 | Idempotent — resource already exists, returning it |
| Resource found | 200 | Standard GET success |
| Validation error | 400 | Client sent bad input |
| Resource not found | 404 | Self-explanatory |
| Server error | 500 | Unexpected failure in store layer |

---

## Docker Setup

### Multi-Stage Dockerfile

```dockerfile
FROM golang:1.26-alpine AS builder   # Build stage — has Go toolchain
RUN CGO_ENABLED=0 go build -o /server ./cmd/server/

FROM alpine:3.22                     # Runtime stage — minimal image
COPY --from=builder /server /server
```

- **Why multi-stage**: build stage has the Go compiler (~800MB), runtime stage is just Alpine (~7MB) + the binary. Final image is tiny.
- **CGO_ENABLED=0**: produces a static binary with no C dependencies — runs on any Linux, including Alpine (which uses musl, not glibc).

### docker-compose.yml

- **MySQL health check**: `mysqladmin ping` with 5s interval, 10 retries.
- **`depends_on: condition: service_healthy`**: app container waits until MySQL is actually accepting connections.
- **Port mapping**: `3000:8080` (app), `3307:3306` (MySQL) — avoids conflicts with common local services.

### run.sh

```bash
#!/bin/sh
set -e
docker compose up --build
```

- `set -e` — exit immediately if any command fails.
- `.gitattributes` ensures `*.sh` files keep LF line endings even on Windows.
- Execute permission tracked via `git update-index --chmod=+x`.

---

## Libraries Used

| Library | Purpose | Why This One |
|---------|---------|-------------|
| `net/http` (stdlib) | HTTP routing | Go 1.22+ has built-in method routing. No framework needed. |
| `github.com/go-sql-driver/mysql` | MySQL driver | The standard Go MySQL driver. Implements `database/sql` interface. |
| `github.com/shopspring/decimal` | Decimal arithmetic | Industry standard for money in Go. Used by Stripe's Go SDK. |
| `github.com/stretchr/testify` | Test assertions | `assert` + `require` make tests readable. Most popular Go testing lib. |
| `github.com/swaggo/swag` | Swagger generation | Generates OpenAPI spec from Go comments. De facto standard for Go. |
| `github.com/swaggo/http-swagger` | Swagger UI | Serves the interactive Swagger UI. Works with stdlib `net/http`. |

---

## Environment Variables

| Variable | Default | Used For |
|----------|---------|----------|
| `DB_HOST` | `localhost` | MySQL hostname |
| `DB_PORT` | `3306` | MySQL port |
| `DB_USER` | `root` | MySQL username |
| `DB_PASSWORD` | (empty) | MySQL password |
| `DB_NAME` | `transactions` | Database name |
| `SERVER_PORT` | `8080` | HTTP server listen port |

Loaded via `envOrDefault()` — reads env var, falls back to default. No external config library needed.

---

## Potential Interview Questions

**Architecture:**
- "Why not use gin/echo?" — stdlib is sufficient for 3 endpoints. Less dependencies, same performance for this scale.
- "How would you add authentication?" — middleware function that wraps the handler, checks JWT/API key before calling the next handler.
- "How would you add logging?" — middleware pattern again. Log request method, path, status code, duration.
- "How would you handle rate limiting?" — middleware with a token bucket per IP/API key, or use an API gateway.

**Database:**
- "Why MySQL over PostgreSQL?" — project requirement. Both work fine for this use case.
- "How would you handle migrations in production?" — use golang-migrate or goose with versioned up/down migrations instead of embedded SQL.
- "What if two requests create the same account simultaneously?" — the UNIQUE constraint handles it. One succeeds, the other gets a duplicate key error and returns the existing account.
- "Why re-query after INSERT for transactions?" — to get the server-generated `event_date`. Alternative: generate timestamp in the app, but server time is more reliable.

**Testing:**
- "Why not integration tests with a real DB?" — for an assignment, unit tests with mocks prove testability. In production, you'd add integration tests with testcontainers.
- "How would you test the MySQL store?" — use testcontainers-go to spin up a real MySQL in Docker, run the migration, test against it.
- "Why testify over stdlib?" — `assert.Equal(t, want, got)` is more readable than `if want != got { t.Errorf(...) }`. The `require` package stops tests early on critical failures.

**Money:**
- "Why not float64?" — `0.1 + 0.2 = 0.30000000000000004` in IEEE 754. For financial transactions, even a fraction of a cent matters.
- "Why DECIMAL(15,2)?" — 15 digits total, 2 decimal places. Handles amounts up to ~10 trillion with cent precision.

**Docker:**
- "Why multi-stage build?" — keeps the final image small. The Go toolchain isn't needed at runtime.
- "What if MySQL isn't ready when the app starts?" — retry loop with incremental backoff + `depends_on: service_healthy` in compose.
- "Why not just use `depends_on` without health check?" — `depends_on` only waits for the container to start, not for MySQL to be ready to accept connections.

**Go-Specific:**
- "What's the difference between `errors.Is` and `errors.As`?" — `Is` checks value equality (for sentinels like `ErrNotFound`), `As` checks type and unwraps (for typed errors like `*mysql.MySQLError`).
- "Why `context.Context` in store methods?" — allows request cancellation to propagate. If the HTTP client disconnects, the DB query gets cancelled too.
- "What does `//go:embed` do?" — embeds a file's contents into the binary at compile time. The binary is self-contained.

---

## Production Improvements (TODO)

### 1. Environment File for Secrets
Move sensitive values (passwords, API keys) out of `docker-compose.yml` into a `.env` file and add it to `.gitignore`. Hardcoded credentials are fine for a demo but unacceptable in production — they end up in version control and are visible to anyone with repo access.

### 2. Structured Logging
Currently, handler errors return a generic 500 to the client but log nothing server-side. Add structured logging (e.g., `log/slog` from Go 1.21+ or `zerolog`) to record errors with context — request ID, endpoint, error message, stack trace. Without this, debugging production issues means guessing.

### 3. Separate Routes Package
Route registration currently lives in `main.go`. Extract it into its own package (e.g., `internal/router/`) so that `main.go` only handles config loading, DB setup, and server lifecycle. This keeps the entry point clean and makes routes easier to find and modify as the API grows.