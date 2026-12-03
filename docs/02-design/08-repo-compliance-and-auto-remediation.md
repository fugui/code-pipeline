# 代码仓合规检查与一键合格系统技术设计 (`08-repo-compliance-and-auto-remediation`)

- **状态**：草案 / 待现网 API 契约确认
- **日期**：2026-12-03
- **关联文档**：
  - [需求规格与 29 条规则治理矩阵](../01-features/02-repo-compliance-and-auto-remediation.md)
  - [HTTP API 契约与现网采集清单](../03-api/05-repo-compliance-and-remediation-api.md)
  - [TDD 实施任务卡](../04-tasks/09-repo-compliance-and-remediation-tasks.md)
  - [ADR-01：存量业务表名锁定与新增表 `pipeline_` 前缀策略](../05-adr/01-legacy-table-preservation-and-prefix-policy.md)

---

## 1. 总体架构与闭环流程图

围绕「合规基线定义 → 定时/异步可信巡检 → 大盘与单仓诊断 → 安全一键合格 → 源头建仓即合规 → 漂移告警」构建端到端治理闭环：

```mermaid
flowchart TD
    Baseline["合规基线配置 (全局/分层 + 豁免)"] --> Scheduler["定时调度器 & 异步巡检队列 (Worker Pool)"]
    Scheduler --> AuditEngine["四态合规检查引擎 (passed / failed / unknown / exempted)"]
    AuditEngine -->|"实时采集 (CodeHub / GitLab Proxy)"| RemoteRead["项目详情 / MR设置 / 保护分支 / Webhook / MergeGate / 成员分页"]
    AuditEngine -->|"写入快照"| ReportDB["repo_compliance_reports (is_latest + 按日快照)"]
    ReportDB --> Dashboard["管控 Dashboard & 代码仓大盘 (合规分/筛选/趋势)"]
    ReportDB --> Drawer["仓库管控抽屉「合规诊断」Tab"]
    Drawer -->|"点击一键合格"| PlanStep["1. Plan: 实时拉取 + Diff比对 + Pre-flight预检"]
    PlanStep -->|"用户确认勾选"| ApplyStep["2. Apply: Before快照 + Read-Modify-Write下发"]
    ApplyStep -->|"部分失败可回滚"| Rollback["Rollback: 基于Before快照还原"]
    ApplyStep -->|"成功落库审计"| VerifyStep["3. Verify: 自动单仓复检刷新报告"]
    Approval["repo_create 审批通过"] -->|"建仓即合规"| ApplyStep
    AuditEngine -->|"对比上次基线关键红线变弱"| DriftAlert["配置漂移告警 (通知Owner/Admin)"]
```

---

## 2. 四态合规检查引擎升级设计

### 2.1 检查结果四态模型（消除 Fail-Open）

在 `models/compliance.go` 的 `ComplianceCheckResult` 中扩展字段，同时保留 `passed: bool` 以保持既有消费者向后兼容：

| 字段 | 类型 | 说明 |
| :--- | :--- | :--- |
| `status` | `string` | `"passed"` \| `"failed"` \| `"unknown"` \| `"exempted"` |
| `passed` | `bool` | 兼容字段：仅当 `status == "passed" || status == "exempted"` 时为 `true`；`unknown` 时为 `false` |
| `error_reason` | `string` | 当 `status == "unknown"` 时记录远端调用失败原因（如 `403 Forbidden` / `timeout` / `not_configured`） |
| `remediation_type` | `string` | `"auto"` \| `"guided"` \| `"manual"` |
| `risk_level` | `string` | `"safe"` \| `"blocking"` \| `"high_risk"` |
| `exemption_id` | `*uint` | 当 `status == "exempted"` 时关联生效的豁免单 ID |

### 2.2 计分、定级与真实数据源补齐

1. **计分口径**：
   - `passed` 与 `exempted` 计入 `passedWeight`；`failed` 与 `unknown` 不计入 `passedWeight`。
   - 报告汇总新增 `unknown_checks` 与 `exempted_checks` 计数；若 `unknown_checks > 0`，前端显著展示「部分检查项采集异常，结果仅供参考」，避免误导业务。
   - 若存在任意 `critical` 规则处于 `failed`，报告标记红线未过，界面标红提示。
