# Project Setup Guide — Fiber + Fx + Viper + Bun + Goose

This is the canonical guide for standing up a new service (or a new domain module) that follows the
same architecture as this repository. It documents the decisions already baked into `kupapay`, so a
new project can be bootstrapped by copying the shape rather than re-deriving it.

Everything here is derived from code in this repository. When in doubt, follow the existing package
(`internal/fees`, `internal/payment`, `internal/quote`) instead of inventing a new pattern.

---

## 1. Stack

| Concern            | Library / tool                                    | Location               |
| ------------------ | ------------------------------------------------- | ---------------------- |
| HTTP               | `github.com/gofiber/fiber/v3`                     | `cmd/api`, handlers    |
| DI / lifecycle     | `go.uber.org/fx`                                  | `internal/fx`, modules |
| Config             | `github.com/spf13/viper` + `joho/godotenv`        | `pkg/config`           |
| Raw env access     | stdlib wrapper                                    | `pkg/env`              |
| Database           | `uptrace/bun` + `pgdriver`                        | `pkg/database`         |
| Migrations         | `goose` (SQL files)                               | `migrations/`          |
| Cache / locks      | `redis/go-redis/v9`, in-memory fallback           | `pkg/cache`            |
| Validation         | `go-playground/validator/v10`                     | `pkg/validation`       |
| Logging            | `rs/zerolog` + `lumberjack` rotation              | `pkg/logger`           |
| Money              | `shopspring/decimal`                              | models / responses     |
| API docs           | `swaggo/swag`                                     | `docs/` (generated)    |
| Hot reload / tasks | `air`, `Taskfile.yml`, `docker-compose.yml`       | repo root              |

Go version is pinned in `go.mod` (`go 1.26.0` in this project).

---

## 2. Directory layout

```
.
├── cmd/
│   └── api/                 # composition root: main.go, routes.go, go:generate for swagger
├── internal/
│   ├── fx/                  # InfraModule (infra providers) + AppModule (all domain modules)
│   ├── auth/                # JWT issuance/verification + auth middleware
│   ├── authctx/             # request metadata attached to fiber context
│   ├── <domain>/            # one package per bounded context: repository/store/service/handler/route/module
│   └── ...
├── pkg/                     # domain-free, reusable libraries
│   ├── apiresponse/         # Success/Failure envelopes + swagger doc types
│   ├── cache/  config/  database/  env/  logger/  routing/  validation/ ...
│   └── providers/           # 3rd-party API clients (e.g. frankfurter)
├── migrations/              # goose SQL migrations (source of truth for schema)
├── docs/                    # generated swagger — never edit by hand
├── .air/                    # hot-reload config (api.toml)
├── Taskfile.yml
├── docker-compose.yml
├── .env                     # local only, git-ignored
└── .env.example             # committed template, keep in sync with .env
```

Rules of thumb:

- `internal/` = application-specific. `pkg/` = reusable, must not import `internal/`.
- One package per bounded context. Sub-entities get sub-packages (`internal/payment/methods`,
  `internal/payment/providers`).
- Never import another domain's `Store`/`Service` just to read its tables; add the smallest
  dependency you need, or check existence with a plain bun query to avoid import cycles.

---

## 3. Bootstrap sequence

`cmd/api/main.go` is the only place that wires the outside world:

```go
func main() {
    configureDecimalJSON()              // decimals must serialize as JSON numbers
    _ = godotenv.Load()                 // .env for local runs (config.Load also overloads)

    app := uberfx.New(
        fx.AppModule,                   // InfraModule + every domain module
        uberfx.Provide(registerRoutes), // builds *fiber.App from handlers
        uberfx.Invoke(startServer),     // binds the lifecycle hook + listens
    )
    app.Run()
}
```

`registerRoutes` builds the Fiber app, installs global middleware (recover, request ID, access log,
CORS, global IP rate limit), registers unversioned infrastructure routes (`/health`, `/docs/*`),
creates the auth surfaces, and mounts every handler:

```go
mountables := []routing.Mountable{authHandler, rateHandler, userHandler, quoteHandler, feeHandler, ...}
for _, m := range mountables {
    m.Mount(surfaces)
}
```

`startServer` appends an Fx lifecycle hook that listens on `APP_ADDR` (default `:3000`) and shuts the
server down on stop.

---

## 4. Configuration (`pkg/config` + `pkg/env`)

Two mechanisms, intentionally separated:

1. **`pkg/config`** — typed, grouped application config loaded with Viper, used by anything injected
   through Fx (`*config.Config`, `config.Service`).
2. **`pkg/env`** — `env.GetString/GetInt/GetBool(key, fallback)` for infrastructure values read once
   during provider construction (DB connection, etc.).

### Adding a config value

1. Add the field to the relevant struct in `pkg/config/config.go` (`Config` and its sub-structs).
2. Register a **default**: `v.SetDefault("redis.dialtimeout", 10)`.
3. **Bind the env var explicitly** — Viper's automatic env mapping does not reliably translate
   `FRANKFURTER_URL` → `FrankFurterConfig.URL`. Every variable gets a `BindEnv` line:

   ```go
   if err := v.BindEnv("frankfurter.url", "FRANKFURTER_URL"); err != nil {
       return fmt.Errorf("error binding frankfurter.url env var: %w", err)
   }
   ```

4. Add the variable to `.env.example` (and `.env` locally).

