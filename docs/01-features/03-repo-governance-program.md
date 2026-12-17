# 代码仓治理专项需求规格 (`03-repo-governance-program`)

- **状态**：已定稿 (Accepted — 基于现状代码/配置核实与 4 项关键决策拍板)
- **日期**：2026-12-17
- **输入来源**：`../07-requirements-repo-governance.md`（同事清单） + 代码级现状核实
- **关联文档**：
  - [系统技术设计](../02-design/09-repo-governance-architecture.md)
  - [HTTP API 契约](../03-api/08-repo-governance-api.md)
  - [TDD 实施任务卡](../04-tasks/10-repo-governance-tasks.md)
  - [R7 服务账号与建仓新规权限矩阵](../06-ops/03-repo-governance-service-account-and-permissions.md)

---

## 1. 背景与治理目标

平台启动代码仓治理三大专项（存量无主仓架构绑定、存量僵尸分支清理、配置合规整改），并配套发布建仓新规（新仓统一经 `code-pipeline` 审批与自动创建）。

经代码级核实，平台已具备约 75%~85% 的底层执行能力（定时巡检调度器、四态 Fail-Closed 合规引擎、单仓分支清理、一键合格、`arch_bind` 审批流等），本次专项的核心目标是**补齐闭环、统一指标口径、落地通知与看板可视化，并修正原清单中与现状不符的假设**。

---

## 2. 相对原需求清单的 4 项关键调整说明

| 序号 | 原清单假设 / 表述 | 代码核实发现 | 本次调整方案 |
| :--- | :--- | :--- | :--- |
| **1** | R4 称“已有负责人通知”，R5 称“发站内信/邮件”；分支仅存 `last_author` | `NotifyBranchOwner` 为空桩仅 `log.Printf`；全平台无站内信表/邮件通道；`ManagedBranchMonitor` 未存 `last_author_email` | **自建轻量化站内通知表 `pipeline_notifications` + 通知中心界面**，预留可插拔 Webhook 外部推送开关（默认关闭）；`ManagedBranchMonitor` 补采 `last_author_email`，按邮箱→用户名→仓 Owner 逐级兜底匹配 |
| **2** | R0 仅提示关注分钟限流，验收字段写 `last_audited_at` | 默认 `rate_limit_per_hour=4800`（80次/分），2,598 仓串行+全量巡检约需 4–5 小时；调度器无多副本防重锁；分支审计未过滤 `is_hidden`；表字段实际为 `updated_at` | **补充 PostgreSQL Advisory Lock 周期防重**；`AuditAllReposBranches` 对齐 `is_hidden=false`；在 `scheduler.go` 周期结束挂 `postCycleHook`，**同期落地每日治理汇总快照表**（为 R6 趋势图攒历史数据）；验收字段修正为 `managed_branch_monitors.updated_at` |
| **3** | R1 以 `subsystem_id` 判定架构绑定；`repositories.project_id = managed_repositories.id`；缺 16→4 规则与空仓处理 | `subsystem_id` 为可手改元数据，真实绑定口径为 `GetLinkageSummary`（经 `repositories` 关联 `architecture_elements.repo_id`）；`project_id` 为字符串需转类型且有 URL 兜底；空仓 `last_commit_time` 恒为空 | **统一 SSOT 口径**：架构绑定以 `architecture_elements.repo_id` 为准，CI 接入以 `execution_schemes` 为准（复用 `project_id` + URL 路径双匹配）；**固化 16→4 确定性打标表**，并将“空仓 (`branch_count=0`)”与“待复采 (`branch_count>0 && last_commit_time IS NULL`)”显式区分 |
| **4** | R2 仅新增 `archive` 类型与截图字段；R4 超期分支进 R2；R7 未覆盖工具/验证仓建仓豁免 | `ManagedRepoApproval` 已有 `arch_bind`；无图片上传底座；`ToggleArchive` 可绕过审批直接归档；R2 是仓归档而非分支清理；`repo_create` 强绑定架构节点会卡死工具/验证仓 | **R2**：自动采集结构化 JSON 证据快照 `archive_evidence`；封堵 `toggle-archive` 直接归档入口并新增带理由的 `restore` 接口；新增 `governance.remote_archive_enabled` 灰度开关（默认关闭）；**R4** 超期未认领分支进**未合并分支删除候选台账**；**R7**：在 `repo_create` 审批增加 `arch_bind_mode="exempt"`（工具/验证仓豁免绑定，与 R1 复用同一标准标签集） |

---

## 3. R0–R7 需求规格摘要

