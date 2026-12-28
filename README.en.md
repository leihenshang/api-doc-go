[中文](README.md) | **English**

# API-DOC-GO (Server)

**API-DOC-GO** is a lightweight API documentation and collaboration tool. This repository is its **server + web collaboration side**: a Go (gin + gorm) backend and a Vue 3 frontend, with Markdown docs, projects and groups for organizing APIs, environments, import/export — plus **PAT authentication and incremental bidirectional sync** for the
[mygo desktop client](https://github.com/leihenshang/api-doc-mygo).

| Repository | Purpose |
|---|---|
| **api-doc-go** (this repo) | Server + web: projects / members / permissions, APIs and docs, variables, import/export, PAT, sync, read-only sharing |
| [api-doc-mygo](https://github.com/leihenshang/api-doc-mygo) | Desktop client: debug and author local collections (plain-text YAML), optionally bound to a project here for sync |
| [api-doc-go-share](https://github.com/leihenshang/api-doc-go-share) | Rules shared by both sides: collection format, variable resolution, code generation, OpenAPI / Postman conversion, sync protocol |

> The old PHP (`backend/`) and Vue2 (`front/`) code is kept for historical reference only. It is no longer maintained —
> do not build on it.

## Features

- Markdown editing with live preview for APIs and docs, organized by project and group, with drag-to-reorder and a
  trash (batch restore / permanent delete)
- API detail sections mirror the mygo desktop client: params / headers / body (with field table and notes) / auth /
  request settings / scripts / assertions / response params / response examples
- Multiple response examples rendered by `content_type`, response field documentation, API lifecycle (status + version)
- Project members and permissions: owner / read-write / read-only, with a matrix down to "query / update / delete /
  view plaintext variables"
- Environment variables (secrets masked) and request-level variable substitution, with multiple environments per project
- Import / export: OpenAPI 3.0, Postman, Bruno, Markdown, self-contained HTML, api-doc-go collection bundles
- Code generation (cURL / fetch / axios / Go / Python), built-in mock, online debug proxy, contract check (read-only diff)
- Revision snapshots for APIs and docs: list, field-level diff, rollback
- Read-only share links (token + expiry), global search, bilingual UI
- **PAT authentication** and **incremental sync** for the client (`change_log` stream + cursor, `ext_uid` for offline
  identity, idempotent `op_id`)
- SQLite (default, pure Go driver, no CGO) or PostgreSQL; built-in SQL migrations in matching up/down pairs

## Screenshots

Login:

![Login](doc/web-ui-review-2026-10-18/screenshots/01-login.png)

Project list:

![Projects](doc/web-ui-review-2026-10-18/screenshots/02-projects.png)

API detail (tree on the left, sectioned view on the right — same information structure as the mygo desktop client):

![API detail](doc/web-ui-review-2026-10-18/screenshots/05-api-detail.png)

Variables and environments:

![Variables](doc/web-ui-review-2026-10-18/screenshots/09-variables.png)

More screens in [`doc/web-ui-review-2026-10-18/screenshots/`](doc/web-ui-review-2026-10-18/screenshots/).

## Deployment

### Docker Compose (recommended)

One container serves both the Go backend and the built frontend, so a single port is all you need:

```bash
cp .env.example .env        # set your own ADMIN_PASSWORD and JWT_SECRET
docker compose up -d --build
# Open http://localhost:9090 and log in with the admin account from .env
```

`docker-compose.yml` uses `:?` to require both variables — under `GIN_MODE=release` the server **refuses to start with
an empty password or secret**, so demo credentials never leak into an internal network. Data lands in the
`apidoc-data` (SQLite) and `apidoc-uploads` (uploaded files) volumes.

### Single container with `docker run`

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

## Environment variables (excerpt)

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

Full list and defaults live in `server/internal/config`. Precedence: built-in defaults < `config/config.yaml` < environment variables.

## MCP (AI tool calls)

The web service exposes an MCP (Model Context Protocol) endpoint at `POST /mcp`; AI tools talk JSON-RPC 2.0 to read
and write platform data. **Permissions are the existing ones**: the caller identity comes from the token owner and every
tool calls the service layer with that identity, so project permission bits apply. Platform administration (user
management, permission management, system settings, PAT management) is **not exposed**.

1. In the web app open "Personal center → MCP": the token is an input box. The panel ensures one default MCP token
   (scope `*`, one per user) and fills it in; you can also type your own token or click "Generate" to regenerate it.
   The eye icon toggles plain/masked text; the configuration example below is JSON-highlighted and copy-ready.
2. Client configuration:

```json
{
  "mcpServers": {
    "api-doc-go": {
      "type": "http",
      "url": "http://localhost:9090/mcp",
      "headers": { "Authorization": "Bearer pat_your_mcp_token" }
    }
  }
}
```

3. Security boundaries: `/mcp` only accepts PATs with the `mcp` scope (JWT sessions and `sync` tokens are refused);
browser requests that carry an `Origin` must be listed in `MCP_ORIGINS`; only `sync`/`all` tokens can call the regular
REST API, so an `mcp` token cannot reach admin endpoints; sensitive variables are returned masked only; every tool
enforces the caller's `query/create/update/delete` bits (non-members and read-only members get `FORBIDDEN`);
delete tools carry `destructiveHint` annotations.
4. **Per-project access**: in "Personal center → MCP" configure each project you lead (`project.mcp_mode`; only the
   project leader or an admin can change it). The main switch is on (= read/write) by default and off (= read-only);
   "Disable MCP for this project" turns MCP off entirely (both read and write tools return `READ_ONLY`). Permission is
   no longer tied to the token.
5. **Call logs**: every `tools/call` (including rejections by a read-only token) writes an `mcp_call_log` summary (tool
   name, group, result, duration; no arguments or results), browsable and filterable under "Personal center → MCP".
6. Tool list (see `tools/list`): project/group reads, API/doc reads and search, variable/environment reads and
maintenance, field mappings, OpenAPI export, and more.

## Working with the mygo desktop client

The client treats collections as local files; the server only provides collaboration and a change stream. Once bound,
**one collection maps to one project** and syncs bidirectionally.

### 1. Create a project

Log in to the web app → **New project**. A project is the boundary for both sync and permissions; the projects listed
by "Fetch projects" in the client are exactly the ones visible to your account.

### 2. Issue a PAT

Avatar → **Personal center** → **Access tokens** → create:

- Name: name it after the device (e.g. `laptop`) so you can revoke it independently later
- Scope: choose **sync**; choose "all" if you also need other APIs
- Expiry: days, `0` means never

After creating it, click the eye icon to reveal the plaintext (`pat_…`) and copy it into the client. The server stores it
with AES-256-GCM — plaintext never touches the database or `localStorage`, and you can reveal or revoke it at any time.
Revoking cuts that device off immediately.

### 3. Bind the client

In the client, click `···` on the collection root row → **Sync settings**, fill in the server URL and PAT → **Fetch
projects** → pick a project → pick a mode → **Link**:

| Mode | Behavior |
|---|---|
| Auto (default) | Pull then push for the active collection every 120s |
| Manual | Runs only when you click "Sync now" |
| Read-only mirror | Pull only, never push |

> URL rules: loopback addresses (`localhost` / `127.0.0.1`) may use `http`; **non-loopback addresses must use `https`** —
> otherwise the token would cross the network in plaintext and the client refuses. When proxying to this server, set
> `TRUSTED_PROXIES` to the proxy address, or rate limiting will bucket everyone under the proxy IP.

### 4. Sync internals (server side)

- **Change stream**: every write to every entity records a `change_log` row (project-level auto-increment cursor).
  Web changes are recorded too (`device="web"`), so anything edited in the browser reaches the client on its next round.
- **Identity**: entities carry `ext_uid` (a client-generated UUID), so offline renames and moves keep their identity;
  `sync_op` is idempotent via `op_id`, making replays safe.
- **Pull then push**: the client reads `state` for the cursor → `changes` for the delta (paged) → applies it → pushes
  locally dirty items (precise dirty tracking + tombstones). A cursor gap triggers a full `snapshot`.
- **Conflicts**: if a push's `base_rev` no longer matches the server's `last_change_id`, the server returns `conflict`
  with its own version; the client decides which side wins (local copies stay in `.conflicts/`).
- **Permissions**: reading sync endpoints requires query permission; pushing requires update permission, and a batch
  containing deletes also requires delete permission. Read-only members get `rejected.forbidden`.
- **Scope**: groups, APIs, docs, response examples, environments, variables and the field dictionary — seven entity types.
  Secret variables sync as `enc:v1:` ciphertext encrypted by the client passphrase; the server **stores but never parses
  it**, and callers without plaintext permission receive a redacted payload.
- **Images**: the client uploads Markdown images from `/doc-assets/<sha256>` and rewrites them to server URLs, then
  downloads them back into local `assets/` on pull.

### 5. API versions and compatibility

- Two prefix sets are mounted at once: `/api` (legacy, used by already-released desktop builds) and `/api/v1` (new code
  and the web frontend).
- `GET /api/meta` performs capability negotiation; the client checks protocol compatibility when connecting.
- Authentication accepts both `Authorization: Bearer <JWT>` and a PAT; the JWT path refreshes the principal on every
  request, so disabling or demoting a user invalidates existing tokens immediately.

## Data and backups

- The database and uploads live under `data/` and `data/uploads/` (inside the container: `/app/data` and `/app/uploads`).
- **Built-in backups**: with `BACKUP_ENABLED=true`, a backup runs every `BACKUP_INTERVAL_MIN` and `BACKUP_RETENTION` copies
  are kept (defaults: daily, 7 copies, mode 0600):
  - SQLite: consistent `VACUUM INTO` snapshot named `<timestamp>-apidoc.db`;
  - PostgreSQL: `pg_dump --format=custom --no-owner --no-privileges` producing `<timestamp>-apidoc.dump`
    (needs `pg_dump` on the host or `BACKUP_PG_DUMP`). **A missing `pg_dump` is never silently skipped**: startup logs a
    warning and `GET /api/health` reports `backup.available=false` with `backup.reason` (“backup disabled”); the loop keeps
    running and recovers automatically on the next round once `pg_dump` is installed. Connection parameters are passed via
    `PG*` environment variables, so the password never appears in argv.
  - `docker compose` enables the SQLite backup by default (`BACKUP_ENABLED=true`, `BACKUP_DIR=/app/data/backups`).
- **Backup encryption**: set `BACKUP_ENCRYPT_KEY` (use a high-entropy value, e.g. `openssl rand -hex 32`) to encrypt each
  backup with AES-256-GCM **before** it lands on disk (32-byte key derived from the passphrase via SHA-256, random nonce,
  64 KiB chunks, `.enc` suffix, mode 0600); the plaintext temp file is deleted right after encryption. Without a key,
  backups remain plaintext (backwards compatible with SQLite). The key is never logged — **store it separately from the
  backups** (losing it makes the backups unrecoverable).
- **Backup / restore baseline (R8)**: RPO ≤ 24h (hourly when `BACKUP_INTERVAL_MIN=60`), RTO ≤ 30min. Keep a copy of
  `data/backups/` off the machine. For PostgreSQL the built-in daily `pg_dump` keeps at least 7 copies (ideally 30 days,
  off-host). Rehearse a restore every quarter.
- **SQLite restore**: stop the server first (`docker compose stop apidoc`), then run
  `docker compose run --rm --entrypoint /app/apirestore apidoc -backup /app/data/backups/<file> -db /app/data/apidoc.db`
  (or from source: `go run ./cmd/restore -backup <file> -db data/apidoc.db`). For encrypted backups pass
  `BACKUP_ENCRYPT_KEY=<key>` or `-key-file <file>`; a missing or wrong key is rejected without touching the live database.
  The tool decrypts encrypted backups to a 0600 temp file (removed afterwards), checks the backup with `PRAGMA quick_check`,
  snapshots the current database to `<db>.before-restore-<timestamp>`, removes stale `-wal/-shm/-journal` sidecars and
  swaps the file atomically. Start the server again and verify before deleting the previous snapshot.
- **PostgreSQL restore** (stop the server first; target must be an empty database): run
  `go run ./cmd/restore -driver postgres -dsn 'host=... dbname=apidoc ...' -backup data/backups/<timestamp>-apidoc.dump[.enc]`
  (use `BACKUP_ENCRYPT_KEY`/`-key-file` for encrypted backups and `-pg-restore` to override the binary). The tool validates
  the archive with `pg_restore --list`, then restores with `--no-owner --no-privileges --exit-on-error`; arguments are
  passed without a shell and the password travels via `PG*` environment variables. `pg_restore` is not transactional, so
  stop the server and confirm the target database first.
- **Databases and backups contain plaintext business data (the variable table may hold tokens). Never commit them and
  never paste them into issues.** `BACKUP_ENCRYPT_KEY` only protects the backup files; keep key and backups safe.
  `server/.gitignore` already covers `*.db`, `*.db-*`, `*.db.bak*`, `*.db.enc`, `*.dump*`, `data/backups/` and friends.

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