2. **真实数据源补齐清单**：
   - **远端保护分支**：新增 `codehubClient.GetRemoteProtectedBranches(ctx, projectID)`，实时拉取分支保护规则列表，核验默认分支是否在列、`allow_force_push == false`、`push_access_level` 与 MR 审核字段；远端接口报错时对应 3 条规则置为 `unknown`。
   - **Webhook 实时核验**：巡检时调用 `pipelineClient.CheckWebhookRegistered`，若远端状态与本地 `ManagedRepository.WebhookRegistered` 不一致，同步修正本地缓存；审批建仓（`managed_approval_service.go`）失败时严禁写死 `WebhookRegistered: true`。
   - **Merge Gate 实时核验**：新增 `codehubClient.CheckMergeGateRegistered(ctx, projectID)`，彻底替换当前的硬编码 `Passed = true`。
   - **仓库容量单位配置**：在 `models.CodeHubConfig` 新增 `storage_size_unit`（默认 `"mb"`，可选 `"bytes"`），统一折算为 MB 后对比阈值。
   - **成员列表分页全量采集**：`GetRemoteRepoMembers` 增加分页循环（默认 `per_page=100`），避免大仓第 2 页以后的个人 Committer 漏检。

---

## 3. 异步巡检、有界并发与定时调度设计

### 3.1 异步全量巡检队列（脱离 HTTP 超时）

- 将 `POST /api/managed-repos/compliance/audit` 改为提交后台任务并立即返回 `202 Accepted` + `job_id`（写入 `pipeline_compliance_audit_jobs`）。
- 后台使用固定大小 Worker 池（`worker_count` 默认 `4`，单仓调用间隔与单仓超时受 `context.WithTimeout` 控制）执行全量巡检，实时更新 `completed_repos` / `success_count` / `fail_count`。
- 若检测到上游返回 `429 Too Many Requests`，自动执行指数退避并在任务结果中记录限流统计。

### 3.2 定时调度器与优雅停机

- 在 `services/container.go` 装配轻量级定时调度器（基于 `time.Ticker` + 每日固定窗口配置，支持配置开关与触发时间，如每日 `02:00`）。
- 调度顺序：**先执行全量分支健康审计（`BranchAuditor.AuditAllReposBranches`），再触发全量合规巡检（`ComplianceService.AuditAllReposCompliance`）**，保证分支卫生度数据新鲜。
- 在 `main.go` 的 `commonServer.Options.OnShutdown` 中触发调度器 `Stop()` 并等待在途任务退出。

### 3.3 按日快照保留策略

- 修改 `ComplianceRepository.ReplaceRepoReport` 行为：
  - 插入新报告前，将同一仓既有 `is_latest = true` 的记录更新为 `is_latest = false`；
  - 若同一仓同一 `snapshot_date`（`YYYY-MM-DD`）已存在历史快照，则覆盖当日快照并设 `is_latest = true`；跨天则保留前一日快照，从而以可控存储成本支撑 30/90 天合规率趋势回溯。

---

## 4. 三段式「一键合格」修复引擎（`Plan -> Apply -> Verify`）

### 4.1 交互与执行时序

```mermaid
sequenceDiagram
    participant U as Owner / Admin
    participant F as 前端诊断与修复弹窗
    participant S as RemediationService
    participant G as CodeHub / GitLab Proxy
    participant D as PostgreSQL

    U->>F: 点击「一键合格」
    F->>S: POST /api/managed-repos/:id/compliance/remediate/plan
    S->>G: 实时拉取 RepoDetail / MRSetting / ProtectedBranches / Webhook / MergeGate / Members
    S->>D: 查询本地元数据、流水线/CodeCheck绑定、Active Committer数
    S->>S: 计算 Diff (Before -> Target) + 运行 Pre-flight 预检
    S-->>F: 返回 Plan (safe可勾选 / blocking带警告 / guided引导 / manual说明)
    U->>F: 勾选确认项，点击「执行一键合格」
    F->>S: POST /api/managed-repos/:id/compliance/remediate/apply
    S->>D: 写入 pipeline_compliance_remediation_logs (status=running, before_snapshot)
    S->>G: Read-Modify-Write 下发勾选的配置变更
    S->>D: 回写每项执行结果 & after_snapshot
    S->>S: Verify: 自动触发 AuditSingleRepoByID
    S-->>F: 返回修复明细 + 最新合规报告
    opt 业务出现异常需回退
        U->>F: 点击「回滚本次配置」
        F->>S: POST .../remediate/:log_id/rollback
        S->>G: 按 before_snapshot 恢复远端设置
    end
```

