**中文** | [English](README.en.md)

# API-DOC-GO（服务端）

**API-DOC-GO** 是一套轻量的接口文档协作工具。本仓库是它的**服务端 + Web 协作端**：Go（gin + gorm）后端 +
Vue 3 前端，支持 Markdown 文档、按项目 / 分组管理接口、环境变量、导入导出，并为
[桌面客户端](https://github.com/leihenshang/api-doc-mygo) 提供 **PAT 鉴权 + 增量双向同步** 能力。

| 仓库 | 作用 |
|---|---|
| **api-doc-go**（本仓库） | 服务端 + Web 端：项目 / 成员 / 权限、接口与文档、变量、导入导出、PAT、同步、只读分享 |
| [api-doc-mygo](https://github.com/leihenshang/api-doc-mygo) | 桌面客户端：本地集合（纯文本 YAML）的调试与编写，可绑定本项目双向同步 |
| [api-doc-go-share](https://github.com/leihenshang/api-doc-go-share) | 两端共用的规则：集合格式、变量解析、代码生成、OpenAPI / Postman 转换、同步协议 |

> 旧的 PHP（`backend/`）、Vue2（`front/`）仅作历史参考，已不再维护，勿在其上开发。

## 功能特性

- 接口 / 文档的 Markdown 编辑与实时预览，按项目、分组组织，支持拖拽排序与回收站（批量还原 / 彻底删除）
- 接口详情分段对齐客户端：请求参数 / 请求头 / 请求体（含字段表格与备注）/ 认证 / 请求设置 / 脚本 / 断言 / 返回参数 / 响应示例
- 多响应示例（按 `content_type` 渲染）、响应字段说明、接口生命周期（状态 + 版本）
- 项目成员与权限：负责人 / 读写 / 只读，权限矩阵精确到「查询 / 更新 / 删除 / 查看变量明文」
- 环境变量（含 secret 掩码）与请求级变量替换，项目级多环境
- 导入 / 导出：OpenAPI 3.0、Postman、Bruno、Markdown、自包含 HTML、api-doc-go 集合包
- 代码生成（cURL / fetch / axios / Go / Python）、内置 Mock、在线调试代理、契约校验（只读 diff）
- 接口 / 文档修订快照：列表、字段级 diff、回滚
- 只读分享链接（令牌 + 有效期）、全局搜索、中英双语界面
- 面向客户端的 **PAT 鉴权**与**增量同步**（`change_log` 流水 + 游标、`ext_uid` 离线身份、按 `(project_id, op_id)` 幂等）
- SQLite（默认，纯 Go 驱动，无 CGO）/ PostgreSQL 双支持；SQL 迁移内置且成对（up/down）

## 界面预览

登录：

![登录](doc/web-ui-review-2026-10-18/screenshots/01-login.png)

项目列表：

![项目列表](doc/web-ui-review-2026-10-18/screenshots/02-projects.png)

接口详情（左树 + 分段展示，与桌面客户端信息结构一致）：

![接口详情](doc/web-ui-review-2026-10-18/screenshots/05-api-detail.png)

变量与环境：

![变量](doc/web-ui-review-2026-10-18/screenshots/09-variables.png)

更多界面见 [`doc/web-ui-review-2026-10-18/screenshots/`](doc/web-ui-review-2026-10-18/screenshots/)。

## 部署

### Docker Compose（推荐）

单容器同时托管 Go 服务与前端构建产物，一个端口即可访问：

```bash
cp .env.example .env        # 改成自己的 ADMIN_PASSWORD 与 JWT_SECRET
docker compose up -d --build
# 打开 http://localhost:9090 ，用 .env 中的管理员账号登录
```

`docker-compose.yml` 用 `:?` 强制要求这两个变量非空 —— `GIN_MODE=release` 下服务端**拒绝以空口令/空密钥启动**，
避免把演示凭据带进内网。数据落在 `apidoc-data`（SQLite）与 `apidoc-uploads`（上传文件）两个卷。

### 单容器 `docker run`

```bash
docker build -t apidoc-go:latest .
docker run -d --name apidoc -p 9090:9090 \
  -e ADMIN_PASSWORD='换成你的口令' -e JWT_SECRET='换成随机长串' \
  -v apidoc-data:/app/data -v apidoc-uploads:/app/uploads \
  apidoc-go:latest
```

镜像内已设好 `PORT=9090 DB_DRIVER=sqlite DB_DSN=/app/data/apidoc.db WEB_DIR=/app/web UPLOAD_DIR=/app/uploads`，
并带 `/api/health` 健康检查。

### 源码 / 二进制运行

```bash
cd server
./bin/run.sh start        # 默认加载 bin/env.test：端口 9090、SQLite、admin/admin123
./bin/run.sh status       # start | stop | restart | status | build
ENV_FILE=config/prod.env ./bin/run.sh start   # 换配置文件
```

或不走脚本：

```bash
cd server && go run ./cmd/server
```

超级管理员：首次启动自动创建 `admin`（存在即不改）。**debug** 未配置 `ADMIN_PASSWORD` 时随机生成并在首次创建时
提示一次；**release 必须显式配置 `ADMIN_PASSWORD`，否则拒绝启动**。重置已有口令：

```bash
cd server && ADMIN_PASSWORD='新口令' go run ./cmd/seed -force
```

### 前端单独部署

前端产物可由本服务直接托管（设 `WEB_DIR` 指到 `web/dist`），也可交给 nginx：

```bash
cd web
npm ci
npm run build             # 产物 web/dist
npm run dev               # 开发：http://localhost:5173，代理 /api、/uploads 到后端
```

如果前端与服务端不同域，需要放行跨域（`middleware.CORS`），并把上传目录 `/uploads/*` 一并代理。

## 编译与校验

```bash
# 后端
cd server
go build ./... && go vet ./... && go test ./...
go build -trimpath -ldflags "-s -w" -o bin/apiserver ./cmd/server   # 静态二进制（CGO_ENABLED=0）

# 前端
cd web
npm run build             # vue-tsc 类型检查 + vite 构建
npm run check             # type-check + lint + vitest + build
npm run dev:start         # 后台起 dev（.dev.pid/.dev.log）；配套 dev:stop / dev:status

# 全套门禁（与 CI 同源：gofmt / build / vet / test / vue-tsc / eslint / build）
bash scripts/check.sh
```

数据库迁移在启动时自动执行：`server/migrations/` 下的 SQL 由 `embed.FS` 打包，按版本写入 `schema_migrations`，
单版本单事务；已有库首次接入会自动基线化。模型变更必须补 up/down 成对的迁移（`TestMigrationsMatchModels` 会拦截漂移）。

## 环境变量（节选）

| 变量 | 说明 | 默认 |
|---|---|---|
| `PORT` | 监听端口 | `9090` |
| `GIN_MODE` | `debug` / `release` | `debug` |
| `DB_DRIVER` | `sqlite` / `postgres` | `sqlite` |
| `DB_DSN` | sqlite 文件路径或 postgres 连接串 | `data/apidoc.db` |
| `JWT_SECRET` / `JWT_EXPIRE_HOURS` | JWT 密钥与有效期；**release 必须显式配置 `JWT_SECRET`** | - / `24` |
| `TRUSTED_PROXIES` | 可信反代 IP/CIDR（逗号分隔）；留空 = 不信任 `X-Forwarded-For` | 空 |
| `UPLOAD_DIR` | 上传目录 | `data/uploads` |
| `WEB_DIR` | 前端产物目录（设了即由本服务托管 SPA） | 空 |
| `ADMIN_NAME` / `ADMIN_PASSWORD` | 启动时种子的超管；release 必须显式配置口令 | `admin` / 随机（debug） |
| `BACKUP_ENABLED` / `BACKUP_INTERVAL_MIN` / `BACKUP_DIR` / `BACKUP_RETENTION` | 内置备份（SQLite `VACUUM INTO` / PostgreSQL `pg_dump` 一致性备份 + 轮转） | 关闭 / `BACKUP_DIR=data/backups` / `7` |
| `BACKUP_ENCRYPT_KEY` / `BACKUP_PG_DUMP` | 备份加密口令（非空则备份落盘前 AES-256-GCM 加密，文件名加 `.enc`）；`pg_dump` 路径（留空从 PATH 查找） | 空 / 空 |
| `LOG_RETENTION_DAYS` | 操作日志保留天数 | `70` |
| `RATE_LIMIT_PER_MIN` / `AUTH_RATE_LIMIT_PER_MIN` | 全局限流与登录/注册限流（每 IP 每分钟，0 = 关闭） | 见 `internal/config` |
| `MCP_ORIGINS` | 允许调用 `/mcp` 的浏览器 Origin 白名单（逗号分隔）；留空 = 拒绝所有带 Origin 的请求（非浏览器客户端不受限） | 空 |

完整变量与默认值见 `server/internal/config`。配置优先级：内置默认值 < `config/config.yaml` < 环境变量。

## MCP（AI 工具调用）

Web 服务提供 MCP（Model Context Protocol）端点 `POST /mcp`，AI 工具可经 JSON-RPC 2.0 读写本平台业务数据。
**权限完全复用现有体系**：调用者身份来自令牌所属用户，每个工具都以该身份调用 service，受项目权限位约束；
用户管理、权限管理、系统设置、PAT/令牌管理等平台管理功能**不开放**（不在工具列表中）。

1. 在 Web「个人中心 → MCP」：令牌是一个输入框，面板自动确保一枚默认 MCP 令牌（作用域 `*`，每人默认只有一枚）并填入，也可手动输入自己的令牌或点「生成」重新生成；眼睛图标切换明文/密文；下方配置示例带 JSON 着色，可一键复制。
2. 客户端配置示例：

```json
{
  "mcpServers": {
    "api-doc-go": {
      "type": "http",
      "url": "http://localhost:9090/mcp",
      "headers": { "Authorization": "Bearer pat_你的MCP令牌" }
    }
  }
}
```

3. 安全边界：`/mcp` 只接受带 `mcp` 作用域的 PAT（JWT 登录态与 `sync` 令牌均不可）；带 `Origin` 的浏览器请求需在 `MCP_ORIGINS` 白名单内；仅 `sync`/`all` 作用域的令牌才可访问普通 REST 接口，`mcp` 令牌不能反向调用管理类 REST；敏感变量只返回掩码（不提供明文回显），所有工具按调用者对项目的 `query/create/update/delete` 权限位校验，非成员与只读成员写一律 `FORBIDDEN`。
4. **项目级访问权限**：在「个人中心 → MCP」按「我负责的项目」设置（`project.mcp_mode`，仅项目负责人/管理员可改）：主开关默认开启=读写、关闭=只读；另可打开「关闭该项目 MCP」整体停用（读写工具均返回 `READ_ONLY`）。权限不再挂在令牌上。
5. **调用记录**：每次 `tools/call`（含被只读拒绝的调用）写入一条 `mcp_call_log` 摘要（工具名、分组、结果、耗时，不含参数与返回值），在「个人中心 → MCP」查看与过滤。
6. 工具清单（`tools/list` 可查）：项目与分组读取、接口/文档读取与检索、变量与环境的读取/维护、字段映射维护、OpenAPI 导出等；删除类工具带 `destructiveHint` 注解。

## 与桌面客户端联动

客户端把集合当成本地文件，服务端只负责「协作 + 版本流水」。绑定后 **一个集合对应一个项目**，双向增量同步。

### 1. 建项目

登录 Web → **新建项目**。项目是同步与权限的边界；客户端「获取项目」列出的就是当前账号可见的项目。

### 2. 签发 PAT

头像 → **个人中心** → **访问令牌** → 创建：

- 名称：给设备起个名字（如 `笔记本`），便于日后单独吊销
- 作用域：选 **同步（sync）**；需要调用其它接口时选全部
- 有效期：天数，`0` 表示长期

创建后点眼睛查看明文（`pat_…`），复制到客户端。服务端以 AES-256-GCM 加密存储，明文不落库、不进 localStorage，
可随时再查看或删除；删除后该设备立即失去访问权。

### 3. 客户端绑定

在客户端集合根行 `···` → **同步设置**，填服务端地址 + PAT → **获取项目** → 选项目 → 选方式 → **关联**：

| 方式 | 行为 |
|---|---|
| 自动双向（默认） | 每 120s 对活动集合先拉后推 |
| 手动拉取 | 只在点「立即同步」时跑 |
| 只读镜像 | 只拉不推 |

> 地址规则：本机回环（`localhost` / `127.0.0.1`）可用 `http`；**非回环地址必须 `https`** —— 否则令牌会以明文过网，
> 客户端直接拒绝。反向代理到本服务时，记得把 `TRUSTED_PROXIES` 配成反代地址，限流才按真实客户端 IP 计。

### 4. 同步机制（服务端视角）

- **流水表**：所有实体的写操作都记 `change_log`（项目级自增游标），Web 端改动同样记流水（`device="web"`），
  所以 Web 上改的东西客户端下一轮就能拉到。
- **身份**：实体带 `ext_uid`（客户端 UUID），离线改名 / 移动不丢身份；`sync_op` 按 `(project_id, op_id)` 幂等，重放安全且不同项目互不串缓存。
- **先拉后推**：客户端 `state` 探游标 → `changes` 增量（分页）→ 应用 → 推送本地脏项（精确 dirty + tombstone）。
  游标断层走 `snapshot` 全量对齐。
- **冲突**：push 的 `base_rev` 与服务端 `last_change_id` 不一致时返回 `conflict` 并附服务端版本，
  由客户端决定以哪一边为准（本地副本会留在 `.conflicts/`）。
- **权限**：读同步接口需查询权限；推送需更新权限，批内含删除还需删除权限；只读成员会得到 `rejected.forbidden`。
- **同步范围**：分组、接口、文档、响应示例、环境、变量、字段字典共七类实体。
  secret 变量以客户端口令加密后的 `enc:v1:` 密文同步，服务端**只存不解析**；无明文权限的调用方拿到的是脱敏载荷。
- **图片**：客户端把 Markdown 里的 `/doc-assets/<sha256>` 上传后改写为服务端地址，拉取时再下载回本地 `assets/`。

### 5. API 版本与兼容

- 同时挂载两套前缀：`/api`（历史，已发布的桌面端在用）与 `/api/v1`（新代码与 Web 前端）。
- `GET /api/meta` 做能力协商，客户端连接时校验协议兼容性。
- 鉴权支持 `Authorization: Bearer <JWT>` 与 PAT 两种；JWT 路径每请求回源刷新主体，禁用 / 降权后存量令牌立即失效。

## 数据与备份

- 数据库与上传文件在 `data/` 与 `data/uploads/`（容器里是 `/app/data`、`/app/uploads` 两个卷）。
- **内置备份**：`BACKUP_ENABLED=true` 后按 `BACKUP_INTERVAL_MIN` 自动备份，保留 `BACKUP_RETENTION` 份（默认每天一次、保留 7 份，文件权限 0600）：
  - SQLite：用 `VACUUM INTO` 生成一致性快照，文件名 `<时间戳>-apidoc.db`；
  - PostgreSQL：调用 `pg_dump --format=custom --no-owner --no-privileges` 生成 `<时间戳>-apidoc.dump`
    （需系统有 `pg_dump`，可用 `BACKUP_PG_DUMP` 指定路径）。**缺少 `pg_dump` 不会静默跳过**：启动即打印告警，
    并在 `GET /api/health` 的 `backup.available=false` + `backup.reason` 标记「备份未启用」；后台循环仍保留，
    装好 `pg_dump` 后下一轮自动恢复。连接参数通过 `PG*` 环境变量传给 `pg_dump`，口令不进命令行参数。
  - `docker compose` 默认开启 SQLite 备份（`BACKUP_ENABLED=true`、`BACKUP_DIR=/app/data/backups`）。
- **备份加密**：设置 `BACKUP_ENCRYPT_KEY`（建议高熵随机串，如 `openssl rand -hex 32`）后，备份**落盘前**用
  AES-256-GCM 加密（口令经 SHA-256 派生 32 字节密钥、随机 nonce、64 KiB 分块，文件后缀 `.enc`，权限 0600），
  明文临时文件加密后立即删除；不设置则保持明文备份（兼容既有 SQLite 行为）。密钥不写入日志，**必须与备份文件
  分开保管**（密钥丢失则备份无法恢复）。
- **备份与恢复基线（R8）**
  - 目标：RPO ≤ 24 小时（可把 `BACKUP_INTERVAL_MIN` 调到 60 缩短到 1 小时）、RTO ≤ 30 分钟。
  - 备份目录 `data/backups/` 必须落在持久卷，并定期复制到异机 / 对象存储（同机磁盘损坏时本机备份不可用）。
  - PostgreSQL：内置每日 `pg_dump`（至少保留 7 份，建议 30 天并异机保存），也可配合托管快照；
    恢复用 `pg_restore` 导入空库后启动服务端。
  - 每季度至少做一次恢复演练：从一份真实备份恢复、启动服务、登录并抽查项目 / 同步数据。
- **SQLite 恢复步骤**（会覆盖当前库，先停服务）：
  1. 停止服务：`docker compose stop apidoc`（二进制部署则停进程）。
  2. 选备份：`ls data/backups/*-apidoc.db*`（文件名带时间戳，按时间倒序取需要的那份；加密备份以 `.enc` 结尾）。
  3. 执行恢复（任选一种）：
     - 二进制部署：`go run ./cmd/restore -backup data/backups/<备份文件> -db data/apidoc.db`
     - 容器部署：`docker compose run --rm --entrypoint /app/apirestore apidoc -backup /app/data/backups/<备份文件> -db /app/data/apidoc.db`
     - 加密备份：加 `BACKUP_ENCRYPT_KEY=<口令>` 环境变量或 `-key-file <密钥文件>`；缺密钥 / 错密钥会直接拒绝且**不改动当前库**。
  4. 恢复工具会先判断备份是否加密（加密备份先解密到权限 0600 的临时文件，结束即清理），再对备份执行
     `PRAGMA quick_check`，校验通过后把当前库另存为 `<db>.before-restore-<时间>`，删掉旧的 `-wal/-shm/-journal`
     旁路文件，再原子替换数据库（权限 0600）。
  5. 启动服务：`docker compose up -d apidoc`，登录并抽查数据；确认无误后再手动清理旧库快照。
- **PostgreSQL 恢复步骤**（先停服务端，目标库为空库）：
  1. 执行恢复：`go run ./cmd/restore -driver postgres -dsn 'host=... user=... password=... dbname=apidoc' -backup data/backups/<时间戳>-apidoc.dump[.enc]`
     （加密备份同样用 `BACKUP_ENCRYPT_KEY` 或 `-key-file`；可用 `-pg-restore` 指定 `pg_restore` 路径）。
  2. 工具先 `pg_restore --list` 校验归档完整性，再以 `--no-owner --no-privileges --exit-on-error` 导入；
     命令用参数逐个传递（无 shell 拼接），连接参数走 `PG*` 环境变量，口令不进命令行。`pg_restore` 无整库回滚，
     所以务必先停服务并备份/确认目标库。
  3. 启动服务端并抽查数据。
- **数据库与备份含明文业务数据（变量表可能存令牌），不要提交进仓库、不要贴进 issue。**
  设置 `BACKUP_ENCRYPT_KEY` 只保护备份文件本身，密钥与备份都需妥善保管。
  `server/.gitignore` 已忽略 `*.db`、`*.db-*`、`*.db.bak*`、`*.db.enc`、`*.dump*`、`data/backups/` 等。

## 目录结构

```
server/           Go 后端
  cmd/server/       入口 main.go
  cmd/seed/         超管种子（-force 可重置口令）
  internal/
    config/         配置加载（默认值 < 配置文件 < 环境变量）
    database/       GORM 连接 + 迁移执行
    model/          GORM 实体
    dto/            请求 / 响应契约（按操作拆分）
    repository/     数据访问（仅 CRUD）
    service/        业务逻辑（事务、规则、同步管线）
    handler/        HTTP 层
    router/         路由注册
    middleware/     auth、permission、cors、限流
    pkg/            response、errcode、page、jwt、logger
  migrations/       生产迁移（sqlite/ 与 postgres/ 两套，up/down 成对）
web/              Vue 3 前端（src/{api,router,stores,views,components,types,utils}）
doc/              设计与规范文档（项目开发规范.md 为权威约定）
scripts/          check.sh 等工程门禁
```

## 许可证

MIT（见 [LICENSE](./LICENSE)）。
