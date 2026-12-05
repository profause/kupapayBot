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
  endpoint returns 503. Requests must include `Authorization: Bearer <MCP_API_KEY>`. It currently
  exposes the read-only `get_exchange_rate` tool, which calls the Core API and accepts only `GHS`
  ↔ `XOF`.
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
