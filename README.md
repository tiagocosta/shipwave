# shipwave

**Production-ready Go services, from the first command to the deploy.**

[![CI](https://github.com/tiagocosta/shipwave/actions/workflows/ci.yml/badge.svg)](https://github.com/tiagocosta/shipwave/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/tiagocosta/shipwave.svg)](https://pkg.go.dev/github.com/tiagocosta/shipwave)
[![Go](https://img.shields.io/badge/go-1.26+-00ADD8?logo=go)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

shipwave generates Go backend services that are ready for production from day one.
Authentication, APIs, messaging, observability, deployment and load tests come
included, and every part ships with its tests.

```bash
shipwave new github.com/acme/orders --with-auth --with-grpc --with-messaging
```

That one command gives you a service you can run, test, load-test and deploy to
Kubernetes. Your team then spends its time on the product, not on the plumbing every
service needs.

## Why shipwave

- **Production concerns are solved, and tested.** Most of a backend's risk sits in the
  same places: authentication, retries, partial failures, overload, and visibility in
  production. shipwave handles them with patterns that are known to hold, such as the
  transactional outbox, rate limits, circuit breakers and readiness probes. Each one is
  checked by tests that run against real databases and brokers.
- **You own the code.** The generated service is plain, idiomatic Go in your repository,
  laid out in Clean Architecture. There is no runtime or framework to lock you in:
  change anything. The few parts that are easy to get wrong or that matter for security
  live in small packages of the [kit](https://pkg.go.dev/github.com/tiagocosta/shipwave),
  so a fix reaches every service with `go get -u`.
- **Everything is measured.** Each project comes with `make load`: k6 runs against the
  service's production image, on a stack of its own, and the run fails when the latency
  or the errors cross the limits you set.

## What a generated service includes

| Area | What you get |
|---|---|
| **HTTP API** | `net/http`, chi or gin; request validation; consistent JSON errors; pagination; CORS; request ids |
| **HTTP clients** | Clients for the APIs the service calls, configured per service: base URL, timeout, token, TLS, retries only of the requests safe to repeat, a circuit breaker, errors by category, and `make http-client` to add one |
| **Authentication** (`--with-auth`) | Sign-up with e-mail activation, login with access and refresh tokens, sessions per device, password reset and change, account deletion |
| **Authorization** | Roles, and an admin API to list, block and manage users, with an audit trail of the admin actions |
| **gRPC** (`--with-grpc`) | A gRPC server with an authentication rule per service, mutual TLS, clients with deadlines, and `make grpc-service` to add a service |
| **Messaging** (`--with-messaging`) | RabbitMQ with a transactional outbox and an idempotent inbox, retries, dead letter queues, quorum queues, and events between services |
| **Resilience** | Rate limits per IP and per account, shared by every replica; a bounded password hasher that answers 503 instead of piling up; circuit breakers on Redis and on the services called; a broker connection that recovers on its own; graceful shutdown |
| **Data** | PostgreSQL, MySQL or MariaDB through GORM and `database/sql`; versioned migrations; transactions across repositories; a configurable connection pool |
| **Observability** | Structured logs (`slog`) with request ids; OpenTelemetry tracing (`--with-tracing`) and metrics (`--with-metrics`) across HTTP, the services called, gRPC, the database, Redis and the messaging |
| **Delivery** | Distroless images for the app and its migrations, a GitHub Actions CI, and Kubernetes manifests with probes, a disruption budget and a migrations Job |
| **Load testing** | `make load` with k6: smoke, login, authenticated reads and token refresh scenarios, plus your own |

Generators keep it growing the same way: `shipwave make entity`, `make consumer`,
`make grpc-service`, `make http-client` and `make migration` add code that follows the
same layout, with its tests.

## Proof, not promises

- **Tests at every level.** The CLI and the kit have more than 800 tests, which run
  against real PostgreSQL, MySQL, MariaDB, Redis and RabbitMQ containers where it
  matters. Every generated project ships with its own suite. There, the repositories,
  the outbox, the inbox and the transactions run against a real container of the
  project's database, with its own migrations applied.
- **End-to-end.** The end-to-end suite builds the real CLI and generates projects for
  each combination of flags and routers. It builds, vets, lints and tests each of them,
  and runs them against real PostgreSQL, RabbitMQ, Jaeger and Prometheus. It also runs a
  load test on them and deploys one to a Kubernetes cluster (kind).
- **Under load.** These are the `make load` scenarios of a generated service with the
  app limited to 2 CPUs, and k6 on the same laptop. Every response was a success:

  | Scenario | Rate | p99 latency |
  |---|---|---|
  | Read the signed-in user (`GET /users/me`) | 200 requests/s | about 5 ms |
  | Rotate a refresh token (`POST /auth/refresh`) | 100 requests/s | about 9 ms |
  | Log in (`POST /auth/login`, bcrypt cost 12) | 4 requests/s | about 370 ms |

  The login is slow on purpose: hashing passwords is what protects them. It scales with
  CPUs and replicas, and past its capacity the service answers 503 instead of slowing
  everything down.

## Quick start

```bash
go install github.com/tiagocosta/shipwave@latest

shipwave new github.com/your-user/my-api --with-auth
cd my-api
make start_compose        # PostgreSQL, Redis and MariaDB in Docker
shipwave migrate up
make run                  # the API on http://localhost:4000

shipwave make entity car  # entity, repository, usecases and handlers, with tests
make load                 # the smoke load test
```

## Architecture

```mermaid
flowchart LR
    clients([Clients]) -- HTTP / gRPC --> framework
    broker[(RabbitMQ)] -- events --> framework
    subgraph service [Generated service]
        framework["framework<br/>servers, handlers, consumers,<br/>repositories, outbox relay"] --> usecase --> domain
    end
    framework --> db[(PostgreSQL / MySQL)]
    framework --> redis[(Redis)]
    framework -- outbox --> broker
    framework -. OTLP .-> telemetry([Tracing and metrics])
```

Dependencies point inwards: `framework` → `usecase` → `domain`. The domain knows nothing
about HTTP, SQL or RabbitMQ, so the business rules are tested on their own, and a
transport or a database can change without touching them.

## See it grown

[shipwave-example](https://github.com/tiagocosta/shipwave-example) is a service generated
with `--with-auth --with-grpc --with-messaging` and grown with features of its own: a
welcome e-mail sent through the messaging, gRPC services for other services and for the
signed-in user, and a test that holds the contract of its events.

## Stack

Go 1.26 · `net/http`, [chi](https://github.com/go-chi/chi) or [gin](https://github.com/gin-gonic/gin) ·
[grpc-go](https://github.com/grpc/grpc-go) · PostgreSQL ([pgx](https://github.com/jackc/pgx)),
MySQL and MariaDB with [GORM](https://gorm.io) · [golang-migrate](https://github.com/golang-migrate/migrate) ·
Redis · RabbitMQ · [OpenTelemetry](https://opentelemetry.io) · [k6](https://grafana.com/docs/k6/) ·
Docker · Kubernetes · GitHub Actions

## Documentation

[The shipwave guide](docs/guide.md) covers everything in detail:

- [Installing](docs/guide.md#installing-the-cli) and [using the CLI](docs/guide.md#using-the-cli)
- [The generated project](docs/guide.md#generated-project-layout)
- [Authentication](docs/guide.md#authentication---with-auth) and [configuration](docs/guide.md#configuration-env)
- [gRPC](docs/guide.md#grpc-server), [messaging](docs/guide.md#messaging---with-messaging),
  [tracing](docs/guide.md#tracing---with-tracing) and [metrics](docs/guide.md#metrics---with-metrics)
- [Deploy](docs/guide.md#deploy) and [load testing](docs/guide.md#load-testing)
- [Status and known limitations](docs/guide.md#status-and-known-limitations)

## Work with me

shipwave is built by Tiago Silva, a backend engineer with 15+ years in production:
the last 14 on a mission-critical federal budgeting platform, maintaining its Java
monolith and building the Go microservices that are replacing it.

I take on freelance work in Go and Java backends:

- New REST or gRPC services, tested and ready to deploy
- Migrating a Java monolith to Go microservices, step by step
- Performance and reliability: PostgreSQL, caching, messaging, observability

[Hire me on Upwork](https://www.upwork.com/freelancers/~015898f192a3d339e3)

## License

shipwave is released under the [MIT License](LICENSE).

The code the CLI generates belongs to whoever generates it: use, change and license it
as you like. A generated project imports packages of the shipwave kit
(`github.com/tiagocosta/shipwave/pkg/...`), which stay under the MIT License; keep its
notice if you copy them, for example with `go mod vendor`.
