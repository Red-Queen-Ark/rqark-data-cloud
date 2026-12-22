# Architecture Overview

`rqark-data-cloud` is the identity and storage service of the RQArk Ecology System: it owns accounts, groups, API keys, and the per-account data every rqark application keeps — agents, providers, sessions, projects, tasks, todos, memory, SOPs, skills and usage. It is a single Go HTTP service that fronts a Postgres database and a Redis instance, and it is the only place in the ecosystem that holds passwords and provider credentials.

## 1. Project Structure

```
rqark-data-cloud/
├── cmd/
│   ├── server/                       Service entrypoint (config, migrate, routes, serve)
│   └── createsuperuser/              Cold-start CLI that writes the first superuser
├── internal/
│   ├── api/                          HTTP handlers (one file per resource) + router.go
│   │   └── internal/                 Internal task claim/finalize routes, excluded from swagger
│   ├── config/                       Environment settings, Postgres and Redis clients
│   ├── middlewares/                  Auth, API key, superuser, internal token guards
│   ├── repository/                   GORM models and query helpers
│   ├── service/                      Business rules, scheduler, claim transactions, mailer
│   │   └── templates/                Password reset mail templates
│   ├── utils/                        Tokens, API key hashing, pagination, error envelope
│   └── version/                      Build version injected at link time
├── docs/                             Generated Swagger/OpenAPI spec (committed)
├── _docs/                            Hand-written per-resource documentation
├── docker/                           dockerfile (multi-stage image build)
├── .github/workflows/                Release image workflow
├── .gitea/                           PR template
├── .env                              Local/default environment file
├── docker-compose.yml                Local stack: pgsql, redis, server
├── docker-compose.production.yml     Production stack on external network
├── go.mod / go.sum                   Module definition and dependencies
├── AGENTS.md                         Repository rules for agents
├── CONTRIBUTING.md                   Commit, branch, PR and release rules
├── README.md                         Project overview and setup
└── LICENSE                           MIT License (RedQueenArk)
```

## 2. High-Level System Diagram

```
                         ┌────────────────────────────────────────────┐
                         │  Reverse proxy (public address, TLS)       │
                         │  (deployment-provided, outside this repo)  │
                         └───────────────────┬────────────────────────┘
                                             │
   rqark-app cloud client ──┐                │ HTTP
   rqark-task worker ───────┤                ▼
   rqark-agent-cloud        │   ┌────────────────────────────────────┐
   rqark-tui / web-ui       └──▶│      rqark-data-cloud (Go, gin)    │
                               │                                    │
                               │  /api/*            (bearer/API key) │
                               │  /api/internal/*   (X-Internal-Token)│
                               │  /api/swagger.*    (public spec)   │
                               │  /swagger/*        (Swagger UI)     │
                               │                                    │
                               │  layers: api ─▶ service ─▶ repository│
                               └───┬────────────────┬───────────────┘
                                   │                │
                                   ▼                ▼
                         ┌─────────────────┐  ┌──────────────────────┐
                         │  PostgreSQL     │  │  Redis               │
                         │  (gorm)         │  │  refresh tokens      │
                         │  users, groups, │  │  password reset      │
                         │  agents,        │  │  tokens              │
                         │  providers,     │  └──────────────────────┘
                         │  sessions,      │
                         │  tasks/runs,    │  ┌──────────────────────┐
                         │  usage_logs,    │  │  SKILLS_PATH volume  │
                         │  ... tables     │◀─┤  <name>.zip archives │
                         └─────────────────┘  └──────────────────────┘

   Outbound from the service:
   - POST /api/chat  ──▶  Provider api_base + /chat/completions (API key added server-side)
   - Password reset mail ──▶ console log | SMTP server | dropped (EMAIL_BACKEND)
```

## 3. Core Components

### 3.1 HTTP API Layer (`internal/api`)

- **Description**: Gin handlers, one file per resource, registered by `internal/api/router.go`. Parses requests, binds JSON, maps service/repository errors to an error envelope (`utils.Abort`). `internal/api/internal/` holds the claim/finalize endpoints deliberately kept out of the public spec.
- **Technologies**: Go, `github.com/gin-gonic/gin`, `github.com/swaggo/gin-swagger`.
- **Deployment**: Compiled into the `server` binary; gin's `r.Run()` reads `PORT` from the process environment and falls back to `8080` when unset (not parsed by `internal/config/setting.go`); the committed `.env` sets `PORT=7302`, which compose passes into the container.

