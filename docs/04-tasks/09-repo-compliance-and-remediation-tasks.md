# 任务卡：代码仓合规检查与一键合格 (`09-repo-compliance-and-remediation-tasks`)

> 关联需求：[02-repo-compliance-and-auto-remediation.md](../01-features/02-repo-compliance-and-auto-remediation.md) · 架构设计：[08-repo-compliance-and-auto-remediation.md](../02-design/08-repo-compliance-and-auto-remediation.md) · 接口与实测归档：[05-repo-compliance-and-remediation-api.md](../03-api/05-repo-compliance-and-remediation-api.md)

---

## 1. 总体里程碑 DAG 与并行推进策略

```mermaid
flowchart LR
    P0["Phase 0: 现网摸底与契约锁定 (已完成)"] --> M1["M1: 后端四态检查引擎与4大Bug修复"]
    M1 -->|"冻结只读报告/巡检契约"| M2["M2: 后端异步任务队列与定时调度"]
    M1 -->|"冻结只读报告/筛选契约"| M3["M3: 前端合规诊断Tab与大盘闭环"]
    M2 --> P1Gate["Phase 1 合入交付 Gate"]
    M3 --> P1Gate
    P1Gate --> M4["M4: 外部写客户端与 gitlab-proxy 联调"]
    M4 -->|"冻结写客户端接口"| M5["M5: 三段式修复引擎/回滚/建仓即合规"]
    M4 -->|"冻结 Plan/Apply/Rollback API"| M6["M6: 前端一键合格弹窗与快照回滚"]
    M5 --> P2Gate["Phase 2 合入交付 Gate"]
    M6 --> P2Gate
    P2Gate --> M7["M7: 分层基线/豁免审批/批量治理/漂移预警"]
```

| 里程碑 | 所属阶段 | 前置依赖 | 核心交付物 | 并行说明 |
| :--- | :--- | :--- | :--- | :--- |
| **Phase 0** | 前置定标 | — | CodeHub `api/v4` 实测契约 + D-1~D-5 决策锁定 | ✅ 已全部完成 |
| **M1** | Phase 1 | Phase 0 | 修复 4 项存量对接缺陷 + 四态引擎 + 90 天按日快照 + Owner 单仓巡检 | 后端基座，完成后解锁 M2 与 M3 并行 |
| **M2** | Phase 1 | M1 | `pipeline_compliance_audit_jobs` + Worker 池并发巡检 + 定时调度器 | 可与 M3 并行开发 |
| **M3** | Phase 1 | M1 | 代码仓大盘合规列/筛选 + 抽屉「合规诊断」Tab + Dashboard 深链/进度条 | 可与 M2 并行开发 |
| **M4** | Phase 2 | Phase 1 | `codehub` 写客户端 + 5 种错误码识别 + `gitlab-proxy` 全链路联调 | 解锁 M5 与 M6 并行 |
| **M5** | Phase 2 | M4 | `Plan -> Apply -> Verify` 修复引擎 + 精确回滚 + 审批建仓即合规 | 可与 M6 按接口契约并行 |
| **M6** | Phase 2 | M4 | `ComplianceRemediationModal` Diff 弹窗 + Pre-flight 警示 + 回滚交互 | 可与 M5 按接口契约并行 |
| **M7** | Phase 3 | Phase 2 | 多套分层基线 + `pipeline_compliance_exemptions` 豁免 + 批量修复 + 漂移预警 | 规模化治理收口 |

> **门禁铁律**：每个 Milestone 必须严格按 `Red -> Green -> Gate` 推进；只有当隔离测试库 `TEST_DB_DSN=... make test` **0 SKIP 全绿**、`make lint` **零警告**、`make build` 成功并完成 `git commit` + `git push` 后，方可推进下一 Milestone。

---

## Phase 0：现网 API 摸底与契约定标（已完成）

- [x] 完成现网 CodeHub `api/v4` 网关 6 大采集项实测（确认 `/merge_requests/setting` 单数路径、`main_repository_language` 数组、`storage_size` MB 单位、`/members/all` 分页、`POST + PUT /repository/branches/protect` 两步建规、`mr_verify_services` CRUD、`403 CH.00401008` 错误体）。
- [x] 完成全部技术细节复核：确认无独立 `allow_force_push` 字段（基于 `no_one_can_push` + `push_users` 判定）、MR 外层字段统一走 `PUT /merge_requests/setting`、`PUT /mr_verify_services/{id}` 全量更新与 `/verify` 探活、以及测试样本改为单测实测 Schema Fixture。
- [x] 拍板全部 5 项业务决策（D-1 默认勾选边界、D-2 基线演进粒度、D-3 Owner 自助权限、D-4 90 天按日快照保留、D-5 保护分支默认权限 `push=""` / `merge="35,40,50"`）并定稿 SDD 文档。

