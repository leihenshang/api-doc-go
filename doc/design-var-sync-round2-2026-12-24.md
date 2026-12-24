# 变量同步第二轮：联调验收与后续项调整

**日期**：2026-12-24
**工作流**：工作流 2（系统设计）/ 工作流 1（代码审查）/ 回归验证
**参与成员**：甄宇航（主理人）、Cody（代码审查师）、Tessa（测试专家）

---

## 📌 TL;DR（执行摘要）

- 按上一轮推荐优先级完成全部项：**共享库收口（varx 新顺序 + syncapi Proto 2）**、**变量同步统一（请求/集合/分组/环境四类）**、分组敏感值、ext_uid 稳定、范围设置原子写、回收站恢复策略、Web 体验、文档清理；并完成真实服务端联调验收。
- 同步协议做破坏性统一（Proto 1→2，不考虑旧数据兼容）：请求级变量走 `variable` 表 `scope=1+api_uid`，移除 API extra `vars`；集合级=`scope=2+env_uid空`；分组级=`scope=3+group_uid`；`OpResult.uid` 回传规范 `ext_uid`。
- 服务端新增迁移 `0030_variable_cascade_delete`：只随父级级联删除的变量在回收站恢复时复原，手工删除的变量不复活；恢复逐条跳过同名冲突并先广播分组再广播变量。
- 独立审查指出 6 类问题（不可解密密文被清空、Web `script_vars` 双源、请求变量删除不传播、恢复误复活、恢复冲突、并发同名竞态），已全部修复并有回归测试；最终审查修复后全门禁通过，真实服务端 E2E（S01–S23）PASS。
- 改动未提交；三仓工作树保留改动待复核。本地联调靠父目录 `go.work`（`scripts/gowork.sh` 已指向 `api-doc-mygo`）；发布前需先给 share 打 `v0.17.0` 并把两端 `go.mod` require 升到该版本。

---

## 🎯 核心结论卡片

| 项目 | 内容 |
|------|------|
| 整体评级 | 🟢 通过（可复核后提交） |
| 阻塞项数量 | 0（审查建议项已修复并回归） |
| 关键行动项 | 4 条 |
| 建议下一步 | 复核三仓 diff → 发布 share v0.17.0 → 两端升 require → 先服务端后 mygo 发布 |

---

## ✅ 调整内容（按推荐优先级）

### 1. 联调验收（真实服务端 E2E）
- 临时 SQLite 服务端启动（端口 19091、独立临时库），迁移 0001–0030 自动执行成功；`SYNC_E2E=1 TestSyncE2ELiveServer` 全 PASS（协议 Proto=2、23 个场景，含推送/拉取/冲突/删除/敏感值）。
- 自动化验证：
  - share：`go test ./...`（全部包）
  - server：`go vet ./...` + `go test ./...`
  - mygo：`FORCE=1 bash scripts/check.sh`（static/build/vet/test/race 901 tests/mygo vet）
  - web：`npm run i18n:check` / `type-check` / `lint` / `build`

### 2. 共享库收口（api-doc-go-share）
- `varx`：作用域改为 `ScopeRequest / ScopeFolder / ScopeCollection / ScopeEnvironment`；`Var.Depth` 表示分组距离；`Rank` 统一为 请求(1) > 分组(10+Depth) > 集合(1000) > 环境(1001)。服务端 `variable_view.go varRank` 改为投影调用共享实现，不再自带排名。
- `syncapi`：`Proto=2`；新增 `VarScopeRequest/Project/Folder`；`OpResult.UID`；移除 `ExtraKeyVars/ScriptVar`；补齐 v0.16.0 基线（`TypeDefaults`/`extra.go`）。
- 三仓本地联动：`scripts/gowork.sh` 指向 `api-doc-mygo`；mygo 脚本去掉强制 `GOWORK=off`，支持父目录 `go.work`。

### 3. 变量同步统一（服务端 + mygo）
- 四类变量统一：请求级 `scope=1 + api_uid`、集合/通用 `scope=2 + env_uid 空`、环境级 `scope=2 + env_uid`、分组级 `scope=3 + group_uid`；API extra `vars` 通道删除。
- 服务端 `upsertVariable`：按「作用域+owner+名称」复用已有行、保留 `ext_uid`、返回 `OpResult.uid`；同作用域并发首推同名时重查复用。
- 服务端删除/恢复：API/分组删除在事务内级联软删请求/分组变量并写流水；`DeleteApi` 同样事务化；回收站恢复连带恢复（`delete_cascade` 标记，迁移 0030），逐条跳过同名唯一索引冲突，先广播分组 upsert 再广播变量，操作人记录真实用户。
- mygo：新增 `internal/app/sync_scope_vars.go`，集合级与请求级变量双向同步；本地删除走 pending delete / 推送基线差集，拉取后记录推送基线；远程删除清理推送键；UID 采纳覆盖环境/集合/分组/请求；范围合并停用行不覆盖上层启用变量。
- Web：接口详情「变量」段改为读取 variable 表（scope=1+api_id），不再读写 `api.script_vars` 旧列。

