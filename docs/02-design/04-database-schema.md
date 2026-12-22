# 数据库 Schema 与模型契约 (`04-database-schema`)

本文档固化 `code-pipeline` 在共享 PostgreSQL 库（默认库名 `code_shield`）中的**共享只读表边界**、**16 张存量自有表契约**以及**后续新表命名规范**。

---

## 1. 共享表隔离红线（严禁在 `code-pipeline` 中迁移）

`code-pipeline` 与 `code-bench` 共用同一 PostgreSQL 实例，以下 5 张表由 `code-bench` 或 `code-common` 负责 DDL 主权，**`database.OwnModels()` 严禁包含这些表**（已由 `database/db_test.go` `TestOwnModels_ExcludesSharedTablesAndReusesDepartment` 守护）：

| 模型名 (`models/`) | 物理表名 | 来源与权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `User` | `users` | `code-common/backend/models.User`（读写用户字段，无 DDL 权） | 通过 `ProvisionPipelineUser` / `SyncPipelineUser` 按 Email/ID 关联用户 |
| `Department` | `departments` | `code-common/backend/models.Department`（只读 + 子树查询） | 供 Committer 与被管仓部门筛选及 `depttree.ResolveSubtreeIDs` 使用 |
| `SysAuditLog` | `sys_audit_logs` | `code-common/backend/models.SysAuditLog`（由 `commonAudit` 写入） | 全局操作审计日志表 |
| `Subsystem` | `architecture_elements` | `models.Subsystem` 显式映射（只读查询） | 关联 `code-bench` 产品(`product`)与子系统(`subsystem`)层级字典 |
| `Repository` | `repositories` | 只读镜像表（不纳入 `OwnModels()` 自动迁移） | 供流水线执行方案绑定代码仓、按产品/子系统过滤与 MR 全览查询 |

> **历史残留清理（M1）**：移除 `database/db.go` 中针对 `users` 表重复且硬编码 `admin@code-shield.com`/`admin123` 的种子用户代码（统一由 `main.go` 调用 `commonAuth.EnsureSeedAdmin(database.DB, "pipeline_admin")` 接管）。

---

## 2. 16 张存量自有业务表字典（锁定表名不变）

根据 [ADR-01](../05-adr/01-legacy-table-preservation-and-prefix-policy.md)，现网已有数据的 16 张业务表**保持既有表名不变**，并在 M1 中全部显式实现 `TableName() string` 以锁定 GORM 映射，防止因结构体改名或 GORM 版本变化导致表名漂移。

