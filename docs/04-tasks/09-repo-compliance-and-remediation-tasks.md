# 任务卡：代码仓合规检查与一键合格 (`09-repo-compliance-and-remediation-tasks`)

> 关联需求：[02-repo-compliance-and-auto-remediation.md](../01-features/02-repo-compliance-and-auto-remediation.md) · 架构设计：[08-repo-compliance-and-auto-remediation.md](../02-design/08-repo-compliance-and-auto-remediation.md) · 接口与实测归档：[05-repo-compliance-and-remediation-api.md](../03-api/05-repo-compliance-and-remediation-api.md)

---

## Phase 0：现网 API 摸底与契约定标（主体已完成）

- [x] 完成现网 CodeHub `api/v4` 网关 6 大采集项实测（确认 `/merge_requests/setting` 单数路径、`main_repository_language` 数组、`storage_size` MB 单位、`/members/all` 分页、`POST + PUT /repository/branches/protect` 两步建规、`mr_verify_services` CRUD、`403 CH.00401008` 错误体）。
- [x] 拍板 4 项业务决策（D-1 默认勾选边界、D-2 基线演进粒度、D-3 Owner 自助权限、D-4 90 天按日快照保留）并定稿设计文档为 `Accepted`。
- [ ] 将脱敏后的 5 份 JSON 样本（`project_detail.json`、`mr_setting.json`、`protected_branches.json`、`hooks.json`、`list_member_paginated_sample.json`）入库至 `docs/07-references/codehub/` 作为测试 Golden Fixture，并在编码/联调时复核保护分支 `allow_force_push`、MR 外层 4 字段写入口及 `mr_verify_services` 更新态（非阻塞细项）。

---

## Phase 1：把「合规检查」做真、做准、做可见（MVP 1）

### M1：后端 — 修复 4 项存量对接缺陷、四态合规引擎与历史快照

- [ ] **Red**：
  - 扩展 `services/compliance_engine_test.go` 与 `services/clients/codehub/client_test.go`：覆盖 `/merge_requests/setting` 单数路径、`main_repository_language` 数组/字符串/null 兼容解析、`/members/all` 串行翻页（`per_page <= 100` + `x-next-page`）、`GET /hooks` 翻页及明文 `token` 不落日志、`GET /protected_branches` `{total, protected_branches[]}` 包装解析、`merge_gate_registered` 双重校验（`evaluation_merge_gate` + `mr_verify_services`）、远端超时/`403`/`429`/500 时标 `status="unknown"`（严禁 Fail-Open）、90 天按日快照不误删历史、`repo.OwnerID` 权限放行与非 Owner 越权 `403`。
- [ ] **Green**：
  - 模型与迁移：`models/compliance.go`（扩展 `ComplianceCheckResult` 四态与治理元数据；`RepoComplianceReport` 增加 `unknown_checks` / `exempted_checks` / `is_latest` / `snapshot_date`）、`models/config.go`（新增 `CodeHubConfig.StorageSizeUnit` 默认 `"mb"` 等配置项）。
  - 外部读客户端：`services/clients/codehub/repo.go`（修正 `/merge_requests/setting` 单数路径；新增 `FlexibleLanguage` 兼容数组 `["Go", "#00ADD8"]`；新增 `GetRemoteVerifyServices`）、`services/clients/codehub/branch.go`（`GetRemoteProtectedBranches` 解析 `{total, protected_branches[]}`）、`services/clients/codehub/acl.go`（改调 `/members/all` 串行循环分页）、`services/clients/pipeline/repo_hook.go`（`CheckWebhookRegistered` 按 `x-next-page` 翻页并丢弃明文 `token`）。
  - 仓储与服务：`repositories/compliance_repo.go`（`ReplaceRepoReport` 按日快照保留与列表筛选查询 `ListLatestReports` / `ListHistoryByRepoID`）、`services/compliance_engine.go`（移除全部假合规 `else` 分支并标注 `remediation_type` / `risk_level`；补齐远端保护分支、Webhook、Merge Gate 双重校验）、`services/managed_approval_service.go`（修复建仓 Webhook 注册失败仍写死 `true` 的缺陷）。
  - 路由与处理器：`handlers/compliance.go`、`handlers/routes.go`（开放单仓巡检给仓库 Owner + Admin；新增台账列表与历史趋势接口）。
- [ ] **Gate**：`TEST_DB_DSN=... make test` 零 SKIP 全绿，`make lint` 零警告。

### M2：后端 — 异步巡检队列与定时调度

- [ ] **Red**：
  - 新增 `services/compliance_scheduler_test.go` & `handlers/compliance_job_test.go`：覆盖异步任务入队立即返回 `202` + `job_id`、Worker 池信号量有界并发（默认 `10`）、`retry_count: 2` + `429`/5xx 指数退避、取消与重复触发保护、90 天超期非最新快照清理、定时任务生命周期与优雅停机。
