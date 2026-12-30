# The shipwave guide

The reference of shipwave: the commands of the CLI, the generated project, its settings
and each feature, in detail. For what shipwave is and a quick start, see the
[README](../README.md).

- [Overview](#overview)
- [Requirements](#requirements)
- [Installing the CLI](#installing-the-cli)
- [Using the CLI](#using-the-cli)
- [Generated project layout](#generated-project-layout)
- [Authentication (`--with-auth`)](#authentication---with-auth)
- [Configuration (`.env`)](#configuration-env)
- [Tracing (`--with-tracing`)](#tracing---with-tracing)
- [Metrics (`--with-metrics`)](#metrics---with-metrics)
- [Messaging (`--with-messaging`)](#messaging---with-messaging)
- [Several services](#several-services)
- [Deploy](#deploy)
- [Working on the project](#working-on-the-project)
- [Status and known limitations](#status-and-known-limitations)

## Overview

The repository is the Go module `github.com/tiagocosta/shipwave`: the `shipwave` CLI
(`main.go` and `cli/`) and the packages the generated apps import (`pkg/`).

A sample app lives in a repository of its own,
[shipwave-example](https://github.com/tiagocosta/shipwave-example): a project generated with
`--with-auth --with-grpc --with-messaging`, plus a welcome e-mail sent through the
messaging and two gRPC services. It shows how a generated project grows; the end-to-end
tests are what check the current templates.

### Stack

- **HTTP:** `net/http`: the generated project routes with `http.ServeMux`, [chi](https://github.com/go-chi/chi) or [gin](https://github.com/gin-gonic/gin) (`--router`) and validates the requests with [validator](https://github.com/go-playground/validator); the HTTP server takes any `net/http` handler
- **gRPC (optional, `--with-grpc`):** [grpc-go](https://github.com/grpc/grpc-go)
- **Database:** PostgreSQL ([pgx](https://github.com/jackc/pgx)) and MySQL/MariaDB, through `database/sql` and/or [GORM](https://gorm.io)
- **Migrations:** [golang-migrate](https://github.com/golang-migrate/migrate)
- **Cache and rate limit:** Redis ([go-redis](https://github.com/redis/go-redis))
- **Messaging (optional, `--with-messaging`):** RabbitMQ ([amqp091-go](https://github.com/rabbitmq/amqp091-go)), through an outbox table
- **E-mail:** SMTP
- **CLI:** [Cobra](https://github.com/spf13/cobra)

### The app owns its code

shipwave is not a runtime the app runs inside. The generated project holds its whole
lifecycle as its own code: the configuration (`internal/framework/config`), the HTTP and
gRPC servers (`internal/framework/server`), the wiring (`internal/framework/engine`),
`cmd/main.go` and the graceful shutdown. Change any of it as the app needs.

What is easy to get wrong, or matters for security, stays in packages of
`github.com/tiagocosta/shipwave`, so a fix reaches every app with `go get -u`:

| Package | What it does |
|---------|--------------|
| `pkg/env` | Loads `.env` and reads the settings, collecting every invalid value into one error |
| `pkg/httpclient` | The client of an HTTP service the app calls: base URL, timeout, token sent only to its host, TLS, the request id, JSON in and out (`Do`), retries of the requests safe to repeat, a circuit breaker, and errors by category (`httpclient.ErrUnavailable`, `httpclient.ErrTimeout`, `httpclient.ErrCircuitOpen`, `*httpclient.StatusError`) |
| `pkg/breaker` | A circuit breaker (`breaker.New`, `Enter`, `Leave`): after failures in a row the calls fail at once for a cooldown, then one tries again. The HTTP clients and the rate limiter use it |
| `pkg/httpmw` | HTTP middlewares: client IP behind trusted proxies, request log, panic recovery, CORS |
| `pkg/httpx` | `httpx.ClientIP(r)`, and the paths of the probes (`httpx.LivenessPath`, `httpx.ReadinessPath`, `httpx.IsProbe`), which the tracing and the metrics leave out |
| `pkg/logx` | The app's `slog.Logger`: `LOG_LEVEL` and `LOG_FORMAT` parsed and checked, which requests the request logs record (`logx.Requests`: all, the failed and slow ones, or none), and the log scope of a request or a message (`logx.NewScope`, `logx.Add`), whose ids every record carries |
| `pkg/requestid` | The request id: `X-Request-ID` (`x-request-id` in the gRPC metadata and the AMQP headers), accepted when well formed or made anew, in the context (`requestid.From(ctx)`) |
| `pkg/tracex` | OpenTelemetry tracing: the provider that exports to an OTLP collector (off without an endpoint), the `OTEL_TRACES_SAMPLER` samplers, the W3C propagation, the HTTP middleware and the route name of the span (`tracex.SetRoute`), the gRPC server and client (`tracex.GRPCServer`, `tracex.GRPCClient`), the HTTP clients (`tracex.HTTPClient`), the Redis commands (`tracex.Redis`), the spans only inside a request (`tracex.ChildOnly`), and the log handler that adds `trace_id` and `span_id` to the records |
| `pkg/tracex/tracexgorm` | The GORM plugin that makes a span of each query of a request, with its SQL but not its values (apart from `tracex`, so the apps without a database do not depend on GORM) |
| `pkg/metricx` | OpenTelemetry metrics: the provider that pushes to an OTLP/HTTP endpoint every `OTEL_METRIC_EXPORT_INTERVAL` (off without an endpoint), the Go runtime metrics, the HTTP middleware that measures the requests by method, status code and route (`metricx.HTTP`, `metricx.SetRoute`), the requests of the HTTP clients (`metricx.HTTPClient`), the pools of the database (`metricx.DBPool`) and of Redis, the Redis commands (`metricx.Redis`), the requests a rate limit counts, by outcome (`metricx.RateLimiter`), and the buckets of the durations (`metricx.DurationBuckets`) |
| `pkg/metricx/metricxgrpc` | The gRPC server and client handlers that measure the calls by method and status code (apart from `metricx`, so the apps without gRPC do not depend on it) |
| `pkg/metricx/metrictest` | A provider that keeps what it measures, for the tests (`metrictest.New(t)`), and its histograms, sums and gauges by attributes |
| `pkg/gormlog` | GORM's logger on `slog`: the slow queries, with their SQL but not its values, and the ids of their context; no record of a failed query, whose error goes to the caller |
| `pkg/logtest` | A `slog.Logger` that records what it logs, for the tests (`logtest.New()`) |
| `pkg/authcookie` | The refresh token cookie: transport, `SameSite`, allowed origins |
| `pkg/grpcx` | gRPC TLS and mutual TLS credentials, the request id, call log and panic recovery interceptors, and the client of a service with a default deadline that sends the request id on (`grpcx.NewClient`) |
| `pkg/grpcauth` | The access token of the gRPC calls, with the auth rule each service declares (`grpcauth.Required`, `grpcauth.Public`, `Except`) |
| `pkg/database` | Opens PostgreSQL and MySQL/MariaDB (`database/sql` and GORM), and their DSNs; tells an unavailable database from a bad query; `DeleteInBatches`, the cleanups in short batches |
| `pkg/cache` | The Redis cache and `cache.Remember` |
| `pkg/ratelimit` | Rate limits shared by every instance of the app, in Redis (GCRA, one atomic script per request), and the circuit breaker that stops asking a Redis that fails |
| `pkg/mailer` | The SMTP mailer, with a timeout from the connection to the answer, and authentication only with a username |
| `pkg/amqpx` | The RabbitMQ connection that reconnects on its own, publishing with the broker's confirmation, consuming that resumes as soon as the connection is back, and classic or quorum queues with their retry and dead letter queues |

## Requirements

- Go 1.26+
- Docker and Docker Compose (for local Postgres, Redis and MariaDB)

## Installing the CLI

```bash
go install github.com/tiagocosta/shipwave@latest
```

Or, from a clone of this repository:

```bash
make install_cli      # builds and installs ~/go/bin/shipwave
```

Make sure `~/go/bin` is in your `PATH`:

```bash
shipwave version
# shipwave v0.1.1
```

`shipwave version` prints the tag the CLI was installed from. A CLI built from a clone
prints a pseudo-version of its commit (such as `v0.1.2-0.20261228150000-7dd27668f04d`),
and one run with `go run`, `devel`.

## Using the CLI

Every command has a detailed help with examples:

```bash
shipwave --help
shipwave make entity --help
```

`new` and `version` run anywhere. The `make` and `migrate` commands must run from the root
folder of a generated project: `make entity`, `make migration` and every `migrate`
subcommand read the project's `.env`, and fail with a clear error when it is not there
(as do `make grpc-service` and `make http-client`).

Generators never overwrite your code: when a file they would create already exists, the
command fails and leaves the file untouched. The only exceptions are files shared by
several generators, such as `response.go` and `pagination.go`, which are kept as they are.

### Creating a project

```bash
shipwave new <name> [--with-auth] [--with-grpc] [--with-messaging] [--router std|chi|gin] [--shipwave-path <folder>]
```

- `<name>` must be a valid Go module path, such as `shop` or `github.com/your-user/my-api`.
  It is lowercased and used as the module path in `go.mod` and as `APP_NAME` in `.env`.
  Names such as `acme/`, `../shop` or `my shop` are rejected before anything is created.
- The project is created in a folder named after the last element of the name (`my-api`).
  The folder must not exist yet, or be empty: an existing project is never overwritten.
- It generates the folder structure, `.env`, `.gitignore`, `docker-compose.yml`, `Makefile`,
  the images of the app and of its migrations (`Dockerfile`, `Dockerfile.migrate` and
  `.dockerignore`, see [Deploy](#deploy)), the workflow of GitHub Actions
  (`.github/workflows/ci.yml`, see [CI](#ci)), the manifests of Kubernetes (`deploy/k8s`,
  see [Kubernetes](#kubernetes)), `cmd/main.go`, the engine, the routes and a welcome handler, then runs `go mod init` and
  `go mod tidy`, waiting for each one and reporting their output when they fail.
- The project name (the folder name) is used where the generated config needs one: the
  database name in `.env` and `docker-compose.yml`, `REDIS_PREFIX`, the refresh token
  cookie name (`COOKIE_NAME=<project>_refresh_token`) and the `SMTP_FROM_*` sender.
- `--with-auth` adds the authentication module (see below). It generates all the files
  first, runs `go mod tidy` again for the new dependencies and applies the auth
  migrations last. If the database set in `.env` is not running, the project is still
  complete: start the database (for example with `docker compose up -d`) and run
  `shipwave migrate up`. It also replaces the `Makefile` and `cmd/main.go` with
  versions that run the app's commands, such as `make grant` (see [Roles](#roles)).
- `--with-grpc` adds gRPC: the gRPC server (started when `GRPC_SERVER_PORT` is set), the
  clients of the services the app calls, their settings in `.env`, the `proto/` folder
  and a `make proto` target (see [gRPC server](#grpc-server) and
  [gRPC clients](#grpc-clients)). Without it the project has no gRPC code, settings or
  dependency. Decide when creating the project: no command adds gRPC later (see
  [Adding gRPC to an existing project](#adding-grpc-to-an-existing-project)).
- `--with-messaging` adds publishing and consuming events with RabbitMQ: the
  `domain.Event` and `domain.EventPublisher` interfaces, the `outbox` and `inbox` tables
  and their migration, the relay that publishes the outbox, the consumers server, the
  app's exchanges and queues, the `RABBITMQ_*` settings and a RabbitMQ service in
  `docker-compose.yml` (see [Messaging](#messaging---with-messaging)). The outbox lives in the database, so the
  project requires `DATABASE_TYPE`. Without the flag the project has no messaging code,
  settings or dependency.
- `--with-tracing` adds OpenTelemetry tracing: each HTTP request and gRPC call is a span
  exported to an OTLP collector, with the spans of its queries, Redis commands and calls
  to other services inside, the logs of a request carry its `trace_id`, the
  `OTEL_*` settings and a Jaeger service in `docker-compose.yml` (see
  [Tracing](#tracing---with-tracing)). Without the flag the project has no tracing code,
  settings or dependency.
- `--with-metrics` adds OpenTelemetry metrics: the duration of each HTTP request and gRPC
  call, by route (or method) and status code, the requests in progress, the pools of the
  database and of Redis, the Redis commands, the outcomes of the rate limit, the
  messaging (the outbox, the publishing and the consumers) and the Go runtime, pushed with OTLP to Prometheus or any OTLP backend, the `OTEL_*` settings and a
  Prometheus service in `docker-compose.yml` (see [Metrics](#metrics---with-metrics)). It
  does not need `--with-tracing`, and goes with it. Without the flag the project has no
  metrics code, settings or dependency.
- `--router` picks the HTTP router of the routes: `std` (the default, `http.ServeMux` from
  the standard library, no extra dependency), `chi` or `gin`. The handlers and
  middlewares are the same `net/http` code for every router: only
  `internal/framework/http/routes` changes (see [Writing handlers](#writing-handlers)). An
  unknown router is rejected before anything is created.
- `--shipwave-path` makes the project use a local clone of shipwave instead of the
  published module. It is meant for working on shipwave: see
  [Using your local shipwave in a generated project](#using-your-local-shipwave-in-a-generated-project).

### Generating code

| Command | Creates |
|---------|---------|
| `shipwave make entity <name>` | Domain entity and repository interface, GORM model, GORM and SQL repositories, mock, the CRUD usecases in one file and the handler of their routes in another, both working and tested (see [Creating an entity](#creating-an-entity)) |
| `shipwave make handler <name>` | Standalone handler skeleton in `internal/framework/http/handlers` |
| `shipwave make middleware <name>` | Middleware skeleton in `internal/framework/http/middlewares`. A name whose type the project already declares, such as `auth` or `rate_limit` with auth, is refused |
| `shipwave make migration <name>` | A `<timestamp>_<name>.up.sql` / `.down.sql` pair in `migrations/`, sharing the same version |
| `shipwave make grpc-service <name>` | With `--with-grpc`: a gRPC service, its contract in `proto/` and its server with a test (see [Creating a gRPC service](#creating-a-grpc-service)) |
| `shipwave make http-client <name>` | The client of an HTTP service the app calls: the port in `internal/domain`, its adapter in `internal/framework/clients` with a test, and its mock (see [HTTP clients](#http-clients)) |
| `shipwave make consumer <name> --event <event> [--from <app>]` | With `--with-messaging`: a consumer of an event, of this app or of another, in `internal/framework/messaging/consumers`, with a test (see [Creating a consumer](#creating-a-consumer)) |

- `make entity` turns a plural name into a singular one: `cars` creates a `car` entity,
  and `OrderItem`, `order_item` and `order_items` all create `order_item`.
- After `make entity`, you still have to create and apply the table migration and paste
  the lines it prints in the engine and the routes (see
  [Creating an entity](#creating-an-entity)).
- `make handler` creates a handler that is not bound to a usecase, for endpoints that are
  not entity CRUD. Entity handlers are created by `make entity`.
- The `make` commands do not run `go mod tidy`: run it if the generated code needs new
  dependencies.

### Creating an entity

```bash
shipwave make entity car
```

creates, besides the entity, its model, repositories and mock:

- `internal/usecase/car.go`: `CreateCarUsecase`, `GetCarByIDUsecase`, `ListCarUsecase`
  (a page, 10 by default and 100 at most), `UpdateCarUsecase` and `DeleteCarUsecase`, on
  the repository, with their tests in `car_test.go`;
- `internal/framework/http/handlers/car.go`: `CarHandler`, which answers `POST /cars`
  (201), `GET /cars?page=&page_size=`, `GET /cars/{id}`, `PUT /cars/{id}` and
  `DELETE /cars/{id}` (204), with 400 for an invalid `{id}`, page or body and 404 for a
  car that does not exist, tested in `car_test.go`.

The car has only its id and timestamps: add its fields to `domain.Car` (and its rules to
`Validate`), to the model and the migration, then to `carRequest` (with their `validate`
tags), `applyTo` and `carResponse`. `UpdateCarUsecase` reads the car, applies the change
and validates it again before saving.

The command changes neither the engine nor the routes, which are the app's own code: it
prints the lines to paste, for the router of the project. With chi and the auth:

```text
next steps:
	1. create the table: shipwave make migration create_cars_table, write it, and run: shipwave migrate up
	2. create the handler in initHandlers (internal/framework/engine/engine.go):
		cars := gormrepo.NewCarRepository(gormdb.NewGormDB(app.DB.DBType, app.DB.Pool))
		app.Handlers.Car = handlers.NewCarHandler(handlers.CarUsecases{
			Create: usecase.NewCreateCarUsecase(cars),
			...
		})
	3. add its field to Handlers (internal/framework/http/routes/routes.go):
		Car *handlers.CarHandler
	4. register the routes in RegisterRoutes:
		protected.Get("/cars", handlers.Car.List)
		...
	5. pin them in routes_test.go (internal/framework/http/routes), in protectedRoutes:
		"GET " + APIBasePath + "/cars",
		...
	   and in resourcePrefixes, ...:
		APIBasePath + "/cars",
```

With the auth the routes are protected: any signed-in user reaches them, so a rule of who
may do what goes in the usecases, with the user's [roles](#roles). Without the auth they
are public and the database is optional, so the handler is created only with one
(`if app.DB != nil`), and the first entity needs a `go mod tidy` for GORM.

### Migrations

| Command | Action |
|---------|--------|
| `shipwave migrate up` | Applies all pending migrations; before the first migration of a new project, does nothing |
| `shipwave migrate down` | Rolls back the last migration |
| `shipwave migrate down <n>` | Rolls back the last `n` migrations |
| `shipwave migrate down all` | Rolls back all migrations |
| `shipwave migrate reset` | Rolls back all migrations, then applies them again |
| `shipwave migrate force` | Recovers a dirty database after a failed migration |
| `shipwave migrate force <version>` | Records `<version>` as the version of the database, clean, without running any migration |

A migration that fails halfway leaves the database *dirty*, and no migration runs again
until it is fixed. `migrate force` moves the database back to the version before the
failed migration (or to no version, when it was the first one), keeping the migrations
that succeeded. It does not undo what the failed migration applied before failing: undo
it by hand, fix the migration and run `shipwave migrate up`. A clean database is left
untouched.

`migrate force <version>` is for a database that already has what the migrations up to
`<version>` do, without them being recorded: tables created before the migrations
were, or a failed migration finished by hand. It records `<version>`, clean, whatever
the database had, and runs nothing: the migrations up to it count as applied, and
`migrate up` applies the later ones. The version must be one of `migrations/`, so a typo
does not skip migrations. Without it, `migrate up` on such a database fails on the
first `CREATE TABLE` and leaves it dirty:

```bash
shipwave migrate force 1796830017500021   # the auth tables already exist
shipwave migrate up                       # applies the migrations after it
```

## Generated project layout

```
my-api/
├── cmd/main.go                  # bootstrap and graceful shutdown; with arguments, a command (--with-auth)
├── migrations/                  # .up.sql / .down.sql files
├── proto/                       # --with-grpc: the gRPC contracts (.proto)
├── internal/
│   ├── domain/                  # entities, rules and interfaces (repositories, hasher, mailer...)
│   ├── usecase/                 # the usecases, one file per area or entity, with its tests
│   ├── mocks/                   # mocks of the domain interfaces, for tests
│   └── framework/               # concrete implementations
│       ├── config/              # the app's settings, read from .env
│       ├── server/              # HTTP server, and gRPC with --with-grpc: middlewares, options, shutdown
│       ├── grpc/                # --with-grpc: code made from proto/, and {servers,clients,interceptors}/
│       ├── engine/              # opens the connections and wires the app (repositories, usecases, handlers, servers)
│       ├── commands/            # --with-auth: the commands of cmd/main.go, such as roles
│       ├── messaging/           # --with-messaging: the outbox relay, the consumers server, and the exchanges and queues of the app
│       │   └── consumers/       # the consumers of the events (make consumer)
│       ├── database/
│       ├── auth/                # the authenticated user in the context, token manager, cleanup worker
│       ├── crypto/              # bcrypt and token generator
│       ├── mail/                # SMTP, console and background (queue) mailers
│       ├── models/              # GORM models
│       ├── repository/{gorm,sql}/
│       └── http/{handlers,middlewares,routes}/
├── .github/workflows/ci.yml     # the CI: make ci, the images, and their push on a tag
├── deploy/k8s/                  # the app on Kubernetes (make k8s-deploy); migrate/, the Job of the migrations
├── loadtest/                    # the load test with k6 (make load): its stack and the scenarios in k6/
├── .env
├── .gitignore                   # keeps .env, db-data/, tmp/, logs/ and loadtest/results/ out of git
├── .dockerignore                # keeps .env and the local data out of the images
├── Dockerfile                   # the image of the app (make docker-build)
├── Dockerfile.migrate           # the image of the migrations
├── docker-compose.yml           # the services; with the app profile, the images too
└── Makefile                     # also make lint, make vuln and make ci, the checks of the CI
```

Dependencies point inwards: `framework` → `usecase` → `domain`. The domain knows nothing
about HTTP, GORM or SQL.

**One file per area.** Each usecase is a struct of its own, with its constructor and
`Execute`, so it declares only what it needs and is tested alone, but the usecases of an
area share a file, next to their tests: with `--with-auth`, `usecase/auth.go` (login,
refresh, logout, password reset), `registration.go` (sign-up, activation), `account.go`
(`/users/me`), `sessions.go`, `users.go` (the reads and the roles) and `admin_users.go`.
The handlers follow the same areas, one handler per area, with a method per route and a
struct of the usecases it calls:

```go
app.Handlers.Account = handlers.NewAccountHandler(handlers.AccountUsecases{
	Update:         app.UpdateUserUsecase,
	ChangePassword: app.ChangePasswordUsecase,
	Delete:         app.DeleteAccountUsecase,
}, refreshCookie)

protected.PUT("/users/me", handlers.Account.Update) // routes.go
```

`make entity` does the same for an entity: `usecase/car.go` and `handlers/car.go`, each
with its test.

### Transactions

A usecase that writes more than once runs those writes through `domain.Transactor`, so
they are saved together or not at all:

```go
err := uc.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
	if _, err := uc.orderRepo.Create(ctx, order); err != nil {
		return err // rolls back
	}
	return uc.stockRepo.Update(ctx, stock)
})
```

The GORM implementation (`internal/framework/repository/gorm/transactor.go`, wired as
`app.Transactor`) carries the open transaction in `ctx`. Every GORM repository starts its
queries with `conn(ctx, r.db)`, never `r.db.WithContext(ctx)`, so a repository called with
the `ctx` received by the function takes part in the transaction. `make entity` generates
repositories that do this. A transaction started inside another one joins it. Keep
e-mails and calls to other services out of the function: they cannot be rolled back.

With `--with-auth`, the project comes with tests (testify suites, using the mocks in
`internal/mocks`), so `go test ./...` passes from the start:

- `internal/domain`: user and token rules, including the e-mail format, and the error
  kinds (every project has this one).
- `internal/usecase`: every usecase with a business rule (sign-up, activation, login,
  refresh, forgot and reset password, change password, resend activation, session
  revocation, user listing and update): which writes run inside one transaction, which
  sessions each one ends, database failures not being taken for "not found", and every
  lookup by e-mail being case-insensitive.
- `internal/framework/auth`: the token manager (the access token linked to its refresh
  token, rotation keeping the session, reuse of a rotated refresh token ending every
  session).
- `internal/framework/repository/gorm`: how the transactor finds the open transaction,
  and the user and token repositories on a real database: the one of `DATABASE_TYPE`
  (PostgreSQL, MySQL or MariaDB) in a container
  ([testcontainers](https://golang.testcontainers.org/)), with the migrations of
  `migrations/` applied. They check what the SQL does: "not found" errors, pagination,
  an update storing zero values (such as `false`) without touching the creation time,
  the roles read with the user (one query for a whole page), granted once, revoked one
  by one and never written by `Create` or `Update`, the block time stored and cleared,
  which sessions are active and in which order, which tokens each revocation reaches
  (only the user's, never twice), the expired-token cleanup, and a rolled-back
  transaction. One container serves the package, and each test starts from empty
  tables. They need Docker, and are skipped without it.
- `internal/framework/http/handlers`: the probes (the liveness pinging nothing, the
  readiness answering 503 for a required service down or while draining, `degraded` for
  an optional one, the services checked at once within the timeout); how
  login, refresh and logout carry the refresh token for each transport; account deletion;
  invalid request
  bodies answered with 400; protected handlers answering 401 without authentication; the
  middleware errors having the same format as the handler errors; and every known error
  mapped to its status (400, 401, 403, 404, 409, 429, with `Retry-After`), never 500.
- `internal/framework/http/middlewares`: the auth middleware, including a database
  failure answered with 500 rather than 401; and the rate limit middleware (429 with
  `Retry-After`, the key of each kind of client address, Redis down letting the request
  through).
- `internal/framework/http/routes`: the authorization rule. The registered routes are
  pinned, every protected one is behind the auth middleware, every protected one but the
  admin ones acts only on the authenticated user (see [Authorization](#authorization)),
  and every admin one refuses a user who is not an admin before any read. Every public
  route but the probes is behind the rate limit.
- `internal/framework/engine` and `internal/framework/config`: the rate limit on Redis,
  sharing the client of the cache, configured by `RATE_LIMIT_*`, the startup warning
  when it is off, and the login and e-mail routes refusing an account past its limit.
- `internal/framework/commands` and `internal/domain`: the `roles` command (arguments,
  output, errors), the role names, the checks of `HasRole`, `HasAnyRole` and
  `RequireAdmin`, and blocking a user (`Block`, `Unblock`, `CheckAccess`).
- `internal/usecase` and `internal/framework/http/handlers`: the admin routes. A user who
  is not an admin is refused before any read; an admin cannot block, delete or demote
  itself; setting the roles grants and revokes only the difference, in one
  transaction; blocking revokes every token with it; and the responses (pages,
  `blocked_at`, roles, no password, invalid `{id}` or `page`). A blocked user is refused
  at login, refresh, the auth middleware and the gRPC authenticator, and gets no
  e-mail. Each change records one admin action and publishes one event, inside its
  transaction, and none when nothing changes; an admin demoted, blocked or deleted
  meanwhile is refused (`ADMIN_ONLY`, `ACCOUNT_BLOCKED`).
- `internal/framework/repository/gorm`, on a real database: the admin actions (details
  kept as JSON, pages newest first, filters, rolled back with the transaction),
  `LockUsers` making a second transaction wait, and the race of two admins demoting each
  other at the same time, which leaves exactly one admin. Without the lock, that test
  fails.
- `internal/framework/messaging` (with `--with-messaging`): the JSON contract and the
  routing key of each account event.
- `internal/usecase` and `internal/framework/auth`: the login counting every attempt by
  the normalized e-mail before the lookup and clearing it on success, the e-mails
  counted before anything is sent, and the attempt limiter hashing the keys and letting
  attempts through when Redis fails.

### Errors

Every error a client may get is a `domain.Error` (`internal/domain/err.go`): a `Code`
that tells it apart, such as `EMAIL_ALREADY_IN_USE`, a `Message` that is safe to show, and
one of seven kinds, which decides the HTTP status and the gRPC code:

| Kind | HTTP | gRPC | Default code |
|------|------|------|--------------|
| `domain.ErrInvalid` | 400 | `InvalidArgument` | `INVALID_INPUT` |
| `domain.ErrUnauthorized` | 401 | `Unauthenticated` | `UNAUTHORIZED` |
| `domain.ErrForbidden` | 403 | `PermissionDenied` | `FORBIDDEN` |
| `domain.ErrNotFound` | 404 | `NotFound` | `NOT_FOUND` |
| `domain.ErrConflict` | 409 | `AlreadyExists` | `CONFLICT` |
| `domain.ErrTooManyRequests` | 429 | `ResourceExhausted` | `TOO_MANY_REQUESTS` |
| `domain.ErrUnavailable` | 503 | `Unavailable` | `SERVICE_UNAVAILABLE` |

Declare an error next to what it is about (an entity's errors in its domain file, a
usecase's in the usecase file), once, as a package variable:

```go
var ErrPlateInUse = domain.NewError(domain.ErrConflict, "PLATE_IN_USE", "plate already in use")
```

- `errors.Is(err, domain.ErrConflict)` holds for it, also when wrapped with
  `fmt.Errorf("save car: %w", err)`, and the client still gets its own message, not the
  wrapping context.
- An error that only wraps a kind, such as `make entity`'s
  `ErrCarNotFound = fmt.Errorf("car %w", ErrNotFound)`, gets the kind's default code and
  its own text as the message.
- **The database down, restarting or out of connections** is not a bug: the client may
  retry. `database.IsUnavailable` (the kit) tells it apart: a connection refused, reset
  or lost, a server shutting down or starting (PostgreSQL `57P01`-`57P03`, class `08`,
  MySQL `1053`) and one out of connections or resources (PostgreSQL class `53`, such as
  `53300`, MySQL `1040`, `1203`, `1226`). `RespondError`, the auth middleware, the gRPC
  `statusError` and the gRPC authenticator answer it with `domain.ErrServiceUnavailable`:
  503 `SERVICE_UNAVAILABLE` with `Retry-After: 1`, or `Unavailable` with a `RetryInfo`.
  The cause is logged at warn level, `"http request unavailable"` (or
  `"grpc call unavailable"`), as for any error of kind `ErrUnavailable`, such as a busy
  password hasher (`SERVER_BUSY`, see [Authentication](#authentication---with-auth)).
- Anything else, such as a failed query, is answered with 500 or `Internal`. The
  client gets no detail and the cause is logged: over HTTP, `RespondError` writes an
  error record, `"http request failed"` (method, path, error), with the ids of the request.
  The errors the client can fix (4xx) are not logged.
- Nothing has to be added to a mapping table: `handlers.RespondError` and the gRPC
  `statusError` read the kind. Only the errors of the transport (the request body, the
  router, the refresh token cookie) are mapped one by one, in `handlers/response.go`.
- With `--with-grpc`, `statusError(ctx, err)` (`internal/framework/grpc/servers/errors.go`)
  answers a gRPC method with the code of the kind and the message, and puts the error's
  `Code` in an `errdetails.ErrorInfo` detail, as its `Reason`, so a client can tell the
  errors apart as an HTTP client does with `code`.
- An error with a wait, `domain.WithRetryAfter(err, d)`, also gets the header
  `Retry-After` (whole seconds, rounded up) or an `errdetails.RetryInfo` detail.
  `errors.Is` and `domain.AsError` still see the error it wraps.

## Authentication (`--with-auth`)

Authentication uses **opaque tokens** (not JWT); only their hash is stored, in the
`tokens` table. Each token has a purpose: `auth`, `refresh`, `activation` or
`password_reset`.

- **Sign-up** saves the user and the activation token in one transaction, then sends the
  activation e-mail. If the e-mail fails, the sign-up still succeeds (the failure is
  logged with `slog`): the user can ask for a new link with *resend activation*.
- **The e-mails are sent in the background**, after the request answers
  (`mail.AsyncMailer`): in a load test, a mail server that did not answer held every
  sign-up for a minute, and the e-mail was lost when the client gave up. Now the sign-up,
  *resend activation* and *forgot password* answer at once, so their time no longer
  tells whether the address has an account either. The e-mails wait in a queue of
  `SMTP_QUEUE_SIZE` (100), 4 are sent at once, each for up to `SMTP_TIMEOUT` (10s). A
  failed e-mail is logged (`sending an email failed`, with the request id, without the
  address); with the queue full, as when the mail server is down for a while, the
  e-mail is dropped and logged (`email dropped: the queue is full`), and the user can ask
  again. On shutdown, the e-mails still queued are sent in the time left of
  `APP_SHUTDOWN_TIMEOUT`. The queue is in memory: the e-mails of an instance that
  crashes are lost, the same as a failed one. In debug mode the e-mails go to the log, at
  once.
- **Login** creates an *access* + *refresh* token pair, tied to a `session_id` that keeps
  the user agent and the IP. An inactive account (`ACCOUNT_INACTIVE`) or one an admin
  blocked (`ACCOUNT_BLOCKED`) is reported only after the right password, and the password
  is hashed for an unknown e-mail too (`PasswordHasher.CompareUnknown`), so neither the
  answer of a login nor its time reveals which e-mails are registered.
- **Reuse of a rotated refresh token** means a copy was stolen: every session of the user
  is ended.
- **Refresh** issues a new access token from the refresh token (`parent_id`) and
  rotates the refresh token.
- **Sessions**: users can list their own sessions and revoke one of them or all the others.
- **Account activation** and **password reset** work with tokens sent by e-mail. The
  e-mails state when the link expires, from `ACTIVATION_TOKEN_TTL` and
  `FORGOT_PASSWORD_TOKEN_TTL`.
- **Password reset** ends every session of the user: both the access and the refresh
  tokens are revoked, so a stolen refresh token stops working too. **Password change**
  ends every session except the current one.
- **E-mails are case-insensitive.** `domain.NormalizeEmail` (trim + lowercase) is applied
  when an account is created and before every lookup (login, forgot password, resend
  activation), so `John@Example.com` and `john@example.com`
  are the same account. The address must be a plain one with a domain such as
  `john@example.com` (no display name, no `john@localhost`).
- **A background worker deletes the old tokens**, the expired and the revoked ones, every
  `TOKEN_CLEANUP_INTERVAL` (an hour) once they are older than `TOKEN_CLEANUP_RETENTION`. It
  deletes them in batches of `TOKEN_CLEANUP_BATCH_SIZE` (1000), each a statement of its own
  with its own `TOKEN_CLEANUP_TIMEOUT`, until a batch is short (`database.DeleteInBatches`).
  Each refresh makes two tokens (access and refresh), so an app with 50 refreshes a second
  has ~360,000 tokens to delete each hour, ~8.6 million a day: in the load test, one daily statement for all of
  them would have outlasted its timeout, deleting nothing, and the table would only grow.
  A batch that fails stops the round; what the batches
  before it deleted stays deleted, and the next round goes on from there. With several
  instances, each one runs it: a batch that finds its rows gone deletes fewer and ends the
  round of its instance.
- **Password hashes are limited.** A bcrypt hash (cost 12) takes ~0.2 s of CPU: in a load
  test, ~60 logins a second took all of the CPU of the machine, and every request of the
  app slowed down until the readiness failed on every pod. `crypto.BcryptHasher` runs at
  most `PASSWORD_HASH_CONCURRENCY` hashes at once (half of `GOMAXPROCS` by default, which
  follows the CPU limit of the container); a login, sign-up, password change or account
  deletion past it waits up to `PASSWORD_HASH_WAIT` for a turn, then gets 503
  `SERVER_BUSY` with `Retry-After`, which is not a wrong password.
- Each client IP has a **limit of requests** to the public routes (login, sign-up,
  password reset...), each account a limit of login attempts and each address a limit of
  e-mails, counted in Redis: see [Rate limiting](#rate-limiting).

### Endpoints

Base path: `/api/v1`. Protected routes require `Authorization: Bearer <access_token>`.

Every error, from a handler or from the auth middleware, has the same format:
`{"error": {"code": "...", "message": "..."}}`. Successful responses carry `{"data": ...}`;
actions without an entity, such as a password change, answer
`{"data": {"message": "..."}}` (`RespondMessage`). The most common errors:

| Status | Code | When |
|--------|------|------|
| 400 | `VALIDATION_ERROR` | The JSON body is missing or malformed, has a field of the wrong type or breaks a `validate` rule; the message says which, such as `email must be a valid email; password is required` |
| 400 | `INVALID_INPUT` | The data breaks a domain rule (e.g. a password that is too short), or a path or query parameter is invalid (a malformed `{session_id}`, an `{id}` read with `parseID` that is not a positive integer, a `page` or `page_size` that is not one) |
| 400 | `CANNOT_REVOKE_CURRENT_SESSION` | `DELETE /sessions/{session_id}` with the current session (use logout) |
| 400 | `INVALID_OR_EXPIRED_TOKEN` | An activation, password reset or refresh token is invalid or expired |
| 400 | `INVALID_ROLE` | A role that is not one of `domain.KnownRoles` (see [Roles](#roles)) |
| 400 | `CANNOT_CHANGE_OWN_ACCOUNT` | An admin blocking or deleting their own account, or removing their own admin role |
| 401 | `UNAUTHORIZED` | A protected route without a valid `Authorization: Bearer` header |
| 401 | `INVALID_OR_EXPIRED_TOKEN` | The access token is invalid or expired |
| 401 | `INVALID_CREDENTIALS` | Wrong e-mail or password at login |
| 401 | `WRONG_CURRENT_PASSWORD` | The current password is wrong when changing the password or deleting the account |
| 401 | `MISSING_REFRESH_TOKEN` | A refresh with no refresh token |
| 403 | `ACCOUNT_INACTIVE` | The account is not activated |
| 403 | `ACCOUNT_BLOCKED` | An admin blocked the account (see [Admin routes](#admin-routes)) |
| 403 | `ADMIN_ONLY` | An admin route called by a user who is not an admin |
| 403 | `ORIGIN_NOT_ALLOWED` | The refresh cookie sent from an origin that is not allowed |
| 404 | `NOT_FOUND` | The user (or entity) does not exist |
| 404 | `ROUTE_NOT_FOUND` | No route has this path |
| 405 | `METHOD_NOT_ALLOWED` | The path has routes, but not for this method (the `Allow` header lists them) |
| 409 | `EMAIL_ALREADY_IN_USE` | Sign-up with an e-mail that is already registered |
| 409 | `ACCOUNT_ALREADY_ACTIVE` | Activation of an account that is already active |
| 413 | `BODY_TOO_LARGE` | A JSON body over 1 MB (`maxBodyBytes` in `handlers/request.go`) |
| 429 | `TOO_MANY_REQUESTS` | A client IP past its limit of requests to the public routes (see [Rate limiting](#rate-limiting)) |
| 429 | `TOO_MANY_ATTEMPTS` | An account past its limit of logins, or an address past its limit of activation and reset e-mails |
| 500 | `INTERNAL_SERVER_ERROR` | Unexpected failures, such as the database being down; no internal detail is returned. The auth middleware also answers 500, not 401, when it cannot check the token, so a front-end does not sign the user out because of an outage |

The status comes from the kind of the error (see [Errors](#errors)): an error of your own
usecases, built with `domain.NewError`, needs no new entry anywhere. The repositories
return `domain.ErrUserNotFound`, and `make entity` creates an `Err<Entity>NotFound` for
each entity, both answered with 404.

| Method | Route | Access |
|--------|-------|--------|
| GET    | `/livez`, `/readyz` (outside the base path, see [Probes](#probes-and-the-graceful-shutdown)) | public |
| POST   | `/auth/login` | public |
| POST   | `/auth/refresh` | public |
| POST   | `/auth/forgot-password` | public |
| POST   | `/auth/reset-password` | public |
| POST   | `/users` | public (sign-up) |
| POST   | `/users/activate` | public |
| POST   | `/users/resend-activation` | public |
| POST   | `/auth/logout` | protected |
| GET    | `/users/me` | protected |
| PUT    | `/users/me` | protected |
| PATCH  | `/users/me/password` | protected |
| DELETE | `/users/me` | protected; body `{"current_password": "..."}` (204 No Content) |
| GET    | `/sessions` | protected |
| DELETE | `/sessions/{session_id}` | protected |
| DELETE | `/sessions` | protected (revokes the other sessions) |
| GET    | `/admin/users?page=&page_size=` or `?email=` | admins (see [Admin routes](#admin-routes)) |
| GET    | `/admin/users/{id}` | admins |
| PUT    | `/admin/users/{id}/roles` | admins; body `{"roles": ["admin"]}` |
| POST   | `/admin/users/{id}/block` | admins |
| POST   | `/admin/users/{id}/unblock` | admins |
| DELETE | `/admin/users/{id}` | admins |
| GET    | `/admin/actions?actor_id=&target_id=&page=&page_size=` | admins (see [Audit trail](#audit-trail)) |

### Authorization

Being authenticated is not being authorized. Every protected route acts only on the
authenticated user: its account (`/users/me`), its password and its sessions. Only the
[admin routes](#admin-routes) act on someone else's account, and only for an admin.

- `DELETE /users/me` deletes the user's own account. The current password is asked again,
  so a stolen access token or an unattended session is not enough. Every token of the
  account is revoked in the same transaction, and the refresh token cookie is cleared.
  It publishes `users.deleted`, as the admin deletion does (see
  [Account events](#account-events)).
- The usecases that read any user and check no permission (`GetUserByID`,
  `GetUserByEmail`, `ListUser`) are wired in the engine, but no route exposes them. A
  route of your own that acts on another user's data needs a check of the user's
  [roles](#roles) in its usecase, answering `domain.ErrForbidden` (403), as the admin
  usecases do with `domain.RequireAdmin`.
- The generated `routes_test.go` enforces the rule: a new protected route outside
  `/users/me`, `/sessions`, `/auth/logout` and `/admin/` fails it, and every `/admin/`
  route must answer 403 `ADMIN_ONLY` to a signed-in user who is not an admin, before any
  read. The routes of the app's own data, such as those of `make entity`, go in its
  `resourcePrefixes`: any signed-in user reaches them, and their usecases decide who may
  do what. `make entity` prints the lines to add.
- `handlers.parseID` reads a positive integer `{id}` for your own handlers (400
  `INVALID_INPUT` otherwise).

### Roles

A user has any number of roles, none for a regular user. They are in the `user_roles`
table (`user_id`, `role`), and come with the user: the middleware and the gRPC
authenticator read the user from the database at every request, so the handler or
usecase sees its current roles, and a revoked role stops counting at the next request.

- **The roles are constants** of `internal/domain/role.go`: `domain.RoleAdmin`, and
  yours, listed in `domain.KnownRoles`. The database takes any name, so a new role
  needs no migration; `domain.ParseRole` refuses the ones out of the list.
- **Check them in the usecase**, where the rule holds on HTTP and gRPC alike:

  ```go
  if err := domain.RequireAdmin(actor); err != nil { // 403 ADMIN_ONLY
      return err
  }
  if !actor.HasAnyRole(domain.RoleAdmin, "support") { // a rule of your own
      return domain.NewError(domain.ErrForbidden, "SUPPORT_ONLY", "only the support can do it")
  }
  ```

- **Only `UserRepository.GrantRole` and `RevokeRole` change them.** `Create` and
  `Update` never write the roles, so a field in a request body, or a bug that sets
  `User.Roles`, cannot make anyone an admin.
- **`GET /users/me` lists them** (`"roles": ["admin"]`, or `[]`), so a front-end can
  show an admin menu. What the client shows is not a permission: the server checks.
- **The app's `roles` command grants and revokes them**, such as the first admin. It
  runs on the database of `.env` alone (no server, Redis or RabbitMQ):

  ```bash
  make grant  EMAIL=john@example.com ROLE=admin   # go run ./cmd roles grant john@example.com admin
  make revoke EMAIL=john@example.com ROLE=admin
  make roles  EMAIL=john@example.com              # john@example.com: admin
  ```

  The e-mail is normalized, an unknown role is refused (a role taken out of
  `KnownRoles` can still be revoked), and wrong arguments print the usage and exit
  with 2. An admin also sets them with `PUT /admin/users/{id}/roles`.

### Admin routes

The routes under `/api/v1/admin/users` let an admin manage the users. They are protected
routes, behind the auth middleware; their usecases (`internal/usecase/admin_users.go`)
take the actor, the authenticated user, and call `domain.RequireAdmin` first, so anyone
else gets 403 `ADMIN_ONLY` before anything is read; a gRPC service calling them gets the
same rule.

- **List**: `GET /admin/users?page=2&page_size=20` answers a page (`items`,
  `total_items`, `page`, `page_size`, `total_pages`), 10 users by default and 100 at
  most; `?email=john@example.com` answers the page of that user, with one item or none.
  Each user has `id`, names, `email`, `active`, `blocked_at` (`null` when not blocked),
  `roles`, `created_at` and `updated_at`, never the password.
- **Roles**: `PUT /admin/users/{id}/roles` with `{"roles": ["admin"]}` gives the user
  exactly those roles, `[]` for a regular user, in one transaction: an unknown role is
  refused (400 `INVALID_ROLE`) before any change.
- **Block**: `POST /admin/users/{id}/block` stores when the user was blocked and
  revokes every token of its account (sessions, activation and reset links) in the same
  transaction. Blocking is not deactivating: `active` tells whether the user confirmed
  its e-mail, which a blocked user could do again. A blocked user cannot sign in
  (`ACCOUNT_BLOCKED`, only after the right password), refresh, nor use a session, and
  asking for an activation or reset e-mail answers 200 and sends none.
  `POST /admin/users/{id}/unblock` lets it sign in again.
- **Delete**: `DELETE /admin/users/{id}` deletes the account and its tokens, without a
  password: the admin acts on someone else's account.
- **An admin cannot act against itself**: blocking or deleting its own account, or
  setting its own roles without `admin`, answers 400 `CANNOT_CHANGE_OWN_ACCOUNT`.
- **The app is never left without an admin**, even when two admins demote, block or
  delete each other at the same time. Every change runs in `withinAdminTransaction`,
  which first locks the rows of the actor and of the target (`UserRepository.LockUsers`,
  `SELECT ... FOR UPDATE`, in id order, so two admins never wait for each other), then
  reads the actor again and checks it is still an active admin. The second of two
  concurrent changes waits for the first, sees its actor demoted, blocked or deleted,
  and is refused (`ADMIN_ONLY` or `ACCOUNT_BLOCKED`).
- **Nothing to change, nothing recorded**: setting the roles the user already has, or
  blocking a blocked user, answers 200 with no admin action and no event.

#### Audit trail

Each change of an admin is recorded in the `admin_actions` table, in the transaction of
the change, so a change is never left without its record, nor a record without its
change: `actor_id`, `action` (`roles.set`, `user.block`, `user.unblock`, `user.delete`),
`target_id`, `details` and `created_at`. Setting the roles keeps them in `details`, as
`{"before": ["admin"], "after": []}`. The table has no foreign key, so the record of a
deletion outlives the deleted user.

`GET /admin/actions` answers a page of them, newest first, filtered by
`?actor_id=` (what an admin did) and `?target_id=` (what was done to a user), with
`page` and `page_size` as `/admin/users`; an `actor_id` or `target_id` that is not a
positive integer answers 400 `INVALID_INPUT`. Your own admin usecases record theirs with
`domain.NewAdminAction` and `AdminActionRepository.Create`, with an action type of your
own.

#### Account events

The account changes publish an event with the [outbox](#messaging---with-messaging), in
their transaction:

| Event (routing key) | Published by | Body |
|-------|--------------|------|
| `users.blocked` | `POST /admin/users/{id}/block` | `{"user_id", "actor_id", "blocked_at"}` |
| `users.unblocked` | `POST /admin/users/{id}/unblock` | `{"user_id", "actor_id", "unblocked_at"}` |
| `users.roles_changed` | `PUT /admin/users/{id}/roles` | `{"user_id", "actor_id", "roles", "changed_at"}`, the roles after the change, sorted |
| `users.deleted` | `DELETE /admin/users/{id}` and `DELETE /users/me` | `{"user_id", "actor_id", "deleted_at"}`; `actor_id` is `user_id` when the user deleted its own account |

The events are in `internal/domain/account_events.go` and their contracts in
`messaging.Encode`. Another app subscribes with `shipwave make consumer ForgetUser
--event users.deleted --from <app>`, for example to delete what it keeps about the user (see
[Between apps](#between-apps)). Without `--with-messaging`, the usecases are given
`domain.NoEvents`, which publishes nothing.

#### Exposing the admin usecases on gRPC

The admin usecases take the actor and check the rule themselves, so a gRPC service
calling them needs no rule of its own. The CLI does not create one: create the service
and write the methods you need.

```bash
shipwave make grpc-service admin
```

```proto
// proto/admin/v1/admin.proto
syntax = "proto3";

package admin.v1;

option go_package = "github.com/you/myapp/internal/framework/grpc/adminv1";

service AdminService {
  rpc BlockUser(BlockUserRequest) returns (AdminUser);
  rpc UnblockUser(UnblockUserRequest) returns (AdminUser);
}

message BlockUserRequest { uint64 id = 1; }
message UnblockUserRequest { uint64 id = 1; }

message AdminUser {
  uint64 id = 1;
  string email = 2;
  bool blocked = 3;
  repeated string roles = 4;
}
```

```go
// internal/framework/grpc/servers/admin.go
type AdminServer struct {
	adminv1.UnimplementedAdminServiceServer
	block *usecase.AdminBlockUserUsecase
}

func NewAdminServer(block *usecase.AdminBlockUserUsecase) *AdminServer {
	return &AdminServer{block: block}
}

func (s *AdminServer) BlockUser(ctx context.Context, req *adminv1.BlockUserRequest) (*adminv1.AdminUser, error) {
	actor, err := auth.GetAuthenticatedUser(ctx)
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, "authentication required")
	}
	user, err := s.block.Execute(ctx, actor, uint(req.GetId()))
	if err != nil {
		return nil, statusError(ctx, err) // ADMIN_ONLY answers PermissionDenied
	}
	roles := make([]string, 0, len(user.Roles))
	for _, role := range user.Roles {
		roles = append(roles, string(role))
	}
	return &adminv1.AdminUser{Id: uint64(user.ID), Email: user.Email, Blocked: user.IsBlocked(), Roles: roles}, nil
}
```

Register it as `grpcauth.Required`, so every call carries the access token of a
signed-in user:

```go
adminv1.RegisterAdminServiceServer(app.GRPC.Server, servers.NewAdminServer(app.AdminBlockUserUsecase))
app.GRPC.Auth.Service(adminv1.AdminService_ServiceDesc.ServiceName, grpcauth.Required)
```

### Rate limiting

The public routes take a password, an e-mail or a token: anyone may try to guess one, or
flood a mailbox with activation and reset e-mails. Each client IP therefore has a limit
of requests to them, `RATE_LIMIT_AUTH_PER_IP` (20 a minute by default), shared by all of
them: `POST /auth/login`, `/auth/refresh`, `/auth/forgot-password`, `/auth/reset-password`,
`/users`, `/users/activate` and `/users/resend-activation`. The probes and the
protected routes are not limited.

- **Past the limit**, the client gets `429 TOO_MANY_REQUESTS`, in the format of the other
  errors, with `Retry-After`: the seconds until it may try again.
- **The counts are in Redis**, so every instance of the app shares them: three instances
  do not allow three times the limit. That is why the rate limit requires Redis
  (`REDIS_HOST`), even with `CACHE` empty, and has no in-memory mode. It shares the
  Redis client of the cache, its keys under `<REDIS_PREFIX>:ratelimit:` (see
  [Redis](#redis-the-cache-and-the-rate-limit) for what Redis down or emptied means for each).
- **The algorithm is GCRA** (`pkg/ratelimit`): a client may send the whole limit at once,
  then gets one more request every period/limit (every 3 seconds, at 20 a minute), rather
  than all of them when a fixed window turns, which would allow twice the limit around
  the turn.
- **The client IP** is the one of the [HTTP server](#http-server), so list the proxies in
  front of the app in `HTTP_SERVER_TRUSTED_PROXIES`: otherwise every client has the IP of
  the proxy and they all share one limit. An IPv6 client counts by its `/64`, as one host
  usually gets a whole `/64`.
- **Redis down does not take the routes down.** The request goes on, unlimited, and the
  error is logged. The app also starts without Redis, as with the cache.
- **A circuit breaker stops asking a Redis that fails** (`ratelimit.Breaker`). Unreachable,
  Redis costs each call its dial timeout and its retries: in the load test, ~20 s per
  login (three calls). After `RATE_LIMIT_BREAKER_FAILURES` failures in a row (3), the
  circuit opens: for `RATE_LIMIT_BREAKER_COOLDOWN` (10s) the limits let every request
  through at once, without asking Redis or logging each one. Then one request tries
  Redis: if it answers, the circuit closes; if not, it opens again. The app logs a warning
  when it opens and an info when it closes. The readiness still asks Redis, so it reports
  `rate_limit` `degraded` meanwhile, and the metric counts those requests as `failed`.
- **Off** (`RATE_LIMIT_ENABLED=false`), nothing limits the attempts at a password, and,
  with `DEBUG_MODE=false`, the app logs a warning at startup.

A limit by IP does not stop an attack from many IPs at one account, or at one mailbox.
The usecases therefore count by account too, through `domain.AttemptLimiter`
(`internal/framework/auth/attempt_limiter.go`, on the same Redis):

- **Logins**: each account has `RATE_LIMIT_LOGIN_PER_ACCOUNT` attempts (5 every 15
  minutes), from any IP. Every attempt counts, before the password is checked, so an
  unknown e-mail is limited as a known one and the answer tells nothing about the
  account. A successful login clears the count. A login refused with 503 `SERVER_BUSY`
  (the [password hashes](#authentication---with-auth) all busy) counted too: under a
  burst, a user who keeps retrying can reach the limit and wait for the period, the price
  of the limit saving the CPU of a hash for each attempt past it.
- **E-mails**: each address gets `RATE_LIMIT_EMAILS_PER_ADDRESS` activation and password
  reset e-mails (3 an hour), counted together.
- **Past the limit**, the usecase returns `domain.ErrTooManyAttempts`: `429
  TOO_MANY_ATTEMPTS` with `Retry-After`, or `ResourceExhausted` with a `RetryInfo` over
  gRPC. The login refuses even the right password: someone who knows an e-mail can lock
  its owner out until the period ends, the price of limiting guesses at it.
- **The keys hold a hash of the e-mail** (`<REDIS_PREFIX>:ratelimit:login:<sha256>`),
  not the address. Redis down lets the attempt through, as with the IP limit.
- To limit something else by account, such as a costly report, give your usecase a
  `domain.AttemptLimiter` made with `auth.NewAttemptLimiter(app.RateLimiter, "report",
  limit, app.Logger)` and call `Attempt(ctx, key)` first.

To limit other routes, give them a `middlewares.NewRateLimitMiddleware` of their own, with
its own name, as `initMiddlewares` does for the public routes: each name has its own
counts. The `ratelimit.Limiter` also works outside HTTP, such as in a use case.

### Front-ends (SPA) and the refresh token cookie

shipwave is meant to serve single-page apps (React, Vue...). `REFRESH_TOKEN_TRANSPORT`
says how the refresh token travels:

| Value | Refresh token | For |
|-------|---------------|-----|
| `cookie` (generated `.env`) | Only in an `HttpOnly` cookie, which the JavaScript of the page cannot read | Browsers |
| `body` (when unset) | Only in the JSON body, as `refresh_token` | Mobile apps and other services |
| `both` | In the cookie and in the body; refresh reads the body first, then the cookie | Browsers and other clients on the same API. The token in the body can be read by JavaScript |

The access token never goes in a cookie: the SPA keeps it in memory (not in
`localStorage`) and sends it in `Authorization: Bearer`. With `cookie`, the flow is:

1. `POST /auth/login` returns the access token and sets the refresh token cookie.
2. When the page reloads or the access token expires, the SPA calls `POST /auth/refresh`
   with no body. The browser sends the cookie, and the API returns a new access token and
   a new cookie.
3. `POST /auth/logout` revokes the session and deletes the cookie.

The cookie is `HttpOnly`, lives as long as `REFRESH_TOKEN_TTL` and is sent only to the
auth routes (`/api/v1/auth`). Against CSRF, `SameSite` (`strict` by default) is checked by
the browser, and `/auth/refresh` refuses the cookie of a request whose `Origin` is neither
the API nor one of `HTTP_SERVER_CORS_ORIGINS` (403 `ORIGIN_NOT_ALLOWED`). A refresh with no
token returns 401 `MISSING_REFRESH_TOKEN`; an expired or revoked one also deletes the cookie.

When the SPA is served from another origin (in development, `http://localhost:5173` calling
`http://localhost:4000`), list it in `HTTP_SERVER_CORS_ORIGINS` and call the API with
`fetch(url, { credentials: "include" })`, or `withCredentials: true` in axios: without it
the browser neither sends nor stores the cookie. Origins are listed one by one; `*` is
refused because the cookie needs credentials.

In production, keep `COOKIE_SECURE=true`. With the SPA and the API on subdomains of the same
site (`app.example.com` and `api.example.com`), `strict` works. On different sites, use
`COOKIE_SAMESITE=none`, which requires `COOKIE_SECURE=true`; browsers that block
third-party cookies may still refuse it, so serving both from the same site is safer.

An invalid value in these settings (transport, `SameSite`, an origin, or `none` without
`Secure`) stops the app at startup, instead of breaking the login of the browsers.

The cookie is handled by the package `github.com/tiagocosta/shipwave/pkg/authcookie`.
The app's configuration (`internal/framework/config`) builds it from `.env` as
`cfg.RefreshCookie`, and the engine sets its `Path` to `routes.AuthBasePath` before passing
it to the login, refresh and logout handlers.

## Configuration (`.env`)

The configuration is the app's own code, generated in `internal/framework/config`:
`config.Load(".env")` reads the file into the environment, when there is one (a variable
already set in the environment wins, as in a container; without the file, as in the
image, the configuration comes from the environment alone) and returns a `*config.Config`. Add the settings of
your features there, read with the `env.Reader` of `github.com/tiagocosta/shipwave/pkg/env`,
so they get the same checks.

The engine only enables a service when it is configured: without `DATABASE_TYPE` there
is no database, without `CACHE` (and, with auth, with `RATE_LIMIT_ENABLED=false`) there
is no Redis, without `SMTP_HOST` there is no mailer,
and, in a project created `--with-grpc`, without `GRPC_SERVER_PORT` there is no gRPC
server. A project created `--with-auth`
requires `DATABASE_TYPE`, `SMTP_HOST` when `DEBUG_MODE=false` (in debug mode the
emails go to the log), and `REDIS_HOST` unless `RATE_LIMIT_ENABLED=false`.

Durations use Go's format: a number followed by a unit (`ms`, `s`, `m` or `h`), such as
`500ms`, `30s`, `15m`, `1h30m` or `168h` (there is no unit for days). Booleans are
`true`/`false` (or `1`/`0`, `t`/`f`) and numbers are integers. An empty variable takes the
default, but a value that is set and invalid (a duration without a unit, `yes` for a
boolean, `20.5` or `-1` for a count) is an error: the app stops at startup and lists every
invalid variable, instead of silently using the default. The database settings can have
any character, such as a password with spaces or quotes.

| Variable | Description | Default |
|----------|-------------|---------|
| `APP_NAME` | Go module path of the app | - |
| `DEBUG_MODE` | `true` in development: the auth e-mails go to the log instead of SMTP, and the startup warnings are off | `false` |
| `LOG_LEVEL` | `debug`, `info`, `warn` or `error`: the records below it are dropped. See [Logging](#logging) | `info` |
| `LOG_FORMAT` | `text` (`key=value`, for people) or `json` (for a log collector) | `text` |
| `LOG_REQUESTS` | The record of each request and gRPC call: `all`, `failed` (only those that failed on the server's side, a 5xx or a gRPC `Internal`, `Unavailable`..., and the slow ones) or `none`. The Kubernetes `config.env` uses `failed`. See [Logging](#logging) | `all` |
| `LOG_SLOW_REQUESTS` | With `LOG_REQUESTS=failed`, a request that takes this long or more is logged too | `1s` |
| `APP_SHUTDOWN_TIMEOUT` | On Ctrl+C / SIGTERM, how long the HTTP and gRPC servers wait for the running requests before closing them. Keep it below the time your orchestrator waits before killing the process (`docker stop`: 10s, Kubernetes: 30s by default) | `10s` |
| `APP_SHUTDOWN_DELAY` | On SIGTERM, how long the app keeps serving with `/readyz` answering 503, before the servers stop: the time the load balancer takes to stop sending requests. See [Probes](#probes-and-the-graceful-shutdown) | `0s` |
| `HTTP_SERVER_PORT` | HTTP port | `4000` |
| `HTTP_SERVER_IDLE_TIMEOUT`, `_READ_TIMEOUT`, `_WRITE_TIMEOUT` | HTTP server timeouts | `30s`, `30s`, `10m` |
| `HTTP_SERVER_READ_HEADER_TIMEOUT` | Time to read the request headers alone, so a client that sends them slowly (slowloris) does not hold the connection for the whole read timeout; `0` uses `HTTP_SERVER_READ_TIMEOUT` | `5s` |
| `HTTP_SERVER_CORS_ORIGINS` | Comma-separated origins (`scheme://host[:port]`) of front-ends served from another origin; they may call the API with credentials (CORS). Empty: no CORS headers | empty |
| `HTTP_SERVER_TRUSTED_PROXIES` | Comma-separated IPs/CIDRs of the reverse proxies. Only their `X-Forwarded-For`/`X-Real-IP` headers are used to get the [client IP](#http-server). Empty: no proxy is trusted | empty |
| `HTTP_SERVER_TLS_ENABLED` | Serve [HTTPS](#https). `true` requires `HTTP_SERVER_TLS_CERT_FILE` and `HTTP_SERVER_TLS_KEY_FILE`. Off: plain HTTP, for a proxy that terminates HTTPS | `false` |
| `HTTP_SERVER_TLS_CERT_FILE`, `_KEY_FILE` | PEM files of the certificate (followed by its chain) and of its key. Set only with TLS on | empty |
| `DATABASE_TYPE` | `postgres`, `mysql` or `mariadb` | - |
| `DATABASE_HOST`, `_PORT`, `_USER`, `_PASS`, `_NAME`, `_SSL_MODE` | Database connection | - |
| `DATABASE_MAX_OPEN_CONNS` | Most connections open at once, per instance (see [The database pool](#the-database-pool)); `0` means no limit | `25` |
| `DATABASE_MAX_IDLE_CONNS` | Most idle connections kept open, no more than `DATABASE_MAX_OPEN_CONNS` | `25` |
| `DATABASE_CONN_MAX_LIFETIME` | Age at which a connection is closed and replaced | `30m` |
| `DATABASE_CONN_MAX_IDLE_TIME` | How long a connection may stay idle before it is closed | `1m` |
| `QUERY_TYPE` | `standard` (database/sql), `gorm`, or empty for both | - |
| `CACHE` | `redis` to enable the cache; any other value is an error | - |
| `CACHE_LOADER_TIMEOUT` | Maximum time a `cache.Remember` loader can run; `0` disables the limit | `30s` |
| `REDIS_HOST` | `host:port` | - |
| `REDIS_USERNAME`, `REDIS_PASSWORD`, `REDIS_PREFIX`, `REDIS_TLS` | Redis connection | `REDIS_TLS=true` |
| `REDIS_*_TIMEOUT`, `REDIS_POOL_SIZE`, `REDIS_*_IDLE_*`, `REDIS_*_RETRY*` | Pool fine-tuning | see `internal/framework/config/config.go` |
| `ACCESS_TOKEN_TTL` | Access token lifetime | `15m` |
| `REFRESH_TOKEN_TTL` | Refresh token lifetime, also the cookie lifetime | `168h` (7 days) |
| `REFRESH_TOKEN_TRANSPORT` | `cookie`, `body` or `both` (see [Front-ends](#front-ends-spa-and-the-refresh-token-cookie)) | `body` |
| `COOKIE_NAME`, `COOKIE_DOMAIN` | Refresh token cookie name, and domain (empty: only the API host) | `refresh_token`, empty |
| `COOKIE_PERSIST` | `true`: the cookie survives closing the browser | `true` |
| `COOKIE_SECURE` | `true`: HTTPS only | `true` |
| `COOKIE_SAMESITE` | `strict`, `lax` or `none` (`none` requires `COOKIE_SECURE=true`) | `strict` |
| `ACTIVATION_TOKEN_TTL`, `FORGOT_PASSWORD_TOKEN_TTL` | Lifetime of the tokens sent by e-mail | `15m` |
| `TOKEN_CLEANUP_INTERVAL` | How often the cleanup deletes the old tokens | `1h` |
| `TOKEN_CLEANUP_RETENTION` | How long the expired and the revoked tokens are kept | `168h` |
| `TOKEN_CLEANUP_TIMEOUT` | Timeout of each batch of the cleanup | `30s` |
| `TOKEN_CLEANUP_BATCH_SIZE` | The most tokens a batch of the cleanup deletes | `1000` |
| `PASSWORD_HASH_CONCURRENCY` | Most password hashes (bcrypt) at once, per instance; `0` means half of `GOMAXPROCS`, at least 1 (see [Authentication](#authentication---with-auth)) | `0` |
| `PASSWORD_HASH_WAIT` | How long a login or sign-up waits for a turn of the hasher before 503 `SERVER_BUSY` | `1s` |
| `RATE_LIMIT_ENABLED` | The [rate limit](#rate-limiting) of the public routes; `true` requires `REDIS_HOST`. Only in projects created `--with-auth` | `true` |
| `RATE_LIMIT_AUTH_PER_IP` | Requests of each client IP to the public routes, as `<requests>/<period>`, such as `20/1m` or `100/1h` | `20/1m` |
| `RATE_LIMIT_LOGIN_PER_ACCOUNT` | Login attempts at each account, from any IP; a successful login clears the count | `5/15m` |
| `RATE_LIMIT_EMAILS_PER_ADDRESS` | Activation and password reset e-mails asked for each address | `3/1h` |
| `RATE_LIMIT_BREAKER_FAILURES` | Failures of Redis in a row that open the circuit of the limiter: the requests stop asking Redis | `3` |
| `RATE_LIMIT_BREAKER_COOLDOWN` | How long the circuit stays open, the requests going on without the limit at once, before one tries Redis again | `10s` |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD` | SMTP server. TLS through STARTTLS when the server offers it. An empty `SMTP_USERNAME` sends without authenticating, as to a relay that trusts the network; with a username, the server must offer AUTH | `SMTP_PORT=1025` |
| `SMTP_TIMEOUT` | How long an e-mail may take, from the connection to the answer of the server; past it the connection is closed, so the e-mail is not sent later | `10s` |
| `SMTP_QUEUE_SIZE` | Auth: e-mails waiting to be sent in the background; more are dropped and logged | `100` |
| `SMTP_FROM_EMAIL`, `SMTP_FROM_NAME` | Sender | - |
| `SMTP_FRONTEND_URL` | Front-end URL used in the activation and password reset links | - |
| `HTTP_CLIENT_SERVICES` | Comma-separated names of the [HTTP services the app calls](#http-clients); each one is configured by its own `HTTP_CLIENT_<NAME>_*` variables | empty |
| `HTTP_CLIENT_<NAME>_BASE_URL` | `http://` or `https://` URL the paths of the requests are added to, such as `https://billing.example.com/v1` (required) | - |
| `HTTP_CLIENT_<NAME>_TIMEOUT` | How long a request may take, reading the answer included; `0` sets none | `10s` |
| `HTTP_CLIENT_<NAME>_TOKEN`, `_AUTH_HEADER` | Credential of the service, sent only to its host: as `Authorization: Bearer <token>`, or in `_AUTH_HEADER` (such as `X-API-Key`) as it is. On Kubernetes, the token goes in `secrets.env` | empty |
| `HTTP_CLIENT_<NAME>_TLS_CA_FILE` | CA of the service's certificate (empty: the system's CAs); `https://` only | empty |
| `HTTP_CLIENT_<NAME>_TLS_CERT_FILE`, `_TLS_KEY_FILE` | Client certificate, for services that require mutual TLS | empty |
| `HTTP_CLIENT_<NAME>_MAX_RESPONSE_MB` | Largest answer read (MB) | `4` |
| `HTTP_CLIENT_<NAME>_RETRY_MAX` | Retries of the requests safe to repeat (GET, HEAD, OPTIONS, PUT, DELETE, or with an `Idempotency-Key`) that got no answer, a 429, 502, 503 or 504, within the timeout; `0` turns them off (at most `10`) | `2` |
| `HTTP_CLIENT_<NAME>_BREAKER_FAILURES`, `_BREAKER_COOLDOWN` | Failures in a row (the network, a timeout or a 5xx) that open the circuit, and how long it stays open; `0` failures turns the breaker off | `5`, `30s` |
| `GRPC_SERVER_PORT` | Port of the [gRPC server](#grpc-server), on every interface. Empty: no gRPC server. This and the other `GRPC_*` variables exist only in projects created `--with-grpc` | empty |
| `GRPC_SERVER_TLS_ENABLED` | TLS for gRPC; `true` requires `GRPC_SERVER_TLS_CERT_FILE` and `GRPC_SERVER_TLS_KEY_FILE` | `true` |
| `GRPC_SERVER_TLS_CA_FILE` | CA that signs the client certificates: turns on mutual TLS | empty |
| `GRPC_SERVER_MAX_RECV_MSG_SIZE_MB`, `_MAX_SEND_MSG_SIZE_MB` | Largest message received and sent (MB) | `4`, `4` |
| `GRPC_SERVER_MAX_CONCURRENT_STREAMS` | Concurrent calls per connection | `250` |
| `GRPC_SERVER_KEEPALIVE_*` | Connection lifetime and pings; `_MIN_TIME` is the shortest ping interval accepted from clients | see the generated `.env` |
| `GRPC_SERVER_REFLECTION_ENABLED` | Server reflection, for tools such as `grpcurl` | `false` |
| `GRPC_CLIENT_SERVICES` | Comma-separated names of the [gRPC services the app calls](#grpc-clients); each one is configured by its own `GRPC_CLIENT_<NAME>_*` variables | empty |
| `GRPC_CLIENT_<NAME>_TARGET` | gRPC target of the service, such as `dns:///billing-service:50051` (required) | - |
| `GRPC_CLIENT_<NAME>_TLS_ENABLED`, `_TLS_CA_FILE` | TLS, and the CA of the server certificate (empty: the system's CAs) | `true`, empty |
| `GRPC_CLIENT_<NAME>_TLS_CERT_FILE`, `_TLS_KEY_FILE` | Client certificate, for servers that require mutual TLS | empty |
| `GRPC_CLIENT_<NAME>_TIMEOUT` | Deadline of the unary calls made without one; `0` disables it | `10s` |
| `GRPC_CLIENT_<NAME>_MAX_RECV_MSG_SIZE_MB` | Largest message received (MB) | `4` |
| `GRPC_CLIENT_<NAME>_KEEPALIVE_TIME`, `_KEEPALIVE_TIMEOUT` | Keepalive pings (empty: off; at least `10s`) | empty, `20s` |
| `GRPC_CLIENT_<NAME>_LOAD_BALANCING` | `round_robin` or `pick_first` | `round_robin` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `http://host:4317` (or `https://`) of the OTLP gRPC collector the spans go to. Empty: tracing off. This and the other `OTEL_*` variables exist only in projects created `--with-tracing` or `--with-metrics`: the tracing ones and the metrics ones with their flag. See [Tracing](#tracing---with-tracing) | `http://localhost:4317` |
| `OTEL_SERVICE_NAME` | The name of the app in the traces and the metrics; their `service.version` is the version of the build (see [Deploy](#deploy)) | the last part of `APP_NAME` |
| `OTEL_TRACES_SAMPLER` | `always_on`, `always_off`, `traceidratio`, `parentbased_always_on`, `parentbased_always_off` or `parentbased_traceidratio` | `parentbased_always_on` |
| `OTEL_TRACES_SAMPLER_ARG` | The ratio of the `traceidratio` samplers, from `0` to `1` | `1` |
| `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` | The full `http://` (or `https://`) URL of the OTLP/HTTP endpoint the metrics are pushed to, path included, such as Prometheus's `/api/v1/otlp/v1/metrics`. Empty: metrics off. See [Metrics](#metrics---with-metrics) | `http://localhost:9090/api/v1/otlp/v1/metrics` |
| `OTEL_METRIC_EXPORT_INTERVAL` | How often the metrics are pushed, in milliseconds | `60000` (the generated `.env`: `15000`) |
| `RABBITMQ_URL` | `amqp://user:password@host:5672/vhost` of the broker. Empty: no broker, and the events wait in the outbox. This and the other `RABBITMQ_*` variables exist only in projects created `--with-messaging` | empty |
| `RABBITMQ_RELAY_INTERVAL` | How often the relay looks for events to publish | `1s` |
| `RABBITMQ_RELAY_BATCH_SIZE` | The most events the relay publishes in one transaction | `100` |
| `RABBITMQ_OUTBOX_RETENTION` | How long the published events stay in the outbox before being deleted | `168h` |
| `RABBITMQ_CONSUMER_PREFETCH` | The most messages of each queue the consumers process at a time | `10` |
| `RABBITMQ_CONSUMER_TIMEOUT` | Time limit of each message: its handler's context ends then, and the message is retried | `30s` |
| `RABBITMQ_INBOX_RETENTION` | How long the inbox remembers a processed message, so its redeliveries are ignored. Keep it longer than a message may take to come back, after its retries | `168h` |
| `RABBITMQ_QUEUE_TYPE` | The type of the queues of the consumers: `classic`, or `quorum`, replicated over the nodes of a cluster (see [Exchanges and queues](#messaging---with-messaging)) | `classic` |

> Do not commit `.env`: it holds credentials.

### The database pool

Each instance of the app keeps a pool of connections to the database
(`database.OpenDB`, with the `DATABASE_MAX_*` and `DATABASE_CONN_*` settings). Without
a limit, `database/sql` opens one connection for each concurrent query. A few instances
under load then pass the `max_connections` of the database (100 by default on PostgreSQL,
151 on MySQL), and the database refuses every client, the other services included.

- **Size it from the database down.** Instances × `DATABASE_MAX_OPEN_CONNS` must stay below
  `max_connections`, with room left for the instance a rollout adds (`maxSurge` in
  `deploy/k8s`), the migrations, an admin session and the other apps. Four instances at the
  default 25 take the 100 of a default PostgreSQL. Lower the limit, raise `max_connections`,
  or put PgBouncer or RDS Proxy in front of the database. Past it, the database refuses the
  new connections: the app answers those requests with 503 `SERVICE_UNAVAILABLE` (see
  [Errors](#errors)), and in a load test 5 instances of 25 on a PostgreSQL of 100 had 1-2% of
  their requests refused.
- **What takes a connection:** each concurrent request that queries, each message the
  consumers are processing (`RABBITMQ_CONSUMER_PREFETCH` per queue, each one in a
  transaction), and the outbox relay and the token cleanup while they run.
- **A full pool slows down, it does not fail.** A query past the limit waits for a free
  connection until its context ends: the latency goes up, the database stays up.
  With `--with-metrics`, the waits are measured (`db.client.connection.waits`), with the
  connections in use: see [Metrics](#metrics---with-metrics).
- **Idle and lifetime.** The idle connections are kept ready (as many as the open ones by
  default, so a burst does not open new ones) and closed after
  `DATABASE_CONN_MAX_IDLE_TIME`, a minute by default, so after a peak they do not keep the
  database full for the migrations of the next deploy. Every connection is replaced after
  `DATABASE_CONN_MAX_LIFETIME`, so the app moves to a new server after a failover.
- `config.Load` refuses a negative value and an idle limit above the open one. `0` keeps
  the default of `database/sql`: no limit of open connections, 2 idle ones, connections
  that never expire.

### Probes and the graceful shutdown

Every project answers two probes, outside the API version and the rate limit, for a load
balancer or Kubernetes:

| Route | It tells | It checks | Status |
|-------|----------|-----------|--------|
| `/livez` | The process is up; if not, restart it | Nothing | Always 200 |
| `/readyz` | The app takes traffic; if not, send the requests elsewhere | The services of the app | 200 or 503 |

```json
{"data": {"status": "ready", "checks": {"database": "up", "cache": "up", "rate_limit": "up", "messaging": "up"}}}
```

- **Only the database is required.** When it does not answer, `/readyz` answers 503
  with `"status": "not_ready"` and `"database": "down"`: the load balancer sends the
  requests to other instances until it is back. The other services leave the app ready,
  `degraded`: the cache and the rate limit fail open (see
  [Redis](#redis-the-cache-and-the-rate-limit)), and the events wait in the outbox while
  RabbitMQ is down. A service the app is not configured with is `disabled`.
- **The liveness checks nothing.** A database outage that made `/livez` fail would get
  every instance restarted, which does not bring the database back.
- **The services are checked at once**, each for 500ms, so the answer comes within the
  1 second a Kubernetes probe waits by default. The checks are in the engine
  (`healthChecks`): add one for a service of your own, with a `Ping(ctx) error` method.
- **The shutdown drains first.** Without it, the load balancer still sends requests for a
  few seconds after SIGTERM, to a server that no longer takes them. On SIGTERM, the app
  answers 503 on `/readyz` (`"status": "draining"`) and `NOT_SERVING` on the gRPC health
  service, keeps serving for `APP_SHUTDOWN_DELAY`, and then stops as before, waiting for
  the running requests up to `APP_SHUTDOWN_TIMEOUT`.

`APP_SHUTDOWN_DELAY` is `0s` by default, fine with docker compose. On Kubernetes, give
it about the time of two readiness probes (5s with `periodSeconds: 2`), and a
`terminationGracePeriodSeconds` above the delay plus the timeout:

```yaml
terminationGracePeriodSeconds: 20   # APP_SHUTDOWN_DELAY=5s + APP_SHUTDOWN_TIMEOUT=10s, and some room
containers:
  - name: app
    livenessProbe:
      httpGet: { path: /livez, port: 4000 }
    readinessProbe:
      httpGet: { path: /readyz, port: 4000 }
      periodSeconds: 2
```

### Logging

The app logs with [`log/slog`](https://pkg.go.dev/log/slog), on the standard output. The
engine builds `app.Logger` from `LOG_LEVEL` and `LOG_FORMAT` (`logx.New`), and
`cmd/main.go` makes it slog's default with `slog.SetDefault(app.Logger)`, so the whole app
logs to the same place in the same format:

```
time=2026-12-23T10:00:00.000-03:00 level=INFO msg="http server listening" addr=:4000 tls=false
time=2026-12-23T10:00:01.250-03:00 level=INFO msg="http request" method=GET path=/api/v1/users/me status=200 duration_ms=4.217 ip=203.0.113.7 request_id=9f2c4b1e0d8a4c3b8e7f6a5d4c3b2a19 user_id=42 session_id=6f1c2a4e-1b7d-4c8e-9f0a-2b3c4d5e6f70
```

With `LOG_FORMAT=json`, each record is a JSON object, ready for a log collector:

```json
{"time":"2026-12-23T10:00:01.250-03:00","level":"INFO","msg":"http request","method":"GET","path":"/api/v1/users/me","status":200,"duration_ms":4.217,"ip":"203.0.113.7","request_id":"9f2c4b1e0d8a4c3b8e7f6a5d4c3b2a19","user_id":42,"session_id":"6f1c2a4e-1b7d-4c8e-9f0a-2b3c4d5e6f70"}
```

**The ids of the request or the message.** Each record of a request carries its
`request_id`, and, once the auth middleware knows who calls, `user_id` and `session_id`:
the request log, a panic, and the logs of the use cases called with the request's `ctx`.
Search the logs by `request_id` to see all a request did. A gRPC call is the same
(`"grpc request"` is its request log). So is a message: the records of its consumer, and
of the use cases its handler calls, carry `request_id`, `queue`, `message_id` and `type`.

**One id across the apps.** The request id goes on with what the request starts, so the
logs of every app it reaches are found by the same `request_id`:

```
browser ──X-Request-ID──▶ HTTP ──x-request-id──▶ gRPC service (another app)
                           │
                           └─ outbox.request_id ──▶ relay ──x-request-id──▶ consumer (any app)
                                                                              │
                                                     its handler's events keep it
```

- **gRPC calls.** The clients of `dialGrpc` (`grpcx.NewClient`) send the id of the call's
  `ctx` in the `x-request-id` metadata; the gRPC server takes it, as the HTTP one takes
  the header, and sends it back in the response header.
- **Messages.** The outbox stores the id of the `ctx` that publishes the events (its
  `request_id` column), and the relay sends it in the `x-request-id` header of the
  message, which the retries and the dead letter copies keep. The consumer takes it, so
  the events its handler publishes carry it on. A message without one (from an app that
  does not send it, or published outside a request, as by a background job) gets a new
  one. With `--with-tracing`, the trace goes the same way (see
  [Tracing](#tracing---with-tracing)).

- **The request id** comes from the `X-Request-ID` header, when it is 1 to 128 letters,
  digits, `-`, `_`, `.` or `:` (a UUID, or the id a proxy such as nginx or a load balancer
  sets), or is made anew; anything else is replaced, so a client cannot fill the logs with
  what it sends. The response has it in `X-Request-ID`, which the browser pages may read
  (CORS), so a front-end can show it to the user who reports a problem. Read it with
  `requestid.From(ctx)` (`github.com/tiagocosta/shipwave/pkg/requestid`).
- **It works through the scope of the context.** The request id middleware opens one
  (`logx.NewScope`), and the auth middleware adds the user to it (`logx.Add`): `Add`
  changes the scope in place, so even the request log, written by a middleware outside
  the auth, has the user. The gRPC interceptors and authenticator do the same, and the
  consumers open one for each message. Add the ids of your
  own work the same way, such as in a background job:

```go
ctx = logx.NewScope(ctx, slog.String("job", "invoice-run"), slog.Int64("batch_id", id))
logx.Add(ctx, slog.Int64("customer_id", customer.ID)) // later records carry it too
```

- **Logs carry ids, never personal data.** No e-mail, name, password, token, request or
  message body: a log is copied to collectors, backups and screens that do not protect
  them as the database does. Log the `user_id` and look the user up when needed. The
  console mailer is the one exception, on purpose: in development (`DEBUG_MODE=true`) it
  logs the address and the token of each e-mail so you can follow the link.

- **A record is a fixed message plus attributes.** The message names the event (`"http
  request"`, `"consumer message failed"`, `"outbox relay failed"`) and the values go in
  the attributes (`status`, `queue`, `message_id`, `error`), so a collector can filter
  and count them. Write yours the same way:
  `slog.InfoContext(ctx, "order paid", slog.Int64("order_id", id))`.
- **The framework code gets the logger**, `app.Logger`: the servers, the middlewares, the
  rate limit, the relay, the consumers, the token cleanup and the console mailer. The
  usecases use slog's functions (`slog.ErrorContext`...), which go to the default logger.
  Pass the `ctx` of the request or the message, as the framework code does.
- **Levels.** `info` for what the app does (each request, a connection opened, a message
  ignored as a redelivery), `warn` for what may need someone (a retried message, the
  rate limit off, plain HTTP without a proxy), `error` for a failure (a panic, a dead
  lettered message, Redis down under the rate limit). `debug` for the detail, such as
  each event the relay publishes (`event_id`, `topic`).
- **The request log**: one record per request, and one per gRPC call, at info level.
  `LOG_REQUESTS` says which: `all` (the default), `failed` or `none`. Under load, `all`
  writes a line per request, thousands a second, and the kubelet rotates the log of a
  pod in seconds. With `failed`, as in the Kubernetes `config.env`, only the requests
  that failed on the server's side (a status of 500 or more; a gRPC `Unknown`,
  `Internal`, `Unavailable`, `DataLoss`, `DeadlineExceeded` or `Unimplemented`) are
  logged, plus those that took `LOG_SLOW_REQUESTS` (1s) or more. A 4xx is the client's
  doing: the metrics count it (`--with-metrics`). The cause of a 500 and of a 503 has its
  own record, whatever the mode.
- **GORM logs only the slow queries**: a query slower than `slowQueryThreshold` (200ms,
  in `internal/framework/database/db.go`) is a `"slow query"` record at warn level, with
  the SQL and its placeholders (`$1`, `?`), never the values, its `duration_ms`, its
  `rows` and the ids of its context (`gormlog.New`). A failed query is not logged by
  GORM: its error goes to the caller, which answers it (a duplicate e-mail is a 409) or
  logs it, as the cause of a 500 below. GORM's own logger would write the SQL with its
  values, such as an e-mail, for every failed query.
- **The cause of a 500 is logged.** The client gets no detail of an unexpected error;
  `RespondError` (and the auth middleware, when it cannot check the token) logs it,
  `"http request failed"` at error level, with the method, the path, the `error` and the
  ids of the request. So a 500 has two records: this one, with the cause, and the request
  log. The 4xx are only in the request log.
- **An invalid `LOG_LEVEL` or `LOG_FORMAT` stops the app at startup**, as any invalid
  setting.
- **The commands** (`go run ./cmd roles ...`) log only their errors, on the standard
  error: their output is their own.
- **In the tests**, `logtest.New()` (`github.com/tiagocosta/shipwave/pkg/logtest`) gives a
  `*slog.Logger` and a recorder of what it logs, safe to use from other goroutines:

```go
log, logs := logtest.New()
worker := auth.NewTokenCleanupWorker(tokenRepo, time.Hour, 7*24*time.Hour, time.Second, 1000, log)

worker.runOnce(ctx)

record, ok := logs.Find("token cleanup removed expired tokens")
suite.Require().True(ok)
suite.Equal(int64(3), record.Attrs["deleted"])
```

`Records()`, `Messages()` and `Count(msg)` give the rest; the attributes of a group are
`"group.key"`, and those of the log scope of the context are there too.

### HTTP server

The HTTP server is the app's code, in `internal/framework/server/http.go`. The engine
creates it with the router built by `routes.NewRouter`; any `net/http` handler works
(`http.ServeMux`, chi, gin...):

```go
httpServer, err := server.NewHTTP(app.Config.HTTP, app.Config.DebugMode,
	routes.NewRouter(app.Handlers, app.Middlewares), app.Logger)
```

`cmd/main.go` runs it with `app.HTTP.Serve()` and stops it with `app.Shutdown(ctx)`. The
router is served inside the middlewares of `server.Middlewares`, configured from `.env`:

```
client IP → request id → request log → panic recovery → CORS → app's router
```

(`--with-tracing` adds the span of the request after the request id: see
[Tracing](#tracing---with-tracing). `--with-metrics` measures the request there too,
before the span: see [Metrics](#metrics---with-metrics).)

- **Client IP.** Behind the proxies of `HTTP_SERVER_TRUSTED_PROXIES`, the client IP is
  read from `X-Forwarded-For` (from the right: the first IP that is not a trusted proxy)
  or `X-Real-IP`; otherwise it is the peer that opened the connection. It is written to
  `r.RemoteAddr`, so every router reads the same IP: use `httpx.ClientIP(r)`
  (`github.com/tiagocosta/shipwave/pkg/httpx`). The two headers are then removed, so nothing
  down the chain (even a router that trusts every proxy, as gin does by default) can be
  fooled by a client that sends its own.
- **Request id.** Each request gets an id (`X-Request-ID`, sent back in the response),
  which every record of the request carries: see [Logging](#logging).
- **Request log.** One info record per request, `"http request"`: method, path (without
  the query string, which may carry tokens), status, duration (`duration_ms`) and client
  IP. It is outside the recovery, so it logs the 500 of a panic. `LOG_REQUESTS=failed`
  keeps only the failed and slow requests, `none` drops it.
- **Panics are recovered.** A panic in a handler becomes a 500 without a body, logged with
  its stack (`"http panic"`, at error level).
- **CORS.** The preflights of `HTTP_SERVER_CORS_ORIGINS` are answered before the router,
  so they work for any route. The pages may send `X-Request-ID`, and read the
  `X-Request-ID` and `Retry-After` of the responses.

The middlewares come from `github.com/tiagocosta/shipwave/pkg/httpmw`; change the chain in
`server.Middlewares` if the app needs another one. For end-to-end tests,
`app.HTTP.Server.Handler` is the router inside the middlewares, to be called with
`net/http/httptest`.

### HTTPS

The login sends the password itself, and the API sends back tokens and the refresh
cookie. Only TLS protects them on the network. The handlers get the password in clear
text, compare it with its bcrypt hash and discard it. Hashing the password in the browser
would not help: whoever captures the hash logs in with it. In production the traffic
must reach the app over HTTPS, in one of two ways.

**A proxy terminates HTTPS (recommended).** nginx, Caddy, Traefik, a cloud load balancer
or a Kubernetes ingress holds the certificate and renews it (Let's Encrypt). It also
redirects `http://` to `https://` and sets HSTS (`Strict-Transport-Security`). The app
serves plain HTTP behind it, with `HTTP_SERVER_TLS_ENABLED=false`. List the proxy in
`HTTP_SERVER_TRUSTED_PROXIES`, so the app gets the real [client IP](#http-server). The hop
from the proxy to the app is not encrypted: keep it on the same host or a private
network, or turn TLS on in the app too and have the proxy connect with HTTPS.

**The app serves HTTPS.** Set `HTTP_SERVER_TLS_ENABLED=true`, with
`HTTP_SERVER_TLS_CERT_FILE` (the certificate followed by its chain) and
`HTTP_SERVER_TLS_KEY_FILE`, both PEM. The server accepts TLS 1.2 or later and keeps
HTTP/2. A plain `http://` request to its port gets a 400 and never reaches a handler.
The certificate is read at startup: restart the app after renewing it. The app listens
on one port, so a redirect from `http://` on port 80 needs something in front of it.
Set HSTS with a middleware in `server.Middlewares` if no proxy does it.

**The startup warning.** With `DEBUG_MODE=false`, TLS off and no
`HTTP_SERVER_TRUSTED_PROXIES`, nothing the app knows of encrypts the traffic.
`server.NewHTTP` then logs a warning that names both settings. The app still starts,
because a proxy may be in front without being listed. Even then, list it: without
that, the client IP is the proxy's. In development (`DEBUG_MODE=true`, `http://localhost`)
there is no warning.

Related settings:

- `COOKIE_SECURE=true` (the default): the browser sends the refresh cookie only over
  HTTPS. Turn it off only in development over `http://localhost`.
- The gRPC server has TLS of its own, on by default (see [gRPC server](#grpc-server)).

### Writing handlers

The generated handlers and middlewares are plain `net/http`: a handler is
`func(w http.ResponseWriter, r *http.Request)`, a middleware is
`func(http.Handler) http.Handler`, for every router. Only `internal/framework/http/routes`
knows the router chosen with `--router`: `routes.go` registers the routes, and `router.go`
holds what the router needs to answer like the others, such as the 404/405 in the API's
JSON format.

```go
type createCarRequest struct {
	Plate string `json:"plate" validate:"required,len=7"`
	Year  int    `json:"year" validate:"min=1950"`
}

// CarHandler serves /cars; CarUsecases are the usecases it calls.
type CarHandler struct {
	uc CarUsecases
}

func (h *CarHandler) Create(w http.ResponseWriter, r *http.Request) {
	user, err := auth.GetAuthenticatedUser(r.Context()) // behind the auth middleware
	if err != nil {
		RespondError(w, r, err)
		return
	}

	var req createCarRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	id, err := h.uc.Create.Execute(r.Context(), user.ID, req.Plate, req.Year)
	if err != nil {
		RespondError(w, r, err)
		return
	}
	RespondCreated(w, createCarResponse{ID: id})
}
```

The routes of that handler in `routes.go`, with each router:

```go
// std: http.ServeMux, with the groups of router.go
cars := v1.Group("/cars", middlewares.AuthMiddleware.Middleware)
cars.POST("", handlers.Car.Create)
cars.GET("/{id}", handlers.Car.Get) // id, err := parseID(r, "id")

// chi: inside r.Route(APIBasePath, func(v1 chi.Router) { ... })
v1.Route("/cars", func(cars chi.Router) {
	cars.Use(middlewares.AuthMiddleware.Middleware)
	cars.Post("/", handlers.Car.Create)
	cars.Get("/{id}", handlers.Car.Get)
})

// gin: std and stdMiddleware adapt the net/http handlers and middlewares
cars := v1.Group("/cars", stdMiddleware(middlewares.AuthMiddleware.Middleware))
cars.POST("", std(handlers.Car.Create))
cars.GET("/:id", std(handlers.Car.Get))
```

| | `std` | `chi` | `gin` |
|---|---|---|---|
| Path parameter | `{id}` | `{id}` | `:id` |
| Read in the handler with | `r.PathValue("id")` | `r.PathValue("id")` | `r.PathValue("id")` (`std` copies it) |
| `GET` route answers `HEAD` | yes | yes (`middleware.GetHead`) | no: 405 |
| `/cars/` when the route is `/cars` | 404 | 404 | 404 (no redirect) |
| Unclean path (`/a/../cars`) | 307 to the clean path | 404 | 404 |
| No route / other method | JSON 404 / 405 with `Allow` | JSON 404 / 405 with `Allow` | JSON 404 / 405 with `Allow` |

`routes_test.go` lists the routes of each router the same way, so it checks the same API
surface and authorization rule with any of them. With chi, a subrouter of `r.Route` or
`r.Mount` keeps the JSON 404/405, because `newRouter` sets them before any route. With
gin, `stdMiddleware` runs the next handlers inside the middleware, with the request it
passes on; a middleware that replaces the `ResponseWriter` (to wrap the response) has to
be written for gin. gin runs in release mode unless `GIN_MODE` is set: shipwave already logs
the requests.

In a chi `v1.Route("/cars", ...)`, `cars.Post("/", ...)` answers both `/cars` and
`/cars/`; register the route on `v1` (`v1.Post("/cars", ...)`) to keep only `/cars`.

- **`decodeJSON`** (`handlers/request.go`) reads the body up to 1 MB and checks the
  `validate` tags ([validator](https://github.com/go-playground/validator)). Its error is
  written for the client, with the field names of the JSON: `request body is required`,
  `invalid JSON body: year must be a number`, `plate must have exactly 7 characters`.
  `ruleMessage` describes the common rules (`required`, `email`, `min`, `max`, `len`,
  `oneof`, `uuid`, `url`); add the ones your requests use.
- **Responses:** `RespondSuccess`, `RespondCreated`, `RespondMessage`, `RespondNoContent`,
  `RespondError(w, r, err)` (status, code and message from the error, see
  [Errors](#errors); the cause of a 500 is logged with the ids of `r`) and
  `RespondValidationError`.
- **The authenticated user** is in the request context, read with the `auth` package
  (`internal/framework/auth`), the same for HTTP and gRPC:
  `auth.GetAuthenticatedUser(r.Context())`, `GetAuthenticatedToken`,
  `GetAuthenticatedSessionID`; without authentication they return
  `domain.ErrUnauthorized` (401). In tests, build that context with
  `auth.WithAuthentication(ctx, user, rawToken, &sessionID)`. Only the `auth` package can
  write it, so no other code can fake an authenticated user.
- **Path parameters** are read with `r.PathValue("id")` with every router (see the
  table above for their syntax); `parseID(r, "id")` reads a positive integer id.
- **Listings** read `?page=&page_size=` with `pageQuery(r)` (400 for one that is not a
  positive integer) and answer `toPageResponse(result, toCarResponse)`: `items` (`[]`,
  never `null`), `total_items`, `page`, `page_size` and `total_pages`
  (`handlers/pagination.go`).
- **Tests** call a handler directly, with no router: `httptest.NewRequest`, then
  `req.SetPathValue("id", "42")` and `req.WithContext(auth.WithAuthentication(...))`.

### HTTP clients

Every project can call the HTTP APIs of other services: a payment provider, a CRM,
another app. List them in `HTTP_CLIENT_SERVICES` and configure each one with its own
`HTTP_CLIENT_<NAME>_*` variables (the name in upper case, with `-` as `_`). Only
`_BASE_URL` is required (see the [configuration](#configuration-env) and the commented
example in the generated `.env`):

```
HTTP_CLIENT_SERVICES=billing,crm

HTTP_CLIENT_BILLING_BASE_URL=https://billing.example.com/v1
HTTP_CLIENT_BILLING_TOKEN=sk_live_...

HTTP_CLIENT_CRM_BASE_URL=https://crm.internal:8443/api
HTTP_CLIENT_CRM_TOKEN=...
HTTP_CLIENT_CRM_AUTH_HEADER=X-API-Key
HTTP_CLIENT_CRM_TLS_CA_FILE=certs/internal-ca.crt
HTTP_CLIENT_CRM_TIMEOUT=3s
```

`shipwave make http-client <name>` creates the client of a service: the port the usecases
depend on, with an example call, in `internal/domain/<name>_client.go`; its adapter, with
a test against a test server, in `internal/framework/clients/<package>`; and the mock of
the port, in `internal/mocks`. It changes no existing file: it prints the lines to add to
the engine, to the `testConfig` of the engine's test and to `.env`.

```bash
shipwave make http-client billing
# PaymentGateway, payment_gateway and payment-gateway create the payment-gateway
# service, configured by HTTP_CLIENT_PAYMENT_GATEWAY_*, in the paymentgateway package
shipwave make http-client PaymentGateway
```

The configuration reads the variables into `cfg.HTTPClients`, in
`internal/framework/config/http_clients.go`. The engine's `initHttpClients` makes the
client of each service with `app.httpClient`, and gives it to the adapter that
implements the port of the domain, a field of `app.Clients`:

```go
func (app *App) initHttpClients() error {
	client, err := app.httpClient("billing")
	if err != nil {
		return err // "billing" is not in HTTP_CLIENT_SERVICES, or its certificates cannot be read
	}
	app.Clients.Billing = billing.NewClient(client)
	return nil
}
```

The adapter calls the service with `pkg/httpclient`, and turns its errors into the
domain's with `serviceError`: the service down, slow or busy is
`domain.ErrServiceUnavailable`, a 503 with `Retry-After` the app's clients may retry,
logged with its cause; any other error is a failure of the app, a 500 without details.
An answer the call expects, such as a 404, becomes an error of the domain:

```go
func (c *Client) Invoice(ctx context.Context, id string) (domain.Invoice, error) {
	var res invoice
	err := c.http.Do(ctx, http.MethodGet, "/invoices/"+url.PathEscape(id), nil, &res)
	switch {
	case err == nil:
		return res.toDomain(), nil
	case httpclient.StatusCode(err) == http.StatusNotFound:
		return domain.Invoice{}, domain.ErrInvoiceNotFound
	default:
		return domain.Invoice{}, serviceError(err)
	}
}
```

`Do` sends `in` as JSON and decodes the answer into `out`. For anything else, such as a
file upload, `NewRequest` and `Send` keep the same errors, and `HTTPClient()` is the plain
`*http.Client`.

- **No request hangs forever.** Each one gets `HTTP_CLIENT_<NAME>_TIMEOUT`, reading the
  answer included; a shorter deadline in the context is kept. The answer read by `Do` is
  limited to `_MAX_RESPONSE_MB`.
- **The token stays with its service.** It is sent only to the host of the base URL: a
  redirect to another host does not get it. A path with a scheme or a host is refused.
- **The request id goes on.** The requests send the request id of their `ctx` in
  `X-Request-ID`, so the service called can log with it.
- **The errors tell what to do.** `httpclient.ErrUnavailable` is a request that may work
  later: the network, a 5xx, a 429 or the timeout (`httpclient.ErrTimeout`). Any other
  answer is a `*httpclient.StatusError`, with the status, the headers and the start of the
  body; `httpclient.StatusCode(err)` reads its status. The errors carry the URL without its
  query, which may hold a secret.
- **Retries only when safe.** A request that got no answer, or a 429, 502, 503 or 504,
  is sent again up to `_RETRY_MAX` times, if repeating it cannot run it twice: its method
  is idempotent (GET, HEAD, OPTIONS, PUT, DELETE), or it has an `Idempotency-Key` header
  (`httpclient.IdempotencyKeyHeader`), which the service uses to run it once. A POST or
  a PATCH without one, such as a payment, is sent once. The waits double from 100ms up
  to 2s, half of them random, or are the `Retry-After` of the answer; a `Retry-After`
  over 10s, or a wait past the timeout, returns the answer instead. A 500 is not retried:
  the request itself may be the cause.
- **A failing service is left alone for a while.** After `_BREAKER_FAILURES` failures in a
  row (the network, a timeout or a 5xx; each attempt counts), the circuit opens: the
  requests fail at once with `httpclient.ErrCircuitOpen`, an `ErrUnavailable`, without
  waiting for the timeout, for `_BREAKER_COOLDOWN`. Then one request tries the service,
  and closes the circuit if it works. The engine logs when it opens (warn) and closes.
  A request canceled by its caller does not count, and the service's 4xx are answers,
  not failures.
- **They are observed.** With `--with-tracing`, each attempt is a span, and the service
  gets the trace to continue it; with `--with-metrics`, its duration and outcome are
  measured by service (see [Tracing](#tracing---with-tracing) and
  [Metrics](#metrics---with-metrics)).
- **Mistakes fail early.** A listed service without `_BASE_URL`, invalid settings and any
  `HTTP_CLIENT_*` variable that belongs to no listed service stop the app at startup, as
  do unreadable certificates and a client made for a service that is not listed.
  `app.Close` closes the connections kept open.

### gRPC server

A project created with `--with-grpc` can serve gRPC next to HTTP. Set `GRPC_SERVER_PORT` and the engine creates the
server (`app.GRPC`, nil otherwise); the generated `cmd/main.go` runs it with
`app.GRPC.Serve()` and stops it with the HTTP server on Ctrl+C / SIGTERM. The generated
`.env` leaves the port empty and turns TLS off for development; in production, set
`GRPC_SERVER_TLS_ENABLED=true` with the certificate.

The server is the app's code, in `internal/framework/server/grpc.go`, and `app.GRPC.Server`
is the `*grpc.Server` itself. Register the services in the engine's
`registerGrpcServices`, with the function `protoc` generated for each one; it only runs
when `GRPC_SERVER_PORT` is set:

```go
func (app *App) registerGrpcServices() {
	pb.RegisterUserServiceServer(app.GRPC.Server, servers.NewUserServer(...))
}
```

With `--with-auth`, each service also declares its auth rule there (see
[Authenticating the gRPC calls](#authenticating-the-grpc-calls)).

Each call goes through: request id → call log → panic recovery → authentication (with
`--with-auth`) → app's interceptors → service; with `--with-tracing`, the call is a span
around all of it, and the request id is added to it (see
[Tracing](#tracing---with-tracing)); with `--with-metrics`, the call is measured around
the span (see [Metrics](#metrics---with-metrics)). Other interceptors are server options:
pass them to `server.NewGRPC` in the engine's `initGrpcServer` with
`grpc.ChainUnaryInterceptor` and `grpc.ChainStreamInterceptor`, which run them inside
those (`grpc.UnaryInterceptor` would run outside them).

- **Request id.** Each call gets an id: the one of the `x-request-id` metadata, under the
  same rules as the HTTP header, or a new one. It goes back in the response header and in
  every record of the call: see [Logging](#logging).
- **Call log.** One info record per call, `"grpc request"`: method, code (`OK`,
  `NotFound`...), duration (`duration_ms`) and peer IP; a stream is logged when it ends.
  With `--with-auth`, it has the `user_id` and `session_id` of an authenticated call. It
  is outside the recovery, so it logs the `Internal` of a panic.

- **Panics are recovered.** gRPC does not recover panics on its own: one would end the
  process. The recovery interceptors of `github.com/tiagocosta/shipwave/pkg/grpcx` turn a
  panic in a call (or in an app interceptor) into an `Internal` error, log it with its
  stack, and keep serving.
- **Health checks.** The standard `grpc.health.v1.Health` service answers `SERVING` for
  the server and for each registered service, and `NOT_SERVING` from the shutdown signal
  on, while the app drains (`app.Drain`, see [Probes](#probes-and-the-graceful-shutdown)).
- **Graceful shutdown.** Shutdown stops the HTTP and gRPC servers at the same time,
  waiting for the running calls up to `APP_SHUTDOWN_TIMEOUT` (or the context given to
  Shutdown, if sooner), then cancels those left. Long-lived streams, such as a health
  `Watch`, only end there, so reaching the timeout is logged as information, not as
  an error.
- **Mistakes fail early.** Invalid settings or certificate files stop the app at
  startup.

See [A complete gRPC example](#a-complete-grpc-example), from the `.proto` to both apps.

### Authenticating the gRPC calls

In a project created with `--with-auth --with-grpc`, the gRPC server accepts the same
access tokens as the HTTP API, sent in the `authorization: Bearer <token>` metadata. The
decision is per service, and per method when needed: each service declares its rule
right after it is registered, in `registerGrpcServices`.

```go
func (app *App) registerGrpcServices() {
	// every method requires an access token
	accountv1.RegisterAccountServer(app.GRPC.Server, servers.NewAccountServer(...))
	app.GRPC.Auth.Service(accountv1.Account_ServiceDesc.ServiceName, grpcauth.Required)

	// every method requires one, except GetPublicProfile
	profilev1.RegisterProfilesServer(app.GRPC.Server, servers.NewProfilesServer(...))
	app.GRPC.Auth.Service(profilev1.Profiles_ServiceDesc.ServiceName,
		grpcauth.Required.Except("GetPublicProfile"))

	// no method requires one: the callers are other services, authenticated by
	// mutual TLS (GRPC_SERVER_TLS_CA_FILE)
	usersv1.RegisterUserDirectoryServer(app.GRPC.Server, servers.NewUserDirectoryServer(...))
	app.GRPC.Auth.Service(usersv1.UserDirectory_ServiceDesc.ServiceName, grpcauth.Public)
}
```

`grpcauth.Public.Except("Delete")` is the opposite: public, except `Delete`.

- **Forgetting the rule stops the app.** `Serve` checks the rules against the services
  registered before it listens: a service without a rule, a rule of a service that is not
  registered, a method named in `Except` that the service does not have, or a service
  declared twice is an error, and the app does not start. A service cannot be left open
  by mistake. The health and reflection services are public.
- **The same checks as the HTTP middleware.** `interceptors.Authenticator`
  (`internal/framework/grpc/interceptors`) validates the token: a missing, malformed, unknown, expired or revoked token answers
  `Unauthenticated`; an inactive account, `PermissionDenied`; a failure such as the
  database being down, `Internal` (not `Unauthenticated`, which would make the client sign
  the user out). Streams are authenticated as unary calls are.
- **The services read the user as the handlers do**, with
  `auth.GetAuthenticatedUser(ctx)` (and `GetAuthenticatedToken`,
  `GetAuthenticatedSessionID`). Being authenticated is not being authorized: the same
  rules as the HTTP routes apply (see [Authorization](#authorization)).
- A client sends the token with
  `metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+accessToken)`.

The rules live in `github.com/tiagocosta/shipwave/pkg/grpcauth`, usable in any gRPC server:
`grpcauth.NewPolicy`, `Policy.Verify`, and the interceptors
`grpcauth.UnaryServerInterceptor` and `StreamServerInterceptor`, with your own
`grpcauth.Authenticator`.

### Generating the gRPC code

Put the contracts in `proto/`, one folder per package and version, such as
`proto/users/v1/users.proto`, then run `make proto` (and `go mod tidy` the first time).
It needs [protoc](https://protobuf.dev/installation/) and its Go plugins:

```sh
brew install protobuf   # protoc
go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
```

Each `.proto` becomes a package in `internal/framework/grpc`, named after its folder
without the slashes: `proto/users/v1/users.proto` becomes `internal/framework/grpc/usersv1`.
The `go_package` option is not needed, and is overridden if present, so the same contract
can be copied as it is into every app that serves or calls it. A contract may import
another one of `proto/`. Run `make proto` again when a contract changes.

### Creating a gRPC service

```bash
shipwave make grpc-service billing
```

creates, in a project created with `--with-grpc`:

- `proto/billing/v1/billing.proto`: the contract of `billing.v1.BillingService`, with an
  example method, `GetBilling`, to replace with the service's own;
- `internal/framework/grpc/servers/billing.go`: `BillingServer`, the server of the
  service, which implements the example method (the methods not written yet answer
  `Unimplemented`) and shows how to answer the usecase's errors with `statusError`;
- `internal/framework/grpc/servers/billing_test.go`: its tests, which call it directly and
  through a gRPC client.

A compound name gives one package: `OrderItem`, `order_item` and `order-item` create
`orderitem.v1.OrderItemService`, and a trailing `Service` is dropped. The command does not
change the engine: it prints the next steps and the lines that register the service, to
paste in `registerGrpcServices`, with their imports. With `--with-auth`, they include the
auth rule, `grpcauth.Required`, to change if the service needs another one:

```go
billingv1.RegisterBillingServiceServer(app.GRPC.Server, servers.NewBillingServer())
app.GRPC.Auth.Service(billingv1.BillingService_ServiceDesc.ServiceName, grpcauth.Required)
```

The project builds again once `make proto` has generated `internal/framework/grpc/billingv1`.

### gRPC clients

A project created with `--with-grpc` can call the gRPC services of other apps (made with
shipwave or not). List them in
`GRPC_CLIENT_SERVICES` and configure each one with its own `GRPC_CLIENT_<NAME>_*`
variables (the name in upper case, with `-` as `_`): each service usually belongs to
another app, with its own certificates, limits and keepalive policy, so nothing is
shared between them. Only `_TARGET` is required; the rest has defaults (see the
[configuration](#configuration-env) and the commented example in the generated `.env`).

```
GRPC_CLIENT_SERVICES=billing,auth

GRPC_CLIENT_BILLING_TARGET=dns:///billing-service:50051
GRPC_CLIENT_BILLING_TLS_CA_FILE=certs/billing-ca.crt
GRPC_CLIENT_BILLING_TIMEOUT=30s

GRPC_CLIENT_AUTH_TARGET=dns:///auth-service:50051
GRPC_CLIENT_AUTH_TLS_CA_FILE=certs/internal-ca.crt
GRPC_CLIENT_AUTH_TLS_CERT_FILE=certs/myapp.crt
GRPC_CLIENT_AUTH_TLS_KEY_FILE=certs/myapp.key
GRPC_CLIENT_AUTH_TIMEOUT=1s
```

The configuration reads them into `cfg.GRPCClients`, in
`internal/framework/config/grpc_clients.go`. The clients are fields of `app.Clients`, with
the type `protoc` generated for each service, created in the engine's `initGrpcClients`:

```go
// Clients are the clients of the gRPC services the app calls.
type Clients struct {
	Billing billingpb.BillingServiceClient
	Auth    authpb.AuthServiceClient
}

func (app *App) initGrpcClients() error {
	conn, err := app.dialGrpc("billing")
	if err != nil {
		return err // "billing" is not in GRPC_CLIENT_SERVICES, or its certificates cannot be read
	}
	app.Clients.Billing = billingpb.NewBillingServiceClient(conn)

	// dial options add to the settings, such as an interceptor sending a token
	conn, err = app.dialGrpc("auth", grpc.WithChainUnaryInterceptor(authTokenInterceptor))
	if err != nil {
		return err
	}
	app.Clients.Auth = authpb.NewAuthServiceClient(conn)
	return nil
}
```

`dialGrpc` creates the connection with `grpcx.NewClient` and the settings of the service.
It does not connect yet: the connection opens on the first call, and reopens when it
drops. The engine calls `initGrpcClients` after opening the database and the cache, before
wiring the usecases, which can then receive the clients. `app.Shutdown` closes the
connections after the servers stop, since the requests being served may still call other
services.

- **No call hangs forever.** A unary call made without a deadline gets
  `GRPC_CLIENT_<NAME>_TIMEOUT`. A deadline already in the context, such as the one of the
  HTTP request being served, is kept. Streams get none: they are often long on purpose.
  The app's interceptors run after the deadline is set.
- **The request id goes on.** The calls send the request id of their `ctx` (the HTTP
  request's, or the message's) in the `x-request-id` metadata, so the service called logs
  with it. A call whose metadata already has one keeps its own.
- **TLS is on by default.** The server certificate must name the target host
  (`billing-service` in `dns:///billing-service:50051`).
- **No automatic retries.** gRPC already retries the calls that never reached the server.
  Retrying an `UNAVAILABLE` call could run it twice (such as a payment), so that is left
  to the app, for the calls that are safe to repeat.
- **Mistakes fail early.** A listed service without `_TARGET`, invalid settings and any
  `GRPC_CLIENT_*` variable that belongs to no listed service (a typo, or a service left
  out of the list) stop the app at startup, as do unreadable certificates and a client
  created for a service that is not listed.

See [A complete gRPC example](#a-complete-grpc-example), from the `.proto` to both apps.

### Adding gRPC to an existing project

The generators never change files that exist, so gRPC is added by hand to a project
created without `--with-grpc`. The simplest way is to generate a throwaway project with the
same options plus `--with-grpc` and bring over what differs:

- the new files: `internal/framework/server/grpc.go`, `internal/framework/config/grpc_clients.go`
  and their tests;
- in `internal/framework/config/config.go`: the `GRPC` and `GRPCClients` fields, the `GRPC`
  type, `readGRPC` and the `GRPC_*` defaults;
- in the engine: the `GRPC`, `Clients` and `grpcConns` fields, `initGrpcServer` in `wire`,
  `initGrpcClients` in `openConnections`, `registerGrpcServices`, `dialGrpc`, and the gRPC
  parts of `Shutdown` and `Close` (and of the engine test);
- with `--with-auth`: `internal/framework/grpc/interceptors/authenticator.go` and its
  test, and the auth version of `server/grpc.go` (the `Auth` field);
- the gRPC server in `cmd/main.go`, the `GRPC_*` block of `.env`, and the `proto` target of
  the `Makefile`.

Then run `go mod tidy`.

### A complete gRPC example

Two apps generated with shipwave and `--with-grpc`: `users` (also with `--with-auth`) lets the company's other
services read its users, and `orders` reads them to place orders. The calls use mutual
TLS: only services holding a certificate signed by the internal CA can call `users`.
That is the authorization check the `GetUserByID` usecase needs, which is why no HTTP
route exposes it (see [Authorization](#authorization)). The `users` side is in
[shipwave-example](https://github.com/tiagocosta/shipwave-example), with the tests of its server.

**1. Install the tools** (once): protoc and its Go plugins, see
[Generating the gRPC code](#generating-the-grpc-code).

**2. Write the contract.** The same `.proto` goes in both apps, in `proto/users/v1/users.proto`.
It has no `go_package`: each app chooses where its own Go code is generated.

```proto
syntax = "proto3";

package users.v1;

// UserDirectory lets the other services of the company read the users.
service UserDirectory {
  rpc GetUser(GetUserRequest) returns (GetUserResponse);
}

message GetUserRequest {
  uint64 id = 1;
}

message GetUserResponse {
  uint64 id = 1;
  string first_name = 2;
  string last_name = 3;
  string email = 4;
  bool active = 5;
}
```

**3. Generate the Go code.** Run `make proto` and `go mod tidy` in each app. Each one gets
the package `internal/framework/grpc/usersv1` in its own module. Run `make proto` again
when the contract changes.

**4. Serve it (in `users`).** The server is the gRPC adapter of the usecases, as the
handlers are the HTTP one: it turns the request into a usecase call, and its errors into gRPC
status codes with `statusError` (see [Errors](#errors)), in
`internal/framework/grpc/servers/user_directory.go`:

```go
package servers

import (
	"context"

	"github.com/acme/users/internal/domain"
	"github.com/acme/users/internal/framework/grpc/usersv1"
	"github.com/acme/users/internal/usecase"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UserDirectoryServer serves the users.v1.UserDirectory service: the gRPC
// adapter of the usecases, as the handlers are the HTTP one.
type UserDirectoryServer struct {
	usersv1.UnimplementedUserDirectoryServer
	getUserByID *usecase.GetUserByIDUsecase
}

func NewUserDirectoryServer(getUserByID *usecase.GetUserByIDUsecase) *UserDirectoryServer {
	return &UserDirectoryServer{getUserByID: getUserByID}
}

func (s *UserDirectoryServer) GetUser(ctx context.Context, req *usersv1.GetUserRequest) (*usersv1.GetUserResponse, error) {
	if req.GetId() == 0 {
		return nil, status.Error(codes.InvalidArgument, "id is required")
	}

	user, err := s.getUserByID.Execute(ctx, uint(req.GetId()))
	if err != nil {
		// domain.ErrUserNotFound is NotFound; a failure, Internal, with the
		// cause in the log only
		return nil, statusError(ctx, err)
	}

	return &usersv1.GetUserResponse{
		Id:        uint64(user.ID),
		FirstName: user.FirstName,
		LastName:  user.LastName,
		Email:     user.Email,
		Active:    user.Active,
	}, nil
}
```

Register it in the engine's `registerGrpcServices`, which runs after the usecases are
wired and before the servers start. The callers are services, not signed-in users: mutual
TLS authenticates them, so the service needs no access token (`grpcauth.Public`, see
[Authenticating the gRPC calls](#authenticating-the-grpc-calls)):

```go
func (app *App) registerGrpcServices() {
	// called by the other services, which mutual TLS authenticates
	// (GRPC_SERVER_TLS_CA_FILE): no access token
	usersv1.RegisterUserDirectoryServer(app.GRPC.Server,
		servers.NewUserDirectoryServer(app.GetUserByIDUsecase))
	app.GRPC.Auth.Service(usersv1.UserDirectory_ServiceDesc.ServiceName, grpcauth.Public)
}
```

```
# .env of users
GRPC_SERVER_PORT=50051
GRPC_SERVER_TLS_ENABLED=true
GRPC_SERVER_TLS_CERT_FILE=certs/users.crt
GRPC_SERVER_TLS_KEY_FILE=certs/users.key
# only the services with a certificate signed by this CA can call
GRPC_SERVER_TLS_CA_FILE=certs/internal-ca.crt
```

`cmd/main.go` already starts the gRPC server when `GRPC_SERVER_PORT` is set.

**5. Call it (in `orders`).** The domain says what it needs, without knowing it is gRPC,
in `internal/domain/customer.go`:

```go
package domain

import (
	"context"
	"fmt"
)

var ErrCustomerNotFound = fmt.Errorf("customer %w", ErrNotFound)

// Customer is a user of the users service, as this app sees it.
type Customer struct {
	ID     uint
	Name   string
	Email  string
	Active bool
}

// CustomerDirectory finds the customers. The domain does not know it is a
// gRPC call to another app.
type CustomerDirectory interface {
	GetCustomer(ctx context.Context, id uint) (*Customer, error)
}
```

The client adapter implements it with the generated client, in
`internal/framework/grpc/clients/customer_directory.go`:

```go
package clients

import (
	"context"
	"fmt"

	"github.com/acme/orders/internal/domain"
	"github.com/acme/orders/internal/framework/grpc/usersv1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var _ domain.CustomerDirectory = (*CustomerDirectory)(nil)

// CustomerDirectory implements domain.CustomerDirectory with the
// users.v1.UserDirectory service of the users app.
type CustomerDirectory struct {
	users usersv1.UserDirectoryClient
}

func NewCustomerDirectory(users usersv1.UserDirectoryClient) *CustomerDirectory {
	return &CustomerDirectory{users: users}
}

func (d *CustomerDirectory) GetCustomer(ctx context.Context, id uint) (*domain.Customer, error) {
	res, err := d.users.GetUser(ctx, &usersv1.GetUserRequest{Id: uint64(id)})
	if status.Code(err) == codes.NotFound {
		return nil, domain.ErrCustomerNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get customer %d: %w", id, err)
	}

	return &domain.Customer{
		ID:     uint(res.GetId()),
		Name:   res.GetFirstName() + " " + res.GetLastName(),
		Email:  res.GetEmail(),
		Active: res.GetActive(),
	}, nil
}
```

Create the client in the engine's `initGrpcClients`, with a `Users` field in `Clients`,
and pass the adapter to the usecases that need it when they are wired:

```go
type Clients struct {
	Users usersv1.UserDirectoryClient
}

func (app *App) initGrpcClients() error {
	conn, err := app.dialGrpc("users")
	if err != nil {
		return err
	}
	app.Clients.Users = usersv1.NewUserDirectoryClient(conn)
	return nil
}

// in initUsecases
customers := clients.NewCustomerDirectory(app.Clients.Users)
app.PlaceOrderUsecase = usecase.NewPlaceOrderUsecase(app.GormOrderRepo, customers)
```

```
# .env of orders
GRPC_CLIENT_SERVICES=users
GRPC_CLIENT_USERS_TARGET=dns:///users-service:50051
GRPC_CLIENT_USERS_TLS_CA_FILE=certs/internal-ca.crt
# the certificate of orders, signed by the internal CA
GRPC_CLIENT_USERS_TLS_CERT_FILE=certs/orders.crt
GRPC_CLIENT_USERS_TLS_KEY_FILE=certs/orders.key
GRPC_CLIENT_USERS_TIMEOUT=2s
```

The certificate of `users` must name the target host (`users-service`). The usecases of
`orders` receive a `domain.CustomerDirectory`, and pass the context of the request they
serve: its deadline goes with the call, so `users` can stop working when the caller gives up.

```go
customer, err := uc.customers.GetCustomer(ctx, input.CustomerID)
if errors.Is(err, domain.ErrNotFound) {
	return nil, err // 404, as the other "not found" errors
}
```

**6. Try it in development.** Turn TLS off on both sides
(`GRPC_SERVER_TLS_ENABLED=false`, `GRPC_CLIENT_USERS_TLS_ENABLED=false`, without the
certificate variables), and turn on `GRPC_SERVER_REFLECTION_ENABLED=true` in `users` to
call it with [grpcurl](https://github.com/fullstorydev/grpcurl):

```sh
grpcurl -plaintext localhost:50051 list
grpcurl -plaintext -d '{"id": 1}' localhost:50051 users.v1.UserDirectory/GetUser
grpcurl -plaintext localhost:50051 grpc.health.v1.Health/Check
```

**7. Test it.** The adapters are tested like the HTTP handlers: the server with the usecase
over `mocks.UserRepositoryMock`, the client adapter with a fake `usersv1.UserDirectoryClient`.

### Redis: the cache and the rate limit

Redis has two jobs in the app, with one client (`app.Redis`) and one `REDIS_PREFIX`:

- **The cache** (`CACHE=redis`), for performance only.
- **The [rate limit](#rate-limiting)** (in projects created `--with-auth`,
  `RATE_LIMIT_ENABLED=true` by default), for protection: the counts of the requests of
  each IP and of the attempts at each account, under `<REDIS_PREFIX>:ratelimit:`.

So Redis is needed even with `CACHE` empty, unless the rate limit is off. Neither job
keeps data the app cannot lose: both fail open, and the app serves the same data with
Redis empty or down. What changes is different for each one:

| Redis empty or down | The cache | The rate limit |
|---------------------|-----------|----------------|
| What the app loses  | Speed: the data comes from its source | Protection: nothing is limited while it is down, and emptying it (`FLUSHDB`, a restart without persistence) resets every count, even an account locked after too many logins |
| What it logs        | The errors of the reads and writes | `"rate limiter failed"` or `"attempt limiter failed"`, at error level, for each request or attempt let through |

That is why a production Redis that the rate limit uses should not lose its keys
lightly. Give it the memory to keep them. An eviction policy (`maxmemory-policy`) that
drops keys under memory pressure may drop the counts with the cache entries. Treat the
`"rate limiter failed"` and `"attempt limiter failed"` errors of the logs as an outage
of the protection, not only of the speed.

**The cache:**

- **Reads fail open.** When `cache.Remember` cannot read a key (a miss or a Redis error),
  it logs the error and runs the loader, so the data comes from its source instead.
- **Writes are best effort.** When storing the loaded value fails, the error is logged
  and the request still gets the value.
- **No startup dependency.** The app starts without checking Redis. With `CACHE` empty
  there is no cache at all.
- **`/readyz` reports it**, beside the rate limit and the database:

  ```json
  {"data": {"status": "ready", "checks": {"database": "up", "cache": "disabled", "rate_limit": "degraded"}}}
  ```

  `cache` and `rate_limit` are `up`, `degraded` (configured but not answering: the app
  still serves, slower without the cache, unprotected without the rate limit) or
  `disabled` (`CACHE` empty, `RATE_LIMIT_ENABLED=false`). With `CACHE` empty,
  `rate_limit` is what tells whether Redis answers. Neither makes the app not ready, as
  both fail open: taking every instance out of the load balancer on a Redis outage would
  only add a second one. Alert on `rate_limit: degraded` instead.

Tokens and sessions are critical state, so they are not kept in the cache: they live in
the database. Store in the cache only data that can be loaded again from its source, so
that Redis can be flushed or go down without losing data.

## Tracing (`--with-tracing`)

A log tells what one app did; a trace tells what a request did across the apps it went
through, and how long each step took. With `--with-tracing`, each HTTP request and gRPC
call is a *span* of [OpenTelemetry](https://opentelemetry.io/), with a span inside it for
each query, Redis command and call to another service, sent to an OTLP collector, such as
[Jaeger](https://www.jaegertracing.io/), Grafana Tempo or the OpenTelemetry Collector.

```bash
docker compose up -d jaeger   # the collector and its UI, in docker-compose.yml
go run ./cmd                  # OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4317
curl localhost:4000/api/v1/welcome
open http://localhost:16686   # the traces, by service
```

- **The settings are the standard `OTEL_*` variables** (see [Configuration](#configuration-env)),
  read and checked by `config.Load`: an invalid endpoint, sampler or ratio stops the app
  at startup, as any invalid setting. `OTEL_EXPORTER_OTLP_ENDPOINT` empty turns tracing
  off, with no collector needed.
- **One span per request**, made by the middleware after the request id
  (`tracex.HTTP`): client IP → request id → **span** → request log → panic recovery →
  CORS → router. It is named after the route, not the path: `GET /api/v1/users/{id}`,
  so the requests of a route are grouped whatever the id. The router names it
  (`tracex.SetRoute`), with the pattern that matched; a request that matches no route is
  named after its method only. The span has the method, the route (`http.route`), the
  status code and the `request_id`; a 5xx or a panic marks it as an error, a 4xx does
  not (it is the client's). The probes (`/livez` and `/readyz`, `tracex.LivenessPath`
  and `tracex.ReadinessPath`), which a load balancer or Kubernetes calls every few
  seconds, are not traced: they are still served and logged. Everything else is traced; control the volume with the
  sampling below.
- **One span per gRPC call**, named after its method (`users.v1.Account/Get`), with the
  `request_id` (`tracex.GRPCServer`, made before the interceptors; `tracex.GRPCRequestIDUnary`
  adds the id, after `grpcx.RequestIDUnary`). Internal, Unknown, Unavailable and the like
  mark it as an error; the codes of the client's errors (NotFound, InvalidArgument...) do
  not. The health and reflection calls, which probes and tools make all the time, are not
  traced.
- **Inside a request, the spans of its work:**
  - each **query** of GORM (`SELECT users`, `INSERT orders`...), with the SQL and its
    placeholders (`db.query.text`), never the values. A failed query is an error with
    the type of the error and its SQLSTATE, but not its message, which may quote a value
    (MySQL's `Duplicate entry 'ana@example.com'`); a query that finds nothing is not an
    error. `NewGormDB` adds the plugin (`tracexgorm.Plugin`), so the repositories of
    `make entity` are traced too: the line it prints passes `app.Tracing`;
  - each **Redis command** of the cache and the rate limit (`get`, `evalsha`, or
    `redis.pipeline get set`), with its name, never its keys or values. A miss is not an
    error; the setup of a new connection is not traced;
  - each **call to another service** of `dialGrpc` (`tracex.GRPCClient`), which sends the
    trace in the `traceparent` metadata, so the service called continues it;
  - each **request to an HTTP service** of `httpClient` (`tracex.HTTPClient`), named after
    the method and the service (`GET billing`), until the answer is read. Each attempt of
    a retried request is a span; one stopped by the open circuit, never sent, has none. An
    answer from 400 up or a failure is an error, by its kind (`error.type`: `503`,
    `timeout`, `network`...). It has the URL without the query. The service gets the
    `traceparent`, but not the `baggage`: it may carry what the app's own caller sent, and
    the service is often someone else's.

  The queries and the Redis commands make spans only inside the span of a request
  (`tracex.ChildOnly`): a query of the token cleanup or of the outbox relay, which poll
  the database, makes no trace of its own. Pass the request's `ctx` (`db.WithContext(ctx)`, as the repositories do) or the
  query is not part of its trace.
- **The trace goes on from the caller.** A request with the W3C `traceparent` header
  (and `baggage`) continues the caller's trace, so a front-end or another app that
  traces shows the whole path. An app with tracing off still passes the trace id on to
  its logs.
- **The logs carry the trace.** Each record of a sampled request has `trace_id` and
  `span_id`, besides the `request_id`: from a trace in Jaeger, find its logs by
  `trace_id`.
- **Sampling.** `parentbased_traceidratio` with `OTEL_TRACES_SAMPLER_ARG=0.1` keeps 10%
  of the new traces, and follows the caller's decision for the others; the generated
  `.env` keeps them all (`1`). The `always_*` samplers ignore the caller.
- **The spans are sent in batches**, in the background: a collector that is down does
  not slow down the requests, and its errors are logged (`"opentelemetry failed"`, at warn
  level). At shutdown the app sends the spans still in memory
  (`"tracing stopped cleanly"`), waiting up to 5 seconds.
- **The spans carry ids, never personal data**, as the logs: no query string, body,
  e-mail or token. Add your own spans or attributes with the tracer of the
  `ctx`: `trace.SpanFromContext(ctx).SetAttributes(attribute.Int64("order_id", id))`.
- **In the code**, the engine creates the provider (`app.Tracing`, in
  `internal/framework/engine/tracing.go`) before anything else, and closes it last;
  `cmd/main.go` makes it OpenTelemetry's global one (`tracex.SetGlobals`), so the
  libraries that trace find it.
- **The trace goes on through the messages** (with `--with-messaging`), from the request
  that publishes an event to the consumers of any app:

  ```
  POST /api/v1/orders                       (the request)
  ├─ INSERT outbox                          (the event, stored with its traceparent)
  └─ publish orders.paid                    (the relay, later: producer span)
     └─ process billing.charge-order        (a consumer, maybe of another app)
        ├─ INSERT inbox
        └─ ...                              (its queries, and the events it publishes)
  ```

  - The outbox stores the W3C `traceparent` of the `ctx` that publishes the event (its
    `trace_parent` column, `tracex.TraceParent`), as it stores the request id.
  - The relay publishes each event in a span `publish <topic>`, a child of that
    traceparent (`tracex.StartPublish`), and sends the span's `traceparent` (and the
    `baggage`) in the headers of the message, which the retries and the dead letter
    copies keep. An event published outside a span, as by a background job, gets a trace
    of its own. A message the broker does not confirm is an error.
  - The consumer processes each message in a span `process <queue>`, a child of the
    publishing (`tracex.StartProcess`), and the handler runs in it: its queries and the
    events it publishes are part of the trace, and its logs carry `trace_id`. A handler
    that fails marks it as an error, with the `outcome` of the message (`retried`,
    `dead-lettered` or `requeued`); the error itself goes to the logs only.
  - The spans have the message id, the exchange or queue, the routing key and the
    `request_id`, never the body. The polling of the relay is not traced.

## Metrics (`--with-metrics`)

A trace tells what one request did; the metrics tell how all of them are doing: how many
requests a route gets, how long they take (the 99th percentile, not only the average),
how many fail, how many goroutines the app runs. With `--with-metrics`, the app measures
each HTTP request and gRPC call and the Go runtime with
[OpenTelemetry](https://opentelemetry.io/), and pushes the metrics with OTLP over HTTP
to [Prometheus](https://prometheus.io/) (3.x, with its OTLP receiver on) or any backend
that receives OTLP, such as Grafana Mimir or the OpenTelemetry Collector.

```bash
docker compose up -d prometheus   # in docker-compose.yml, with --web.enable-otlp-receiver
go run ./cmd                      # OTEL_EXPORTER_OTLP_METRICS_ENDPOINT=http://localhost:9090/api/v1/otlp/v1/metrics
curl localhost:4000/api/v1/welcome
open http://localhost:9090        # query: http_server_request_duration_seconds_count
```

- **The settings are the standard `OTEL_*` variables** (see [Configuration](#configuration-env)),
  read and checked by `config.Load`: an invalid endpoint or interval stops the app at
  startup. `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` empty turns the metrics off, with no
  backend needed. The app pushes every `OTEL_METRIC_EXPORT_INTERVAL` (15 seconds in the
  generated `.env`), so it needs no port of its own for the metrics, and an instance that
  stops pushes its last ones at shutdown (`"metrics stopped cleanly"`, waiting up to 5
  seconds).
- **Each instance has its own series.** The resource of the metrics and the spans has
  `service.instance.id`, the host name: the pod name in Kubernetes, the container id in
  Docker. Without it, the replicas of an app would write the same series, each export
  overwriting the others. `OTEL_RESOURCE_ATTRIBUTES` sets it, and other attributes such as
  `deployment.environment.name`; it does not change `service.name`, which is
  `OTEL_SERVICE_NAME`.
- **Each HTTP request** is measured by the middleware after the request id
  (`metricx.HTTP`): client IP → request id → **metrics** → span (with `--with-tracing`) →
  request log → panic recovery → CORS → router. `http.server.request.duration` is a
  histogram in seconds, by method (`http.request.method`), status code
  (`http.response.status_code`) and route (`http.route`, the pattern that matched, set by
  the router with `metricx.SetRoute`, so `/api/v1/users/{id}` is one series whatever the
  id); a request that matches no route has no route. A panic is measured as the 500 it is
  answered with. `http.server.active_requests` counts the requests in progress, by method.
  The probes (`/livez` and `/readyz`) are not measured. An unknown method is `_OTHER`,
  so a client cannot make a series for each method it invents.
- **Each gRPC call** is measured by its method and status code (`rpc.server.call.duration`,
  with `rpc.method` such as `users.v1.Account/Get` and `rpc.status_code` such as `OK` or
  `NOT_FOUND`; `metricxgrpc.Server`), and the calls to other services of `dialGrpc` on
  the client side (`rpc.client.call.duration`, `metricxgrpc.Client`). The health and
  reflection calls are not measured. With `--with-tracing`, the measures come before the
  span, so the call runs in the span of the tracing.
- **Each request to an HTTP service** of `httpClient` (`metricx.HTTPClient`), until the
  headers of the answer: `http.client.request.duration`, by service (`service.peer.name`,
  its name in `HTTP_CLIENT_SERVICES`), method and status code, with `error.type` when it
  fails (the status from 400 up, `timeout`, `network`...). Each attempt of a retried
  request counts; those stopped by the open circuit, never sent, do not. The path is not
  measured. For instance, the failures of each service:

  ```promql
  sum by (service_peer_name, error_type) (rate(http_client_request_duration_seconds_count{error_type!=""}[5m]))
  ```
- **The pool of the database** (`metricx.DBPool`, read from `database/sql` at each export),
  named after the database (`db.client.connection.pool.name`): the connections by state
  (`db.client.connection.count`, `used` or `idle`), the most it may open
  (`db.client.connection.max`, `DATABASE_MAX_OPEN_CONNS`), the times a query waited for a
  connection, all of them in use, and how long in all (`db.client.connection.waits` and
  `db.client.connection.wait.duration`), and the connections the pool settings closed, by
  `reason` (`db.client.connection.closed`: `max_idle`, `max_idle_time`, `max_lifetime`).
  Waits that keep growing tell the pool is too small for the load; closings for
  `max_idle`, that `DATABASE_MAX_IDLE_CONNS` is too low and the pool keeps opening new
  connections. See [The database pool](#the-database-pool).
- **Redis** (`metricx.Redis`), for the cache and the rate limit: the duration of each
  command (`db.client.operation.duration`), by its name (`db.operation.name`: `get`,
  `evalsha`...; a pipeline is `pipeline`), with `error.type` when it fails (`timeout`,
  `network`, `canceled`, `redis`...; a miss is not an error), never its keys or values;
  the commands that set up a connection are not measured. Its pool too, named after its
  address, with the same instruments as the database's, plus the requests waiting for a
  connection (`db.client.connection.pending_requests`) and the waits that timed out
  (`db.client.connection.timeouts`).
- **The rate limit** (with `--with-auth`, `metricx.RateLimiter`): each request a limit
  counts (`ratelimit.requests`), by limit (`ratelimit.limit`: `auth`, `login` or
  `emails`) and outcome (`ratelimit.outcome`): `allowed`, `rejected` (the 429s) or
  `failed`, when the limiter could not count it, as with Redis down, and the request went
  on unlimited (fail open). Alert on `failed`: while it grows, the limits are off.

  ```promql
  sum by (ratelimit_limit) (rate(ratelimit_requests_total{ratelimit_outcome="rejected"}[5m]))
  ```
- **The messaging** (with `--with-messaging`, in `internal/framework/messaging/metrics.go`,
  the app's code):
  - the **outbox**, read at each export, in one query (`OutboxRepository.PendingStats`):
    the events not published yet (`messaging.outbox.pending`) and how long the oldest
    has waited (`messaging.outbox.oldest_age`, seconds). They grow while the broker is
    down or the relay cannot keep up: alert on the age. Every instance reads the same
    table, so aggregate them with `max`, not `sum`. A failed query, as with the database
    down, is logged (`"opentelemetry failed"`) and leaves them out of that export only;
  - each **publishing** of the relay, until the broker confirms it
    (`messaging.client.operation.duration`), by exchange and event
    (`messaging.rabbitmq.destination.routing_key`), with `error.type` when the broker
    does not confirm (`timeout`, or `_OTHER`);
  - each **message** of the consumers, from its delivery to its ack or failure
    (`messaging.process.duration`), by queue (`messaging.destination.name`) and
    `outcome`: `processed` (a redelivered one the inbox ignores too), `retried`,
    `dead-lettered` (someone must look at it) or `requeued` (it could not be sent to its
    retry).

  ```promql
  max(messaging_outbox_oldest_age_seconds) > 300
  sum by (messaging_destination_name) (rate(messaging_process_duration_seconds_count{outcome="dead-lettered"}[5m]))
  ```
- **The Go runtime:** goroutines (`go.goroutine.count`), memory, the garbage collector and
  the scheduler.
- **The names follow the OpenTelemetry semantic conventions.** Prometheus translates them
  to its own: `http_server_request_duration_seconds_bucket`, `_count` and `_sum`, with
  the labels `http_route`, `http_request_method` and `http_response_status_code`, and
  `job` is the `OTEL_SERVICE_NAME`. For instance, the 99th percentile of each route over
  5 minutes:

  ```promql
  histogram_quantile(0.99, sum by (le, http_route) (rate(http_server_request_duration_seconds_bucket[5m])))
  ```
- **The labels are never ids or personal data:** the route, not the path; no query
  string, user or IP. A label with an unbounded set of values makes a series for each,
  which is what makes a metrics backend slow and costly.
- **In the code**, the engine creates the provider (`app.Metrics`, in
  `internal/framework/engine/metrics.go`) at startup, and closes it first in `Close`, once
  the servers stopped and before the connections, so the last export has the measures of
  the last requests and still reads the pools and the outbox; `cmd/main.go` makes it OpenTelemetry's global one (`metricx.SetGlobals`), so
  the libraries that measure find it, and the errors of the export are logged
  (`"opentelemetry failed"`, at warn level), without slowing down the requests. Add your
  own instruments with the meter of the provider:

  ```go
  orders, _ := app.Metrics.Meter("shop").Int64Counter("shop.orders.created")
  orders.Add(ctx, 1, metric.WithAttributes(attribute.String("plan", plan)))
  ```

  In the tests, `metrictest.New(t)` returns a provider and what it measured.

## Messaging (`--with-messaging`)

A use case publishes events, such as "a user activated the account", that other parts of
the app or other apps react to. They go through RabbitMQ, with the
[transactional outbox](https://microservices.io/patterns/data/transactional-outbox.html):
the event is saved in the `outbox` table in the same transaction as the use case's writes,
and a relay publishes it to the broker afterwards. Publishing straight to the broker
inside the use case would either lose the event (the broker is down after the commit) or
announce writes that were rolled back.

**Publishing.** An event is a domain type with an `EventName`, which is its routing key.
It has no `json` tags. The use case receives a `domain.EventPublisher` (wired as
`app.Events`) and publishes inside its transaction:

```go
// internal/domain
type OrderPaid struct {
	OrderID uint
}

func (OrderPaid) EventName() string { return "orders.paid" }

// internal/usecase
err := uc.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
	if err := uc.orderRepo.MarkPaid(ctx, order); err != nil {
		return err
	}
	// saved in the outbox with the order: published only if the transaction commits
	return uc.events.Publish(ctx, OrderPaid{OrderID: order.ID})
})
```

**The message.** The body of the message is the contract other apps read, so it lives in
the framework, as the HTTP responses live in the handlers.
`internal/framework/messaging/messages.go` has a message type per event, with the `json`
tags, and `messaging.Encode`, which the outbox calls to make the body:

```go
// internal/framework/messaging/messages.go
type OrderPaidMessage struct {
	OrderID uint `json:"order_id"`
}

func Encode(event domain.Event) ([]byte, error) {
	switch e := event.(type) {
	case domain.OrderPaid:
		return json.Marshal(OrderPaidMessage{OrderID: e.OrderID})
	}
	return nil, fmt.Errorf("%w %s: add it to messaging.Encode", ErrNoMessage, event.EventName())
}
```

Renaming a field of the domain does not change what the consumers read: changing the
contract is a decision made here. Publishing an event without a case fails with
`messaging.ErrNoMessage`, inside the transaction, which rolls back. Give a message a new
name, such as `OrderPaidMessageV2`, for a change the consumers would not understand.

**The relay** (`internal/framework/messaging/relay.go`, started by `cmd/main.go`) checks
the outbox every `RABBITMQ_RELAY_INTERVAL`. It locks up to `RABBITMQ_RELAY_BATCH_SIZE`
pending events (`FOR UPDATE SKIP LOCKED`, so several instances of the app share the work),
publishes them in order, waiting for the broker to confirm each one, and marks them as
published. When the broker fails, the events published before the failure are marked and
the rest wait for the next round. Beside the publishing, so as not to hold it up, it
deletes every hour the events published more than `RABBITMQ_OUTBOX_RETENTION` ago, in
batches of 1000 with a timeout each (`database.DeleteInBatches`), as the consumers do
with the inbox records older than `RABBITMQ_INBOX_RETENTION`.

- **At least once.** An event can be published twice, for example when the app stops
  between the broker's confirmation and the commit. Consumers must handle duplicates:
  the message id (`MessageId`) is the event's id in the outbox.
- **The message.** Published to the topic exchange `<project>.events`
  (`messaging.EventsExchange`) with the event name as the routing key, persistent,
  `application/json`, with `Type` set to the event name, `AppId` to the project
  (`messaging.AppID`), the time the event was saved and, when the event was published
  by a request or a message, its request id in the `x-request-id` header.
- **The broker is optional.** With `RABBITMQ_URL` empty there is no relay and no
  consumer, and the events wait in the outbox. With it set, the app connects at startup and fails when the broker
  is down; after that the connection reconnects on its own, and the relay logs the outage
  once and resumes. The reconnection waits 0.5s at first, doubling up to 5s, each wait
  a random part of it (between half and all), so the instances of an app do not all
  dial a broker that restarts at the same time; the consumers consume again as soon as
  it is back.
- **The payload is kept as written.** The column is `JSON` in PostgreSQL (not `JSONB`,
  which rewrites the text) and `LONGTEXT` in MySQL.
- Apply the migration of the `outbox` and `inbox` tables with `shipwave migrate up`.

**Exchanges and queues.** `internal/framework/messaging/topology.go` declares them on each
connection, the first one and each reconnection: the exchanges in `exchanges` (the app's
own, and those of the [other apps](#between-apps) it consumes) and the queues in `queues`. Each
`amqpx.Queue` is declared with its bindings, a dead letter queue (`<queue>.dlq`) and a
retry queue per delay (`<queue>.retry.10s`), which sends the message back to the queue
when the delay ends.

- **Classic or quorum.** The queues are classic by default: on one node, they are lost
  with it. With a cluster of brokers, set `RABBITMQ_QUEUE_TYPE=quorum`: the queues, their
  retry and dead letter queues are replicated on a majority of the nodes and survive the
  loss of one. A quorum queue also dead-letters a message delivered more times than the
  delivery limit of the broker (20 by default, in RabbitMQ 4), as one whose handler
  crashes the app each time: it lands in `<queue>.dlq` instead of looping. RabbitMQ does
  not change the type of a queue that exists, so the app fails at startup with
  `inequivalent arg 'x-queue-type'`: once a queue is empty, delete it (with its retry and
  dead letter queues) and the app declares it again with the new type.

**Consuming.** A consumer is a `messaging.Handler`: the adapter of a use case, as an HTTP
handler is. It decodes the body and calls the use case. Its queue is declared as a
variable in `topology.go` and added to `queues`, and the engine registers the consumer in
`registerConsumers`, as it does with the gRPC services. `shipwave make consumer`
generates the consumer and prints the rest (see [Creating a consumer](#creating-a-consumer)).

`app.Consumers` (`internal/framework/messaging/consumers.go`, started by `cmd/main.go`
and stopped by `app.Shutdown` with the HTTP server) consumes each queue with up to
`RABBITMQ_CONSUMER_PREFETCH` messages at a time, and for each message:

- **Runs the handler once.** The handler runs inside a transaction, together with the
  message's record in the `inbox` table (its `MessageId` and the queue). A message
  delivered again finds its record and is acked without running the handler. Its
  database writes (through repositories called with the `ctx`) are committed with the
  record or not at all. What the handler does outside the database, such as sending an
  e-mail, cannot be rolled back: a failure after it repeats it on the next attempt.
- **Acks** the message when the handler returns `nil`.
- **Retries a failure.** On any other error the message goes to the next retry queue of
  its queue and comes back after the delay. `amqpx.Attempt(d)` gives the attempt number.
  After the last retry it goes to the dead letter queue, with the error in the
  `x-last-error` header.
- **Dead-letters what a retry would not fix.** An error marked `amqpx.Permanent`, or of a
  [domain kind](#errors) (`domain.ErrInvalid`, `ErrNotFound`...), goes to the dead letter
  queue at once. So does a message with no `MessageId`, which the inbox needs. A panic
  in the handler is retried.
- **Bounds the time.** The handler's context ends after `RABBITMQ_CONSUMER_TIMEOUT`.
- **Shuts down gracefully.** On shutdown the consumers stop taking messages and wait for
  those in progress, up to `APP_SHUTDOWN_TIMEOUT`. Messages not acked go back to their
  queues.

A queue that does not exist stops the app at startup, as a port in use does.

### Creating a consumer

In a project created `--with-messaging`, run from the project's root folder:

```bash
shipwave make consumer SendReceipt --event orders.paid
```

It creates `internal/framework/messaging/consumers/send_receipt.go`, with a test. The
consumer decodes the message into a struct of its own (for an event of the app, use its
`messaging.<Event>Message` instead) and returns `amqpx.Permanent` for a body that
cannot be decoded. `--event` is the routing key the queue is bound to, or a pattern:
`orders.*` (one word) or `orders.#` (any words). `SendReceipt`, `send_receipt` and
`send-receipt` all create `SendReceipt`, with the queue `<project>.send-receipt`. For an
event of another app, add `--from <app>` (see [Between apps](#between-apps)).

As `make grpc-service`, the command changes no existing file. It prints the rest of the
steps:

1. Declare the queue in `internal/framework/messaging/topology.go` (import `time`) and
   add it to `queues`:

   ```go
   var SendReceiptQueue = amqpx.Queue{
   	Name:     "shop.send-receipt",
   	Bindings: []amqpx.Binding{{Exchange: EventsExchange, Key: "orders.paid"}},
   	Retry:    []time.Duration{time.Second, 10 * time.Second, time.Minute},
   }

   var queues = []amqpx.Queue{SendReceiptQueue}
   ```

2. Give the consumer its fields and the use case it calls:

   ```go
   func (c *SendReceipt) Handle(ctx context.Context, d amqp.Delivery) error {
   	var msg messaging.OrderPaidMessage // an event of this app: its message
   	if err := json.Unmarshal(d.Body, &msg); err != nil {
   		return amqpx.Permanent(fmt.Errorf("decode %s: %w", d.Type, err))
   	}
   	return c.usecase.Execute(ctx, msg.OrderID)
   }
   ```

3. Register it in `registerConsumers` (`internal/framework/engine/engine.go`), importing
   `<module>/internal/framework/messaging/consumers`:

   ```go
   app.Consumers.Handle(messaging.SendReceiptQueue, consumers.NewSendReceipt(app.SendReceiptUsecase))
   ```

[shipwave-example](https://github.com/tiagocosta/shipwave-example) has a complete example:
activating an account publishes `domain.UserActivated`,
mapped to `messaging.UserActivatedMessage`, and `consumers.SendWelcomeEmail` decodes that
message and sends the welcome e-mail.

An e-mail sent by a consumer goes out at once, not through the queue of the
[background e-mails](#authentication---with-auth): the consumer needs the failure, so the
message is retried. A method added to `domain.Mailer` for such an e-mail is added to
`mail.AsyncMailer` too, calling `a.next` directly, as shipwave-example does for
`SendWelcomeEmail` (`internal/framework/mail/welcome_email.go`).

### Between apps

Two apps (or services) made with shipwave talk through the same RabbitMQ (the same vhost),
each with its own database. Each app publishes to its own exchange, `<project>.events`,
so two apps can have an event with the same name. An app that consumes the events of
another binds its own queue to that exchange. The queue, its retries and its dead letter
queue belong to the consumer, and its inbox deduplicates by the `MessageId`, a UUID made
by the publisher's outbox. The publisher does not know who consumes its events.

To consume the `orders.paid` events of the `shop` app in the `billing` app:

```bash
shipwave make consumer ChargeOrder --event orders.paid --from shop
```

`--from` is the name of the other app: the last element of its module path, which names
its exchange. Besides the steps of [Creating a consumer](#creating-a-consumer), the
command prints the exchange to declare in `topology.go`:

```go
const ShopEvents = "shop.events"

var exchanges = []string{EventsExchange, ShopEvents}

var ChargeOrderQueue = amqpx.Queue{
	Name:     "billing.charge-order",
	Bindings: []amqpx.Binding{{Exchange: ShopEvents, Key: "orders.paid"}},
	Retry:    []time.Duration{time.Second, 10 * time.Second, time.Minute},
}
```

- **Either app can start first.** Both declare `shop.events` the same way, as a durable
  topic exchange. `billing` can start before `shop` ever ran: its queue is bound from
  the start, and it keeps the events `shop` publishes while `billing` is down.
- **The consumer keeps its own copy of the contract.** The generated consumer decodes a
  struct of its own, `chargeOrderMessage`. Give it only the fields it needs, with the
  JSON names that `shop` gives them. `encoding/json` ignores the other fields, so `shop`
  can add fields without breaking `billing`. Prefer this to a module of contracts
  shared by both apps, which ties their releases together.
- **The publisher keeps its contract stable.** `shop` cannot see who reads its events.
  A test of `messaging.Encode` that fixes the exact JSON of each event catches a renamed
  field (shipwave-example's `user_messages_test.go` does this for `users.activated`). For a change
  that would break the consumers, publish a new event (`orders.paid.v2`, with its own
  `OrderPaidMessageV2`) next to the old one until the consumers move.
- **Each message says where it came from.** `AppId` is the publisher's project, and the
  copies in the retry and dead letter queues keep it.
- **Permissions.** In production, give each app its own RabbitMQ user. RabbitMQ asks for:
  - *configure* to declare an exchange or a queue;
  - *write* on the queue and *read* on the exchange to bind;
  - *write* on an exchange to publish to it (retries and dead letters go through the
    default exchange, `amq.default`);
  - *read* on a queue to consume it.

  For `billing`, that is configure `^(billing\..*|shop\.events)$`, write
  `^(billing\..*|amq\.default)$` and read `^(billing\..*|shop\.events)$`.

The messages say that something happened, and the app that publishes them does not wait
for an answer. When an app needs an answer from another, such as a price or a check
before it goes on, call it with [gRPC](#grpc-clients).

### `pkg/amqpx`

The package holds the parts that are easy to get wrong, for the app's own code:

| Function | What it does |
|----------|--------------|
| `amqpx.Dial(url, opts...)` | Connects, runs the `WithSetup` functions, and reconnects with backoff (`WithBackoff`, 0.5s doubling up to 5s, each wait between half and all of it) when the connection is lost, running them again |
| `conn.PublishConfirmed(ctx, exchange, key, msg)` | Publishes and waits for the broker's confirmation; `ErrNotConfirmed` when the broker refuses it, such as a missing exchange. Persistent unless the message says otherwise. An unroutable message is confirmed and dropped |
| `conn.Consume(ctx, queue, prefetch, handle)` | Runs `handle` on each delivery, up to `prefetch` at a time, and consumes again as soon as a reconnection is done. When `ctx` ends, it stops taking deliveries and waits for the handlers in progress. It fails when the queue does not exist |
| `conn.Fail(ctx, q, d, err)` | Sends a failed delivery to its next retry queue, or to the dead letter queue when `err` is `amqpx.Permanent` or the retries are spent. It acks the delivery only after the broker confirms the copy |
| `amqpx.Permanent(err)`, `amqpx.Attempt(d)` | Marks an error a retry would not fix; gives the attempt number of a delivery, from 1 |
| `conn.Channel()` | A new channel on the current connection; `ErrNotConnected` while reconnecting |
| `conn.Ping(ctx)` | Why the connection cannot be used: `ErrNotConnected` while reconnecting, `ErrClosed` after `Close`; nil when it is up. It does not go to the broker. The readiness of the app reports it as `messaging` |
| `amqpx.DeclareQueue(ch, q)` | Declares the queue, its bindings, its dead letter queue and its retry queues, of `q.Type` (`amqpx.Classic` or `amqpx.Quorum`, `ParseQueueType`); `RetryQueue` and `DeadLetterQueue` give their names |

## Several services

A system of a few services, each generated with shipwave: the front-end talks to one of
them, the **edge**, the only one reached from outside. The others talk to each other
directly. The example is an appointment booking system that takes a deposit, with three
services:

```
front-end ──HTTPS, access token──> accounts   the edge: users, login, the API of the front-end
                                      │
                                      ├──gRPC, mutual TLS──> bookings   the schedule and the bookings
                                      └──gRPC, mutual TLS──> billing    the deposits, the payment provider

bookings ──bookings.created──> billing     requests the deposit    (RabbitMQ)
billing  ──deposits.paid─────> bookings    confirms the booking    (RabbitMQ)
```

```bash
shipwave new github.com/acme/accounts --with-auth --with-grpc
shipwave new github.com/acme/bookings --with-grpc --with-messaging
shipwave new github.com/acme/billing --with-grpc --with-messaging
```

- **Each service has its own database.** None reads the tables of another: it asks by gRPC,
  or keeps what it needs from the events.
- **Only the edge has users and tokens.** An access token is checked against the database
  of `accounts` at each request, so a logout or a block takes effect at once, and the
  other services never see a token.
- **The edge is not a plain gateway.** It has the routes the screens need, and puts
  together in one answer what comes from several services. The rules stay with their
  owners: `bookings` decides what a booking may do, not the edge.
- **Call for an answer, publish what happened.** The edge calls when the user waits for
  the answer. The rest goes by [events](#between-apps), which wait for a service that is
  down.

Start with one app, and split it when a part needs its own release, scale or team: a
module in the same app is simpler than a service.

### Who the user is

The edge authenticates the user, and tells the others who asks in a field of the request,
such as `customer_id`. This is `proto/bookings/v1/bookings.proto`, created by
`shipwave make grpc-service bookings` in `bookings` and copied to `accounts`:

```proto
// BookingsService is called by the other services, never from outside. The
// edge authenticated the user: customer_id is who asks, and an answer has
// only what is theirs.
service BookingsService {
  rpc ListUpcomingBookings(ListUpcomingBookingsRequest) returns (ListUpcomingBookingsResponse);
}

message ListUpcomingBookingsRequest {
  uint64 customer_id = 1;
}

message ListUpcomingBookingsResponse {
  repeated Booking bookings = 1;
}

message Booking {
  uint64 id = 1;
  google.protobuf.Timestamp starts_at = 2;
  string status = 3;
}
```

`bookings` trusts the `customer_id` it gets, so two things must hold:

- **Only your services can call it.** Mutual TLS lets in only the callers with a
  certificate of the internal CA (`GRPC_SERVER_TLS_CA_FILE`). Any of them could name any
  customer, so sign certificates for your services only, and on Kubernetes let only the
  pods that call it reach the port, with a `NetworkPolicy`.
- **It is never exposed.** Only `accounts` has an Ingress. The HTTP port of the others is
  for their probes.

The service that owns the data filters it by that customer, in the query, and refuses a
request without one:

```go
// bookings: internal/framework/grpc/servers/bookings.go
func (s *BookingsServer) ListUpcomingBookings(ctx context.Context, req *bookingsv1.ListUpcomingBookingsRequest) (*bookingsv1.ListUpcomingBookingsResponse, error) {
	if req.GetCustomerId() == 0 {
		// never "the bookings of everyone"
		return nil, status.Error(codes.InvalidArgument, "customer_id is required")
	}
	bookings, err := s.listUpcoming.Execute(ctx, uint(req.GetCustomerId()))
	if err != nil {
		return nil, statusError(ctx, err)
	}

	res := &bookingsv1.ListUpcomingBookingsResponse{}
	for _, b := range bookings {
		res.Bookings = append(res.Bookings, &bookingsv1.Booking{
			Id: uint64(b.ID), StartsAt: timestamppb.New(b.StartsAt), Status: b.Status,
		})
	}
	return res, nil
}
```

### A route of the edge

`GET /api/v1/bookings` lists the bookings of the user, from `bookings`, each with the
status of its deposit, from `billing`. The domain of `accounts` says what it needs, not
where it comes from:

```go
// accounts: internal/domain/booking.go
// DepositUnknown is the status of a deposit billing could not tell now.
const DepositUnknown = "unknown"

// Booking is a booking of the bookings service, as the front-end shows it.
type Booking struct {
	ID       uint
	StartsAt time.Time
	Status   string
	// Deposit is the status of its deposit, from billing: empty without
	// one, DepositUnknown when billing did not answer.
	Deposit string
}

// BookingDirectory reads the bookings. The domain does not know it is a call
// to another service.
type BookingDirectory interface {
	ListUpcoming(ctx context.Context, customerID uint) ([]Booking, error)
}

// DepositDirectory reads the status of the deposits, by booking.
type DepositDirectory interface {
	ListStatuses(ctx context.Context, customerID uint, bookingIDs []uint) (map[uint]string, error)
}
```

The usecase decides what each failure means. Without `bookings` there is nothing to show;
without `billing`, the bookings still are:

```go
// accounts: internal/usecase/bookings.go
func (uc *ListMyBookingsUsecase) Execute(ctx context.Context, userID uint) ([]domain.Booking, error) {
	bookings, err := uc.bookings.ListUpcoming(ctx, userID)
	if err != nil {
		return nil, err // no bookings, no page
	}
	if len(bookings) == 0 {
		return bookings, nil
	}

	ids := make([]uint, len(bookings))
	for i, b := range bookings {
		ids[i] = b.ID
	}
	statuses, err := uc.deposits.ListStatuses(ctx, userID, ids)
	if err != nil {
		// the bookings are still worth showing without the deposits
		slog.WarnContext(ctx, "bookings listed without their deposits", "error", err)
	}
	for i := range bookings {
		bookings[i].Deposit = statuses[bookings[i].ID]
		if err != nil {
			bookings[i].Deposit = domain.DepositUnknown
		}
	}
	return bookings, nil
}
```

`accounts` has no rule of bookings or deposits here: its `Booking` is only what the screen
shows, and the usecase only puts the answers together. Whether a slot is free or a deposit
is refunded is decided by the service that owns it. A rule that another edge would have to
repeat does not belong in this one.

The adapters call the services with the clients `protoc` generated. `serviceError` tells a
service that is down or slow, a 503 the front-end may retry, from a failure of the app:

```go
// accounts: internal/framework/grpc/clients/errors.go
// serviceError turns the error of a call to service into one of the app. The
// service down, slow or busy is domain.ErrServiceUnavailable: a 503 the
// front-end may retry. Any other error is a failure of the app: a 500.
func serviceError(service string, err error) error {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
		return fmt.Errorf("%s: %w: %w", service, domain.ErrServiceUnavailable, err)
	}
	return fmt.Errorf("%s: %w", service, err)
}

// accounts: internal/framework/grpc/clients/bookings.go
func (d *BookingDirectory) ListUpcoming(ctx context.Context, customerID uint) ([]domain.Booking, error) {
	res, err := d.bookings.ListUpcomingBookings(ctx, &bookingsv1.ListUpcomingBookingsRequest{CustomerId: uint64(customerID)})
	if err != nil {
		return nil, serviceError("bookings", err)
	}
	bookings := make([]domain.Booking, 0, len(res.GetBookings()))
	for _, b := range res.GetBookings() {
		bookings = append(bookings, domain.Booking{ID: uint(b.GetId()), StartsAt: b.GetStartsAt().AsTime(), Status: b.GetStatus()})
	}
	return bookings, nil
}
```

The adapter of the deposits is alike, on `depositsv1.DepositsServiceClient`. The handler
takes the user from the token, never from the request:

```go
// accounts: internal/framework/http/handlers/bookings.go
// List answers GET /bookings.
func (h *BookingsHandler) List(w http.ResponseWriter, r *http.Request) {
	user, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}
	// the id comes from the token, never from the request
	bookings, err := h.listMine.Execute(r.Context(), user.ID)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	// ...answer them as JSON, with RespondSuccess
}
```

Wire it in the engine, as in [A complete gRPC example](#a-complete-grpc-example): the
clients in `initGrpcClients` (`app.dialGrpc("bookings")` and `app.dialGrpc("billing")`),
the handler in `initHandlers`, and the route beside the other protected ones:

```go
protected.GET("/bookings", handlers.Bookings.List)
```

The generated tests ask for three more lines: the route in the list of `routes_test.go`,
its path in `resourcePrefixes` there (see [Authorization](#authorization)), and the two
services in the `GRPCClients` of the `testConfig` of `engine_test.go`, as the engine does
not start without them.

### The settings

Each service has a certificate signed by the internal CA, which names its host:

```
# .env of accounts
GRPC_CLIENT_SERVICES=bookings,billing

GRPC_CLIENT_BOOKINGS_TARGET=dns:///bookings:50051
GRPC_CLIENT_BOOKINGS_TLS_CA_FILE=certs/internal-ca.crt
GRPC_CLIENT_BOOKINGS_TLS_CERT_FILE=certs/accounts.crt
GRPC_CLIENT_BOOKINGS_TLS_KEY_FILE=certs/accounts.key
GRPC_CLIENT_BOOKINGS_TIMEOUT=2s

GRPC_CLIENT_BILLING_TARGET=dns:///billing:50051
GRPC_CLIENT_BILLING_TLS_CA_FILE=certs/internal-ca.crt
GRPC_CLIENT_BILLING_TLS_CERT_FILE=certs/accounts.crt
GRPC_CLIENT_BILLING_TLS_KEY_FILE=certs/accounts.key
# short: the page goes on without the deposits
GRPC_CLIENT_BILLING_TIMEOUT=500ms

# .env of bookings; billing is alike
GRPC_SERVER_PORT=50051
GRPC_SERVER_TLS_ENABLED=true
GRPC_SERVER_TLS_CERT_FILE=certs/bookings.crt
GRPC_SERVER_TLS_KEY_FILE=certs/bookings.key
GRPC_SERVER_TLS_CA_FILE=certs/internal-ca.crt
```

The default timeout of a client is for any call; give each service the time its answer is
worth. With `billing` down or slow, the route answers within that time:

```json
{"data": [{"id": 41, "starts_at": "2027-01-15T17:00:00Z", "status": "confirmed", "deposit": "unknown"}]}
```

The request id of the front-end's request goes on to both services, so one id finds its
logs in the three. With `--with-tracing` in all of them, one trace shows the whole request,
and the events it published.

### What goes by events

Booking a time slot does not wait for the payment provider. `bookings` saves the booking as
pending and publishes `bookings.created` in the same transaction (see
[Messaging](#messaging---with-messaging)). `billing` requests the deposit from the provider,
through a client made by [`make http-client`](#http-clients), and publishes `deposits.paid`
when it is paid, which confirms the booking:

```bash
# in billing
shipwave make consumer RequestDeposit --event bookings.created --from bookings
# in bookings
shipwave make consumer ConfirmBooking --event deposits.paid --from billing
```

With `billing` or the provider down, customers still book: the events wait. The price is that
the two services agree a moment later, so the screens need the state in between
(`pending`), and a booking nobody paid for must expire. An event may arrive twice: the inbox
skips the repeated one, but send the provider an `Idempotency-Key`, such as the booking's
id, as the inbox cannot undo a charge.

### Between the services

`bookings` and `billing` do not go back through the edge to reach each other:

| The service needs to | Use | Example |
|---|---|---|
| Say that something happened | An event | `bookings.created` makes `billing` request the deposit |
| Have an answer before it goes on | gRPC, with mutual TLS | `billing` asks `bookings` whether a booking can still be canceled, before a refund |
| Read the same data of another all the time | Events, and a copy of its own | `billing` keeps the time of the booking, which came in the event |

When in doubt, use an event: with the other service down, the work waits instead of
failing. For the calls:

- **One direction only.** If `billing` calls `bookings`, `bookings` tells `billing` by
  events. Two services that call each other go down together.
- **No long chains.** Each service in the way of a request adds its latency and its
  failures.
- **Say on whose behalf.** A call made for a user has the `customer_id`. One the system
  makes on its own, such as a job that expires bookings, has no user: give it a method of
  its own, rather than accept an empty `customer_id`.
- **Mutual TLS tells that the caller is one of your services, not which one.** For a
  method only `billing` may call, check the name in its certificate, in an interceptor of
  your own.

### When one edge is not enough

- **The edge is the way in for everything:** run at least two replicas. The rate limits
  are already shared by them, in Redis.
- **Other clients need other answers**, such as a mobile app or partners: give them an edge
  of their own.
- **The front-end must call the services directly.** Each one then has to check the token:
  asking `accounts` for it, with a short cache, keeps the logout and the block almost
  immediate; a signed token (JWT) needs no call, but stays valid until it expires.
  Either one is code of your own: shipwave's tokens are made for a single edge.

## Deploy

Every project builds two images: the app, which only serves, and its migrations, which
run once per release, before the app. Both are tagged with `VERSION`, the tag of the
commit by default (`git describe`):

```bash
make docker-build VERSION=v1.2.0   # my-api:v1.2.0 and my-api-migrate:v1.2.0
make start_compose_app             # both, with the services of docker-compose.yml
make stop_compose_app
make load                          # a load test of both, with k6 (see Load testing)
```

### The image of the app

The `Dockerfile` builds a static binary (`CGO_ENABLED=0`, `-trimpath`) on
`golang:1.26` and copies it alone to
[distroless](https://github.com/GoogleContainerTools/distroless) `static-debian13:nonroot`:
no shell or package manager, only the CA certificates and the time zones, running as a
user that is not root. The app of a basic project is about 36 MB; with auth, gRPC,
messaging, tracing and metrics, about 53 MB.

- **The configuration comes from the environment.** The image has no `.env`
  (`.dockerignore` keeps it out, with `db-data/`, `tmp/` and `.git/`), and the app starts
  without one: give it the variables of `.env` as those of the container. The checks are
  the same: a project with auth stops at startup without `SMTP_HOST` when
  `DEBUG_MODE=false`, or without Redis while the rate limit is on.
- **The version of the build** goes in with `-ldflags "-X main.version=$(VERSION)"`. It
  is in the first log of the app (`msg=starting version=v1.2.0`) and, with tracing or
  metrics, in the `service.version` of the spans and the metrics. A binary built with
  `go build` or `make run` is `dev`.
- **The probes are HTTP**, `/livez` and `/readyz` (see
  [Probes](#probes-and-the-graceful-shutdown)): the image has no `HEALTHCHECK`, which
  would need a shell or curl. Docker sends SIGTERM on `docker stop`, and the app drains
  and stops as on Kubernetes.
- **The commands of the app** run in the same image: `docker run --rm my-api:v1.2.0
  roles grant ana@example.com admin` (with `--with-auth`).
- **A local shipwave.** The build only sees the project folder. When `go.mod` replaces
  shipwave with a local folder (`--shipwave-path`, see
  [Using your local shipwave](#using-your-local-shipwave-in-a-generated-project)),
  `make docker-build` vendors the dependencies first (`go mod vendor`) and removes
  `vendor/` afterwards; a `vendor/` of your own is kept. A `go.work` is ignored by the
  build, which downloads the published shipwave.

### The image of the migrations

`Dockerfile.migrate` adds `migrations/` to the official image of the
[golang-migrate CLI](https://github.com/golang-migrate/migrate/tree/master/cmd/migrate), at
the version shipwave uses. Its arguments are the command, `up` by default:

```bash
docker run --rm -e DATABASE_MIGRATE_URL='postgres://user:pass@db:5432/my_api?sslmode=disable' my-api-migrate:v1.2.0
docker run --rm -e DATABASE_MIGRATE_URL=... my-api-migrate:v1.2.0 down 1
docker run --rm -e DATABASE_MIGRATE_URL=... my-api-migrate:v1.2.0 version
```

- **The migrations are out of the app.** The image of the app has no migration tool,
  which could drop the database from any instance, and no migration runs when an
  instance starts: they run once, from this image, before the new version of the app.
- **`DATABASE_MIGRATE_URL`** is the database as golang-migrate takes it, a URL: the app
  and `shipwave migrate` read `DATABASE_HOST`, `DATABASE_USER`... instead. Escape the
  special characters of the password as in any URL (`%40` for `@`, `%3A` for `:`, `%2F`
  for `/`). In production it is a secret, as `DATABASE_PASS`. On MySQL or MariaDB:
  `mysql://user:pass@tcp(db:3306)/my_api`. Without it the image fails at once.
- `up` before the first migration has nothing to apply, as `shipwave migrate up`, where
  golang-migrate fails on an empty folder.

### Running the images with docker compose

The `app` profile of `docker-compose.yml` runs the two images with the services
(`make start_compose_app` builds them first). `docker compose up -d` still starts the
services alone, for the app run with `go run ./cmd`.

- `migrate` waits for the `postgres` service to be healthy and applies the migrations,
  with the `DATABASE_MIGRATE_URL` of `.env`, which names that service.
- `app` starts once `migrate` exited successfully (and RabbitMQ is healthy, with
  `--with-messaging`), with the variables of `.env` and the hosts of the services in
  place of `localhost`: `DATABASE_HOST=postgres`, `REDIS_HOST=redis:6379`, and
  `rabbitmq`, `jaeger` and `prometheus` when the project uses them. It is on
  `http://localhost:4000` (`HTTP_SERVER_PORT`), and has 30 seconds to stop.
- The profile uses the `postgres` service. With `DATABASE_TYPE=mariadb`, change
  `DATABASE_HOST`, `DATABASE_PORT` and the `depends_on` of `migrate` to `mariadb`, and
  `DATABASE_MIGRATE_URL` to its `mysql://` URL.

### Load testing

`make load` measures the app with [k6](https://grafana.com/docs/k6/), in steps of a
constant rate, on the images of `make docker-build`:

```bash
make load                                     # smoke: 50, 100 and 200 requests/s, 30s each
make load SCENARIO=smoke RATES=100,500 STEP=60 P99_MS=50
make load SCENARIO=read                       # with --with-auth: login, read and refresh too
make load-down                                # removes the stack and its volumes
```

```text
scenario smoke: 20, 50 requests/s, 5s each; limits p99 < 500 ms, failures <= 1%

step  rate/s    request    count   p50 ms   p95 ms   p99 ms  2xx/3xx      429      4xx      5xx  no resp
   0      20      livez       51      0.9      1.4      1.8       51        0        0        0        0
   0      20     readyz       50      1.9      2.4      2.8       50        0        0        0        0
   1      50      livez      126      0.8      1.3      1.8      126        0        0        0        0
   1      50     readyz      125      1.6      2.4      2.8      125        0        0        0        0

ok: every step within the limits
```

- **A stack of its own.** `loadtest/compose.yaml` changes `docker-compose.yml` for a
  compose project apart, `<project>-load`: its containers and volumes are not those of
  `docker compose up`, so the load never touches the data of the development, and it
  publishes no port, as k6 runs in the same network as the app. Both stacks can run at
  once.
- **The settings of production.** The app reads `deploy/k8s/config.env` (no debug mode,
  JSON logs, `LOG_REQUESTS=failed`...) and `loadtest/load.env`, the few that differ: the
  passwords of the services of `docker-compose.yml`, no TLS to the database, and the
  private networks as trusted proxies, so the `X-Forwarded-For` of each virtual user is
  its IP. Never `.env`, which has the passwords of the machine. Its CPUs are limited to
  `LOAD_APP_CPUS` (2), so a run compares with the next.
- **Steps and limits.** `RATES` are the requests a second of each step, of `STEP`
  seconds, one after the other; empty, the steps of the scenario. A step fails when its p99 is over `P99_MS` (500) or more
  than `MAX_ERROR_RATE` (0.01) of its requests fail on the server's side, a 5xx or no
  response; then `make load` fails too, which a CI can use. A 429 of the rate limit or
  another 4xx has its column and is no failure. The data of k6 for the run is written to
  `loadtest/results/<scenario>-<time>.json`, out of git.
- **The scenarios** are the scripts of `loadtest/k6`. `smoke` alternates `/livez`, the
  HTTP stack alone, and `/readyz`, which also pings the database and Redis. For your
  routes, copy `custom.js.example` to `loadtest/k6/<name>.js` and run
  `make load SCENARIO=<name>`: `lib.js` has the steps, the record of each response by
  name, the wait for the app, a random client IP and the summary.
- **The scenarios of the auth** (`--with-auth`) log in the users of
  `loadtest/seed/users.sql`: 2000 active accounts, `load-1@example.com` to
  `load-2000@example.com`, with the password `Load-test-123`, hashed with bcrypt at the
  cost of the app when the project is created. The `seed` service of the stack adds
  them after the migrations and before the app; it adds only those missing, so it runs
  on each `make load`. The SQL is the same on PostgreSQL, MySQL and MariaDB. `auth.js`
  has their requests: `login`, `refresh`, `me` and the sessions of a run.

  | Scenario | Requests | Steps by default |
  |---|---|---|
  | `login` | `POST /auth/login` of a user at random | 1, 2, 4/s |
  | `read` | `GET /users/me` with the access tokens of 50 users logged in before the steps | 50, 100, 200/s |
  | `refresh` | `POST /auth/refresh`, each virtual user rotating the token of its own user, logged in before the steps | 20, 50, 100/s |

  A login costs a hash of bcrypt, about 0.2s of CPU: the app hashes a few at once
  (`PASSWORD_HASH_CONCURRENCY`, half the CPUs) and answers 503 `SERVER_BUSY` past
  `PASSWORD_HASH_WAIT`, so the steps of `login` are low; raise them to find where the
  503s start. Each request has a client IP of its own, so the limit per IP is not
  reached; the limit per account counts the wrong passwords alone, and its 429s have
  their column. The sessions of a run are of users from one at random, so a run after
  another logs in others. An access token lasts `ACCESS_TOKEN_TTL` (15m): a `read`
  longer than that gets 401s. The refresh tokens also come in the body
  (`REFRESH_TOKEN_TRANSPORT=both` in `load.env`), as the cookie of production is
  `Secure` and the stack has no HTTPS.
- **What the numbers say.** k6 and the app share the machine, so the numbers compare a
  version with the next one (a pool, a cost of bcrypt, an index), not the capacity of
  production, which depends on its machines, replicas and database. The stack uses the
  `postgres` service, as the `app` profile.

### CI

`.github/workflows/ci.yml` runs on GitHub Actions, on each push to `main` and each pull
request:

1. `make ci`, the checks of the project, which also run before a push:

   | Command | Checks |
   |---------|--------|
   | `make lint` | gofmt, `go vet` and modernize, the analyzer behind the hints of gopls (not on the `.pb.go` of the gRPC code) |
   | `make vuln` | govulncheck: the known vulnerabilities the code reaches, in Go and in the dependencies |
   | `make ci` | both, then `go test -race` |

   The tools go to `tmp/tools`, at the versions of the Makefile. The tests of the
   repositories run on databases in containers, with the Docker of the runner.
2. `make docker-build`, once `make ci` passes: the images of the app and of its
   migrations, tagged `sha-<commit>`.
3. On a tag `v*`, such as `v1.2.0`, the push of both to the GitHub Container Registry,
   with the token of the run: `ghcr.io/<owner>/<repository>:v1.2.0` and
   `ghcr.io/<owner>/<repository>-migrate:v1.2.0`, private at first (the settings of each
   package change it).

```bash
git tag v1.2.0 && git push origin v1.2.0
```

- The CI uses the Go of the Dockerfile (`GO_VERSION`, 1.26) at its last patch, which has
  the fixes govulncheck looks for: change both together. `make vuln` on a machine with
  an older patch of Go reports the vulnerabilities of its standard library: update Go.
- The `replace` of `--shipwave-path` names a folder of the machine, out of the reach of
  the runner: the CI needs `shipwave` as a published module.

### Kubernetes

`deploy/k8s` has the manifests of the app, applied with the kustomize of `kubectl`, on
the cluster of its current context. The cluster provides the database, Redis (and
RabbitMQ, with `--with-messaging`) and, in front of the Service, the ingress, which
terminates HTTPS.

| File | What it is |
|------|------------|
| `deployment.yaml` | The app: 2 replicas, rolled out one at a time without going below them; `/readyz` and `/livez` as its probes; a CPU request of 500m (a login takes ~0.2 s of CPU) and no CPU limit; `GOMEMLIMIT` from the memory limit; as the nonroot user, on a read-only filesystem, without capabilities or the token of the cluster |
| `service.yaml` | Its address in the cluster, `http://<name>` (and `<name>:50051`, with gRPC) |
| `pdb.yaml` | A drain of the nodes leaves one pod running |
| `config.env` | The settings of `.env`, with the values of production (`DEBUG_MODE=false`, logs in JSON, `COOKIE_SECURE=true`, `APP_SHUTDOWN_DELAY=5s`...), in a ConfigMap |
| `secrets.env.example` | The passwords (`DATABASE_PASS`, `REDIS_PASSWORD`, `SMTP_PASSWORD`, `RABBITMQ_URL`), for a Secret |
| `migrate/job.yaml` | The Job of the migrations: the image of `Dockerfile.migrate`, run once, with the `DATABASE_MIGRATE_URL` of `migrate/secrets.env.example`, which the app never sees |

```bash
cp deploy/k8s/secrets.env.example deploy/k8s/secrets.env                  # then fill them in
cp deploy/k8s/migrate/secrets.env.example deploy/k8s/migrate/secrets.env
make k8s-deploy IMAGE=ghcr.io/acme/my-api VERSION=v1.2.0
```

- `make k8s-deploy` runs `make k8s-migrate` first: it deletes the Job of the last run,
  starts the new one and waits for it, with its logs. When the migrations fail, it
  stops there and the app keeps its version. When the pod of the Job cannot start, such
  as with an image the cluster cannot pull (`ImagePullBackOff`, a wrong `VERSION`), it
  fails at once, with the image and the reason, and deletes that Job, instead of waiting
  for its deadline (10 minutes). Then it applies the app with the images
  `IMAGE:VERSION` and waits for its pods to be ready. The images come from
  `make docker-build`, pushed to a registry the cluster pulls from (the CI pushes
  them on a tag). `make k8s-delete` removes everything, by the label
  `app.kubernetes.io/part-of`.
- The `secrets.env` files are out of git (`.gitignore`) and of the images
  (`.dockerignore`). A change in `config.env` or `secrets.env` creates a ConfigMap or
  Secret of a new name, which rolls the pods out again.
- A failed migration is not retried (`backoffLimit: 0`): it leaves the database
  dirty, see [Migrations](#migrations).
- `config.env` points to the services `postgres` and `redis` of the namespace, with
  `DATABASE_SSL_MODE=require`: change them to the addresses of yours. The database of
  the cluster limits the connections: the replicas times `DATABASE_MAX_OPEN_CONNS` stay
  below its `max_connections`.
- With gRPC, its server is on `50051`, without TLS inside the cluster: for TLS, mount
  the certificate from a Secret and set `GRPC_SERVER_TLS_*`.

## Working on the project

### Tests

```bash
make test       # or: make coverage / make cover
make lint       # gofmt, go vet and modernize
```

- The tests use [testify](https://github.com/stretchr/testify) suites.
- The CI of the repository (`.github/workflows/ci.yml`) runs `make lint`, the tests and
  `make test_e2e` on each push to main, each tag and each pull request. `make test_e2e`
  stops after `E2E_TIMEOUT` (15m); raise it on a slower machine.
- `make lint` fails on a file gofmt would change and on the reports of
  `go vet`, and of [modernize](https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/modernize),
  the analyzer behind the editor's "modernize" hints (such as `errors.AsType` or
  `slices.Contains`). Its version is pinned in the `Makefile`. The templates are Go only
  once they are rendered, so `make test_e2e` runs modernize on the projects it
  generates.
- `make test_e2e` runs the end-to-end tests: they build the real `shipwave`,
  generate a basic project and an auth project with entities, handlers and middlewares,
  plus a basic and an auth project for the `chi` and `gin` routers and a basic and an auth
  project `--with-grpc`, plus a project `--with-messaging` and one with auth, gRPC and
  messaging, plus a basic project `--with-tracing` and one with auth and gRPC, plus a
  basic project `--with-metrics` and one with auth, gRPC and tracing, and run `go build`,
  `go vet`, `go test`, a gofmt check and modernize on them.
  They also check that the projects without `--with-grpc` do not depend on gRPC (nor
  those without `--with-tracing` on OpenTelemetry, nor those without `--with-metrics`
  on the metrics, nor a project with metrics only on the tracing or gRPC), and run
  `make proto` and `make grpc-service`, building and testing the new service registered
  with the lines the command prints (when protoc is installed), and `make http-client`,
  wiring the client in the engine and its test with the printed lines. They run `make consumer`
  the same way, for an event of the app and one of another (`--from`), declaring the
  exchange and the queues and registering the consumers with the printed lines, and
  `make entity` in a project of each router, with and without the auth, pasting the
  lines it prints in the engine, the routes and the routes test. With Docker, they also
  run the messaging project against real PostgreSQL and RabbitMQ containers: an event
  of a rolled-back transaction is not published, and the committed ones reach a queue in
  order, with their properties; a consumer runs once per message, even one delivered
  twice, retries a failure and dead-letters a domain error. Two apps, each with its own
  database, talk through the same broker. `mbilling` consumes the events of `mshop` with
  a consumer made by `make consumer --from mshop`. It starts first and stops, `mshop`
  publishes, and `mbilling`, back up, processes each event once. The tracing project runs against a real Jaeger: a
  request sent with a `traceparent` reaches Jaeger, at shutdown, as a span of that trace
  named after its route, and the request log carries its `trace_id`. The basic metrics
  project runs against a real Prometheus with its OTLP receiver: at shutdown, its requests
  reach Prometheus by route and status code, the probes do not, and the runtime metrics
  and the pool of a real PostgreSQL come along. A project `--with-messaging
  --with-metrics` runs against PostgreSQL, RabbitMQ and Prometheus: an event left in the
  outbox with the broker away is measured with its age, and, with the broker back, its
  publishing is measured by event, and the outbox is empty again. A project
  `--with-messaging --with-tracing` runs against PostgreSQL, RabbitMQ and Jaeger: an
  event published in a span reaches a consumer whose handler runs in the same trace, and
  Jaeger shows the chain request → `INSERT outbox`, `publish` → `process` → `INSERT inbox`.
  The basic project runs on a PostgreSQL container: `/readyz` answers 503 once the
  database stops while `/livez` still answers 200, and on SIGTERM the app drains for
  `APP_SHUTDOWN_DELAY`, still serving, before it stops. The basic project and the one
  with auth, gRPC and messaging build their images with `make docker-build` and run
  them with the `app` profile of their `docker-compose.yml` (without the ports and the
  folders of the machine): the migrations run once from their image, then the app is
  ready on the services, as a user that is not root, with the version of the build in
  its first log, and stops cleanly. The workflow of the CI passes actionlint, and its
  step that names the images gives the tag, or `sha-<commit>`, and a lowercase name.
  `make lint` passes on the basic project and fails on a file out of gofmt or a
  modernize hint, but not on one in a `.pb.go`; `make vuln` runs govulncheck, whose
  findings, which depend on the Go of the machine, are logged; `make ci` passes
  without it, the tests with the race detector included. The basic project and the one
  with auth, gRPC and messaging are deployed with `make k8s-deploy` on a cluster of
  kind, with a kubeconfig of its own, beside a PostgreSQL and a Redis: the Job of the
  migrations runs first, then the pods are ready, with the version in their first log,
  in JSON; a second version runs the migrations again and replaces the pods; a
  migration that fails stops the deploy and leaves the app as it was; and
  `make k8s-delete` leaves nothing behind. The generated
  projects point to the local `shipwave` module, so the current templates and packages
  are tested, including the tests that come with the generated project. They are slower
  and need the dependencies in the Go module cache or network access, so `make test` does
  not run them.
- The CLI tests generate projects in temp folders, with a fake `go` binary in `PATH`, so
  they do not run the real `go mod` or need the network. They also check conventions of
  the generated code: every handler, usecase and middleware `X` has its constructor named
  `NewX`; every sentinel error (`ErrX = errors.New(...)`) is mapped in `response.go`; every
  GORM repository query starts from `conn(ctx, r.db)`; no handler sends a bare string
  or an ad hoc map as data instead of using `RespondMessage`; and the repository tests
  run on a container of the project's database. The templates render valid Go for each
  database.
- The generated project comes with its own tests, besides those of the handlers and
  usecases: its configuration (defaults, every setting, invalid values, and that the
  project's `.env` loads), its HTTP server (middlewares, timeouts, recovery, graceful
  shutdown), and the engine (every handler, middleware and usecase gets its dependencies;
  the probes report the services of the app; the drain answers 503 on `/readyz` for
  `APP_SHUTDOWN_DELAY` while the routes are still served; shutdown waits for the running
  requests up to `APP_SHUTDOWN_TIMEOUT`). With
  `--with-grpc`, also the gRPC server (health, drain, recovery, limits, shutdown) and the gRPC
  clients (their settings, created with their options and closed); with both flags, the
  authentication of the gRPC calls (a service without a rule stops `Serve`, protected
  unary calls and streams, the token validated by the auth middleware).
- The `cli/migrations` tests run the migrations on PostgreSQL, MySQL and MariaDB
  containers, each test on a new database, with the migrate URL of `database.Settings`,
  as `shipwave migrate` does: up, down, steps, a file of many statements, `force` back
  from a failed migration, and `force <version>` on tables created by hand, on a dirty
  database and with a version no migration has. They need Docker, and are skipped
  without it.
- The `pkg/ratelimit` tests run the limiter on [miniredis](https://github.com/alicebob/miniredis),
  with a clock the test moves (the burst, one request back every interval, refused
  requests not counting, keys and their expiry), and on a Redis container, where its Lua
  script runs on the real Redis with the real clock, and 50 concurrent requests get no
  more than the limit. The container tests need Docker, and are skipped without it.
- The `pkg/amqpx` tests run against a RabbitMQ container
  ([testcontainers](https://golang.testcontainers.org/)), including a dropped connection
  while publishing and consuming, the prefetch, the graceful stop, and the retry and
  dead letter queues. They need Docker, and are skipped without it.
- The `pkg/database` tests open PostgreSQL, MySQL and MariaDB containers (the images of
  the repository tests of the generated projects) as the apps do, with the DSN and the
  migrate URL of `database.Settings`: with a password that has a space, quotes, a
  backslash, `@`, `/`, `?` and `#`; the sessions in UTC, even on a database whose own
  zone is not; the times read as `time.Time`; a wrong password failing without the
  password in the error; a migration of two statements going up and down through
  golang-migrate; and the pool: a query past the open limit waiting for a free
  connection, the idle limit, and the connections replaced after their lifetime and
  closed after their idle time; and `Ping`, which the readiness uses, waiting for a free
  connection up to its deadline. They need Docker, and are skipped without it.

### Changing the CLI

The code templates live in `cli/templates/` and are embedded in the binary with
`go:embed`, so **you have to rebuild the CLI** after editing them:

```bash
make install_cli        # installs ~/go/bin/shipwave
make build_cli          # or builds bin/shipwave, to try it without installing it
```

Suggested flow: change the template, rebuild, generate a throwaway project with
`shipwave new --shipwave-path ...` (see below) and run its tests.
`make test_e2e` does all of this automatically.

### Using your local shipwave in a generated project

A generated project depends on `github.com/tiagocosta/shipwave`. By default Go downloads
the published version of that module, so a project generated while you work on the
packages or the templates would not see your local changes, and `shipwave new` could
even fail in its `go mod tidy` step when the published version does not match the
templates.

**New projects: `--shipwave-path`.** Give `shipwave new` the folder of your clone of
shipwave. The CLI adds a `replace` directive to the project's `go.mod` right after
`go mod init`, so `go mod tidy` and `--with-auth` use your local code:

```bash
shipwave new github.com/your-user/my-api --with-auth --shipwave-path /path/to/shipwave
cd my-api
go build ./... && go test ./...
```

A relative path is relative to the folder where you run the command, and the folder must
hold the `go.mod` of `github.com/tiagocosta/shipwave`. The end-to-end tests use this flag,
and shipwave-example has the same `replace`, with the relative path `../shipwave`.

**Existing projects: a `replace` by hand.** To point a project created without the flag
to your clone:

```bash
cd my-api
go mod edit -replace github.com/tiagocosta/shipwave=/path/to/shipwave
go mod tidy
```

Either way, the `replace` is saved in `go.mod`: remove it before publishing the project,
with `go mod edit -dropreplace github.com/tiagocosta/shipwave`.

**Alternative: a Go workspace.** A [`go.work`](https://go.dev/ref/mod#workspaces) leaves
`go.mod` untouched and lets your editor navigate between the project and shipwave.
Create it in a folder outside the `shipwave` clone, next to the project, and do not
commit it:

```bash
cd ~/dev                                    # the folder that holds my-api
go work init ./my-api /path/to/shipwave
cd my-api && go build ./... && go test ./...
```

The workspace only applies to commands run inside that folder, and `go mod tidy` ignores
it.

## Status and known limitations

The project is under active development: see `shipwave version` for the version you run.

- Supported databases: PostgreSQL, MySQL and MariaDB (MariaDB uses the MySQL templates).
- `make consumer`, `make grpc-service` and `make http-client` do not edit the topology,
  the engine or `.env`: they print the lines to add.
- The HTTP server reads its TLS certificate at startup and does not reload it: restart
  the app after renewing it, or let a proxy hold the certificate.
- The rate limit covers the HTTP routes. The gRPC methods have no limit per IP; a
  usecase that counts attempts (the login, the e-mails) limits them on any transport.
- The login limit per account can lock its owner out: someone who knows an e-mail can
  spend its attempts, and the right password then gets 429 until the period ends. The
  limit is low on purpose (5 every 15 minutes); raise `RATE_LIMIT_LOGIN_PER_ACCOUNT` if
  that matters more than slowing down guesses.