| 序号 | Go 结构体 | 锁定 `TableName()` | 归属拆分文件 (`models/`) | 核心字段与关键索引 |
| :---: | :--- | :--- | :--- | :--- |
| 1 | `PipelineGroup` | `pipeline_groups` | `models/pipeline.go` | `group_key`(uniqueIndex), `name`, `is_active`(index) |
| 2 | `Pipeline` | `pipelines` | `models/pipeline.go` | `group_id`(index), `pipeline_id`(uniqueIndex), `name`, `type`, `status`(index), `service_id`, `workspace_id`, `owner_id` |
| 3 | `ExecutionScheme` | `execution_schemes` | `models/pipeline.go` | `repository_id`(index, `idx_es_repo_branch`), `branch`(index `idx_es_repo_branch`, json:`branchs`), `pipeline_id`(column:`pipeline_id`, index), `execution_scheme_id`, `code_checker_task_id`, `mr_binding_id`, `execution_plan_id`, `mr_trigger`, `daily_build`, `custom_attributes` |
| 4 | `MrEvent` | `mr_events` | `models/mr.go` | `mr_id`(index), `mr_num`, `repo_name`, `action`, `is_proto_change`(index), `interface_files`, `payload` |
| 5 | `ManagedGroup` | `managed_groups` | `models/managed_repo.go` | `id`(托管平台 Group ID), `path`(index), `full_path`(uniqueIndex), `parent_id`(index), `synced_at`, `is_hidden` |
| 6 | `ManagedRepository` | `managed_repositories` | `models/managed_repo.go` | `id`(托管平台 Project ID), `managed_group_id`(uniqueIndex `idx_mg_repo`), `name`(uniqueIndex `idx_mg_repo`), `owner_id`(index), `department_id`(index), `subsystem_id`(index), `is_archived`(index), `is_hidden`(index), `bench_sync_status`（历史列 `sync_to_bench` 按 ADR-01 保留不 DROP，但代码已移除读写，单向同步以 CodeBench 台账 `repositories` 为唯一事实源） |
| 7 | `ManagedMemberAccess` | `managed_member_accesses` | `models/managed_repo.go` | `source_type`+`source_id` (`idx_mma_source` / `idx_mma_lookup`), `principal_type`+`principal_id`, `access_level`, `sync_status` |
| 8 | `ManagedBranchMonitor` | `managed_branch_monitors` | `models/managed_repo.go` | `managed_repository_id`(`idx_mbm_repo_status`), `branch_name`(index), `last_commit_time`(index), `is_merged`(index), `is_protected`(index), `status`(`idx_mbm_repo_status`) |
| 9 | `ExecutionReport` | `execution_reports` | `models/execution.go` | `task_id`(uniqueIndex), `task_type`(index), `repo_name`(index), `status`(index), `build_details`, `code_check_details`, `log_content` |
| 10 | `ManagedRepoApproval` | `managed_repo_approvals` | `models/approval.go` | `type`(`repo_create`/`protected_branch`), `applicant_id`, `managed_group_id`, `repo_id`, `status`, `approver_id` |
| 11 | `ManagedBatchBranchLog` | `managed_batch_branch_logs` | `models/approval.go` | `batch_id`(index), `feature_name`, `creator_id`（M1 下线对应接口，但禁止生产 `DROP TABLE`） |
| 12 | `ManagedProtectedBranchRule` | `managed_protected_branch_rules` | `models/approval.go` | `managed_repository_id`(index), `branch_pattern`, `allow_force_push`, `require_mr_audit`（审批与合规引擎仍在用，长期保留） |
| 13 | `ComplianceBaseline` | `compliance_baselines` | `models/compliance.go` | `name`(uniqueIndex), `is_default`(index), `rules`(JSON), `group_ids`(JSON) |
| 14 | `RepoComplianceReport` | `repo_compliance_reports` | `models/compliance.go` | `managed_repository_id`(index), `baseline_id`(index), `score`, `grade`, `details`(JSON), `audited_at`(index) |
| 15 | `ManagedCommitter` | `managed_committers` | `models/committer.go` | `user_id`(index), `account`(index), `external_id`(index), `appointed_at`, `status`(index), `change_log`(JSON) |
| 16 | `MergeGateLog` | `merge_gate_logs` | `models/committer.go` | `project_id`(index), `mr_iid`(index), `username`(index), `committer_id`(index), `passed`, `created_at`(index) |

---

## 3. `models/` 拆分结构与新表硬性规范

### 3.1 `models/` 按领域拆文件（M1 完成）
将原 `models/models.go`（435 行）拆分为以下按域文件（包名仍为 `package models`，完全兼容外部引用）：
- `models/shared.go`：`User`、`Department`、`SysAuditLog`、`AuditLevel` 别名、`Subsystem`（含 `TableName` 与 `AfterFind`）与 `Repository`。
- `models/pipeline.go`：`PipelineGroup`、`Pipeline`、`ExecutionScheme` 及远端交互结构体（`MRBinding`、`CheckerTaskInfo`、`RemoteExecutionScheme`、`RemoteExecutionPlan`）。
- `models/mr.go`：`MrEvent`。
- `models/execution.go`：`ExecutionReport`。
- `models/managed_repo.go`：`ManagedGroup`、`ManagedRepository`、`ManagedMemberAccess`、`ManagedBranchMonitor`。
- `models/approval.go`：`ManagedRepoApproval`、`ManagedBatchBranchLog`、`ManagedProtectedBranchRule`。
- `models/compliance.go`：`ComplianceBaseline`、`ComplianceRule`、`RepoComplianceReport`、`ComplianceCheckResult`。
- `models/committer.go`：`ManagedCommitter`、`MergeGateLog`。
- `models/config.go`：保持配置结构体与校验逻辑，补充可配置的执行报告日志目录 `ExecutionLogDir`（默认 `logs`）。

### 3.2 新增业务表前缀强制约定
从 M1 起，后续所有新功能新增的 GORM 模型**必须显式实现 `TableName() string` 且表名必须以 `pipeline_` 为前缀**（例如 `pipeline_xxx`），严禁无前缀裸表。
