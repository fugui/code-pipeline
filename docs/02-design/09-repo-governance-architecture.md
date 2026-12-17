# 代码仓治理专项系统架构设计 (`09-repo-governance-architecture`)

> 关联需求：[03-repo-governance-program.md](../01-features/03-repo-governance-program.md) · 接口契约：[08-repo-governance-api.md](../03-api/08-repo-governance-api.md) · 实施任务：[10-repo-governance-tasks.md](../04-tasks/10-repo-governance-tasks.md)

---

## 1. 模块与三层 DI 分层拓扑

严格遵循 ADR-02 / ADR-05 的三层 DI 与粗粒度域拆分，新增独立治理领域包：

```text
models/governance.go                  # 5 张 pipeline_* 新表模型与领域结构体
repositories/governance_repo.go       # GovernanceRepository 接口 + GORM 实现，挂载于 Store
services/governance/
  ├── service.go                      # 公共依赖聚合、共享标签/白名单解析与工具函数
  ├── notification_service.go         # 站内通知发送（DedupeKey 幂等）+ 可插拔 Webhook 推送
  ├── quadrant.go                     # 纯函数：R1 16→4 四象限判定规则引擎
  ├── quadrant_service.go             # R1 三端关联评估与 CSV 导出（复用 architecture_elements + URL 兜底）
  ├── branch_cleanup_service.go       # R3 跨仓批量清理编排：白名单防护、Dry-Run、Worker 池、恢复
  ├── branch_claim_service.go         # R4 未合并分支通知建单、认领、超期分级升级与停滞候选
  ├── housekeeping_service.go         # R0/R4/R5 每日闭环调度：快照采集 + 豁免提醒 + 认领生命周期
  └── dashboard_service.go            # R6 部门/组排行榜、周环比、90 天趋势、治理进度、周报导出
handlers/governance/
  ├── handler.go                      # 路由注册与子处理器聚合
  ├── notification.go                 # 站内通知接口
  ├── quadrant.go                     # R1 四象限评估与导出接口
  ├── branch_cleanup.go               # R3 批量清理与恢复接口
  ├── branch_claim.go                 # R4 认领与通知接口
  ├── dashboard.go                    # R6 看板与周报接口
  └── housekeeping.go                 # 运维手动触发每日巡检收尾动作
```

### 跨包解耦契约（消费者定义接口）
- `services/compliance/scheduler.go`：通过 `SetCycleLocker(...)` 与 `SetPostCycleHook(...)` 注入周期分布式锁与每日收尾钩子，避免 `compliance` 包反向依赖 `governance`。
- `services/repo/approval_service.go`：定义 `QuadrantEvidenceProvider` 与 `GovernanceNotifier` 最小接口，在 `services/container.go` 注入，避免 `repo` 与 `governance` 循环依赖。
- `services/repo/repo_service.go`：定义 `BranchClaimNotifier` 最小接口，使 `NotifyBranchOwner` 无缝切换为真实认领建单 + 站内通知。

---

## 2. 数据库 Schema 设计（`pipeline_` 前缀隔离）

### 2.1 新建 5 张自有表（均注册至 `database.OwnModels()`）

1. **`pipeline_governance_daily_snapshots`**（`GovernanceDailySnapshot`）
   - 唯一复合索引：`idx_gov_snap_date_scope` (`snapshot_date`, `scope_type`, `scope_id`)
   - 维度：`scope_type` (`global` | `department` | `managed_group`)、`scope_id`、`scope_name`
   - 指标：`total_repos`, `active_repos`, `archived_repos`, `arch_bound_repos`, `ci_connected_repos`, `exempt_repos`, `archive_candidate_repos`, `bind_required_repos`, `pending_refresh_repos`, `total_branches`, `stale_unmerged_branches`, `stale_merged_branches`, `compliance_report_count`, `compliance_avg_score`, `compliance_ab_count`, `active_exemptions`

2. **`pipeline_notifications`**（`Notification`）
   - 索引：`recipient_id`、`is_read`、`category`、`created_at`
   - 幂等键：`dedupe_key` (`varchar(180)`, `uniqueIndex`, 指针类型 `*string` 允许为空时忽略唯一冲突)
   - 字段：`severity` (`info` | `warning` | `critical`)、`title`、`content`、`link_path`、`resource_type`、`resource_id`、`is_read`、`read_at`、`webhook_status` (`skipped` | `sent` | `failed`)、`webhook_error`