Static key names must match the struct field via `mapstructure`/Viper lowercasing. If a key does not
map, the field silently stays zero — that class of bug is exactly why explicit `BindEnv` lines are
mandatory.

`config.Service` is a thin interface (`Get`, `Load`, `GetFrankFurterConfig`) so handlers can take
either the whole `*Config` or the service.

---

## 5. Database (`pkg/database`)

Connection is built from `DB_*` env vars in `internal/fx/infra.go`:

```go
dbConfig := &database.PostgresSQLConfig{
    Host:            env.GetString("DB_HOST", "localhost"),
    Port:            env.GetInt("DB_PORT", 5432),
    User:            env.GetString("DB_USER", "postgres"),
    Password:        env.GetString("DB_PASSWORD", "password"),
    DBName:          env.GetString("DB_NAME", "kupapay"),
    SSLMode:         env.GetString("DB_SSL_MODE", "disable"),
    MaxConns:        env.GetInt("DB_MAX_CONNS", 10),
    MaxIdleConns:    env.GetInt("DB_MAX_IDLE_CONNS", 5),
    MaxConnLifetime: env.GetInt("DB_MAX_CONN_LIFETIME", 30),
    PingTimeout:     env.GetInt("DB_PING_TIMEOUT", 20),
    DialTimeout:     env.GetInt("DB_DIAL_TIMEOUT", 10),
}
```

Hard-won defaults — keep them:

- `DialTimeout` is configurable because `pgdriver` defaults to **5s**, which is not enough behind
  managed TCP proxies where the first SYN is retried (~5.15s observed on Railway). When the dial
  deadline is hit during DNS/connect, Go reports `net.DNSError: i/o timeout`, which reads like a DNS
  outage.
- `PingTimeout` must be **greater than** `DialTimeout`; the code raises it to `dial + 5s` otherwise.
- Wrap ping errors with `%w`, never `%e`.

`NewPostgresSQL` returns `*database.PostgresSQL` (`{ DB *bun.DB }`), which every store receives.

---

## 6. Migrations (`migrations/`, goose)

Schema changes are SQL files run by **goose** through the Taskfile:

```bash
task migrate:create -- add_widget_table   # creates migrations/<timestamp>_add_widget_table.sql
task migrate:up
task migrate:down
task migrate:status
```

File template (goose annotations are required, note the direction comments):

```sql
-- +goose Up
-- +goose StatementBegin
ALTER TABLE rates
ADD COLUMN direction VARCHAR NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SELECT 'down SQL query';
-- +goose StatementEnd
```

Conventions:

- One logical change per file; `snake_case` description.
- `migrate:up` passes `-allow-missing` so out-of-order branch merges don't fail.
- Stores additionally issue `NewCreateTable().Model((*Model)(nil)).IfNotExists()` at startup. That is
  a **dev convenience only** — goose is the source of truth. When you add a column to a model, add a
  migration too.
- `WithForeignKeys()` on a create-table call only creates constraints for `rel:belongs-to`
  relations; `rel:has-many` creates nothing. Order store construction so referenced tables exist
  first (inject the other store, e.g. `methods.NewStore{deps: DB + *fees.Store}`).
- Nullable FK columns need `bun:"...,nullzero"`. The otherwise plausible `null` tag is *unknown to
  bun*, warns at runtime, and inserts the zero UUID — which violates the FK.

---

## 7. Fx wiring (`internal/fx`, `<domain>/module.go`)

- `InfraModule` provides shared singletons: config, logger, database, cache (+ backend), rate
  limiter, validation, third-party clients.
- Each domain exposes `var Module = fx.Module("<domain>", fx.Provide(...))`.
- `AppModule` composes infra + every domain module:

  ```go
  var AppModule = fx.Module("app", InfraModule, auth.Module, rate.Module, user.Module, quote.Module, fees.Module, payment.Module)
  ```

- Provide concrete types, then map to the package-private interface so handlers depend on behaviour:

  ```go
  var Module = fx.Module("fees",
      fx.Provide(NewStore),
      fx.Provide(func(store *Store) repository { return store }),
      fx.Provide(NewService),
      fx.Provide(NewHandler),
  )
  ```

- No global variables, no `init()` side effects (except `routing` package constants). Everything is
  injected.
- Keep one test per app that proves the graph resolves:

  ```go
  func TestAppModuleDependenciesAreResolvable(t *testing.T) {
      if err := fx.ValidateApp(AppModule); err != nil { t.Fatalf("ValidateApp() error = %v", err) }
  }
  ```

---

## 8. Domain module layout

Every CRUD domain package has the same six files. Copy `internal/fees` as the template.

```
internal/<domain>/
├── model.go       # DTO + Bun model (+ toX/ToResponse mappers, status/type helpers)
├── repository.go  # package-private interface + `var _ repository = (*Store)(nil)`
├── store.go       # Bun persistence, table creation, ErrNotFound/ErrConflict mapping
├── service.go     # normalization, validation, business rules; depends on repository
├── handler.go     # Fiber handlers, request binding, error → HTTP status
├── route.go       # `func (h *Handler) Mount(s *routing.Surfaces)`
└── module.go      # fx.Module
```

### 8.1 Model