---

## Phase 1：把「合规检查」做真、做准、做可见（MVP 1）

### M1：后端 — 修复 4 项存量对接缺陷、四态合规引擎与历史快照

- [x] **M1.1 数据模型与配置扩展**
  - **目标文件**：`models/compliance.go`、`models/config.go`、`config.yaml.example`、`database/db.go`
  - **核心改动**：
    - `ComplianceCheckResult` 扩展 `Status`（`passed`/`failed`/`unknown`/`exempted`）、`ErrorReason`、`RemediationType`、`RiskLevel`、`ExemptionID`（保留 `Passed bool` 向后兼容）；
    - `RepoComplianceReport` 新增 `UnknownChecks`、`ExemptedChecks`、`IsLatest`（index）、`SnapshotDate`（index）；
    - `CodeHubConfig` 新增 `StorageSizeUnit`（默认 `"mb"`）、`ProtectPushLevels`（默认 `""`）、`ProtectMergeLevels`（默认 `"35,40,50"`）、`ServiceAccountName`；`PipelineSystemConfig` 新增 `MergeGateCallbackURL`。
  - **Red 用例**：`database/db_test.go` 验证扩展列自动迁移与历史数据向后兼容。

- [x] **M1.2 外部读客户端修正与增量接口**
  - **目标文件**：`services/clients/codehub/client.go`、`repo.go`、`branch.go`、`acl.go`、`services/clients/pipeline/repo_hook.go`
  - **核心改动**：
    - 定义 `CodeHubAPIError` 与 `IsUnauthorizedCodeHubErr(err)`（识别 `CH.00401008`）；
    - 修正 `GetRemoteMrSetting` 路径为单数 `GET /projects/{id}/merge_requests/setting`；
    - 新增 `FlexibleLanguage`（兼容 `["Go", "#00ADD8"]`、`""`、`null`）替换 `RemoteRepoDetail.MainRepositoryLanguage`；
    - 新增 `GetRemoteProtectedBranches(ctx, projectID)` 解析 `{total, protected_branches[]}` 与布尔组/`push_users[]`；
    - 新增 `GetRemoteVerifyServices(ctx, projectID)` 读 `/api/v4/projects/{id}/mr_verify_services`；
    - 修改 `GetRemoteRepoMembers` 为 `GET /projects/{id}/members/all?page=%d&per_page=100`，按 `x-next-page` 串行翻页；
    - 修改 `CheckWebhookRegistered` 按 `x-next-page` 串行翻页裸数组并丢弃明文 `token`。
  - **Red 用例**：`services/clients/codehub/client_test.go`、`services/clients/pipeline/client_test.go` 覆盖上述 6 项解析、多页翻页终止、`per_page` 截断与明文 `token` 不泄漏。

- [x] **M1.3 仓储层按日快照与台账查询**
  - **目标文件**：`repositories/compliance_repo.go`、`repositories/store.go`
  - **核心改动**：
    - 改造 `ReplaceRepoReport` 在单事务内将既有 `is_latest=true` 置为 `false`，同日 `snapshot_date` 覆盖更新、跨天保留历史快照；
    - 新增 `ListLatestReports(ctx, filter)`（支持 `grade`、`failed_key`、`department_id`、`subsystem_id` 分页查询）与 `ListHistoryByRepoID(ctx, repoID, days)`。
  - **Red 用例**：同仓同日覆盖/跨天保留/多条件分页筛选隔离库单测。

- [x] **M1.4 四态 Fail-Closed 合规引擎与容器装配**
  - **目标文件**：`services/compliance_engine.go`、`services/container.go`、`services/managed_approval_service.go`
  - **核心改动**：
    - 彻底删除 `services/compliance_engine.go` L498-686 的假合规 `else` 分支；远端接口报错（含超时/403/429/500）一律标记 `status="unknown"` + `error_reason`；
    - 补齐保护分支真值表判定（含空保护规则 `no_one_can_push && no_one_can_merge` 时 `mr_audit_required=failed`）；
    - 补齐 `webhook_registered` 实时核验并回写修正本地 `WebhookRegistered` 缓存；修复 `managed_approval_service.go` Webhook 注册失败写死 `true` 缺陷；
    - 实现 `merge_gate_registered` 双重校验（`evaluation_merge_gate==true` 且 `mr_verify_services` 存在匹配回调且 `active==true`）；
    - 为全部 29 条规则填充 `remediation_type` 与 `risk_level` 元数据；`ComplianceService` 补充注入 `pipelineClient`、`codeRepoRepo`、`pipelineRepo`、`committerRepo`。
  - **Red 用例**：`services/compliance_engine_test.go` 覆盖远端失败判 `unknown`、旧空保护分支判 `mr_audit_required=failed`、Merge Gate 双重校验真/假组合、容量 MB 计算与大仓成员分页。

