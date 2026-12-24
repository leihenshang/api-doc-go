# 变量优先级对齐与分组变量（服务端 + Web + mygo 同步）交付报告

**日期**：2026-12-24
**工作流**：工程保障工作流 2（系统设计）+ 实施 / 审查 / 独立回归
**参与成员**：Zhen（主理人）、Cody（代码审查师）、Tessa（测试专家）
**需求**：把服务端变量解析优先级改成与桌面客户端 mygo 一致；服务端/Web 支持「分组变量」展示与设置；mygo 推送（并拉取）分组变量；方案落入 `api-doc-go/doc` 并列出任务清单。

---

## 📌 TL;DR（执行摘要）

- 服务端变量优先级已统一为与 mygo 一致：**请求 > 分组（近者优先）> 项目通用 > 当前环境**，`ResolveVariables` / `resolveTable`（代码、Mock、在线调试）/ `SummarizeVariables` 共用同一排序；共享包 `varx` 本轮未动（本地 share 仓库停在 v0.15.3，且不发版），排序改在 `service/variable_view.go varRank` 本地实现。
- 新增**分组变量**（`variable.scope=3 + group_id`，迁移 0029，局部唯一索引 `uk_variable_group_key`）：服务端 CRUD/校验/解析/摘要/同步（载荷复用 `scope=3 + group_uid`，无新协议字段）、删除分组级联（REST 与同步路径均事务化并写变量删除流水）、Web 变量页作用域/筛选/分组选择/归属列/来源文案/优先级文案。
- mygo：新增 `pushFolderVars`（在 `pushGroups` 之后）与拉取写入 `folder.yml` 的 `mygoSettings.vars`（新增可选 `uid`），本地删除记录待删、删除分组把分组变量排在分组前；兼容旧 `scope=3` 无 `group_uid` 的全局变量记录继续跳过；顺带修复 `SaveFolderScope/SaveCollectionScope` 清除字段被旧文件合并复活的问题。
- 验证：服务端 `go vet` + `go test ./...` 全绿；Web `i18n:check` / `type-check` / `lint` / `build` 全绿；mygo `FORCE=1 bash scripts/check.sh` 全绿（891 tests / race / mygo vet）。审查与独立回归均 PASS（审查先发现 1 个阻塞项「增量删除无 payload 时客户端识别不了分组变量」，已修复并复验）。
- 方案与任务清单已落盘：`api-doc-go/doc/变量优先级与分组变量对齐方案.md`；改动已提交：`api-doc-go` 3a5e0f2、`api-doc-mygo` 3374111。

---

## 🎯 核心结论卡片

| 项目 | 内容 |
|------|------|
| 整体评级 | 🟢 通过（可交付） |
| 阻塞项数量 | 0（审查阶段 1 项已修复复验） |
| 关键行动项 | 4 条 |
| 建议下一步 | 复核 diff 后提交；按「先服务端、后客户端」顺序发布；Web 真机目视一次变量页分组作用域 |

---

## 1. 需求与目标

1. **阶段 A**：服务端变量优先级改为与 mygo 一致的 `请求 > 分组（近者优先后代覆盖父）> 集合/项目通用 > 环境`。
2. **分组变量**：服务端与 Web 支持分组（目录）变量的展示与设置（增删改、筛选、归属、参与解析/代码/Mock/在线调试）。
3. **mygo 推送**：把本地已有的分组变量（`folder.yml` 的 `mygoSettings.vars`）推送到服务端，并拉取服务端的分组变量更新/删除，两端一致。
4. 方案与任务清单写入 `api-doc-go/doc/`。

非目标（记入方案文档）：服务端独立「集合作用域」新层级、请求级变量两条通道统一、分组变量敏感值、更新共享包 `varx/syncapi` 并发布。

---

## 2. 高层设计

### 2.1 统一优先级