### 4. 分组变量敏感值
- 服务端放开 `scope=3` 的 `is_secret`（掩码/明文权限沿用变量统一规则）。
- mygo 本地以 `secretbox`（`seal:v1:`）落盘，同步用同步口令 `enc:v1:` 密文；无口令跳过并报错。本机无法解封时保留磁盘密文、禁止再次加密推送，避免覆盖为空。
- Web 变量弹窗对分组变量开放敏感值勾选。

### 5. ext_uid 稳定
- 服务端复用已有行时保留原 `ext_uid`，通过 `OpResult.uid` 下发；mygo 环境/集合/分组/请求变量均采纳新 UID 并迁移推送基线/revision。

### 6. 范围设置保存原子化
- `scopeFile` 已知键（params/headers/vars/scriptPre/scriptPost/auth）始终显式输出，避免未知字段合并复活已清字段；`SaveCollectionScope/SaveFolderScope` 单次写盘。
- explorer 写盘改为同目录临时文件 + `Sync()` + rename 原子替换，保留未知嵌套子字段。

### 7. 回收站策略
- 见上：`delete_cascade` 区分级联/手工删除；恢复接口/分组时只恢复级联变量；恢复失败单条跳过不阻断整批。

### 8. Web 体验小项
- 无接口目录时分组变量空态引导（`variable.emptyNoGroups` 中英文案）；筛选分组被删后自动回落「全部分组」；分组敏感值勾选开放。

### 9. 文档清理
- `README.md/README.en.md/doc/项目介绍.md/下一步路线图.md` 等当前时态表述统一指向 `api-doc-mygo`；历史评审文档标注原 `api-doc-go-client` 出处；AGENTS、变量规划、对齐方案补充新协议/迁移/恢复策略。

---

## ✅ 行动清单

| # | 行动 | 负责角色 | 紧急度 | 预期完成 |
|---|------|---------|--------|---------|
| 1 | 复核三仓未提交 diff（share/server/mygo/web 文档）后提交 | 工程负责人 | P0 | 本轮 |
| 2 | 在 share 仓库打 `v0.17.0` tag 并发布，再把 server/mygo 的 `go.mod` require 从 v0.16.0 升到 v0.17.0（当前靠父目录 go.work 用本地 share） | 发布负责人 | P0 | 发布前 |
| 3 | 发布顺序：先服务端（执行迁移 0030）再 mygo 客户端；旧协议客户端会被 Proto=2 拒绝 | 发布负责人 | P0 | 发布时 |
| 4 | 真机目视：Web 变量页分组敏感值/空态、接口详情请求变量段；mygo 集合/请求/分组变量同步与 mask | 工程负责人 | P1 | 发布前 |

---

## ⚠️ 待完善 / 已知局限

- **客户端解析仍未直接复用 `varx`**：mygo 仍用 `internal/send` 自建解析器（顺序已与 varx 一致，且修正了停用行不覆盖上层启用变量）；后续可整体迁到共享 `varx` 实现。
- **恢复链路事务边界**：`RestoreApis` 的接口还原与变量还原仍非同一 DB 事务（已改为逐条跳过冲突、不阻断整批）；恢复分组/接口广播使用 `recordChange`，失败仅忽略（沿用既有模式）。
- **推送放大**：拉取后的环境变量尚未写入推送基线，先拉后推可能重推一次（集合/分组/请求已写基线）；同一批多个变量逐个写盘（未按 owner 聚合）。
- **旧数据兼容**明确放弃：协议 Proto=2、旧 `script_vars` 仅保留列不再作为通道、旧 `scope=3` 无 `group_uid` 视为非法。
- `go.work` 为本机生成文件（不在任一仓库内）；干净环境构建前必须完成 share v0.17.0 发布与 require 升级。

---

## 📚 数据来源 & 成员产出索引

- 主理人：整体方案、跨仓实施与汇编；方案/实施记录见 `api-doc-go/doc/变量优先级与分组变量对齐方案.md` §10。
- Cody（代码审查师）：独立静态审查，提出不可解密密文清空、Web `script_vars` 双源、请求变量删除传播、恢复误复活、恢复冲突、并发同名竞态等问题；修复后复验。
- Tessa（测试专家）：独立回归验证 PASS（share/server/mygo 全量测试与重点行为核对），并提出恢复误复活、UID 采纳测试缺口、集合写盘测试缺口等。
- 关键新增测试：
  - `api-doc-go/server/internal/service/variable_sync_unified_test.go`
  - `api-doc-mygo/internal/app/sync_scope_vars_test.go`
  - `api-doc-mygo/internal/store/scope_test.go`
  - `api-doc-go-share/varx/varx_test.go`、`syncapi/syncapi_test.go`

---

> 本报告由工程保障团队 AI 协作生成，关键决策请由人类工程负责人复核。