### 4.2 核心安全护栏设计

1. **Read-Modify-Write 防覆写机制**：
   - 对于 `PUT /projects/{id}/merge_requests/settings` 等可能存在“全量覆写”语义的接口，下发前必须先 `GET` 远端全量对象结构体，仅修改用户本次勾选的合规字段后再 `PUT` 写回，严禁发送只含 2~3 个字段的残缺 JSON 导致其他开关被清零。
2. **Pre-flight 前置依赖阻断校验**：
   - `pipeline_succeed_required` / `forced_rebuild_required`：检查本平台 `Pipeline` / `ExecutionScheme` 是否已绑定该仓库；未绑定时预检标红提示，**默认取消勾选**，需确认风险或先绑定流水线。
   - `mr_codecheck_enabled`：检查仓库是否已关联 CodeCheck 任务；未关联时预检警示。
   - `approval_min_approvers`：核验当前仓库 Active Committer 数是否 ≥ 阈值；人数不足时阻止盲目提高门槛导致无人能审。
   - `default_branch_protected`：核验远端非空仓且 `default_branch` 真实存在，避免空仓建保护规则报错。
3. **保护分支幂等更新策略**：
   - 若远端支持 `PUT/PATCH /projects/{id}/protected_branches/:name`，直接原地更新；若现网仅支持 `POST` 且规则已存在返回 `409`（需先删后建），仅在显式勾选且有 `before_snapshot` 备份时按原子步骤执行，失败立即尝试恢复旧规则。
4. **Before 快照与一键回滚**：
   - 每次 `Apply` 必落盘完整 `before_snapshot`（涵盖项目安全属性、MR 设置全量 JSON、默认分支保护配置快照、Webhook/Merge Gate 变更前状态），支持按 `log_id` 一键回滚可自动还原的远端设置，并生成 `action_type = "rollback"` 审计记录。

---

## 5. 建仓即合规与权限下放设计

### 5.1 审批建仓自动合规初始化

改造 `services/managed_approval_service.go` 中 `repo_create` 审批通过后的流程：
1. 远程建仓完成后，按全局（或所属组）默认合规基线中的 **`safe` 类低风险自动项**（`disable_merge_by_self`、`can_force_merge_disabled`、`reset_approvals_on_push`、`discussions_resolved_required`、`auto_delete_source_branch`、`request_access_disabled`、`default_branch_protected` + 禁强推 + MR 审核、`webhook_registered`、`merge_gate_registered`）自动调用修复引擎初始化配置；
2. 强门禁项（如 `pipeline_succeed_required`、`mr_codecheck_enabled`）不在建空仓时强开，待后续绑定流水线方案时联动开启；
3. 初始化过程中的远端返回状态与错误记录入 `approval.ProvisionStatus` / `ProvisionError`，确保不静默假成功。

### 5.2 仓库 Owner 自助权限校验

- 统一在 `ComplianceService` / Handler 层封装 `canOperateRepoCompliance(ctx, userID, roles, repo)`：
  - `super_admin` 或 `pipeline_admin` 放行；
  - `repo.OwnerID > 0 && repo.OwnerID == userID` 放行单仓巡检、Plan、Apply、Rollback（记录操作人与 P1/P2 审计日志）；
  - 其他普通用户仅允许只读查看单仓合规报告与修复记录，写操作返回 `403`。

---

## 6. CodeHub 与 GitLab v4 兼容适配层设计