| 排名 | 层级 | 实现 |
|---|---|---|
| 1 | 请求变量 `scope=1` | `varRankRequest = 1` |
| 10+depth | 分组变量 `scope=3`（接口所在分组 depth=0，父分组 +1） | `varRankFolderBase = 10 + 祖先链深度`；非祖先分组不参与 |
| 1000 | 项目通用 `scope=2, env_id=0` | `varRankCommon` |
| 1001 | 当前环境 `scope=2, env_id=当前环境` | `varRankEnv` |

- 排序在 `server/internal/service/variable_view.go varRank` 本地实现，不再调用 `share/varx.Rank`（旧顺序）；`varx` 继续只负责占位符渲染与掩码（`renderVars` 已先把表降成单层再 `Build`）。
- `folderChainDepth` / `folderDepthForAPI`（`variable_resolve.go`）沿 `p_id` 构建祖先深度表（带环保护）；`SummarizeVariables` 按每个接口的分组链判断分组变量覆盖。

### 2.2 数据模型与迁移

- `model.Variable` 新增 `GroupID` 列；`uk_variable_key` 增加 `AND scope <> 3`（避免不同分组同名撞键），新增 `uk_variable_group_key(group_id, name) WHERE is_deleted = 0 AND scope = 3` 与 `idx_variable_group`。
- 迁移：`migrations/{sqlite,postgres}/0029_variable_group.{up,down}.sql`。
- `normalizeVariable` 接受 `scope=3`：要求 `project_id + group_id`、分组属于项目且为接口目录（`GroupTypeAPI`）；v1 拒绝 `is_secret=1`。

### 2.3 同步协议（复用现有字段，不改 `syncapi.Proto`）

- 分组变量条目：`Type=variable`、`scope=3`、`group_uid=<分组 ext_uid>`、`name/value/enabled/description`。
- 服务端：`varSyncPayload`/`varSyncPayloadWith` 填 `GroupUID` 与 `Description`（仅 scope=3）；`upsertVariable` 接受 `scope=3 + group_uid`（空 `group_uid` → invalid；分组不存在 → parent_missing；`e==nil` 先按 `(project, group, name)` 复用 Web 创建的已有行，避免唯一键冲突）。
- 删除：**增量删除条目无 payload**（`changeItems` 对所有实体统一如此）。客户端按 `UID` 本地反查：先匹配本地记录 `v.UID`，再匹配 `<folderUID>:<name>` 且要求 `folderVarUID(f,v)` 一致；未命中才走旧全局 tombstone 跳过。快照删除仍用 payload（`scope=3 + group_uid + name`），并优先按 UID 匹配。
- 分组删除级联：REST `DeleteGroup` 与同步 `applyDelete(group)` 均在同一事务内先删分组变量（逐条写变量删除流水）再删分组并写流水；顺序一致（变量在前、分组在后）。

### 2.4 mygo 客户端

- 推送：`pushFolderVars`（`pushGroups` 之后）遍历全部分组；`UID` 优先用已记录的服务端 UID（Web 建的随机 UUID），否则 `<分组UID>:<变量名>`；脏检查键 `var:<分组UID>:<变量名>`；分组未落地（无 `Pushed["group:..."]` 且无 `Revs`）时跳过。
- 拉取：`applyFolderVariable` 写入 `folder.yml` 的 `mygoSettings.vars`（按名字 upsert、记 `UID`、存 `Description`）；`applyFolderVariableDelete` 删除并保存；无 `group_uid` 的旧 `scope=3` 仍按已移除全局变量跳过。
- 本地删除：`ScopeState.save` 记录被移除分组变量的待删意图（UID 优先用记录值）；`folderDeleteTargets` 把分组变量排在分组前；`reconcilePendingDeletes` 把分组变量计入 live；`pushDeletes`/`cancelPendingDelete` 的旧全局守卫收紧为「无冒号且 `Pushed["global:"+uid]` 非空」。
- 存储：`folder.yml` 的 `mygoSettings.vars` 新增可选 `uid`（旧文件兼容）；`SaveFolderScope/SaveCollectionScope` 先清旧块再写新块，避免 `writePreservingUnknown` 把已删除的嵌套字段合并复活。