### R0：启用每日定时巡检调度器与每日治理快照底座（P0）
- 启用 `compliance.scheduler_enabled: true` 观测指南与 `config.yaml.example` 完整注释（包含 `4800/h` 限流耗时评估与调度窗口建议）。
- `AuditAllReposBranches` 过滤 `is_hidden = false` 并采入 `last_author_email`。
- `ComplianceScheduler` 支持 `CycleLocker`（基于 PostgreSQL `pg_try_advisory_lock` 防多副本重跑）及 `PostCycleHook`（周期结束后自动触发每日治理快照采集、豁免到期提醒与分支认领超期检查）。
- **验收**：48 小时内非隐藏活跃仓完成巡检；`managed_branch_monitors.updated_at` 及时刷新；`pipeline_governance_daily_snapshots` 每日产出一份全局/部门/组快照。

### R1：代码仓四象限价值打标与候选清单（P0）
- **输入维度（全量 SSOT 口径）**：
  1. **活跃度（5 档，兼容空仓/未知）**：
     - `empty`：`branch_count == 0 && last_commit_time == NULL`
     - `unknown`（待复采）：`branch_count > 0 && last_commit_time == NULL`
     - `active`：`last_commit_time` 距今 ≤ 90 天
     - `semi_active`：90 天 < 距今 ≤ 365 天
     - `dormant`：距今 > 365 天
  2. **CI 接入（2 档）**：通过 `project_id` 或规范化 URL 路径匹配到 `repositories`，且其关联 `execution_schemes` 数量 > 0 为 `true`，否则 `false`。
  3. **架构绑定（2 档）**：通过匹配到的 `repositories.id` 在 `architecture_elements.repo_id` 存在至少 1 条记录为 `true`，否则 `false`。
  4. **豁免标签**：仓库 `tags`（逗号/中文逗号/空格/JSON 数组分隔，大小写不敏感）命中 `governance.exempt_repo_tags`（默认 `tool, verify, validation, demo, sandbox, 工具仓, 验证仓`）。
- **确定性判定规则表（按优先级从上到下命中）**：

| 优先级 | 命中条件 | 象限结论 (`quadrant`) | 中文标签 | 建议动作 (`suggested_action`) |
| :---: | :--- | :--- | :--- | :--- |
| 1 | 命中 `exempt_repo_tags` | `exempt` | 豁免打标 | 保留工具/验证仓，维持基础安全合规 |
| 2 | 活跃度 == `unknown` | `pending_refresh` | 待复采 | 等待 R0 巡检刷新最后提交时间后再裁决 |
| 3 | `arch_bound == true` 且 (`active` 或 `semi_active` 或 `ci_connected == true`) | `retain` | 保留 | 纳入常态化合规与分支治理 |
| 4 | `arch_bound == true` 且 (`dormant` 或 `empty`) 且 `ci_connected == false` | `archive_candidate` | 归档候选 | 确认是否下线，发起 R2 归档审批 |
| 5 | `arch_bound == false` 且 (`active` 或 `semi_active` 或 `ci_connected == true`) | `bind_required` | 补绑架构 | 发起 `arch_bind` 审批绑定架构模块并纳管 CodeBench |
| 6 | `arch_bound == false` 且 (`dormant` 或 `empty`) 且 `ci_connected == false` | `archive_candidate` | 归档候选 | 无主低价值沉睡仓，建议发起 R2 归档审批 |

- **交付物**：第一阶段 SQL 导出脚本（[01-repo-quadrant-export.sql](../06-ops/sql/01-repo-quadrant-export.sql)）；第二阶段平台 API + CSV 导出（带生成时间与数据截止时间水印）+「代码仓治理中心」前端页面。

### R2：归档审批流与可逆恢复（P1）
- `ManagedRepoApproval.Type` 与 `ApprovalReviewer.ApprovalType` 新增 `"archive"`。
- 提交归档审批时系统自动采集结构化四象限证据（活跃度、最后提交时间、CI 方案数、架构模块数、僵尸分支数、象限结论）存入 `archive_evidence`，并记录 Owner 确认方式（`owner_confirmed` / `timeout_30d`）。
- 审批通过置 `is_archived=true, is_active=false, is_hidden=true`，同步 CodeBench；当 `governance.remote_archive_enabled=true` 时调用 CodeHub Archive API（失败可重试 `partial_failed`）。
- 封堵旧 `toggle-archive` 直接归档口（仅允许 `archive` 审批归档）；提供 `POST /managed-repos/:id/restore` 填理由恢复，支持同步恢复 CodeBench 与可选 CodeHub Unarchive API；全程字段级 Diff 审计。
- **Explicit Non-Goal**：本期一律软归档，**不做物理删除仓库**。

