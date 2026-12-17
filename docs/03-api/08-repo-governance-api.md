# 代码仓治理专项 HTTP API 契约 (`08-repo-governance-api`)

> 关联需求：[03-repo-governance-program.md](../01-features/03-repo-governance-program.md) · 系统设计：[09-repo-governance-architecture.md](../02-design/09-repo-governance-architecture.md)

所有接口均挂载于 `/api`（嵌入模式经 `/pipeline/api` 转发）。`authed` 需登录 JWT；`admin` 需 `super_admin` 或 `pipeline_admin` 角色。

---

## 1. 站内通知接口（`authed`）

| 方法与路径 | 说明 | 核心参数 / 响应 | 审计级别 |
| :--- | :--- | :--- | :--- |
| `GET /api/notifications` | 分页查询当前用户站内通知 | Query: `unread_only` (`true`/`false`), `page`, `page_size`；响应 `{items, total, unread_count, page, page_size}` | 只读 |
| `GET /api/notifications/unread-count` | 查询未读角标数 | 响应 `{unread_count: number}` | 只读 |
| `POST /api/notifications/:id/read` | 标记单条已读（限本人） | 非本人记录返回 `404`；响应更新后的通知对象 | — |
| `POST /api/notifications/read-all` | 全部标为已读 | 响应 `{updated: number}` | — |

---

## 2. R1 四象限评估与导出（`authed`）

| 方法与路径 | 说明 | 核心参数 / 响应 | 审计级别 |
| :--- | :--- | :--- | :--- |
| `GET /api/managed-repos/governance/quadrants` | 获取全量非归档仓四象限评估结果 | Query: `quadrant`, `department_id`, `group_id`, `activity_tier`, `ci_connected`, `arch_bound`, `search`；响应 `{items, summary, generated_at, data_cutoff_at}` | 只读 |
| `GET /api/managed-repos/governance/quadrants/export` | 导出四象限清单 CSV（带水印） | 同上 Query 参数；返回 `text/csv; charset=utf-8`（含 BOM 与生成/截止时间注释行） | 只读 |

---

## 3. R2 归档审批、恢复与 R7 工具仓豁免（`authed` / `admin`）

### 3.1 `POST /api/managed-approvals` 扩展入参
- **归档申请（`type = "archive"`）**：
  - 必填：`repo_id`, `reason`
  - 可选：`archive_owner_confirm_mode` (`"owner_confirmed"` | `"timeout_30d"`, 默认 `"owner_confirmed"`), `archive_owner_confirm_note`
  - 服务端自动注入：`archive_evidence`（四象限与活跃度/CI/绑定快照）
- **工具/验证仓建仓豁免（`type = "repo_create"`, `arch_bind_mode = "exempt"`）**：
  - 必填：`managed_group_id`, `repo_name`, `department_id`, `exempt_reason`, `tags`（必须至少包含一个 `governance.exempt_repo_tags` 标准标签）
  - 允许留空：`arch_bindings`, `subsystem_id`, `sync_to_bench=false`

### 3.2 旧归档口收口与新恢复接口
- `POST /api/managed-repos/:id/toggle-archive`（`admin`）：**禁止对未归档仓库直接归档**（返回 `400 Bad Request` 引导走 `archive` 审批单）；对已归档仓库保留兼容恢复能力。
- `POST /api/managed-repos/:id/restore`（`admin`）：恢复已归档代码仓。Body `{reason: string}`（必填），记录 **P1** 字段级 Diff 审计，恢复本地状态并同步 CodeBench（及灰度开关开启时调 CodeHub Unarchive）。

---

## 4. R3 跨仓批量分支清理编排（`admin`）