Route groups:

| Group | Guard | Notes |
| --- | --- | --- |
| `/api/ping`, `/api/version`, `/api/system/config` | none | Public health/config/version |
| `/api/swagger.json`, `/api/swagger.yml`, `/swagger/*` | none | OpenAPI spec and UI |
| `/api/auth/*` | none | login, refresh, register, forgot-password, reset-password |
| `/api/agents`, `/api/providers`, `/api/sessions`, `/api/projects`, `/api/tasks`, `/api/todos`, `/api/memory`, `/api/sops`, `/api/skills` (read/download), `/api/chat`, `/api/user-config`, `/api/agent-defaults`, `/api/usage`, `/api/groups` (read) | bearer token or API key | User data |
| `/api/users/me*` | bearer token or API key | Self-service |
| `/api/users` (admin), `/api/groups` (write), `/api/api-keys`, `/api/system-config` (write), `/api/skills` (upload/delete) | bearer token only (+ superuser where noted) | Admin/management |
| `/api/internal/tasks/claim`, `/api/internal/tasks/:task_uuid/runs/:run_uuid` | `X-Internal-Token` | Excluded from swagger |

API conventions (from `AGENTS.md`): user-owned collections (`agents`, `providers`, `sessions`, messages) are returned unpaginated as JSON arrays; management listings (`api-keys`, `users`, `groups`) return `utils.Page` (`{ items, total, limit, offset }`); single resources at `GET /{uuid}`; cross-user access answers `404`.

### 3.2 Auth & Middleware (`internal/middlewares`, `internal/utils`)

- **Description**: `Auth` verifies a JWT bearer access token and loads the user; `AuthOrAPIKey` accepts either an access token or an `rqark-` prefixed API key. `RequireSuperuser` gates admin routes. `InternalToken` compares `X-Internal-Token` in constant time and rejects every call if `INTERNAL_TOKEN` is empty. Run-scoped tokens (`scope: run`) are limited to their own session via an explicit route whitelist (`runScopeRoutes`, `runScopeUnboundRoutes`).
- **Technologies**: Go, `github.com/golang-jwt/jwt/v5` (HS256), `crypto/subtle`.
- **Deployment**: In-process gin middleware.

### 3.3 Service Layer (`internal/service`)

- **Description**: The rules layer. Decides ownership, visibility (e.g. `is_public` agents/providers), validation, pagination and side effects. Includes the task claim transaction (`tasks_claim.go`, `SELECT ... FOR UPDATE SKIP LOCKED`), the stale-run sweep, cron/interval next-run computation (`scheduler.go`, `robfig/cron/v3` with embedded `time/tzdata`), the asynchronous usage recorder, the event pruner (`PruneExpiredEventsEvery`, 24h), the skill archive handler, and the mailer abstraction.
- **Technologies**: Go, `robfig/cron/v3`, `gorm.io/gorm`, `gopkg.in/yaml.v2`.
- **Deployment**: In-process, started by `cmd/server/main.go`.

### 3.4 Repository Layer (`internal/repository`)

- **Description**: GORM model structs and query helpers. Every helper receives the `*gorm.DB` so callers may pass the shared connection or a transaction. Uses Postgres advisory locks (`pg_advisory_xact_lock`) for the last-superuser guard and the memory pinned-row limit, and row locks (`FOR UPDATE`) where needed.
- **Technologies**: Go, `gorm.io/gorm`, `gorm.io/driver/postgres`, `github.com/jackc/pgx/v5`.
- **Deployment**: In-process; schema is auto-migrated at startup by `cmd/server`.

### 3.5 Chat Proxy (`internal/api/chat.go`, `chat_usage.go`)