1. **后端 `codehub.Client` 抽象扩展**：
   - 所有新增读写方法统一收口在 `services/clients/codehub/client.go` 接口与 `pipeline.Client` 接口中，严禁在 `services/` 业务层拼装 URL 或 HTTP 请求；
   - 请求模板延续 `config.yaml` 占位符机制，响应解析兼容裸对象与 `{"status":"success","result":...}` 双格式。
2. **开发环境 `gitlab-proxy` 同步增强**：
   - 现状：`gitlab-proxy/proxy.go` 的 `handleGetMRSettings` 仅从静态内存 `MockMRSetting` 返回，缺少 `PUT` 持久化、保护分支 `GET/PATCH/DELETE` 转换与 Merge Gate 模拟。
   - 升级计划：在 `gitlab-proxy` 内新增按 `project_id` 维度的内存状态表（可选持久化至本地临时状态），支持：
     - `PUT /api/v1/projects/:id/merge_requests/settings`（合并更新并返回最新设置）；
     - `GET / PATCH / DELETE /api/v1/projects/:id/protected_branches`（透传/转换 GitLab v4 `/protected_branches`）；
     - `GET / POST / DELETE /api/v1/projects/:id/merge_gate`（内存模拟 Merge Gate 注册与状态查询）；
     - `PUT /api/v1/projects/:id/settings` 同步透传 `visibility` / `request_access_enabled` 至 GitLab `/projects/:id`。

---

## 7. 数据模型设计（严格遵循 ADR-01）

### 7.1 存量表增量扩展：`repo_compliance_reports`（表名锁定不变）

通过 GORM `AutoMigrate` 安全追加以下向后兼容列：

| 列名 | 类型 | 默认值 / 索引 | 说明 |
| :--- | :--- | :--- | :--- |
| `unknown_checks` | `integer` | `DEFAULT 0` | 采集失败/无权限导致状态未知的检查项数 |
| `exempted_checks` | `integer` | `DEFAULT 0` | 处于有效豁免期内的检查项数 |
| `is_latest` | `boolean` | `DEFAULT TRUE`, `INDEX` | 标识是否为该仓最新报告 |
| `snapshot_date` | `varchar(10)` | `DEFAULT ''`, `INDEX` | 按日快照日期（`YYYY-MM-DD`），用于历史趋势查询 |

### 7.2 新增业务表（强制 `pipeline_` 前缀）

#### 1) `pipeline_compliance_audit_jobs`（异步巡检任务表）

```sql
CREATE TABLE pipeline_compliance_audit_jobs (
    id              BIGSERIAL PRIMARY KEY,
    trigger_type    VARCHAR(20) NOT NULL DEFAULT 'manual', -- 'manual' | 'scheduled'
    triggered_by    BIGINT NOT NULL DEFAULT 0,
    status          VARCHAR(20) NOT NULL DEFAULT 'pending', -- 'pending' | 'running' | 'completed' | 'failed' | 'cancelled'
    total_repos     INT NOT NULL DEFAULT 0,
    completed_repos INT NOT NULL DEFAULT 0,
    success_count   INT NOT NULL DEFAULT 0,
    fail_count      INT NOT NULL DEFAULT 0,
    error_message   TEXT NOT NULL DEFAULT '',
    started_at      TIMESTAMPTZ,
    finished_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_comp_audit_jobs_status ON pipeline_compliance_audit_jobs (status, created_at DESC);
```

#### 2) `pipeline_compliance_remediation_logs`（一键合格与回滚审计表）