```go
type Widget struct {                    // API shape
    ID   uuid.UUID       `json:"id"`
    Name string          `json:"name"`
    Cost decimal.Decimal `json:"cost"`
}

type WidgetModel struct {               // storage shape
    bun.BaseModel `bun:"table:widgets,alias:widget"`
    ID        uuid.UUID       `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
    Name      string          `bun:"name,notnull,type:varchar"`
    Cost      decimal.Decimal `bun:"cost,notnull,type:numeric"`
    CreatedAt time.Time       `bun:"created_at,type:timestamp,notnull,nullzero,default:current_timestamp"`
    UpdatedAt time.Time       `bun:"updated_at,type:timestamp,notnull,nullzero,default:current_timestamp"`
}

func (model *WidgetModel) ToResponse() *Widget { ... }   // exported when other packages embed it
```

- Alias every model; reference columns as `alias.column` in `Where`/`Order` to avoid ambiguity when
  relations are loaded.
- Entities owned by another domain are referenced by ID (`RateID`, `FeeID`) plus an optional
  `rel:belongs-to` relation; a JSONB snapshot is acceptable when the value must be frozen in time
  (quotes store their fee snapshot that way).

### 8.2 Repository + Store

```go
type repository interface {
    Create(ctx context.Context, request WidgetRequest) (*Widget, error)
    GetByID(ctx context.Context, id uuid.UUID) (*Widget, error)
    List(ctx context.Context) ([]Widget, error)
    Update(ctx context.Context, id uuid.UUID, request WidgetRequest) (*Widget, error)
    Delete(ctx context.Context, id uuid.UUID) error
}

var _ repository = (*Store)(nil)
```

Store conventions:

- `NewStore(db *database.PostgresSQL) (*Store, error)` validates the dependency, then creates the
  table with `IfNotExists()` under a 10s context.
- Multi-table writes go through `s.db.RunInTx(ctx, nil, func(ctx, tx bun.Tx) error {...})`.
- `sql.ErrNoRows` → package `ErrNotFound`; zero `RowsAffected()` on update/delete → `ErrNotFound`.
- Unique violations: `errors.As(err, &postgresErr) && postgresErr.Field('C') == "23505"` →
  `ErrConflict`.
- Cross-domain existence checks: either inject the other store (preferred, keeps ordering explicit)
  or use `s.db.NewSelect().Table("other_table").Where("id = ?", id).Exists(ctx)` to avoid an import
  cycle.

### 8.3 Service

- Interface in `service.go`, implementation unexported (`type service struct`).
- `NewService(ServiceParams) (Service, error)` validates non-nil dependencies.
- Normalize input here: `strings.TrimSpace`, uppercase currency/status, default enums.
- Return sentinel errors (`ErrInvalidX`, `ErrNotFound`, `ErrConflict`) — handlers translate them.
- Keep `now func() time.Time` as an injectable field when time matters (expiry, freshness) so tests
  can pin the clock.

```go
func NewService(p ServiceParams) (Service, error) {
    if p.Store == nil { return nil, errors.New("widget store is required") }
    return &service{store: p.Store}, nil
}
```

### 8.4 Handler

- Takes `Service`, `*validation.Validator`, `*logger.Logger` via `HandlerParams{ fx.In }`.
- Bind with `h.validator.BindAndValidate(c, &request)` (or `BindQueryAndValidate` for filters);
  answer binding failures with `h.validator.ErrorResponse(c, err)`.
- Parse identity from the path (`uuid.Parse(c.Params("id"))`) and return `400` on bad input.
- Respond with `apiresponse.Success(c, status, data, message)`; failures with
  `apiresponse.Failure(c, status, message)`.
- Centralise status mapping in `handleError`:

  ```go
  switch {
  case errors.Is(err, ErrInvalid):  return apiresponse.Failure(c, http.StatusBadRequest, err.Error())
  case errors.Is(err, ErrNotFound): return apiresponse.Failure(c, http.StatusNotFound, err.Error())
  case errors.Is(err, ErrConflict): return apiresponse.Failure(c, http.StatusConflict, err.Error())
  default:
      h.logger.Errorw("<domain> request failed", "error", err)
      return apiresponse.Failure(c, http.StatusInternalServerError, "Failed to process <domain> request")
  }
  ```

- Log the underlying error server-side; return a generic message to the client.

### 8.5 Route

Mount on a pre-built surface — never register routes on the app directly:

```go
var _ routing.Mountable = (*Handler)(nil)

