# 任务卡：代码仓合规检查与一键合格 (`09-repo-compliance-and-remediation-tasks`)

> 关联需求：[02-repo-compliance-and-auto-remediation.md](../01-features/02-repo-compliance-and-auto-remediation.md) · 架构设计：[08-repo-compliance-and-auto-remediation.md](../02-design/08-repo-compliance-and-auto-remediation.md) · 接口与采集清单：[05-repo-compliance-and-remediation-api.md](../03-api/05-repo-compliance-and-remediation-api.md)

---

## Phase 0：现网 API 摸底与契约定标（前置阻塞清零）

- [ ] 采集并脱敏归档现网 CodeHub 样本至 `docs/07-references/codehub/`（`project_detail.json`、`mr_settings.json`、`protected_branches.json`、Webhook & Merge Gate 读写抓包）。
- [ ] 确认 `statistics.storage_size` 单位、`PUT .../merge_requests/settings` 是否为全量覆盖、保护分支幂等更新形式、大仓成员分页字段及服务账号 Token 写权限/限流阈值。
- [ ] 拍板 4 项业务决策（D-1 默认勾选边界、D-2 基线演进粒度、D-3 Owner 自助权限、D-4 快照保留周期），并将本文档及关联设计文档状态更新为 `Accepted`。

---

## Phase 1：把「合规检查」做真、做准、做可见（MVP 1）

### M1：后端 — 四态合规引擎、真实数据源与历史快照

- [ ] **Red**：
  - 扩展 `services/compliance_engine_test.go`：覆盖远端接口超时/`403`/500 时关键规则必须标记 `status="unknown"`（严禁 Fail-Open）、保护分支真实校验、Webhook 与 Merge Gate 真实核验、字节/MB 单位换算、成员分页聚合、按日快照不误删历史记录、`repo.OwnerID` 权限放行与非 Owner 越权 `403`。
- [ ] **Green**：
  - 模型与迁移：`models/compliance.go`（扩展 `ComplianceCheckResult` 四态与治理元数据；`RepoComplianceReport` 增加 `unknown_checks` / `exempted_checks` / `is_latest` / `snapshot_date`）、`models/config.go`（`CodeHubConfig.StorageSizeUnit`）。
  - 外部读客户端：`services/clients/codehub/branch.go`（`GetRemoteProtectedBranches`）、`services/clients/codehub/acl.go`（分页循环拉取 `GetRemoteRepoMembers`）、`services/clients/codehub/repo.go`（`CheckMergeGateRegistered`）。
  - 仓储与服务：`repositories/compliance_repo.go`（`ReplaceRepoReport` 按日快照保留与列表筛选查询 `ListLatestReports` / `ListHistoryByRepoID`）、`services/compliance_engine.go`（移除全部假合规 `else` 分支并标注 `remediation_type` / `risk_level`；补齐远端保护分支、Webhook、Merge Gate 检查）、`services/managed_approval_service.go`（修复建仓 Webhook 注册失败仍写死 `true` 的缺陷）。
  - 路由与处理器：`handlers/compliance.go`、`handlers/routes.go`（开放单仓巡检给仓库 Owner + Admin；新增台账列表与历史趋势接口）。
- [ ] **Gate**：`TEST_DB_DSN=... make test` 零 SKIP 全绿，`make lint` 零警告。

### M2：后端 — 异步巡检队列与定时调度

- [ ] **Red**：
  - 新增 `services/compliance_scheduler_test.go` & `handlers/compliance_job_test.go`：覆盖异步任务入队立即返回 `202` + `job_id`、Worker 池有界并发、429 指数退避、取消与重复触发保护、定时任务生命周期与优雅停机。
- [ ] **Green**：
  - 模型与表名：`models/compliance.go` 新增 `ComplianceAuditJob`（表名 `pipeline_compliance_audit_jobs`），并在 `database/db.go`（`OwnModels`）与 `database/db_test.go` 登记校验。
  - 调度与队列：`services/compliance_scheduler.go`（Worker 池异步巡检 + 每日定时先分支审计后合规巡检）、`services/container.go`、`main.go`（接入 `OnShutdown` 优雅停机）。
  - 接口：`handlers/compliance.go`、`handlers/routes.go`（异步 `POST .../compliance/audit` + `GET .../compliance/audit-jobs/:job_id`）。
- [ ] **Gate**：`TEST_DB_DSN=... make test` 零 SKIP 全绿，`make lint` 零警告。

### M3：前端 — 合规诊断抽屉、大盘列筛选与异步进度反馈

- [ ] **Red**：
  - 新增前端单元测试（规则分组、四态汇总、URL `tab=compliance` 深链解析与筛选参数同步）。