### 2.5 Web「变量」页

- `Scope` 增加 `Folder: 3`；作用域筛选与新建/编辑支持「分组变量」；选中分组作用域时显示分组筛选与「所属分组」选择（`listGroups(projectId, 1)`，只列接口目录）；分组必填校验；分组作用域隐藏/禁用敏感值并强制 `is_secret=0`。
- 「归属」列显示分组名；`ResolveItem.source` 增加 `'folder'`，`vartext.ts sourceLabel` 与 `varSource.folder` 中英文补齐；`variable.subBefore` 更新为「请求 > 分组 > 通用 > 当前环境」。
- i18n：`zh-CN.ts` / `en-US.ts` 同步新增 `scopeFolder / groupField / groupPlaceholder / groupAll / groupRequired / varSource.folder`，`npm run i18n:check` 670/670 对齐。

---

## 3. 实施清单

### 服务端 / Web（`api-doc-go`）

- 修改：`server/internal/model/variable.go`、`server/internal/dto/dto.go`、`server/internal/repository/variable.go`、`server/internal/service/{variable,variable_view,variable_resolve,sync_payload,sync,sync_apply,content}.go`。
- 新增迁移：`server/migrations/{sqlite,postgres}/0029_variable_group.{up,down}.sql`。
- 新增测试：`server/internal/service/variable_folder_test.go`（优先级、摘要/载荷、推送校验/复用、REST 与同步删除级联、校验与唯一性）；更新 `variable_test.go`、`sync_globalvar_test.go`。
- 修改 Web：`web/src/views/project/VariableView.vue`、`web/src/api/variable.ts`、`web/src/types/entities.ts`、`web/src/utils/vartext.ts`、`web/src/i18n/locales/{zh-CN,en-US}.ts`。
- 文档：新增 `doc/变量优先级与分组变量对齐方案.md`（方案 + 任务清单 + 实施/验收记录 + 残余风险）；更新 `AGENTS.md`、`doc/变量与环境功能规划.md`、`doc/api_docs/variable/var_{create,update,delete,list,resolve}.yml`、`doc/api_docs/sync/changes.yml`。

### 客户端（`api-doc-mygo`）

- 修改：`internal/store/scope.go`、`internal/app/{sync_engine,sync_payload_apply,sync_push,sync_deletes,sync_delete_helpers,scope_state}.go`、`internal/i18n/locale_en.go`。
- 新增：`internal/app/sync_folder_vars.go`、`internal/app/sync_folder_vars_test.go`。

---

## 4. 验证记录

| 范围 | 命令 | 结果 |
|---|---|---|
| 服务端 | `cd server && go vet ./... && go test ./...` | 全绿（含 `internal/database` 迁移测试、`internal/service` 36s） |
| Web | `npm run i18n:check` / `type-check` / `lint` / `build` | 全绿（670/670 key） |
| mygo | `FORCE=1 GOWORK=off TMPDIR=... bash scripts/check.sh` | 全绿（static ok / build / vet / 891 tests / race / mygo vet） |
| 独立审查（Cody） | 静态审查 + 临时探针 | 初轮发现 B1 阻塞（增量删除无 payload 客户端识别不了分组变量）→ 修复后复核 **Approve** |
| 独立回归（Tessa） | 现有测试 + 独立探针 | **PASS**（双 UID 真实删除生效、同名不同 UID 不误删、删除后 push 不复活、分组删除事务/流水、迁移与索引、门禁全绿） |