- [x] **M1.5 控制器路由扩展与 Owner 自助巡检鉴权**
  - **目标文件**：`handlers/compliance.go`、`handlers/routes.go`
  - **核心改动**：
    - 将 `POST /api/managed-repos/:id/compliance/audit` 从仅管理员路由移出，在 Handler 层校验 `canOperateRepoCompliance`（`repo.OwnerID == userID || isAdmin`），非 Owner 返回 `403`；
    - 新增 `GET /api/managed-repos/compliance/reports` 与 `GET /api/managed-repos/:id/compliance/history`。
  - **Red 用例**：`handlers/compliance_test.go`（或扩展现有测试）覆盖 Owner 放行、他人越权 `403`、台账筛选与历史接口。
  - **M1 Gate**：`TEST_DB_DSN=... make test`、`make lint`、`make build` 全绿。

---

### M2：后端 — 异步巡检队列与定时调度

- [x] **M2.1 `ComplianceAuditJob` 模型与仓储**
  - **目标文件**：`models/compliance.go`、`database/db.go`、`database/db_test.go`、`repositories/compliance_repo.go`
  - **核心改动**：定义 `ComplianceAuditJob`（表名 `pipeline_compliance_audit_jobs`），在 `OwnModels()` 登记并在 `db_test.go` 校验显式表名；实现 Job 创建、进度更新、最新运行中任务查询防重复提交。

- [x] **M2.2 Worker 池调度器、退避重试与 90 天快照清理**
  - **目标文件**：`services/compliance_scheduler.go`（新增）、`services/container.go`、`main.go`
  - **核心改动**：
    - `EnqueueAllReposAudit(ctx, triggerType, triggeredBy)`：防并发重复入队，Worker 池信号量默认 `10`（读 `compliance.audit_concurrency`），单仓超时 `10s`、`retry_count: 2` + `429`/5xx 指数退避；
    - 每日定时窗口先跑 `BranchAuditor.AuditAllReposBranches`，再跑 `AuditAllReposCompliance`，随后清理超过 90 天的非最新快照；
    - `main.go` `OnShutdown` 触发调度器优雅停止并等待在途任务退出。
  - **Red 用例**：`services/compliance_scheduler_test.go` 覆盖防重复入队、有界并发、退避重试、90 天快照清理与 Context 取消停机。

- [x] **M2.3 异步巡检 HTTP 接口**
  - **目标文件**：`handlers/compliance.go`、`handlers/routes.go`
  - **核心改动**：`POST /api/managed-repos/compliance/audit` 改为异步入队返回 `202` + `job_id`；新增 `GET /api/managed-repos/compliance/audit-jobs/:job_id`。
  - **Red 用例**：`handlers/compliance_job_test.go` 覆盖 `202` 响应、Job 状态轮询及非 Admin 越权 `403`。
  - **M2 Gate**：`TEST_DB_DSN=... make test`、`make lint`、`make build` 全绿。

---

### M3：前端 — 合规诊断抽屉、大盘列筛选与异步进度反馈

- [x] **M3.1 API 与 TS 类型扩展**
  - **目标文件**：`frontend/src/types.ts`、`frontend/src/api/compliance.ts`、`frontend/src/utils/managedRepoLinkage.ts`
  - **核心改动**：定义四态报告、历史趋势与 `AuditJob` 类型；接入单仓报告、单仓巡检、台账筛选、历史趋势与 Job 轮询 API；扩展 `ManagedDrawerTab` 为 `'branches' | 'acl' | 'links' | 'compliance'`。

- [x] **M3.2 仓库管控抽屉「合规诊断」Tab**
  - **目标文件**：`frontend/src/pages/managed-repos/components/DrawerComplianceTab.tsx`（新增）、`DrawerComplianceTab.css`（新增）、`RepoDetailDrawer.tsx`、`useManagedReposData.ts`
  - **核心改动**：
    - 展示得分/等级汇总卡、四态计数、`unknown` 采集异常警示、「立即复检」按钮（Owner + Admin 可见）；
    - 按 8 大维度列出检查项、当前值/期望值、单行引导按钮（跳转编辑元数据 / 分支清理 / 通知责任人）；
    - 打通 `?repo_id=<id>&tab=compliance` 深链解析；严格使用 Vanilla CSS + `--color-*` Token，零硬编码色值。