3. **`pipeline_branch_cleanup_jobs`**（`BranchCleanupJob`）
   - 字段：`operator_id`, `operator_name`, `status` (`pending` | `running` | `completed` | `partial_failed` | `failed` | `cancelled`), `filter_snapshot` (JSON), `total_branches`, `completed_branches`, `success_count`, `fail_count`, `error_message`, `started_at`, `finished_at`

4. **`pipeline_branch_cleanup_items`**（`BranchCleanupItem`）
   - 索引：`job_id`、`managed_repository_id`、`status`
   - 快照字段：`repo_name`, `branch_name`, `commit_hash`, `last_author`, `last_author_email`, `last_commit_time`, `status` (`pending` | `deleted` | `failed` | `restored` | `skipped`), `error_message`, `executed_at`, `restored_at`, `restored_by`

5. **`pipeline_branch_claims`**（`BranchClaim`）
   - 唯一复合索引：`idx_branch_claim_repo_branch` (`managed_repository_id`, `branch_name`)
   - 唯一索引：`claim_token` (`varchar(64)`)
   - 字段：`repo_name`, `last_commit_hash`, `last_commit_time`, `last_author`, `last_author_email`, `notified_user_id`, `claimant_id`, `status` (`unclaimed` | `claimed` | `overdue` | `cleanup_candidate` | `resolved`), `expected_action` (`merge` | `delete` | `keep`), `expected_deadline`, `reason`, `escalation_level` (0/1/2), `last_notified_at`, `claimed_at`, `resolved_at`

### 2.2 既有表增量列（仅向后兼容追加可空/默认值列）
- `managed_branch_monitors`：新增 `last_author_email` (`varchar(180) default ''`)
- `managed_repo_approvals`：新增 `archive_evidence` (`jsonb/text`)、`exempt_reason` (`text default ''`)

---

## 3. 核心机制与安全性设计

### 3.1 R0 多副本周期防重与限流平滑
- 在 `services/container.go` 为 `ComplianceScheduler` 注入基于当前 `*gorm.DB` 的 PostgreSQL Advisory Lock（固定锁 ID `74202612`）：获取失败时跳过本轮定时调度并打日志，避免多副本部署在 02:00 并发双倍消耗 CodeHub `4800/h` 配额。
- `AuditAllReposBranches` 与 `ListActiveVisible` 保持完全一致的筛选条件：`is_active = true AND is_archived = false AND is_hidden = false`。

### 3.2 R3 批量分支清理安全闭环
- **绝对防护顺序**：先检查 `is_protected` → 再检查仓库 `default_branch` → 再检查保护模式白名单（`master`, `main`, `develop`, `release/*`, `hotfix/*` + `governance.branch_cleanup_whitelist`）→ 最后校验 `status == "merged_stale"`。任何环节命中保护或状态不符即拒绝清理。
- **并发与限流**：后台 Worker 池使用 `utils.WithRateLimitPriority(ctx, utils.RateLimitPriorityBackground)`，确保高优先级前台交互请求（建仓/MR门禁/手工单仓修复）不被批量删分支饿死。
- **优雅停机与崩溃恢复**：`BranchCleanupService` 接入 `main.go` `OnShutdown`；启动时自动将遗留 `pending`/`running` 清理任务置为 `cancelled`。

### 3.3 R4 认领升级节流与 R5 豁免提醒幂等
- **R4 人员解析链**：`last_author_email`（忽略大小写匹配 `users.email`）→ `last_author`（匹配 `users.username` / `users.name`）→ 回落 `repo.OwnerID`。
- **R4 二级升级**：Level 0→1（超期首轮）发通知给认领人 + 仓库 Owner；超过 `OverdueEscalationCooldownHours`（默认 72h）仍未处理，Level 1→2 升级给 `Department.LeaderID`（无则回落 Owner）。
- **R5 提醒幂等键**：`exemption_expiring:<exemption_id>:<YYYYMMDD>:d<tier>:u<uid>`。日期取 `ExpiresAt` 格式化值，既保证同一到期日同一档期严格仅提醒 1 次，又确保续期修改 `ExpiresAt` 后在新窗口可正常恢复提醒。