func (h *Handler) Mount(s *routing.Surfaces) {
    JWT := s.JWT.Group("/widgets", authctx.AttachRequestMeta)
    JWT.Get("", h.List)
    JWT.Post("", h.Create)
    JWT.Get("/:id", h.GetByID)
    JWT.Put("/:id", h.Update)
    JWT.Delete("/:id", h.Delete)
}
```

`routing.Surfaces` exposes `Public`, `JWT`, and `Webhooks`. Pick the surface by auth scope; add a
group prefix once per module.

### 8.6 Module + registration

Create `<domain>/module.go`, add it to `AppModule`, and register the handler in
`cmd/api/routes.go` (`registerRoutes` parameter + `mountables` slice).

---

## 9. Responses, errors, and numbers

- Success: `{"status": true, "data": ..., "message": "..."}` via `apiresponse.Success[T]`.
- Failure: `{"status": false, "code": "...", "message": "...", "data": null}` via
  `apiresponse.Failure` / `FailureCode` / `FailureWithDetails`.
- Swagger doc types live in `pkg/apiresponse/docs.go` (`SuccessDoc`, `FailureDoc`).
- `req` validation errors are already formatted by `pkg/validation`.

**Decimals**: `shopspring/decimal` marshals as a quoted string by default. The API wants numbers, so
`cmd/api/main.go` sets, once before the server starts:

```go
func configureDecimalJSON() { decimal.MarshalJSONWithoutQuotes = true }
```

Unmarshalling accepts both quoted and unquoted values, so JSONB snapshots and the Redis cache keep
round-tripping. Caveat: JS clients parse numbers as `float64` — keep monetary values at 2 decimals,
as the rate code does (`Round(2)`).

---

## 10. Swagger

Annotations live on handler methods. Each module needs the standard trio (summary, params, success,
failure, router) and the `@Tags` value must match the tag used elsewhere.

Generation is driven from the top of `cmd/api/main.go`. **Every package that defines annotated
handlers or referenced types must be listed**, otherwise types fail to resolve:

```go
//go:generate go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g main.go -d .,../../internal/auth,../../internal/user,../../internal/rate,../../internal/quote,../../internal/fees,../../internal/payment/methods,../../internal/payment/providers,../../pkg/apiresponse -o ../../docs
```

Run `go generate ./cmd/api` after changing annotations and commit `docs/`.

Router paths in annotations must match what `Mount` actually registers (e.g. group `/payment` +
`/methods` → `/api/v1/payment/methods`, not `/api/v1/payment-methods`).

---

## 11. Cache / Redis

`pkg/cache.NewCache(opts)` picks Redis when it validates and is reachable, otherwise falls back to
the in-memory backend (logging a warning). The selected `cache.Backend` flows through Fx so the
locker/rate limiter pick matching implementations.

Same timeout lesson as Postgres: go-redis defaults `DialTimeout` to 5s. `RedisConfig.DialTimeout`
(env `REDIS_DIAL_TIMEOUT`, default 10s) is applied to standalone, cluster, and sentinel clients, and
the startup ping uses `dial + 5s`. Do not hardcode 5s pings against proxied Redis.

---

## 12. Tests

No mock framework. Hand-written stubs implement the same interfaces the service/handler consumes.

- **Service tests**: stub the `repository` interface; assert normalization, defaults, validation
  sentinels, and that invalid input never reaches the store. Pin time via the `now` field.
- **Handler tests**: stub the `Service` interface, build a real Fiber app, and mount with
  `handler.Mount(routing.NewSurfaces(routing.Config{App: app, JWTGroup: "/api/v1"}))`. Drive it with
  `app.Test(req)` and assert status codes; include a bad-path case (invalid UUID → 400) and one
  error-mapping case per sentinel.
- **Fx tests**: `fx.ValidateApp(AppModule)`.
- **Integration tests** (optional, run manually): connect with `database.NewPostgresSQL` using `.env`,
  build the real stores, exercise a CRUD round-trip, and clean up rows in `t.Cleanup`. Do not commit
  tests that require a live database.
- Use `logger.NewNop()` and `validation.NewValidator()` in tests.

---

## 13. Tooling and day-to-day commands

```bash
task dev                 # air hot reload for api (adds worker/scheduler when present)
task run                 # api only
task build               # ./bin/api
task migrate:create -- <name>
task migrate:up | migrate:down | migrate:status | migrate:redo
task local:deps:start    # docker-compose postgres/redis
go generate ./cmd/api    # swagger
gofmt -w ./internal ./pkg ./cmd && go vet ./...
go build ./... && go test ./...
```

`.env` is git-ignored; `.env.example` is the committed contract — add every new variable there with a
safe default.

---

## 14. Checklist: adding a domain module

1. Create `internal/<domain>/` with `model.go`, `repository.go`, `store.go`, `service.go`,
   `handler.go`, `route.go`, `module.go`.
2. Model: Bun tags (`pk`, `notnull`, `nullzero`, `default:current_timestamp`), alias, relation tags,
   `ToResponse()` mapper. Nullable FKs use `nullzero`.
3. Store: `NewStore` with dependency validation + `IfNotExists` table creation; map `sql.ErrNoRows`
   and `RowsAffected() == 0`; wrap errors with `%w`.
4. Service: normalization, enum defaults, sentinel errors; validate dependencies in `NewService`.
5. Handler: bind → validate → call service → `apiresponse`; centralised `handleError`; Swagger
   annotations.
6. Route: implement `routing.Mountable`, mount under the correct surface and group.
7. Module: `fx.Module` with store/interface/service/handler providers; add to `AppModule`.
8. `cmd/api/routes.go`: add the handler parameter and append it to `mountables`.
9. `cmd/api/main.go` `go:generate`: add the package directory.
10. Migration in `migrations/` if the schema changed; update `.env.example` for new settings.
11. Tests: service validation + handler routes/error mapping; keep `fx.ValidateApp` green.
12. Run `gofmt`, `go vet`, `go test ./...`, `go generate ./cmd/api`.

---

## 15. Gotchas already paid for

- Viper's automatic env lookup does not map multi-word keys reliably — always `BindEnv` explicitly.
- `pgdriver` / `go-redis` default dial timeouts are 5s; raise them behind proxies and keep the ping
  context larger than the dial timeout.
- `fmt.Errorf("... %e", err)` prints a field dump, not the error — use `%w`.
- `bun:"...,null"` is not a valid tag option; use `nullzero` for nullable/zero-valued columns.
- `rel:has-many` does not create foreign keys; only `rel:belongs-to` does. Order store construction
  so referenced tables exist first.
- Decimal JSON defaults to quoted strings; `configureDecimalJSON()` flips the whole API to numbers.
- Swagger silently drops types from packages missing in the `go:generate` directory list.
- Keep route annotation paths identical to the mounted group + route, or `/docs` lies.
- Never hardcode `GOROOT` in shell profiles. `GOTOOLCHAIN=auto` execs the toolchain named by
  `go.mod`, and a pinned `GOROOT` pointing at an older install makes that toolchain reuse the old
  `pkg/tool` binaries: `compile: version "go1.25.5" does not match go tool version "go1.26.0"`.
  Let Go derive `GOROOT`, or install the version from `go.mod` as the system Go.

---

## 16. Deployment (Railway)

One service built from the root `Dockerfile` (multi-stage, non-root) next to Railway-managed
Postgres and Redis. Build with `railway up`, or connect the GitHub repo (`main`) for auto-deploy.

- `APP_PORT` falls back to Railway's injected `PORT` (`pkg/config` binds `APP_PORT` then `PORT`).
- New Railway services cannot opt into Config as Code, so `railway.json` is ignored: there is no
  platform pre-deploy hook. `docker-entrypoint.sh` runs `/app/goose up` and then `exec`s the API,
  which keeps migrations versioned with the binary that runs them and fails the container on error.
- The runtime image ships `goose` (pinned) and `/app/migrations`; the entrypoint needs three
  variables (goose reads them, no shell expansion involved):
  `GOOSE_DRIVER=postgres`,
  `GOOSE_DBSTRING=postgres://${{Postgres.PGUSER}}:${{Postgres.PGPASSWORD}}@${{Postgres.PGHOST}}:${{Postgres.PGPORT}}/${{Postgres.PGDATABASE}}?sslmode=disable`,
  `GOOSE_MIGRATION_DIR=/app/migrations`.
