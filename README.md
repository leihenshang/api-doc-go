**中文** | [English](README.en.md)

# API-DOC-GO（服务端）

**API-DOC-GO** 是一套轻量的接口文档协作工具。本仓库是它的**服务端 + Web 协作端**：Go（gin + gorm）后端 +
Vue 3 前端，支持 Markdown 文档、按项目 / 分组管理接口、环境变量、导入导出，并为
[api-doc-mygo](https://github.com/leihenshang/api-doc-mygo) 提供 **PAT 鉴权 + 增量双向同步** 能力。

| 仓库 | 作用 |
|---|---|
| **api-doc-go**（本仓库） | 服务端 + Web 端：项目 / 成员 / 权限、接口与文档、变量、导入导出、PAT、同步、只读分享 |
| [api-doc-mygo](https://github.com/leihenshang/api-doc-mygo) | api-doc-mygo 客户端：本地集合（纯文本 YAML）的调试与编写，可绑定本项目双向同步 |
| [api-doc-go-share](https://github.com/leihenshang/api-doc-go-share) | 两端共用的规则：集合格式、变量解析、代码生成、OpenAPI / Postman 转换、同步协议 |

## 功能特性

- 接口 / 文档的 Markdown 编辑与实时预览，按项目、分组组织，支持拖拽排序与回收站（批量还原 / 彻底删除）
- 接口详情分段对齐 api-doc-mygo 客户端：请求参数 / 请求头 / 请求体（含字段表格与备注）/ 认证 / 请求设置 / 脚本 / 断言 / 返回参数 / 响应示例
- 多响应示例（按 `content_type` 渲染）、响应字段说明、接口生命周期（状态 + 版本）
- 项目成员与权限：负责人 / 读写 / 只读，权限矩阵精确到「查询 / 更新 / 删除 / 查看变量明文」
- 环境变量（含 secret 掩码）与请求级变量替换，项目级多环境
- 导入 / 导出：OpenAPI 3.0、Postman、Bruno、Markdown、自包含 HTML、api-doc-go 集合包
- 代码生成（cURL / fetch / axios / Go / Python）、内置 Mock、在线调试代理、契约校验（只读 diff）
- 接口 / 文档修订快照：列表、字段级 diff、回滚
- 只读分享链接（令牌 + 有效期）、全局搜索、中英双语界面
- 面向 api-doc-mygo 客户端的 **PAT 鉴权**与**增量同步**（`change_log` 流水 + 游标、`ext_uid` 离线身份、按 `(project_id, op_id)` 幂等）
- SQLite（默认，纯 Go 驱动，无 CGO）/ PostgreSQL 双支持；SQL 迁移内置且成对（up/down）

## 界面预览

登录：

![登录](doc/web-ui-review-2026-10-18/screenshots/01-login.png)

项目列表：

![项目列表](doc/web-ui-review-2026-10-18/screenshots/02-projects.png)

接口详情（左树 + 分段展示，与 api-doc-mygo 客户端信息结构一致）：

![接口详情](doc/web-ui-review-2026-10-18/screenshots/05-api-detail.png)

变量与环境：

![变量](doc/web-ui-review-2026-10-18/screenshots/09-variables.png)

更多界面见 [`doc/web-ui-review-2026-10-18/screenshots/`](doc/web-ui-review-2026-10-18/screenshots/)。

## 部署

单容器同时托管 Go 服务与前端构建产物，一个端口即可访问。

### Docker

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

## 环境变量

节选，完整变量与默认值见 `server/internal/config`，配置优先级：内置默认值 < `config/config.yaml` < 环境变量；完整参考见 [`doc/环境变量.md`](doc/环境变量.md)。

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

## MCP（AI 工具调用）

Web 服务提供 MCP（Model Context Protocol）端点 `POST /mcp`，AI 工具可经 JSON-RPC 2.0 读写本平台业务数据。
**权限完全复用现有体系**：调用者身份来自令牌所属用户，每个工具都以该身份调用 service，受项目权限位约束；
用户管理、权限管理、系统设置、PAT/令牌管理等平台管理功能**不开放**（不在工具列表中）。

- 令牌与配置：在 Web「个人中心 → MCP」自动确保一枚默认 MCP 令牌（作用域 `*`）；复制配置示例即可接入。
- 安全边界：`/mcp` 只接受带 `mcp` 作用域的 PAT；带 `Origin` 的浏览器请求需在 `MCP_ORIGINS` 白名单内。
- 项目级访问权限：在「个人中心 → MCP」按项目设置 `project.mcp_mode`（读写 / 只读 / 整体停用）。
- 调用记录：每次 `tools/call` 写入一条 `mcp_call_log` 摘要，可在「个人中心 → MCP」查看与过滤。

完整接入步骤、配置示例与安全说明见 [`doc/MCP接入说明.md`](doc/MCP接入说明.md)。

## 与 api-doc-mygo 客户端联动

api-doc-mygo 把集合当成本地文件，服务端只负责「协作 + 版本流水」。绑定后 **一个集合对应一个项目**，双向增量同步。
同步机制、身份与冲突处理、API 版本兼容说明见 [`doc/与api-doc-mygo客户端联动.md`](doc/与api-doc-mygo客户端联动.md)。

## 数据与备份

数据库与上传文件在 `data/` 与 `data/uploads/`，内置备份（SQLite `VACUUM INTO` / PostgreSQL `pg_dump` + 轮转）、
备份加密与 SQLite / PostgreSQL 恢复步骤见 [`doc/数据与备份.md`](doc/数据与备份.md)。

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