### R3：跨仓批量分支清理编排（P1）
- 先 `Dry-Run` 预览待清理分支清单及安全排除统计，二次确认（`confirm_execute=true`）后生成异步批量任务 `pipeline_branch_cleanup_jobs` 与逐分支快照 `pipeline_branch_cleanup_items`（保存 `commit_hash`、`last_author`、`last_author_email`、`last_commit_time`）。
- **硬性安全红线（Fail-Closed）**：
  - 强制排除 `is_protected=true`；
  - 强制排除仓库 `default_branch`；
  - 强制排除白名单模式（`master`, `main`, `develop`, `release/*`, `hotfix/*` 及 `governance.branch_cleanup_whitelist`）；
  - 仅允许清理 `status == "merged_stale"`，严禁纳入 `active` 与 `unmerged_stale`。
- 使用有界并发 Worker 池 + `RateLimitPriorityBackground` 与 CodeHub 双层令牌桶联动；支持进度查询、取消、仅重试失败项、逐分支按 `commit_hash` 恢复、执行完自动刷新受影响仓库的分支审计缓存。

### R4：未合并分支认领与超期处置（P1）
- 改造 `NotifyBranchOwner` 与批量通知入口：在 `pipeline_branch_claims` 建单生成唯一 `claim_token`，通过 `last_author_email` → `last_author` → `repo.OwnerID` 定位接收人，发送带认领直链的站内通知。
- 支持一键认领（`expected_action`: `merge`/`delete`/`keep`、`expected_deadline`、`reason`）。
- 每日巡检自动生命周期流转：
  - 分支已合并/已删除/转活跃 → 自动 `resolved`；
  - 认领超期 → 置 `overdue` 并按 `overdue_escalation_cooldown_hours`（默认 72h）节流升级（一级：认领人 + 仓 Owner；二级：部门负责人 `Department.LeaderID`）；
  - 未认领且停滞 > `unmerged_candidate_days`（默认 365 天）→ 置 `cleanup_candidate` 进入**未合并分支删除候选台账**（与 R2 仓库归档隔离）。

### R5：豁免到期主动提醒与续期（P2）
- 每日巡检扫描未过期且未失效的 `approved` 豁免：在到期前 7 天 / 3 天（可配置 `governance.exemption_remind_days`）向 `repo.OwnerID`、`applicant_id`、`approver_id` 发送幂等站内通知（`dedupe_key` 包含到期日，续期后自动重置下一周期提醒窗口）。
- 新增管理员续期接口 `POST /managed-repos/:id/compliance/exemptions/:exemption_id/renew` 与前端续期入口。

### R6：治理看板、部门排行榜与周报自动化（P2）
- **第一阶段**：部门周报 SQL 脚本（[02-governance-weekly-report.sql](../06-ops/sql/02-governance-weekly-report.sql)）。
- **第二阶段**：后端聚合接口（排行榜、趋势序列、治理进度、周报 Markdown/CSV 导出）与前端「代码仓治理中心」看板页（部门/组切换排序、下钻仓列表、SVG 趋势图、周报预览与打印导出 PDF）。
- **SSOT 硬约束**：四项核心指标（架构绑定率、僵尸分支占比、合规平均分、B 级以上占比）与 R1 评估结果、`RepoComplianceReport` 最新报告完全同源，未归属部门统一归入「未归属部门」桶避免遗漏。

### R7：建仓新规配套与工具/验证仓豁免（P0）
- 输出完整服务账号清单、权限矩阵、普通用户建仓权限回收方案与应急补录 SOP（[03-repo-governance-service-account-and-permissions.md](../06-ops/03-repo-governance-service-account-and-permissions.md)）。
- 在 `repo_create` 审批流新增 `arch_bind_mode="exempt"`（工具/验证仓豁免绑定）：免选架构节点与 CodeBench 同步，但强制要求填写 `exempt_reason` 且 `tags` 至少包含一个标准豁免标签。

---

## 4. 明确不做（Non-Goals）

1. 本期不做任何代码仓物理删除（`DeleteRemoteRepo`），R2 全部为可逆软归档；
2. 本期不强行修改 `code-common` 或 `code-bench` 的消息中心表结构，通知闭环先在 `code-pipeline` 内通过 `pipeline_notifications` + 可插拔 Webhook 落地；
3. 本期不自动删除任何 `unmerged_stale` 分支（必须经认领确认或进入候选台账人工处置）。