```sql
CREATE TABLE pipeline_compliance_remediation_logs (
    id                    BIGSERIAL PRIMARY KEY,
    managed_repository_id BIGINT NOT NULL,
    action_type           VARCHAR(20) NOT NULL DEFAULT 'apply', -- 'apply' | 'rollback' | 'init_on_create'
    rollback_from_id      BIGINT,                               -- 回滚时关联原 apply 记录 ID
    operator_id           BIGINT NOT NULL DEFAULT 0,
    operator_name         VARCHAR(100) NOT NULL DEFAULT '',
    status                VARCHAR(20) NOT NULL DEFAULT 'running', -- 'running' | 'success' | 'partial_failed' | 'failed'
    selected_keys         JSONB NOT NULL DEFAULT '[]'::jsonb,
    before_snapshot       JSONB NOT NULL DEFAULT '{}'::jsonb,   -- 修改前远端配置全量快照
    after_snapshot        JSONB NOT NULL DEFAULT '{}'::jsonb,   -- 修改后远端配置快照
    item_results          JSONB NOT NULL DEFAULT '[]'::jsonb,   -- 逐项执行状态与错误信息
    report_id_after       BIGINT,                               -- Verify 自动复检生成的报告 ID
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at           TIMESTAMPTZ
);
CREATE INDEX idx_comp_rem_logs_repo ON pipeline_compliance_remediation_logs (managed_repository_id, created_at DESC);
```

#### 3) `pipeline_compliance_exemptions`（单仓规则豁免表，Phase 3 启用）

```sql
CREATE TABLE pipeline_compliance_exemptions (
    id                    BIGSERIAL PRIMARY KEY,
    managed_repository_id BIGINT NOT NULL,
    check_key             VARCHAR(80) NOT NULL,
    reason                TEXT NOT NULL,
    applicant_id          BIGINT NOT NULL,
    approver_id           BIGINT,
    status                VARCHAR(20) NOT NULL DEFAULT 'pending', -- 'pending' | 'approved' | 'rejected' | 'expired' | 'revoked'
    expires_at            TIMESTAMPTZ NOT NULL,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_comp_exemptions_lookup ON pipeline_compliance_exemptions (managed_repository_id, check_key, status);
```

---

## 8. 前端架构与交互规范

严格遵循 [03-frontend-architecture-and-css.md](./03-frontend-architecture-and-css.md) 与工作区前端规范：100% Vanilla CSS + `--color-*` 语义 Token + 复用 `@code/common` `<Drawer>` / `<Modal>` / `<Pagination>`，严禁硬编码 `#fff`/`#000` 及裸写 `position: fixed` 遮罩或 `z-index >= 1000`。

1. **代码仓大盘（`RepoTable.tsx` & `RepoFilterToolbar.tsx`）**：
   - 表格新增「合规状态」列：展示等级徽标（`A/B/C/D` 或 `未巡检`）、分数及 `unknown` 警告角标；点击直达抽屉「合规诊断」Tab。
   - 筛选工具栏增加按「合规等级（A/B/C/D/未巡检）」及「缺失规则（`check_key`）」筛选，使用 `useSearchParams` 同步 URL 状态。
2. **仓库管控抽屉（`RepoDetailDrawer.tsx`）**：
   - 新增第 4 个 Tab `DrawerComplianceTab.tsx`（`tab=compliance`）：
     - 顶部汇总卡：得分、等级、通过/失败/未知/豁免计数、最近巡检时间、「立即复检」与「一键合格」主按钮；
     - 维度检查清单：按 8 大维度展示每项的 `status` 徽标、当前值、期望值、预检警示及单行动作入口（自动修复 / 编辑元数据跳转 / 清理已合并分支 / 通知责任人）；
     - 底部折叠区：展示最近修复流水与「基于快照回滚」按钮。
3. **一键合格预览弹窗（`ComplianceRemediationModal.tsx`）**：
   - 复用 `@code/common` `<Modal>` 组件，展示三块分组：
     - **低风险安全项（默认勾选）**：展示 `当前值 → 期望值` Diff；
     - **强门禁阻断项（带 Pre-flight 预检结果）**：未通过预检项默认禁用或置灰提示原因，通过预检项由用户显式勾选；
     - **不可自动修复项（只读指引）**：展示 `guided` / `manual` 项的快捷处理入口。
4. **Dashboard 深链打通（`ManagedDashboard.tsx`）**：
   - 底部「合规评分最低仓库 Top5」卡片点击跳转 `/managed-repos/hub?repo_id=<id>&tab=compliance`，并在 `useManagedReposData.ts` 识别 `tab=compliance` 自动展开「合规诊断」Tab；
   - 大盘触发全量巡检后轮询 `/api/managed-repos/compliance/audit-jobs/:job_id` 展示实时进度条。