| 方法与路径 | 说明 | 核心参数 / 响应 | 审计级别 |
| :--- | :--- | :--- | :--- |
| `POST /api/managed-repos/governance/branch-cleanup/dry-run` | 预览待清理分支清单 | Body: `{managed_group_ids?, department_ids?, repo_ids?, min_stale_days?}`；响应 `{candidates, excluded_protected_count, excluded_whitelist_count, total_repos, total_branches}` | 只读 |
| `POST /api/managed-repos/governance/branch-cleanup/jobs` | 创建并启动批量清理任务 | Body: `{managed_group_ids?, department_ids?, repo_ids?, min_stale_days?, confirm_execute: true}`；返回 `202 Accepted` + `BranchCleanupJob` | **P0** |
| `GET /api/managed-repos/governance/branch-cleanup/jobs` | 分页查询清理任务列表 | Query: `page`, `page_size` | 只读 |
| `GET /api/managed-repos/governance/branch-cleanup/jobs/:id` | 查询任务详情与逐分支快照明细 | 响应 `{job, items}` | 只读 |
| `POST /api/managed-repos/governance/branch-cleanup/jobs/:id/cancel` | 取消执行中的清理任务 | 响应更新后的 `job` | **P1** |
| `POST /api/managed-repos/governance/branch-cleanup/jobs/:id/retry` | 仅重试失败分支项 | 返回 `202 Accepted` + 更新后的 `job` | **P0** |
| `POST /api/managed-repos/governance/branch-cleanup/items/:item_id/restore` | 按 commit_hash 恢复已删分支 | 调 CodeHub `CreateRemoteBranch` 恢复，更新 `status="restored"` | **P1** |

---

## 5. R4 未合并分支认领与超期处置（`authed` / `admin`）

| 方法与路径 | 说明 | 核心参数 / 响应 | 审计级别 |
| :--- | :--- | :--- | :--- |
| `POST /api/managed-repos/:id/branches_audit/notify` | 通知单分支负责人并生成认领单 | Body: `{branch_name, owner_name}`；生成认领记录并发送站内通知 | **P2** |
| `POST /api/managed-repos/governance/branch-claims/notify` | 批量发起未合并分支认领通知（`admin`） | Body: `{items: [{repo_id, branch_name}], repo_ids?, min_stale_days?}`；返回 `{notified_count, created_count, skipped_count}` | **P1** |
| `GET /api/managed-repos/governance/branch-claims` | 查询认领台账（`authed`） | Query: `status`, `repo_id`, `claimant_id`, `only_mine`, `claim_token`, `search` | 只读 |
| `GET /api/managed-repos/governance/branch-claims/export` | 导出认领/超期/候选分支 CSV（`authed`） | 同上 Query 参数 | 只读 |
| `POST /api/managed-repos/governance/branch-claims/claim` | 一键认领未合并分支（`authed`） | Body: `{claim_id?, claim_token?, repo_id?, branch_name?, expected_action: "merge"\|"delete"\|"keep", expected_deadline: "YYYY-MM-DD", reason}` | **P1** |

---

## 6. R5 豁免续期与每日巡检（`admin`）

| 方法与路径 | 说明 | 核心参数 / 响应 | 审计级别 |
| :--- | :--- | :--- | :--- |
| `POST /api/managed-repos/:id/compliance/exemptions/:exemption_id/renew` | 续期指定合规豁免 | Body: `{expires_at, reason?}`；校验新时间晚于当前时间及原有效期 | **P1** |
| `POST /api/managed-repos/governance/housekeeping` | 手动触发当日快照、豁免提醒与认领超期升级 | 返回 `{snapshot_date, exemptions_reminded, claims_escalated, claims_candidate, claims_resolved}` | **P2** |

---

## 7. R6 治理看板与周报（`authed`）

| 方法与路径 | 说明 | 核心参数 / 响应 | 审计级别 |
| :--- | :--- | :--- | :--- |
| `GET /api/managed-repos/governance/leaderboard` | 部门/被管组四指标排行榜（含周环比） | Query: `group_by` (`department`\|`managed_group`), `sort_by`, `order` | 只读 |
| `GET /api/managed-repos/governance/trends` | 治理趋势序列 | Query: `scope_type` (`global`\|`department`\|`managed_group`), `scope_id`, `days` (默认 30, 最大 90) | 只读 |
| `GET /api/managed-repos/governance/progress` | 各专项治理进度汇总 | 归档处置进度、一键合格累计、豁免存量、批量分支清理累计、认领进度 | 只读 |
| `GET /api/managed-repos/governance/weekly-report` | 周报结构化内容与 Markdown/CSV 导出 | Query: `format` (`json`\|`markdown`\|`csv`) | 只读 |