- [ ] **Green**：
  - 类型与 API：`frontend/src/types.ts`、`frontend/src/api/compliance.ts`（接入单仓报告、单仓巡检、台账筛选、历史趋势与异步 Job 轮询）。
  - 代码仓大盘：`frontend/src/pages/managed-repos/components/RepoTable.tsx`、`RepoFilterToolbar.tsx`、`ManagedReposPage.tsx`（增加「合规状态」列、等级/失败项筛选）。
  - 仓库管控抽屉：`frontend/src/pages/managed-repos/components/DrawerComplianceTab.tsx`（新增）及对应 Vanilla CSS、`RepoDetailDrawer.tsx`（接入第 4 Tab）、`useManagedReposData.ts`（支持 `?repo_id=<id>&tab=compliance`）。
  - Dashboard 联动：`frontend/src/pages/ManagedDashboard.tsx`（Top5 点击带 `tab=compliance` 跳转、巡检按钮接入异步 Job 进度条）。
- [ ] **Gate**：`make test`、`make lint`（`tsc` + `eslint --max-warnings 0` + `check-overlay-guard.mjs`）与 `make build` 全绿，提交并推送 Phase 1。

---

## Phase 2：上线安全可控的「单仓一键合格」+「建仓即合规」（MVP 2）

### M4：外部写客户端与开发环境 `gitlab-proxy` 联调适配

- [ ] **Red**：
  - 扩展 `services/clients/codehub/client_test.go` 与 `gitlab-proxy/proxy_test.go`：覆盖 Read-Modify-Write 字段保留、项目安全属性更新、保护分支幂等更新、Merge Gate 注册与回滚恢复。
- [ ] **Green**：
  - `codehub.Client` 写接口扩展：`services/clients/codehub/repo.go`（`UpdateRemoteRepoSecurity`、`UpdateRemoteMrSetting`、`ConfigureMergeGate`）、`services/clients/codehub/branch.go`（`UpdateBranchProtection`）。
  - `config.yaml.example` & `models/config.go`：补充对应外部写模板与开关。
  - `gitlab-proxy/proxy.go`：新增 `PUT .../merge_requests/settings` 状态持久化、`GET/PATCH/DELETE .../protected_branches` 协议转换及 Merge Gate 内存模拟，保障本地全链路联调。
- [ ] **Gate**：`make test`、`make gitlab-proxy` 与代理集成测试全绿。

### M5：后端 — 三段式修复引擎（`Plan -> Apply -> Verify`）、回滚与建仓即合规

- [ ] **Red**：
  - 新增 `services/compliance_remediation_test.go` & `handlers/compliance_remediation_test.go`：覆盖 Diff 生成、Pre-flight 预检拦截（无流水线/无 CodeCheck/Committer 不足）、Read-Modify-Write 防覆写、部分失败状态、Before 快照一键回滚、Owner 自助 vs 非 Owner `403`、以及审批建仓通过时默认注入安全基线。
- [ ] **Green**：
  - 模型与表：`models/compliance.go` 新增 `ComplianceRemediationLog`（表名 `pipeline_compliance_remediation_logs`），登记 `database/db.go` 与 `database/db_test.go`。
  - 仓储与引擎：`repositories/compliance_repo.go`、`services/compliance_remediation.go`（`Plan` / `Apply` / `Rollback`）、`services/container.go`。
  - 源头闭环：`services/managed_approval_service.go`（`repo_create` 审批通过时调用修复引擎初始化 `safe` 合规策略与默认分支保护）。
  - 路由与审计：`handlers/compliance.go`、`handlers/routes.go`（P1 审计上下文完整留痕）。
- [ ] **Gate**：`TEST_DB_DSN=... make test` 零 SKIP 全绿，`make lint` 零警告。

### M6：前端 — 「一键合格」Diff 预览弹窗、Pre-flight 警示与快照回滚

- [ ] **Red**：
  - 新增前端单测：覆盖 Plan 数据分组（`safe` 默认勾选 vs `blocking` 预检警示）、`acknowledgement` 校验与局部重检刷新。
- [ ] **Green**：
  - `frontend/src/api/compliance.ts` & `frontend/src/types.ts`（接入 Plan / Apply / Rollback / Logs API）。
  - 新增 `frontend/src/pages/managed-repos/components/ComplianceRemediationModal.tsx` 及 Vanilla CSS（复用 `@code/common` `<Modal>`，严禁硬编码色值及 `z-index >= 1000`）。
  - 更新 `DrawerComplianceTab.tsx`（接入「一键合格」按钮、单行引导动作、修复流水与「基于快照回滚」按钮）。
- [ ] **Gate**：`make test`、`make lint`、`make build` 全绿，提交并推送 Phase 2。

---

## Phase 3：规模化治理与长效运营（持续演进）

### M7：分层基线、规则豁免、批量治理与配置漂移预警

- [ ] **Red**：编写多基线匹配（Group/标签优先于全局默认）、豁免有效期与到期自动失效、批量一键合格限流与漂移检测对比单测。
- [ ] **Green**：
  - 激活 `ComplianceBaseline.GroupIDs` 分层匹配与 `ManagedCompliance.tsx` 多模板管理；
  - 落地 `pipeline_compliance_exemptions` 豁免审批与生命周期管理；
  - 落地 `batch-remediate/plan|apply` 与定时巡检关键红线漂移主动告警（通知仓库 Owner 与管理员）。
- [ ] **Gate**：全量隔离库测试、`make lint`、`make build` 全绿，提交并推送 Phase 3。