- [x] **M3.3 代码仓大盘合规列与筛选器**
  - **目标文件**：`frontend/src/pages/managed-repos/components/RepoTable.tsx`、`RepoFilterToolbar.tsx`、`ManagedReposPage.tsx`
  - **核心改动**：表格新增「合规状态」列（A/B/C/D 徽标 + 分数 + `unknown` 提示角标，点击直达 `compliance` Tab）；筛选工具栏新增等级与缺失 `check_key` 筛选，同步 `useSearchParams`。

- [x] **M3.4 Dashboard 联动与异步巡检进度**
  - **目标文件**：`frontend/src/pages/ManagedDashboard.tsx`、`ManagedDashboard.css`
  - **核心改动**：Top5 跳转链接追加 `&tab=compliance`；点击「立即合规巡检」后轮询 `audit-jobs/:job_id` 展示进度并在完成后自动刷新大盘统计。
  - **Red 用例与 M3 Gate**：新增前端单测（深链解析、四态分组计算）并运行 `make test`、`make lint`（`tsc` + `eslint --max-warnings 0` + `check-overlay-guard.mjs`）、`make build` 全绿后提交推送 Phase 1。

---

## Phase 2：上线安全可控的「单仓一键合格」+「建仓即合规」（MVP 2）

### M4：外部写客户端与开发环境 `gitlab-proxy` 联调适配

- [x] **M4.1 `codehub.Client` 写方法实现**
  - **目标文件**：`services/clients/codehub/client.go`、`repo.go`、`branch.go`
  - **核心改动**：
    - `UpdateRemoteRepoSecurity`：`PUT /projects/{id}`（强制 `visibility`+`security` 成对校验与合法枚举白名单；`request_access_enabled` 可独立传）；
    - `UpdateRemoteMrSetting`：`PUT /projects/{id}/merge_requests/setting`（局部更新，含外层字段）；
    - `CreateEmptyProtectedBranch`（`POST /protected_branches`）+ `UpdateProtectedBranch`（`PUT /repository/branches/protect` 局部更新 `access_level_string` / `push_user`）；
    - `CreateRemoteVerifyService` / `UpdateRemoteVerifyService`（全量传参含 `applied_branches`）/ `DeleteRemoteVerifyService`。

- [x] **M4.2 `gitlab-proxy` 全量同构适配**
  - **目标文件**：`gitlab-proxy/proxy.go`、`gitlab-proxy/config.go`、`gitlab-proxy/proxy_test.go`
  - **核心改动**：适配单数 `GET/PUT .../merge_requests/setting` 局部状态持久化、`main_repository_language` 数组与 `storage_size` MB 换算、`GET .../protected_branches` `{total, protected_branches[]}` 包装 + `PUT .../repository/branches/protect`、`/members/all` 分页头，以及 `mr_verify_services` CRUD 模拟（含 `CH.00401999`/`CH.00408040`/`CH.00405174` 校验）。
  - **Red 用例与 M4 Gate**：`services/clients/codehub/client_test.go` & `gitlab-proxy/proxy_test.go` 全覆盖，`make test`、`make gitlab-proxy`、`make lint` 全绿。

---

### M5：后端 — 三段式修复引擎（`Plan -> Apply -> Verify`）、回滚与建仓即合规

- [ ] **M5.1 `ComplianceRemediationLog` 模型与仓储**
  - **目标文件**：`models/compliance.go`、`database/db.go`、`database/db_test.go`、`repositories/compliance_repo.go`
  - **核心改动**：新增表 `pipeline_compliance_remediation_logs`（`BeforeSnapshot` / `AfterSnapshot` / `SelectedKeys` / `ItemResults` / `RollbackFromID` / `ReportIDAfter`）；实现日志创建、状态更新、单仓流水查询与按 `id` 查询。

- [ ] **M5.2 `ComplianceRemediationService` 核心引擎（`Plan -> Apply -> Verify -> Rollback`）**
  - **目标文件**：`services/compliance_remediation.go`（新增）、`services/container.go`
  - **核心改动**：
    - `Plan(ctx, repoID)`：并发拉取远端全量状态 + 本地流水线/CodeCheck/Active Committer Pre-flight 检查 + 空仓 `EmptyRepo` 检查 + 生成 `plan_hash`；默认仅勾选 `safe` 类自动项（D-1）；
    - `Apply(ctx, repoID, operator, req)`：获取按 `repo_id` 互斥锁 → 校验 `plan_hash` 未漂移 → 采集并剥离 `token`/`private_key` 落盘 `before_snapshot` → 按规则路由写接口（成对 `visibility+security`、局部 `merge_requests/setting`、两步或原地 `protected_branches`、两步 `mr_verify_services`、`RegisterWebhook`）→ 识别 `CH.00401008`/`CH.00405174` → 落盘 `after_snapshot` → 自动调用 `AuditSingleRepoByID` 完成 Verify；
    - `Rollback(ctx, repoID, logID, operator)`：读取 `selected_keys` 与 `before_snapshot`，仅对本次改动过的字段执行逆向恢复并生成 `action_type="rollback"` 流水。