- **Description**: `POST /api/chat` and `POST /api/chat/:uuid/chat/completions` forward an OpenAI-style chat completion to a stored provider's `api_base + /chat/completions`, injecting the provider's API key and stored headers server-side so credentials never leave the service. Responses, including SSE streams, are relayed unchanged (with `: keepalive` comment lines during silence). Calls are attributed and recorded to `usage_logs` with an optional `source`, `session_id`, `agent_id`, `is_compaction`.
- **Technologies**: Go `net/http` client (10-minute response header timeout), `encoding/json`.
- **Deployment**: In-process; outbound HTTPS to the provider endpoint.

### 3.6 Command-line Tools (`cmd/`)

- `cmd/server/main.go`: entrypoint. Loads config, connects Postgres, automigrates every model, applies the agent-state content limit migration, starts the event pruner and usage recorder, connects Redis, builds the mailer from config, registers routes with gin, serves Swagger UI, listens on `PORT`.
- `cmd/createsuperuser/main.go`: interactive cold-start tool. Connects to the DB, migrates only `users`, `groups`, `user_groups`, prompts for username/email/password (twice), validates the password, hashes with bcrypt, creates an active superuser.
- **Technologies**: Go, `github.com/robfig/cron/v3`, `gin`, `swaggo`.
- **Deployment**: Both compiled into the Docker image (`/usr/local/bin/server`, `/usr/local/bin/createsuperuser`).

## 4. Data Stores

### PostgreSQL (Postgres in compose)

Single database, all tables auto-migrated by GORM at server start:

| Table | Model file | Purpose |
| --- | --- | --- |
| `users` | `repository/user.go` | Accounts: username, email, bcrypt hash, active/staff/superuser flags, `last_seen_at` |
| `groups`, `user_groups` | `repository/group.go` | Groups and memberships (composite PK on `user_groups`) |
| `api_keys` | `repository/apikey.go` | API keys: `rqark-` prefix, HMAC-SHA256 hash, display prefix, expiry, revocation |
| `agents` | `repository/agent.go` | Agents: prompts/tools as jsonb, `is_public` |
| `agent_defaults` | `repository/agent_default.go` | Default agent per session source per user |
| `agent_state` | `repository/agent_state.go` | Per-agent state board with optimistic concurrency and content limit |
| `providers` | `repository/provider.go` | Model providers: api_base, api_key, headers jsonb, parameters, `is_public` |
| `provider_priorities` | `repository/provider_priority.go` | Per-viewer priority override for shared providers |
| `projects` | `repository/project.go` | Named working directories |
| `sessions`, `session_messages` | `repository/session.go`, `session_message.go` | Conversation sessions and transcripts |
| `tasks`, `task_runs` | `repository/task.go`, `task_run.go` | Scheduled tasks (`at`/`every`/`cron`, `next_run_at`, `run_now_requested_at`) and their runs |
| `todo_items` | `repository/todo.go` | Per-user flat todo list |
| `memory` | `repository/memory.go` | Memory records including expiring event rows |
| `sops` | `repository/sop.go` | Standard operating procedures, slug-addressed |
| `skills` | `repository/skill.go` | Skill marketplace metadata |
| `user_configs` | `repository/user_config.go` | Per-user key/value JSON settings |
| `system_configs` | `repository/system_config.go` | Deployment-wide key/value JSON settings |
| `usage_logs` | `repository/usage_log.go` | Token usage facts with composite PK `(id, created_at)`, no foreign keys |

Notable constraints: `tasks` has a CHECK constraint enforcing the three mutually exclusive schedule shapes; unique indexes on usernames, emails, `(user_id, name)` for tasks and agents, project name/path, SOP slug; `usage_logs` has three composite indexes over `user_id` plus `idx_usage_time` over `created_at`.

Connection: DSN built from `POSTGRES_*`, `TimeZone=UTC`, `sslmode=disable` (as configured in `internal/config/database.go`).

### Redis (Redis in compose)

- Refresh tokens: `auth:rt:<sha256(token)>` → user id, TTL 720h, consumed with `GETDEL` on refresh.
- Password reset tokens: `auth:reset:<sha256(token)>` → user id (TTL 1h), plus `auth:reset:user:<user_id>` → token hash so at most one reset token exists per user.

### Filesystem

