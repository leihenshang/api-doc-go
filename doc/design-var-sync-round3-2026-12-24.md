# 变量同步第三轮：收尾项 4–10

**日期**：2026-12-24
**工作流**：系统设计 / 代码审查 / 回归验证
**参与成员**：甄宇航（主理人）、Cody（代码审查师）、Tessa（测试专家）

---

## 📌 TL;DR

- 已按 4–10 全部调整：文档口径修正、mygo 解析器收口共享 `varx`、移除 `api.script_vars` 旧列并升级集合导入、恢复链路事务化、同步细节/性能/错误提示补齐、旧全局兼容清理、Web 分组数量徽标与接口详情内联编辑请求变量。
- 新增迁移 `0031_drop_api_script_vars`；集合导入 `varsPreRequest` 改落 `variable` 表（scope=1+api_id）。
- 测试全绿：share `go test ./...`、server `go vet ./... && go test ./...`、mygo `FORCE=1 bash scripts/check.sh`（900 tests/race）、Web `i18n:check/type-check/lint/build`。
- 改动已提交并推送：share `a1c8ddf`（docs，最新发布 tag 仍 `v0.17.0`）、server `63ba9ce`、mygo `8a5eb10`。

## 🎯 核心结论卡片

| 项目 | 内容 |
|------|------|
| 整体评级 | 🟢 通过 |
| 阻塞项数量 | 0 |
| 关键行动项 | 3 条 |
| 建议下一步 | 部署前在目标库执行 0031 并目视验收 Web/mygo |

## ✅ 调整明细（4–10）

4. **文档**：`var_{create,update}.yml` 放开分组敏感值；`sync/{meta,changes,push}.yml` 写明 Proto=2、四类变量作用域、`OpResult.uid`、级联删除/恢复、extra 不含 `vars`；对齐方案旧条款标注替代；share README 修正已发布状态（已推送）。
5. **mygo 解析收口 varx**：`send.ResolveWithScopes` 投影四层后走 `varx.Build/ResolveWithBuiltins`；保留 `{{ name : def }}` 空白归一化及 `uuid/timestamp/isoTimestamp/randomInt` 非 `$` 别名。
6. **移除 `api.script_vars`**：服务端模型/DTO/写入删除，迁移 `0031_drop_api_script_vars`（sqlite/postgres up/down）；集合整包导入的 `varsPreRequest` 生成 `variable` 行并写流水；Web 类型移除旧列；接口详情变量段只读写 variable 表。
7. **恢复事务化**：`RestoreApis`/`RestoreDocs` 的祖先分组、分组变量、接口/文档、请求变量与 upsert 广播在同一事务；单条变量还原撞唯一索引只跳过该条并记录日志；广播错误经 `appendChangeTx` 传播。
8. **同步细节**：
   - 环境变量拉取后写入 `b.Pushed` 基线（统一 `scopeVarHash`），先拉后推不再重推；
   - 拉取集合/分组/请求变量按 owner 聚合写盘（dirty 集 + 页末 `flushDeferredScopeSaves`，失败不推进游标）；
   - 变量更新分支补 `rep.Applied`；
   - 无法解密的敏感值保留磁盘密文，并在范围设置/请求变量面板显示可见告警（`ScopeDefaults.SecretsErr` / `Request.VarsErr`）。
9. **旧全局兼容清理**：移除 mygo `global:` 推送标记守卫/`clearDeletedRecord` 旧标记、绑定与轮询/拉取的 `GlobalCursor` 逻辑；移除对应旧测试。
10. **Web 体验**：变量页分组下拉显示分组变量数量 `(N)`；接口详情支持请求变量直接新增/编辑/删除（敏感值编辑走 `with_value=1` 审计回显）。

## ✅ 行动清单

| # | 行动 | 负责角色 | 紧急度 | 预期完成 |
|---|------|---------|--------|---------|
| 1 | 部署前在目标库备份并执行迁移 `0031_drop_api_script_vars`（及 0030） | 发布负责人 | P0 | 部署前 |
| 2 | 真机目视 Web 变量页分组计数/接口详情请求变量编辑、mygo 范围敏感值告警与同步 | 工程负责人 | P1 | 部署前 |
| 3 | 旧客户端/旧数据已明确不兼容：保留 `variable` 表历史 data 情况下确认 `api.script_vars` 删除无外部依赖 | 发布负责人 | P1 | 部署前 |

## ⚠️ 待完善 / 已知局限

- 共享库 `syncapi.State.GlobalCursor` / 服务端兼容响应字段仍保留在协议结构中（客户端已不再使用），彻底移除需下一次共享库协议版本。
- 共享库 README 文档提交在 tag v0.17.0 之后（`a1c8ddf`），tag 内容不变；新版本号未再发。
- mygo 未知内置别名仍不提供 `$` 之外的扩展，仅保留原有四个非 `$` 别名。

## 📚 数据来源 & 成员产出索引

- 主理人：4–10 实施与跨仓验证；方案记录 `api-doc-go/doc/变量优先级与分组变量对齐方案.md` §11。
- 审查/回归：Cody、Tessa 上一轮结论已纳入修复；本轮全门禁重跑结果见上。
- 交付报告目录：`api-doc-go-share/deliverables/engineering-assurance/`。

---

> 本报告由工程保障团队 AI 协作生成，关键决策请由人类工程负责人复核。