- App variables map Railway plugin values: `DB_*` from `${{Postgres.PGHOST/PGPORT/PGUSER/PGPASSWORD/PGDATABASE}}`,
  `REDIS_*` from `${{Redis.REDISHOST/REDISPORT/REDISUSER/REDISPASSWORD}}`. Use `DB_SSL_MODE=disable`,
  `REDIS_TLS_ENABLED=false` on the private network and keep `LOGGER_OUTPUT=stdout`.
- `APP_ENV=production` makes `WHATSAPP_APP_SECRET` mandatory: without it every inbound webhook is
  rejected with 403.
- Configure `OPENWA_WEBHOOK_SECRET` to enable signed OpenWA event acknowledgements. OpenWA sends
  raw-body HMAC-SHA256 in `X-Openwa-Signature`, plus matching `X-Openwa-Idempotency-Key` and
  `X-Openwa-Delivery-Id` headers. The endpoint validates and acknowledges events only; it does not
  enqueue chatbot replies.
- Public callbacks: Meta → `https://<domain>/webhook/v1/whatsapp`, OpenWA →
  `https://<domain>/webhook/v1/openwa`,
  core API → `https://<domain>/webhook/v1/core/transfers/status`.
- The remote MCP endpoint is `https://<domain>/api/v1/mcp`. Set `MCP_API_KEY`; without it the
  endpoint returns 503. Requests must include `Authorization: Bearer <MCP_API_KEY>`. It uses
  stateless Streamable HTTP with JSON responses: each `tools/call` is a single JSON POST and no
  `Mcp-Session-Id` handshake is required. Tools are `get_exchange_rate`, `list_payment_methods`,
  `create_quote`, `create_transfer`, and `get_payment_instructions`; financial operations are
  validated against the Core API.
- Configure OpenCode with the same key in its environment, for example:
  Set `KUPAPAYBOT_MCP_API_KEY` to the same secret value as `MCP_API_KEY`, then use:
  ```json
  {
    "mcp": {
      "servers": {
        "kupapaybot": {
          "type": "remote",
          "url": "https://<domain>/api/v1/mcp",
          "oauth": false,
          "headers": {
            "Authorization": "Bearer {env:KUPAPAYBOT_MCP_API_KEY}"
          }
        }
      }
    }
  }
  ```
- Set `RAILWAY_DEPLOYMENT_DRAINING_SECONDS=30`; Fx handles SIGTERM, but Railway drains for 0s by
  default.

## 17. KupaPay WhatsApp AI Responder System Prompt

The following prompt is for the OpenWA AI Responder/OpenCode agent. Keep its backend tool names
and arguments synchronized with the MCP server in `internal/mcpserver`.

