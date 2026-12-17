# 任务卡：代码仓治理专项 R0–R7 (`10-repo-governance-tasks`)

> 关联需求：[03-repo-governance-program.md](../01-features/03-repo-governance-program.md) · 系统设计：[09-repo-governance-architecture.md](../02-design/09-repo-governance-architecture.md) · 接口契约：[08-repo-governance-api.md](../03-api/08-repo-governance-api.md)

---

## Milestone 总览

- [x] **M0**：SDD 全套规范文档、R1/R6 SQL 脚本、R7 服务账号与权限矩阵文档
- [x] **M1**：R0 巡检调度加固（分布式锁 + `PostCycleHook` + `is_hidden` 过滤 + `last_author_email`）、5 张 `pipeline_` 模型与仓储底座
- [x] **M2**：站内通知基础设施 + 可插拔 Webhook + R1 四象限评估服务 + R5 豁免到期提醒与续期 + 每日快照采集
- [x] **M3**：R2 归档审批流 + 可逆恢复 + 封堵绕过入口 + R7 工具/验证仓建仓豁免
- [ ] **M4**：R3 跨仓批量分支清理编排（Dry-Run / Worker 池 / 恢复）+ R4 未合并分支认领与超期分级升级
- [ ] **M5**：R6 治理看板后端聚合（排行榜、周环比、趋势、进度、周报导出）
- [ ] **M6**：全链路前端页面与交互闭环（通知中心、治理中心、审批/大盘/分支健康/合规升级）+ 终验交付

> 门禁要求：每个 Milestone 均须通过 `TEST_DB_DSN='host=/var/run/postgresql user=ubuntu dbname=postgres sslmode=disable' make test && make lint && make build`，随后 `make clean-bin`、提交并推送。

---

## M0：SDD 文档与 SQL/R7 交付
- [x] M0.1 输出 `01-features/03-repo-governance-program.md`、`02-design/09-repo-governance-architecture.md`、`03-api/08-repo-governance-api.md`、`04-tasks/10-repo-governance-tasks.md`
- [x] M0.2 输出 R7 服务账号与权限矩阵方案 `06-ops/03-repo-governance-service-account-and-permissions.md`
- [x] M0.3 输出 R1 四象限导出 SQL (`06-ops/sql/01-repo-quadrant-export.sql`) 与 R6 部门周报 SQL (`06-ops/sql/02-governance-weekly-report.sql`)
- [x] M0.4 更新 `docs/README.md` 索引并提交推送

## M1：R0 加固与模型/仓储底座
- [x] M1.1 扩展 `models/config.go` 与 `config.yaml.example`（`GovernanceConfig`、`NotificationConfig` 与 R0 注释）
- [x] M1.2 扩展 `models/managed_repo.go`、`models/approval.go`，新增 `models/governance.go`（5 张 `pipeline_` 模型）并注册到 `database/db.go` `OwnModels()`
- [x] M1.3 `codehub` 客户端补采 `author_email`，新增 `ArchiveRemoteRepo` / `UnarchiveRemoteRepo` 并同步补齐所有 mock
- [x] M1.4 `branch_audit.go` 过滤 `is_hidden=false` 并落库 `last_author_email`；`scheduler.go` 支持 `CycleLocker` 与 `PostCycleHook`
- [x] M1.5 新增 `repositories/governance_repo.go` 并接入 `Store`；完成 M1 隔离库单测与全量门禁

## M2：站内通知 + R1 四象限 + R5 豁免提醒与续期
- [x] M2.1 实现 `NotificationService`（幂等落库 + 可插拔 Webhook + 查询/标已读）
- [x] M2.2 实现 `ClassifyRepoQuadrant` 与 `EvaluateQuadrants` / CSV 导出（SSOT 口径）
- [x] M2.3 实现 `ExemptionService.RenewRepoExemption` + `HousekeepingService`（豁免 7d/3d 幂等提醒 + 每日治理快照）
- [x] M2.4 新增 `handlers/governance/` 并装配到 `Container`、`Handlers`、`routes.go`、`scheduler.SetPostCycleHook`
- [x] M2.5 完成 M2 表驱动 + 隔离库单测与全量门禁

## M3：R2 归档审批与恢复 + R7 工具仓豁免
- [x] M3.1 `ApprovalReviewerService` 支持 `archive` 类型；`ApprovalService` 实现 `archive` 审批创建/证据采集/批准/远端归档灰度开关/重试
- [x] M3.2 封堵 `ToggleArchive` 直接归档入口；新增 `RepoService.RestoreArchive` + `POST /managed-repos/:id/restore`
- [x] M3.3 `ApprovalService` 支持 `repo_create` 的 `arch_bind_mode="exempt"`（工具/验证仓标准标签与理由校验）
- [x] M3.4 完成 M3 隔离库单测（同步审视既有归档/审批单测）与全量门禁

## M4：R3 批量分支清理 + R4 未合并分支认领
- [ ] M4.1 实现 `BranchCleanupService`（安全白名单 Fail-Closed、Dry-Run、有界 Worker 池、限流联动、取消/重试、按 `commit_hash` 恢复、优雅停机）
- [ ] M4.2 实现 `BranchClaimService`（替换 `NotifyBranchOwner` 占位符、批量通知、邮箱→用户名→Owner 匹配、一键认领、超期节流二次升级、>365 天进删除候选台账）
- [ ] M4.3 挂载至 `handlers/governance/` 与 `main.go` 停机钩子；完成 M4 单测与全量门禁

## M5：R6 治理看板与周报后端
- [ ] M5.1 实现 `DashboardService`（部门/组排行榜、周环比计算、90 天趋势、治理进度、Markdown/CSV 周报导出，严格复用 R1 + 合规 SSOT）
- [ ] M5.2 注册看板路由并完成 M5 隔离库单测与全量门禁

## M6：前端全链路与终验交付
- [ ] M6.1 扩展 `types.ts`、`api/governance.ts`、`api/approvals.ts`、`api/compliance.ts`、`api/managedRepos.ts`
- [ ] M6.2 新增站内通知中心 `ManagedNotifications.tsx` 与 `NotificationBell.tsx`（接入 `AppSidebar`）
- [ ] M6.3 新增代码仓治理中心 `ManagedGovernance.tsx`（R1 四象限评估与导出 + R6 排行榜/下钻/趋势图/周报导出）
- [ ] M6.4 升级 `ManagedApprovals.tsx`、`ReviewerConfigPanel.tsx`、`ManagedReposPage.tsx`（R2 归档审批与恢复 + R7 工具仓建仓豁免）
- [ ] M6.5 升级 `ManagedBranchHealth.tsx`（R3 跨仓批量清理编排 + R4 未合并分支认领台账与直链定位）与 `ManagedCompliance.tsx`（R5 豁免到期提示与续期）
- [ ] M6.6 新增前端 `governanceHelpers.test.ts` 单测；全量 `make test && make lint && make build` 终验交付