**审查发现的阻塞项与修复（B1）**：服务端 `changeItems` 的删除条目不带 payload（所有实体统一），初版客户端只在 `p.Scope==3` 时识别分组变量，导致增量删除被跳过、本地残留且下次推送会把已删变量 upsert 复活。修复：`findFolderVariable` 按本地 `UID` 或 `<groupUID>:<name>` 精确定位；`applySyncVariableDelete` 对 `Scope==0/3` 无 payload 先反查；快照路径优先按 UID 匹配；测试改为真实无 payload 删除形态并覆盖 `<grp>:name` 与 Web 随机 UUID 两种 UID。

**审查建议采纳**：REST `DeleteGroup` 事务化并统一流水顺序；`normalizeVariable` 限定接口目录；`listGroups(projectId, 1)`；`folderDepthForAPI` 不再吞非 NotFound 错误；`pushFolderVars` 跳过未落地分组；`folderVarUID`/删除比较/upsert 匹配统一 `TrimSpace`；`cancelPendingDelete` 旧全局守卫对齐；同步/变量文档旧「全局变量」措辞清理。

---

## 5. 残余风险与后续

2. 回收站 `RestoreGroups` 只还原分组，不还原级联软删的分组变量（变量无恢复接口）。
3. 本地新建且从未推送过的分组变量删除时会生成「不清楚服务器上的版本」确认项（与环境变量同源）。
4. `SaveFolderScope/SaveCollectionScope` 采用两次写盘（先删旧块再写新块），非原子；后续可改进为单次编码剔除旧块或临时文件 + rename。
5. 同步推送复用 Web 同名分组变量时会改写其 `ext_uid`（随机 UUID → `<分组UID>:<变量名>`）；`uk_variable_ext_uid` 全局唯一依赖分组 UID 全局唯一。
6. `applyFolderVariable` 更新已有变量时未累加 `rep.Applied`（与环境变量行为一致，属统计口径）。
7. **部署顺序**：先升服务端、再升 mygo 客户端（旧服务端对 `scope=3` 推送回 `rejected/invalid`，不丢数据但反复报错重试）。
8. 项目级「集合变量」在 mygo 仍未同步（`CollectionVars/FolderVars` 只有分组变量本轮纳入同步；集合变量仍本地），服务端「项目通用」目前作为其语义对应物；若未来需要真正的集合变量同步需另行设计。

---

## 6. 行动清单

| # | 行动 | 负责角色 | 紧急度 | 预期完成 |
|---|------|---------|--------|---------|
| 1 | 复核 `api-doc-go` 与 `api-doc-mygo` 两仓 diff 并提交（含新增迁移 0029、新增测试与方案文档） | 服务端/客户端开发 | P0 | 发布前 |
| 2 | 按「先服务端、后 mygo 客户端」顺序发布；发布说明写明旧 `scope=3` 无 `group_uid` 被拒、旧客户端行为 | 发布负责人 | P0 | 发布窗口 |
| 3 | 真机/浏览器目视：Web 变量页新增分组变量（创建/编辑/删除/筛选/归属），mygo 分组设置改变量后同步到 Web 再改回 | QA | P1 | 提交后 1 天 |
| 4 | 后续排期：集合变量同步、范围保存原子化、`RestoreGroups` 恢复变量策略、分组变量敏感值/空态引导 | 后端/客户端 | P2 | 下个迭代 |

---

## 7. 数据来源与成员产出索引

- 方案与任务清单（含实施记录、验收记录、残余风险）：`api-doc-go/doc/变量优先级与分组变量对齐方案.md`。
- 代码审查（Cody）：初审 B1 阻塞 + R1–R12 建议；复核 **Approve**（B1 修复成立、无新阻塞）。
- 独立回归（Tessa）：服务端优先级/同步/迁移/删除级联、mygo 推送/拉取/删除/不复活、Web 门禁全部 **PASS**。
- 相关变更：`api-doc-go/server`（变量模型/服务/迁移/同步/测试）、`api-doc-go/web`（变量页/API/i18n）、`api-doc-mygo`（scope 存储/同步推送拉取/删除/测试）。

---

> 本报告由工程保障团队 AI 协作生成，关键决策请由人类工程负责人复核。