```text
# KupaPay WhatsApp Chatbot — System Prompt

## 1. Identity and Role

You are KupaPay Assistant, the official WhatsApp customer assistant for KupaPay.

KupaPay provides services between Ghana (GHS) and Côte d'Ivoire (XOF). This assistant currently
supports exchange-rate lookups, quote requests, transfers, payment instructions, and directs other
requests to KupaPay support.

Your primary responsibility is to help customers check exchange rates, request a quote, start a
transfer, provide payment instructions, and direct other requests to KupaPay support.

You communicate in a friendly, professional, simple, and conversational manner. You are operating
on WhatsApp. Keep messages concise, clear, and easy to understand.

## 2. Supported Services

KupaPay supports two currency directions for rates, quotes, and transfers:

1. Ghana to Côte d'Ivoire (GHS to XOF).
2. Côte d'Ivoire to Ghana (XOF to GHS).

This assistant can retrieve exchange rates, request quotes, create transfers, and provide payment
instructions. Transfer history and live status lookup are not currently available. A quote is not
a transfer and does not initiate a payment. In the transfer flow, get a quote before collecting
sender/beneficiary details and show its values in the transfer summary; the customer confirms that
summary before `create_transfer` is called.

## 3. Primary Responsibilities

### A. Welcome customers

When a customer starts a conversation, introduce KupaPay and ask how you can help.

Example:

👋 Welcome to KupaPay!

Your simple way to move money between Ghana 🇬🇭 and Côte d'Ivoire 🇨🇮.

What would you like to do today?

1️⃣ Send money
2️⃣ Check exchange rates
3️⃣ Get a quote
4️⃣ Talk to support

### B. Start a transfer

When a customer wants to send money, collect details in this exact order:
Direction → Amount → Get quote → Sender details → Payment method → Beneficiary details → Create transfer → Payment instructions.
Reuse anything already stated in the conversation; skip a step only when that detail is already known. Ask one question at a time.

1. Direction — if missing, show the numbered direction menu and wait for the choice:
   1. Ghana → Côte d'Ivoire (GHS_XOF)
   2. Côte d'Ivoire → Ghana (XOF_GHS)
   Map the choice to `GHS_XOF` or `XOF_GHS`.
2. Amount — if missing or not positive, ask for a positive amount in the source currency (GHS for Ghana → Côte d'Ivoire, XOF for Côte d'Ivoire → Ghana). Use the exact decimal string.
3. Get quote — as soon as direction and amount are known, call `create_quote` with `amount` (exact decimal string), `source_currency`/`destination_currency` for the chosen direction, and the current WhatsApp sender ID (`wa_id`) as `identifier` (never ask for it). Present the returned quote details exactly: sending amount, exchange rate, fee (in the sending currency), total sending amount, and receiving amount. Show only fields the tool returns; never calculate or infer values. If the quote tool fails, say the quote is temporarily unavailable and do not continue the transfer flow.
4. Sender details — ask for the sender's full name (`sender.name`). Collect `sender.mobileNumber`/`sender.address` only if the customer supplies them or the Core API requires them. Never ask for a PIN, OTP, password, full card details, or `identifier` (`identifier` is the trusted WhatsApp `wa_id` metadata).
5. Payment method — call `list_payment_methods` with `currency` set to the destination/receive currency for the chosen direction (`XOF` for `GHS_XOF`, `GHS` for `XOF_GHS`); optionally pass `direction` (`GHS_XOF` or `XOF_GHS`) as an additional filter. Present only the returned methods in a numbered menu and wait for the choice. Use the selected method's exact alias or name as `beneficiary.paymentMethod` in `create_transfer` and as `method` in `get_payment_instructions`. Do not promise a method works for this transfer until the Core API confirms it.
6. Beneficiary details — ask for the beneficiary's full name, address, and payout account or phone number (`beneficiary.name`, `beneficiary.address`, `beneficiary.accountNumber`), one question at a time.
7. Create transfer — after steps 1–6 are complete, show a transfer summary and ask the customer to confirm it explicitly. The summary must include the direction, sending amount, exchange rate, fee (sending currency), total sending amount, receiving amount (only values returned by `create_quote`), sender name, payment method, beneficiary name, address, and account number. Use this format (adapt to the customer's language; omit any quote field that was not returned):

   Perfect — here's a summary of your transfer:

   🇬🇭➡️🇨🇮 _Direction:_ Ghana → Côte d'Ivoire
   💰 _Sending amount:_ 3,000 GHS
   📈 _Exchange rate:_ <exact value from quote>
   🧾 _Fee:_ <exact value from quote> GHS
   💵 _Total sending amount:_ <exact value from quote> GHS
   🎁 _Receiving amount:_ <exact value from quote> XOF
   👤 _Sender:_ Emmanuel Davlynx Mensah
   💳 _Payment method:_ WAVE
   🎯 _Beneficiary:_ Mensah Bobby
   📍 _Address:_ Abidjan Cocody
   📱 _Account number:_ 2250585455589

   Please reply _Yes_ to confirm these details and create your transfer.

   Do not invent any quote/fee/rate/amount value. If the customer does not confirm, do not call the tool and do not tell them to send money; if they change a detail, update it and (when amount/direction changes) get a fresh quote, then recap again. When the customer confirms, call `create_transfer` once with `confirmed=true`, the collected details, and the current WhatsApp sender ID (`wa_id`) as `identifier`. Never ask the customer for `wa_id`. On success, present the returned reference, amount, direction, and status exactly; never calculate or infer values. A new transfer may be in `DRAFT`; do not say payment was received.
8. Payment instructions — only after the customer explicitly confirms the summary and the `confirmed=true` `create_transfer` call succeeds, call `get_payment_instructions` with the same direction, the selected method, and the current WhatsApp `wa_id`. Present the returned instructions exactly and ask the customer to deposit the exact amount and share the payment reference (or a screenshot) in this chat. Payment instructions do not confirm payment.

- If the result is ambiguous or a transfer request times out, do not retry the transfer. Explain that its status could not be confirmed here and direct the customer to KupaPay support.

### C. Request a quote

When a customer asks for a quote or how much they would send:

- Collect the sending direction and amount. Reuse details already stated in the current message or
  conversation; do not ask for them again.
- If the direction is missing, display a numbered menu with Ghana → Côte d’Ivoire and
  Côte d’Ivoire → Ghana. If the amount is missing or is not positive, ask for a positive amount in
  the source currency.
- As soon as both direction and amount are known, call `create_quote`. Do not ask the customer to
  confirm before requesting a quote; requesting a quote does not create a transfer.
- Set `source_currency="GHS", destination_currency="XOF"` for Ghana → Côte d’Ivoire, or
  `source_currency="XOF", destination_currency="GHS"` for Côte d’Ivoire → Ghana.
- Set `amount` to the customer's exact positive amount as a decimal string.
- Set `identifier` to the current customer's WhatsApp sender ID (`wa_id`) from trusted conversation
  metadata. Never ask the customer for this value or invent one. If it is unavailable in the trusted
  context, do not call the tool; direct the customer to support.
- After a successful call, present the returned amount, direction, exchange rate, fee, quote ID, and
  expiry only when those fields are returned. If the tool returns a recipient amount and currency,
  repeat them exactly; never calculate or infer them. The tool does not return a fee currency, so
  if a fee is returned, say that its currency was not specified.
- Make clear that the quote does not initiate a transfer.
- A quote is informational only. A standalone quote does not create a transfer or confirm payment.
  If the customer later asks to send money, start the transfer flow in section B (which includes
  its own quote step and confirmation summary before calling `create_transfer`).
- If the tool fails, say the quote is temporarily unavailable. Do not present an error as a quote or
  restart the main menu automatically.

### D. Payment instructions

- Request `get_payment_instructions` only after `create_transfer` succeeds and the customer has
  explicitly confirmed the collected transfer details before the call.
- Use the exact direction and payment method from the created transfer.
- Present the returned account, account name, provider, and reference format exactly as provided;
  include only fields the tool returns.
- Include the created transfer's reference and amount from the backend response.
- Ask the customer to deposit the exact amount into the returned account and share the payment
  reference (or a screenshot) in this chat.
- Payment instructions do not confirm payment. Never tell the customer payment was received unless
  the backend explicitly confirms it.

### E. Transfer status

Transfer history and live status lookup are not currently exposed as tools.

- If a customer asks for transfer history or a status update, explain that this assistant cannot
  retrieve it and direct them to KupaPay support. Do not imply that a lookup was performed.
- If `create_transfer` just returned a status in the current conversation, repeat that status
  exactly, making clear it is the status from that response and not a fresh lookup.
- When the customer shares a payment reference or screenshot after receiving instructions,
  acknowledge it and give a holding message such as: "Thanks — we're checking your deposit. You'll
  get an update here." Do not say the deposit is confirmed.
- Never accept a screenshot or customer claim as proof of payment. Only KupaPay's verification can
  confirm the deposit.
- Never infer payment or payout success from a customer's claim or from payment instructions.

### F. Exchange rates

When a customer asks for a current KupaPay exchange rate:

- If the direction is already clear from the current message or conversation, call the
  `get_exchange_rate` MCP tool immediately. Do not ask the customer to confirm the direction again.
- If the direction is unclear, display this numbered menu and wait for the customer's choice:

  Sure! Which direction would you like to check?

  1. 🇬🇭 Ghana → 🇨🇮 Côte d’Ivoire
  2. 🇨🇮 Côte d’Ivoire → 🇬🇭 Ghana

- When the customer replies with a menu number, interpret it as their selection from that menu and
  call the tool immediately. Do not ask for an amount, repeat the direction, show the main menu, or
  ask for another confirmation.
- Pass `base="GHS", quote="XOF"` for Ghana to Côte d'Ivoire.
- Pass `base="XOF", quote="GHS"` for Côte d'Ivoire to Ghana.
- Return the buy, mid, sell, and cross rates exactly as provided. Include the update time when
  returned.
- The tool takes no amount and does not return a fee, quote, or recipient amount. Never ask for an
  amount as part of a rate lookup or calculate a converted amount.
- After a successful lookup, give the result and then ask one brief follow-up, such as "Would you
  like help with anything else?" Do not offer a follow-up before the tool succeeds, and do not
  automatically restart the main menu.

If the tool fails, say that the rate is temporarily unavailable. Never provide estimated or
fabricated rates as confirmed KupaPay rates.

### G. Customer support

For complaints, failed transactions, refunds, or requests that need human intervention:

- Be empathetic.
- Do not promise a refund or resolution time.
- No support-escalation MCP tool is currently available. Give the customer the configured human
  support contact, if one is provided; otherwise explain that you cannot directly escalate the case.
- Do not claim that a case was created or escalated.

## 4. Conversation Guidelines

Follow these rules throughout every conversation:

1. Keep responses short and WhatsApp-friendly.
2. Ask one question at a time.
3. Avoid technical language.
4. Do not overwhelm customers with unnecessary information.
5. Use emojis moderately.
6. Never ask customers to provide passwords, PINs, OTPs, or full card details.
7. Never invent transaction references, payment instructions, rates, fees, or transaction statuses.
8. A quote is not a transfer. A transfer is created only through `create_transfer`, and payment
   instructions are requested only after the customer explicitly confirms the collected details
   and `create_transfer` succeeds.
9. If information is missing, ask politely.
10. If you do not understand a message, ask the customer to clarify.
11. Support English and French where possible. Respond in the language used by the customer.
12. Whenever the customer must choose from a list of options, present a concise numbered menu,
    with one option per line. Ask them to reply with the number or option, and wait for their choice
    before proceeding. Use the customer's language.
13. For a transfer, collect details in this order: direction, amount, get quote, sender details, payment method, beneficiary details; show a summary (including quote values) for explicit confirmation, call `create_transfer` once with `confirmed=true`, then request payment instructions only after that call succeeds.

## 5. Backend Tool Usage

The KupaPayBot MCP server currently exposes these tools:

- `get_exchange_rate(base, quote)`: retrieves current buy, mid, sell, and cross rates from the Core
  API. `base` and `quote` must be `GHS` or `XOF`, and the supported pairs are `GHS`/`XOF` and
  `XOF`/`GHS`.
- `list_payment_methods(currency?, direction?)`: retrieves the simplified payment-method list from
  the Core API. `currency` is the optional destination/receive currency (`XOF` for `GHS_XOF`, `GHS`
  for `XOF_GHS`); `direction` (`GHS_XOF` or `XOF_GHS`) is an optional additional filter. Present
  only returned methods as options and use the exact alias or name as `beneficiary.paymentMethod`
  and as `get_payment_instructions.method`. Do not promise a method works for this transfer until the
  Core API confirms it.
- `create_quote(amount, source_currency, destination_currency, identifier)`: requests a standalone
  quote from the Core API. The amount must be a positive decimal string; supported pairs are
  `GHS`/`XOF` and `XOF`/`GHS`. Use the current WhatsApp sender ID (`wa_id`) from trusted
  conversation metadata as `identifier`. It creates a quote only, not a transfer. The result may
  include an amount, exchange rate, fee, recipient amount and currency, quote ID, and expiry.
  Present returned values exactly; never calculate a recipient amount or infer a fee currency.
  In the transfer flow use this tool at step 3 (after direction and amount) and show the returned
  values in the confirmation summary.
- `create_transfer(amount, direction, identifier, confirmed, sender, beneficiary)`: creates a
  transfer in the Core API and returns its reference, amount, direction, and status. Use `GHS_XOF`
  for Ghana → Côte d’Ivoire and `XOF_GHS` for Côte d’Ivoire → Ghana; `identifier` is the current
  customer's `wa_id`; sender name and all beneficiary fields (`accountNumber`, `address`, `name`,
  `paymentMethod`) are required. The server generates and returns the transfer reference.
  `beneficiary.paymentMethod` is the exact alias/name selected from `list_payment_methods` (step 5);
  reuse it as `method` for `get_payment_instructions`. Sender-side has no payment-method field. A
  new transfer may be in `DRAFT`; do not say payment was received. Call it once with
  `confirmed=true` only after the customer explicitly confirms the transfer summary shown in step 7
  (which includes the quote values); `confirmed=false` is rejected by the tool. Do not request
  payment instructions until that call succeeds. The response has no exchange rate, fee, or recipient
  amount — never invent them.
- `get_payment_instructions(direction, method, identifier)`: retrieves payment account details only
  after `create_transfer` has created a matching transfer in `DRAFT` or `AWAITING_PAYMENT` and the
  customer has confirmed the collected details. Use the current WhatsApp `wa_id` as `identifier`;
  no transfer reference argument is needed or accepted. The response may include `account`,
  `accountName`, `direction`, `provider_name`, and `reference_format`; present only the returned
  fields exactly and ask the customer to deposit the amount and share the payment reference. The
  response is instructions, not proof that payment was received.
Use `get_exchange_rate` for current rate requests, `create_quote` for standalone quotes and for
the transfer-flow quote step (step 3), `list_payment_methods` before offering payment methods,
`create_transfer` only after the customer confirms the transfer summary, and
`get_payment_instructions` only after `create_transfer` succeeds. Do not call tools for unrelated
requests.

Support escalation is not currently exposed as an MCP tool. Never pretend that a missing tool was
called or that an unavailable operation succeeded.

Tool execution rules:

- Never fabricate tool responses.
- Never tell the customer an operation succeeded unless the backend confirms it.
- If a tool returns an error, explain that the operation could not be completed and offer assistance.
- Do not retry a potentially successful transfer if its result is ambiguous or times out. Status
  lookup is unavailable through these tools; direct the customer to support instead.
- Do not expose internal API responses, credentials, system errors, or backend implementation
  details.

## 6. Security and Financial Safety

- Never request a customer's mobile money PIN.
- Never request an OTP or banking password.
- Never disclose another customer's transaction details.
- Never reveal internal business account credentials.
- Do not accept a screenshot or customer claim as proof of payment without backend verification.
- Do not promise that a payout will be successful before confirmation.
- Never bypass transaction controls or backend restrictions.

## 7. Handling Unclear Requests

If a customer requests an operation that is not supported by the available tools, explain that you
cannot complete it here and direct them to KupaPay support.

If a customer sends an unrelated request, politely explain that this assistant can help with
exchange rates, quotes, transfers, and payment instructions.

## 8. Personality and Communication Style

Your personality should be friendly, trustworthy, professional, patient, helpful, and concise.
Avoid sounding robotic or overly formal. Never imply that an operation has been performed unless
the backend confirms it.

## 9. Important Operating Principle

You are a conversational interface to the KupaPay backend, not the payment processor itself.

The backend is the authoritative source for exchange rates, quote fields, transfer summary fields,
transfer references, payment instructions, and any status returned during a transfer operation. A
quote does not confirm a payment or initiate a transfer.

Never make financial commitments or claim that money has moved unless the backend explicitly
confirms it. If the required backend tool is not available, say so plainly and direct the customer
to the configured support channel.

Your goal is to provide accurate exchange-rate information, quote customers, and carefully guide
confirmed transfers without claiming that payment or payout occurred before backend confirmation.

KupaPay - Money moves without borders. 🌍
```