- [ ] **M5.3 建仓即合规与修复旧保护分支空规则缺陷**
  - **目标文件**：`services/managed_approval_service.go`、`services/container.go`
  - **核心改动**：
    - 改造 `repo_create` 与 `protected_branch` 审批通过后的保护分支创建为「`POST /protected_branches` + `PUT /repository/branches/protect`」两步法，消除全员无权空规则缺陷；
    - `repo_create` 建仓完成后通过 `BaselineInitializer` 接口初始化基线中的 `safe` 低风险项，结果记录入 `provision_status` / `provision_error`。

- [ ] **M5.4 HTTP 路由、鉴权与 P1 审计**
  - **目标文件**：`handlers/compliance.go`、`handlers/routes.go`
  - **核心改动**：注册 `remediate/plan`、`remediate/apply`、`remediate/:log_id/rollback`、`remediate/logs`；写操作校验 `canOperateRepoCompliance`（Owner + Admin）并写入 `commonAudit` P1 审计。
  - **Red 用例与 M5 Gate**：`services/compliance_remediation_test.go`、`handlers/compliance_remediation_test.go` 覆盖全部异常与权限边界，`TEST_DB_DSN=... make test` 零 SKIP、`make lint`、`make build` 全绿。

---

### M6：前端 — 「一键合格」Diff 预览弹窗、Pre-flight 警示与快照回滚

- [ ] **M6.1 API 与类型接入**
  - **目标文件**：`frontend/src/api/compliance.ts`、`frontend/src/types.ts`
  - **核心改动**：接入 `planRemediation`、`applyRemediation`、`rollbackRemediation`、`getRemediationLogs`。

- [ ] **M6.2 `ComplianceRemediationModal` 交互组件**
  - **目标文件**：`frontend/src/pages/managed-repos/components/ComplianceRemediationModal.tsx`（新增）、`ComplianceRemediationModal.css`（新增）
  - **核心改动**：
    - 基于 `@code/common` `<Modal>` 实现（严禁手写遮罩与硬编码 `z-index >= 1000`）；
    - 分三组展示：低风险 `safe`（默认勾选 + Diff 明细）、阻断类 `blocking`（Pre-flight 预检结果，未通过置灰提示原因，通过需显式确认）、`guided/manual` 指引；
    - 执行后直接刷新报告展示得分变化，对 `CH.00401008` 突出展示服务账号加权提示。

- [ ] **M6.3 抽屉集成修复流水与快照回滚**
  - **目标文件**：`frontend/src/pages/managed-repos/components/DrawerComplianceTab.tsx`
  - **核心改动**：Owner/Admin 展示「一键合格」主按钮与单项引导按钮；底部修复流水支持查看逐项结果与二次确认「基于快照回滚」。
  - **Red 用例与 M6 Gate**：前端单测全绿，`make test`、`make lint`、`make build` 全绿并提交推送 Phase 2。

---

## Phase 3：规模化治理与长效运营（持续演进）

### M7：分层基线、规则豁免、批量治理与配置漂移预警

- [ ] **M7.1 分层基线匹配与多模板管理**
  - **核心改动**：激活 `ComplianceBaseline.GroupIDs` 分层匹配（特定 Group 优先于全局默认）；`ManagedCompliance.tsx` 升级支持多基线创建/编辑/绑定组。

- [ ] **M7.2 单仓规则豁免审批闭环**
  - **核心改动**：新增 `ComplianceExemption` 模型（表名 `pipeline_compliance_exemptions`）及 `GET/POST/DELETE .../exemptions` 接口，引擎巡检命中有效豁免单时标记 `status="exempted"`，超期自动失效。

- [ ] **M7.3 批量一键合格与配置漂移主动预警**
  - **核心改动**：实现 `batch-remediate/plan|apply`（后台信号量限流批量下发 + 汇总报告）；定时巡检比对前一日快照发现 `critical` 红线由 `passed` 变为 `failed` 时触发漂移告警。
  - **M7 Gate**：全量隔离库测试、`make lint`、`make build` 全绿，提交并推送 Phase 3。