- `SKILLS_PATH` (default `.rqark/cloud/skills`, resolved to an absolute path at startup) stores `<name>.zip` skill archives on a mounted compose volume (`skills_data`). Upload limits: 32 MiB compressed, 256 MiB uncompressed total, 2000 entries, name pattern `^[a-z0-9][a-z0-9-]{0,63}$`.

## 5. External Integrations / APIs

- **Model providers (outbound)**: `POST /api/chat` proxies OpenAI-compatible `/chat/completions` calls to each provider's stored `api_base`, adding the stored credential and `${name}`-substituted headers. Any OpenAI-compatible endpoint is supported by configuration.
- **SMTP servers (outbound)**: when `EMAIL_BACKEND=smtp`, password reset mail is sent via `EMAIL_HOST`/`EMAIL_PORT` with optional STARTTLS (`EMAIL_USE_TLS`, port 587) or implicit TLS (`EMAIL_USE_SSL`, port 465), optional AUTH, `EMAIL_TIMEOUT`, `DEFAULT_FROM_EMAIL`. `console` (default) logs mail; `dummy` drops it.
- **rqark-task / agent cloud (inbound, internal)**: `POST /api/internal/tasks/claim` (body `{ "limit": 0..32 }`) claims due tasks and returns resolved agent/provider definitions plus a run-scoped `actor_token` (JWT, scope `run`, lifetime `TASK_RUN_TIMEOUT` + `TASK_RUN_TOKEN_BUFFER`). `PATCH /api/internal/tasks/:task_uuid/runs/:run_uuid` finalizes a run (`status`, `error`, optional `session_id`, `finished_at`). Guarded by `X-Internal-Token`.
- **Public HTTP API**: documented at `/api/swagger.json` and `/api/swagger.yml` (no `host`/`schemes` fields on purpose), UI at `/swagger/index.html`. Generated by `go generate ./...` from `cmd/server`.

## 6. Deployment & Infrastructure

- **Runtime image**: `docker/dockerfile` — multi-stage: Go builder image with `CGO_ENABLED=0`, static binaries with `-trimpath -ldflags="-s -w"`, version injected into `rqark-data-cloud/internal/version.Version`; runtime `alpine`, user `app` (uid 10001), workdir `/app`, exposes `7302`, entrypoint `server`.
- **Local compose** (`docker-compose.yml`): `pgsql`, `redis`, `server`; ports bound to `127.0.0.1` (`5432`, `6379`, `${PORT}`); named volumes `db_data`, `redis_data`, `skills_data`.
- **Production compose** (`docker-compose.production.yml`): same three services joined to the external `rqark-project` network under service names `pgsql`, `redis`, `server`; no ports published — a reverse proxy in front decides the public address. Network created once with `docker network create rqark-project`. `VERSION` build arg defaults to `dev`.
- **CI/CD**: `.github/workflows/release.yml` — triggered on `v*` tags (and manual dispatch, but the job only runs for `refs/tags/v*`). Builds multi-arch (`linux/amd64`, `linux/arm64`) images with Buildx, pushes by digest, then creates a manifest list tagged `X.Y.Z` and `X.Y` on **GitHub Container Registry** (`ghcr.io/<repo>`). `VERSION=<tag>` is passed so `/api/version` reports the tag. There is no CI test workflow; checks run locally.
- **Cloud provider / hosting**: TBD (repository does not name a hosting provider). Git remote is `https://gitea.carhyme.top/RedQueenArk/rqark-data-cloud.git`.
- **Monitoring**: No dedicated monitoring/observability infrastructure in the repo. Health endpoints: `GET /api/ping` (always `pong`, does not touch Postgres or Redis) and `GET /api/version`. Errors and mail are logged via standard `log` output. A reverse proxy is expected to sit in front (and the chat proxy emits `: keepalive` SSE comments to survive proxy timeouts).

## 7. Security Considerations