- [ ] **Green**：
  - 模型与表名：`models/compliance.go` 新增 `ComplianceAuditJob`（表名 `pipeline_compliance_audit_jobs`），并在 `database/db.go`（`OwnModels`）与 `database/db_test.go` 登记校验。
  - 调度与队列：`services/compliance_scheduler.go`（Worker 池异步巡检、`timeout: 10s` + 退避重试、每日定时先分支审计后合规巡检、超期快照清理）、`services/container.go`、`main.go`（接入 `OnShutdown` 优雅停机）。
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
  - 扩展 `services/clients/codehub/client_test.go` 与 `gitlab-proxy/proxy_test.go`：覆盖 `PUT /projects/{id}` 成对传递 `visibility+security`、单数 `PUT /merge_requests/setting` 局部更新、保护分支两步建规与 `PUT /repository/branches/protect` 原地幂等更新、`mr_verify_services` CRUD（含 `422 CH.00408040`）、`403 CH.00401008` 与 `409 CH.00404001` 业务错误码识别、以及 `storage_size` Bytes->MB 换算。
- [ ] **Green**：
  - `codehub.Client` 写接口扩展：`services/clients/codehub/repo.go`（`UpdateRemoteRepoSecurity`、`UpdateRemoteMrSetting`、`RegisterVerifyService` / `DeleteVerifyService`）、`services/clients/codehub/branch.go`（`CreateEmptyProtectedBranch` + `UpdateProtectedBranch` 两步与原地更新）。
  - `config.yaml.example` & `models/config.go`：补充 `protect_push_levels`、`protect_merge_levels`、`service_account_name`、`merge_gate_callback_url`、`storage_size_unit` 等配置项。
  - `gitlab-proxy/proxy.go`：适配单数 `GET/PUT .../merge_requests/setting` 局部状态持久化、`main_repository_language` 数组与 `storage_size` MB 转换、`GET .../protected_branches` `{total, protected_branches[]}` 包装与 `PUT .../repository/branches/protect`、`/members/all` 分页响应头、及 `mr_verify_services` CRUD 内存模拟。
- [ ] **Gate**：`make test`、`make gitlab-proxy` 与代理集成测试全绿。

### M5：后端 — 三段式修复引擎（`Plan -> Apply -> Verify`）、回滚与建仓即合规

- [ ] **Red**：
  - 新增 `services/compliance_remediation_test.go` & `handlers/compliance_remediation_test.go`：覆盖 Diff 生成与 `plan_hash` 防漂移校验、Pre-flight 预检拦截（无流水线/无 CodeCheck/Committer 不足/空仓 `EmptyRepo`）、单仓并发互斥锁、部分失败状态、`403 CH.00401008` 精准识别与加权指引、快照剥离 `token`/`private_key` 脱敏、基于 `selected_keys` 的精准字段级回滚、Owner 自助 vs 非 Owner `403`、以及审批建仓通过时修复空保护分支缺陷并默认注入 `safe` 安全基线。
- [ ] **Green**：
  - 模型与表：`models/compliance.go` 新增 `ComplianceRemediationLog`（表名 `pipeline_compliance_remediation_logs`），登记 `database/db.go` 与 `database/db_test.go`。
  - 仓储与引擎：`repositories/compliance_repo.go`、`services/compliance_remediation.go`（`Plan` / `Apply` / `Rollback`）、`services/container.go`。
  - 源头闭环：`services/managed_approval_service.go`（`repo_create` 与 `protected_branch` 审批通过时改用两步法配置保护分支，并调用修复引擎初始化 `safe` 合规策略）。
  - 路由与审计：`handlers/compliance.go`、`handlers/routes.go`（P1 审计上下文完整留痕）。
- [ ] **Gate**：`TEST_DB_DSN=... make test` 零 SKIP 全绿，`make lint` 零警告。

### M6：前端 — 「一键合格」Diff 预览弹窗、Pre-flight 警示与快照回滚

- [ ] **Red**：
  - 新增前端单测：覆盖 Plan 数据分组（`safe` 默认勾选 vs `blocking` 预检警示）、`acknowledgement` 校验与局部重检刷新。
- [ ] **Green**：
  - `frontend/src/api/compliance.ts` & `frontend/src/types.ts`（接入 Plan / Apply / Rollback / Logs API）。
  - 新增 `frontend/src/pages/managed-repos/components/ComplianceRemediationModal.tsx` 及 Vanilla CSS（复用 `@code/common` `<Modal>`，严禁硬编码色值及 `z-index >= 1000`）。
  - 更新 `DrawerComplianceTab.tsx`（接入「一键合格」按钮、`CH.00401008` 缺权加权指引、单行引导动作、修复流水与「基于快照回滚」按钮）。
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
