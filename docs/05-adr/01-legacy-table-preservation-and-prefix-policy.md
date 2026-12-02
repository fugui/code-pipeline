# ADR-01：存量业务表名锁定与新增表 `pipeline_` 前缀策略

- **状态**：已采纳 (Accepted)
- **日期**：2026-12-02
- **关联文档**：[04-database-schema.md](../02-design/04-database-schema.md) · [AGENTS.md](../../../AGENTS.md)

---

## 1. 背景

工作区规范要求子系统 GORM 模型必须显式实现 `TableName() string` 并带模块专属前缀（如 `pipeline_`），严禁无前缀裸表。然而检视 `code-pipeline/models/models.go` 发现，现网已有 **16 张自有业务表**均未显式实现 `TableName()`（依赖 GORM 默认复数命名，如 `pipelines`、`execution_schemes`、`managed_repositories`、`managed_committers` 等），且这些表已在现网 PostgreSQL（`code_shield`）稳定运行并沉淀了大量生产数据。

同时，`code-pipeline` 与 `code-bench` 共用同一数据库，已出现过共享表误迁移的问题（早期已通过 `database.OwnModels()` 排除 `users`、`departments`、`architecture_elements`、`repositories`、`sys_audit_logs`）。

---

## 2. 决策

1. **存量 16 张业务表保留现有物理表名，不执行重命名**：
   - 在 M1 拆解 `models/` 的同时，为全部 16 张存量自有模型显式实现 `TableName() string`，将现网既有表名（如 `pipeline_groups`、`pipelines`、`execution_schemes`、`mr_events`、`managed_groups`、`managed_repositories` 等）锁定为代码常量。
   - 不在启动流程中编写存量表的 `ALTER TABLE RENAME` 迁移脚本，彻底规避现网升级时因多副本灰度、外部只读查询、历史脚本或权限不足导致的表丢失/锁表风险。
2. **新增业务表强制 `pipeline_` 前缀**：
   - 从本重构起，未来在 `code-pipeline` 中新增的任何业务表，**必须**显式实现 `TableName() string` 且表名严格以 `pipeline_` 为前缀（如 `pipeline_xxx`）。
3. **废弃表保护原则**：
   - M1 下线 `batch-create-branch` 与 `protected-rules` 路由后，`ManagedProtectedBranchRule`（`managed_protected_branch_rules`）因审批与合规仍在使用而继续保留；`ManagedBatchBranchLog`（`managed_batch_branch_logs`）停止路由暴露，但**严禁在生产库执行 `DROP TABLE`**，保留历史审计证据与可回滚余地。

---

## 3. 备选方案与权衡

| 方案 | 优点 | 缺点与风险 | 结论 |
| :--- | :--- | :--- | :--- |
| **A. 全量重命名存量表为 `pipeline_*`** | 表面上与 `code-archdoc` / `code-contract` 前缀完全一致 | 现网已有历史数据与外部排查 SQL；需写复杂幂等 `ALTER TABLE RENAME`；多实例灰度或回滚老二进制时直接报 `relation does not exist` | 放弃 |
| **B. 存量表 `TableName()` 锁定现网名 + 新表强制 `pipeline_`** | 现网零迁移风险、无缝原地回滚、同样彻底杜绝 GORM 自动命名漂移 | 存量表名缺少统一前缀（属可控历史包袱） | **采纳** |

---

## 4. 约束与后续影响

- `database/db_test.go` 需在 M1 增加 `TestOwnModels_ExplicitTableNames` 断言，确保 `database.OwnModels()` 中全部模型均显式实现了 `Tabler` 接口。
- 未来 Code Review 中凡新增模型未带 `pipeline_` 前缀且未在 `OwnModels()` 登记的，直接驳回。