### Authentication
- **Access tokens**: JWT HS256 signed with `SECRET_KEY`, subject = user UUID, expiry required; lifetime 60 minutes. Verified by `middlewares.Auth` / `AuthOrAPIKey`. A token for an inactive or missing user is rejected with 401.
- **Token scopes**: `user` (default, absent claim reads as user) and `run` (carries `task_id` and `session_id`, short-lived, restricted by route whitelist to its own session's `GET/PUT /api/sessions/:uuid`, `GET /api/sessions/:uuid/messages`, and `POST /api/chat/:uuid/chat/completions`).
- **Refresh tokens**: opaque random tokens, only their SHA-256 hash stored as a Redis key; single-use (`GETDEL`); TTL 720h; rotated on refresh; re-check `is_active`.
- **API keys**: `rqark-` prefixed, 32 bytes of CSPRNG entropy (base64url), returned once in clear, stored only as HMAC-SHA256 under `SECRET_KEY` with a domain separator; only a 12-character display prefix is kept in clear. May carry an expiry (`expires_at`) and can be revoked (revocation is permanent).
- **Password reset**: opaque token, SHA-256 hash in Redis (1h TTL), at most one active token per user; unknown/inactive accounts are a no-op.
- **Passwords**: bcrypt (`bcrypt.DefaultCost`) with a strength validator; password reset link built from `RESET_PASSWORD_URL` + `?token=`.
- **Internal endpoints**: guarded by `X-Internal-Token`, compared in constant time; an empty configured token rejects every request.
- **Cold start**: `ALLOW_SELF_REGISTRATION` defaults to false; `createsuperuser` CLI is the only way to bootstrap an empty installation.

### Authorization
- Ownership checks in the service/repository layers scope every resource to `user_id`; cross-user access returns 404 (no 403) to prevent ID enumeration.
- `is_public` sharing of agents/providers is settable only by a superuser; only the owner may edit the row.
- Superuser-only routes for user/group administration, system config writes, and skill uploads; account/key management routes accept access tokens only (not API keys) so a leaked key cannot mint another key.
- Last-active-superuser protection serialised with a Postgres advisory lock; cannot self-demote or self-deactivate.
- Pagination caps and body/field limits (e.g. system config value 64 KB, skill archive limits, claim limit 32, agent state content ceiling, max 5 pinned memory rows per agent).

### Data Encryption
- Passwords: bcrypt hashes. API keys: HMAC-SHA256 hashes. Refresh and reset tokens: SHA-256 hashes in Redis.
- Provider credentials (`providers.api_key`, `providers.headers`) are stored in Postgres and returned only to the owner; the chat proxy injects them server-side. They are not encrypted at rest by application code.
- Transport: TLS is expected to be terminated by the front reverse proxy (the service itself listens over plain HTTP on `7302`); Postgres DSN uses `sslmode=disable` as written in code. Redis connection is unauthenticated/plain in code.
- `.env` in the repository contains development values for `SECRET_KEY`, `INTERNAL_TOKEN` and Postgres credentials; production must override them.

### Key Security Tools / Practices
- JWT algorithm pinned to HS256 (`jwt.WithValidMethods`), expiration required.
- Constant-time comparison for the internal token; domain-separated HMAC for API key hashes.
- No `git revert`, no squash merge (process rules in `CONTRIBUTING.md`); version and PR templates mandating verification.
- Generated OpenAPI spec deliberately omits `host`/`schemes`; swagger endpoints allow `*` CORS only for the unauthenticated spec document.

## 8. Development & Testing Environment

### Local setup
1. `docker compose up -d` — starts Postgres, Redis and the server on `127.0.0.1:7302`; `.env` is used as the default configuration.
2. Host alternative: start Postgres and Redis, then `go run ./cmd/server` (`.env` points at `localhost`).
3. Bootstrap first account: `docker compose exec server createsuperuser`.
4. API docs: `http://localhost:7302/swagger/index.html`.

### Environment configuration
Read once at startup from process environment, falling back to `.env` via `godotenv`, with defaults defined in `internal/config/setting.go`. Key variables: `PROJECT_NAME`, `POSTGRES_SERVER/PORT/DB/USER/PASSWORD`, `REDIS_SERVER/PORT`, `SECRET_KEY`, `ALLOW_SELF_REGISTRATION`, `RESET_PASSWORD_URL`, `EMAIL_*`, `DEFAULT_FROM_EMAIL`, `TASK_AT_GRACE`, `INTERNAL_TOKEN`, `TASK_RUN_TIMEOUT`, `TASK_RUN_TOKEN_BUFFER`, `TASK_RUN_STALE_AFTER`, `SKILLS_PATH`. `PORT` is not parsed by `internal/config/setting.go`: gin reads it from the process environment and defaults to `8080`; the committed `.env` sets `7302`.

### Testing
- `go test ./...`
- DB-backed tests require `TEST_POSTGRES_DSN` and skip when unset. Claim tests truncate task tables and only run when the DB name ends in `_test`:
  `TEST_POSTGRES_DSN='postgres://admin:admin@localhost:5432/app_test?sslmode=disable' go test ./...`
- Tests cover HTTP handlers (chat proxy, routes, swagger, system), middlewares (auth, API key context, run scope, last seen), repository (provider priority, usage log), and service (`agent_defaults`, `agent_state`, `apikeys`, `config_value`, `mail_smtp`, `memory`, `projects`, `providers`, `scheduler`, `sessions`, `skill`, `sop`, `tasks/tasks_claim`, `todos`, `usage`, `user_configs`).
- No mocking framework is declared in `go.mod`; tests use the standard `testing` package.

### Code quality tools / workflow
- `go fmt` after every change (`AGENTS.md` rule).
- `go vet ./...` before opening a PR.
- `go generate ./...` from `cmd/server` after changing endpoints or swagger comments; regenerates `docs/` (committed), excluding `internal/api/internal`.
- Commit/PR/branch/version/release conventions in `CONTRIBUTING.md`; `.gitea/PULL_REQUEST_TEMPLATE.md` and `.github` workflow present.
- Comments are written in English (not Chinese) per `AGENTS.md`.

## 9. Future Considerations / Roadmap

The repository contains no explicit roadmap document. Facts observable in the code/docs that indicate direction:

- `usage_logs` uses composite primary key `(id, created_at)` explicitly so the table can later be range-partitioned on `created_at` without changing the primary key (`_docs/rqark/usage.md`).
- `usage_logs` has no foreign keys by design, so rows outlive sessions/agents/providers they reference.
- `providers.vendor` stores a catalog id of a known upstream, with custom endpoints represented as NULL, leaving room for a provider catalogue.
- `agent_state` carries a content ceiling re-applied by a dedicated migration, suggesting evolving state-board limits.
- The task scheduler intentionally rejects descriptor cron syntax (`@daily`, `@every`) and sub-minute intervals; second-granularity scheduling is not supported.
- `skills` marketplace archives are stored on disk under a volume mount, suggesting possible future object storage or CDN if it grows.
- No roadmap items, milestones, or monitoring plans are stated in the repo (TBD).

## 10. Project Identification

- **Project Name**: rqark-data-cloud (RQArk Ecology System — data cloud / identity and storage service)
- **Primary Contact/Team**: RedQueenArk (per `LICENSE`); individual maintainers TBD
- **License**: MIT

## 11. Glossary / Acronyms

| Term | Meaning |
| --- | --- |
| RQArk | Red Queen Ark — the ecology system this service belongs to |
| rqark-core | Stateless Python agent engine library |
| rqark-app | Stateful engine on top of rqark-core; its cloud client is the reference caller of this service |
| rqark-agent-cloud | Agent runtime service (chat WebSocket, ASR, voice); runs the claimed task runs |
| rqark-task | Worker that runs scheduled agent tasks 24/7 |
| rqark-data-cloud | This repository: identity and storage service |
| DTO | Data Transfer Object — the JSON shape an endpoint returns |
| JWT | JSON Web Token, here HS256-signed access tokens |
| HS256 | HMAC-SHA256 JWT signing algorithm |
| API key | `rqark-` prefixed user credential, stored only as an HMAC hash |
| Run token | Short-lived JWT (scope `run`) bound to one task, session and run |
| SOP | Standard Operating Procedure |
| Service layer | `internal/service` — where rules and authorization decisions live |
| Repository layer | `internal/repository` — GORM models and queries |
| Middleware | Gin request guard (auth, superuser, internal token) |
| automigrate | GORM `AutoMigrate` run at server startup to create/update tables |
| SKILLS_PATH | Filesystem directory holding skill marketplace `.zip` archives |
| TBD | To be determined |
