[中文](README.md) | **English**

# API-DOC-GO (Server)

**API-DOC-GO** is a lightweight API documentation and collaboration tool. This repository is its **server + web collaboration side**: a Go (gin + gorm) backend and a Vue 3 frontend, with Markdown docs, projects and groups for organizing APIs, environments, import/export — plus **PAT authentication and incremental bidirectional sync** for the
[api-doc-mygo client](https://github.com/leihenshang/api-doc-mygo).

| Repository | Purpose |
|---|---|
| **api-doc-go** (this repo) | Server + web: projects / members / permissions, APIs and docs, variables, import/export, PAT, sync, read-only sharing |
| [api-doc-mygo](https://github.com/leihenshang/api-doc-mygo) | api-doc-mygo client: debug and author local collections (plain-text YAML), optionally bound to a project here for sync |
| [api-doc-go-share](https://github.com/leihenshang/api-doc-go-share) | Rules shared by both sides: collection format, variable resolution, code generation, OpenAPI / Postman conversion, sync protocol |

## Features

- Markdown editing with live preview for APIs and docs, organized by project and group, with drag-to-reorder and a
  trash (batch restore / permanent delete)
- API detail sections mirror the api-doc-mygo client: params / headers / body (with field table and notes) / auth /
  request settings / scripts / assertions / response params / response examples
- Multiple response examples rendered by `content_type`, response field documentation, API lifecycle (status + version)
- Project members and permissions: owner / read-write / read-only, with a matrix down to "query / update / delete /
  view plaintext variables"
- Environment variables (secrets masked) and request-level variable substitution, with multiple environments per project
- Import / export: OpenAPI 3.0, Postman, Bruno, Markdown, self-contained HTML, api-doc-go collection bundles
- Code generation (cURL / fetch / axios / Go / Python), built-in mock, online debug proxy, contract check (read-only diff)
- Revision snapshots for APIs and docs: list, field-level diff, rollback
- Read-only share links (token + expiry), global search, bilingual UI
- **PAT authentication** and **incremental sync** for api-doc-mygo (`change_log` stream + cursor, `ext_uid` for offline
  identity, idempotent `op_id`)
- SQLite (default, pure Go driver, no CGO) or PostgreSQL; built-in SQL migrations in matching up/down pairs

## Screenshots

Login:

![Login](doc/web-ui-review-2026-10-18/screenshots/01-login.png)

Project list:

![Projects](doc/web-ui-review-2026-10-18/screenshots/02-projects.png)

API detail (tree on the left, sectioned view on the right — same information structure as the api-doc-mygo client):

![API detail](doc/web-ui-review-2026-10-18/screenshots/05-api-detail.png)

Variables and environments:

![Variables](doc/web-ui-review-2026-10-18/screenshots/09-variables.png)

More screens in [`doc/web-ui-review-2026-10-18/screenshots/`](doc/web-ui-review-2026-10-18/screenshots/).

## Deployment

One container serves both the Go backend and the built frontend, so a single port is all you need.

### Docker

```bash
docker build -t apidoc-go:latest .
docker run -d --name apidoc -p 9090:9090 \
  -e ADMIN_PASSWORD='change-me' -e JWT_SECRET='change-me-to-a-long-random-string' \
  -v apidoc-data:/app/data -v apidoc-uploads:/app/uploads \
  apidoc-go:latest
```

The image already sets `PORT=9090 DB_DRIVER=sqlite DB_DSN=/app/data/apidoc.db WEB_DIR=/app/web UPLOAD_DIR=/app/uploads`
and ships an `/api/health` health check.

### From source or a binary

```bash
cd server
./bin/run.sh start        # loads bin/env.test by default: port 9090, SQLite, admin/admin123
./bin/run.sh status       # start | stop | restart | status | build
ENV_FILE=config/prod.env ./bin/run.sh start   # use another env file
```

Or without the script:

```bash
cd server && go run ./cmd/server
```

Super admin: created on first start as `admin` (never modified afterwards). In **debug**, if `ADMIN_PASSWORD` is unset a
random password is generated and printed once when the account is created; in **release** `ADMIN_PASSWORD` must be set
explicitly **or the server refuses to start**. To reset an existing password:

```bash
cd server && ADMIN_PASSWORD='new-password' go run ./cmd/seed -force
```

### Deploying the frontend separately

The server can host the built frontend directly (point `WEB_DIR` at `web/dist`), or you can use nginx:

```bash
cd web
npm ci
npm run build             # output: web/dist
npm run dev               # dev server: http://localhost:5173, proxies /api and /uploads to the backend
```

If the frontend and backend are on different origins, allow CORS (`middleware.CORS`) and proxy `/uploads/*` as well.

## Build and checks

```bash
# Backend
cd server
go build ./... && go vet ./... && go test ./...
go build -trimpath -ldflags "-s -w" -o bin/apiserver ./cmd/server   # static binary (CGO_ENABLED=0)

# Frontend
cd web
npm run build             # vue-tsc type check + vite build
npm run check             # type-check + lint + vitest + build
npm run dev:start         # start dev in background (.dev.pid/.dev.log); dev:stop / dev:status to manage it

# Full quality gate (same as CI: gofmt / build / vet / test / vue-tsc / eslint / build)
bash scripts/check.sh
```

Database migrations run automatically on startup: the SQL under `server/migrations/` is embedded via `embed.FS`, applied
by version into `schema_migrations`, one transaction per version; an existing database is baselined on first run. Model
changes must ship matching up/down migrations (`TestMigrationsMatchModels` fails on drift).

## Environment variables

| Variable | Description | Default |
|---|---|---|
| `PORT` | Listen port | `9090` |
| `GIN_MODE` | `debug` / `release` | `debug` |
| `DB_DRIVER` | `sqlite` / `postgres` | `sqlite` |
| `DB_DSN` | SQLite file path or PostgreSQL connection string | `data/apidoc.db` |
| `JWT_SECRET` / `JWT_EXPIRE_HOURS` | JWT secret and TTL; **`JWT_SECRET` is required in release** | - / `24` |
| `TRUSTED_PROXIES` | Trusted reverse-proxy IPs/CIDRs (comma separated); empty = do not trust `X-Forwarded-For` | empty |
| `UPLOAD_DIR` | Upload directory | `data/uploads` |
| `WEB_DIR` | Frontend build directory (when set, the server hosts the SPA) | empty |
| `ADMIN_NAME` / `ADMIN_PASSWORD` | Seeded super admin; password is required in release | `admin` / random (debug) |
| `BACKUP_ENABLED` / `BACKUP_INTERVAL_MIN` / `BACKUP_DIR` / `BACKUP_RETENTION` | Built-in backup (SQLite `VACUUM INTO` / PostgreSQL `pg_dump` + rotation) | off / `data/backups` / `7` |
| `BACKUP_ENCRYPT_KEY` / `BACKUP_PG_DUMP` | Backup passphrase (when set, backups are AES-256-GCM encrypted before writing, `.enc` suffix); `pg_dump` path (from `PATH` when empty) | empty / empty |
| `LOG_RETENTION_DAYS` | Operation log retention in days | `70` |
| `RATE_LIMIT_PER_MIN` / `AUTH_RATE_LIMIT_PER_MIN` | Global and login/register rate limits (per IP per minute, `0` = off) | see `internal/config` |
| `MCP_ORIGINS` | Comma-separated browser Origin allowlist for `/mcp`; empty = reject every request that carries an Origin (non-browser clients are unaffected) | empty |

Excerpt — full list and defaults live in `server/internal/config`. Precedence: built-in defaults < `config/config.yaml` < environment variables. Full reference: [`doc/环境变量.md`](doc/环境变量.md) (Chinese).

## MCP (AI tool calls)

The web service exposes an MCP (Model Context Protocol) endpoint at `POST /mcp`; AI tools talk JSON-RPC 2.0 to read
and write platform data. **Permissions are the existing ones**: the caller identity comes from the token owner and every
tool calls the service layer with that identity, so project permission bits apply. Platform administration (user
management, permission management, system settings, PAT management) is **not exposed**.

- In the web app open "Personal center → MCP": one default MCP token (scope `*`) is ensured automatically; copy the
  configuration example to connect.
- Security boundaries: `/mcp` only accepts PATs with the `mcp` scope; browser requests carrying `Origin` must be listed
  in `MCP_ORIGINS`.
- Per-project access: configure `project.mcp_mode` under "Personal center → MCP" (read/write, read-only, or disabled).
- Call logs: every `tools/call` writes an `mcp_call_log` summary, browsable and filterable under "Personal center → MCP".

Full setup steps, configuration example and security boundaries: [`doc/MCP接入说明.md`](doc/MCP接入说明.md) (Chinese). API contracts: [`doc/api_docs/mcp/`](doc/api_docs/mcp/).

## Working with the api-doc-mygo client

api-doc-mygo treats collections as local files; the server only provides collaboration and a change stream. Once bound,
**one collection maps to one project** and syncs bidirectionally. Sync internals, identity, conflict handling and API
version compatibility are documented in [`doc/与api-doc-mygo客户端联动.md`](doc/与api-doc-mygo客户端联动.md) (Chinese).

## Data and backups

The database and uploads live under `data/` and `data/uploads/` (inside the container: `/app/data` and `/app/uploads`).
Built-in backups (SQLite `VACUUM INTO` / PostgreSQL `pg_dump` + rotation), backup encryption and restore steps for SQLite
and PostgreSQL are documented in [`doc/数据与备份.md`](doc/数据与备份.md) (Chinese).

## Repository layout

```
server/           Go backend
  cmd/server/       entry point (main.go)
  cmd/seed/         super admin seeding (-force resets the password)
  internal/
    config/         config loading (defaults < config file < env vars)
    database/       GORM connection + migration runner
    model/          GORM entities
    dto/            request / response contracts (split per operation)
    repository/     data access (CRUD only)
    service/        business logic (transactions, rules, sync pipeline)
    handler/        HTTP layer
    router/         route registration
    middleware/     auth, permission, cors, rate limiting
    pkg/            response, errcode, page, jwt, logger
  migrations/       production migrations (sqlite/ and postgres/, up/down pairs)
web/              Vue 3 frontend (src/{api,router,stores,views,components,types,utils})
doc/              Design and convention docs (项目开发规范.md is authoritative)
scripts/          check.sh and other quality gates
```

## License

MIT (see [LICENSE](./LICENSE)).
