# 代码仓合规检查与一键合格系统技术设计 (`08-repo-compliance-and-auto-remediation`)

- **状态**：已定稿 (Accepted — 已基于现网 CodeHub API 实测修正)
- **日期**：2026-12-03
- **关联文档**：
  - [需求规格与 29 条规则治理矩阵](../01-features/02-repo-compliance-and-auto-remediation.md)
  - [HTTP API 契约与现网实测归档](../03-api/05-repo-compliance-and-remediation-api.md)
  - [TDD 实施任务卡](../04-tasks/09-repo-compliance-and-remediation-tasks.md)
  - [ADR-01：存量业务表名锁定与新增表 `pipeline_` 前缀策略](../05-adr/01-legacy-table-preservation-and-prefix-policy.md)

---

## 1. 总体架构与闭环流程图

围绕「合规基线定义 → 定时/异步可信巡检 → 大盘与单仓诊断 → 安全一键合格 → 源头建仓即合规 → 漂移告警」构建端到端治理闭环：

```mermaid
flowchart TD
    Baseline["合规基线配置 (全局/分层 + 豁免)"] --> Scheduler["定时调度器 & 异步巡检队列 (Worker Pool)"]
    Scheduler --> AuditEngine["四态合规检查引擎 (passed / failed / unknown / exempted)"]
    AuditEngine -->|"api/v4 实时采集"| RemoteRead["项目详情 / MR setting(单数) / 保护分支 / Hooks / mr_verify_services / members/all"]
    AuditEngine -->|"写入快照 (90天按日)"| ReportDB["repo_compliance_reports (is_latest + snapshot_date)"]
    ReportDB --> Dashboard["管控 Dashboard & 代码仓大盘 (合规分/筛选/趋势)"]
    ReportDB --> Drawer["仓库管控抽屉「合规诊断」Tab"]
    Drawer -->|"点击一键合格"| PlanStep["1. Plan: 实时拉取 + Diff比对 + Pre-flight预检 + plan_hash"]
    PlanStep -->|"用户确认勾选"| ApplyStep["2. Apply: 单仓互斥锁 + 脱敏Before快照 + 局部/成对下发"]
    ApplyStep -->|"部分失败或异常"| Rollback["Rollback: 基于Before快照按变更字段精准还原"]
    ApplyStep -->|"成功落库审计"| VerifyStep["3. Verify: 自动单仓复检刷新报告"]
    Approval["repo_create 审批通过"] -->|"建仓即合规 & 修复空保护规则"| ApplyStep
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
| `error_reason` | `string` | 当 `status == "unknown"` 时记录远端调用失败原因（如 `403 CH.00401008` / `429` / `timeout` / `not_configured`） |
| `remediation_type` | `string` | `"auto"` \| `"guided"` \| `"manual"` |
| `risk_level` | `string` | `"safe"` \| `"blocking"` \| `"high_risk"` |
| `exemption_id` | `*uint` | 当 `status == "exempted"` 时关联生效的豁免单 ID |

### 2.2 计分、定级与现网实测数据源修正

1. **计分口径**：
   - `passed` 与 `exempted` 计入 `passedWeight`；`failed` 与 `unknown` 不计入 `passedWeight`。
   - 报告汇总新增 `unknown_checks` 与 `exempted_checks` 计数；若 `unknown_checks > 0`，前端显著展示「部分检查项采集异常，结果仅供参考」，避免误导业务。
   - 若存在任意 `critical` 规则处于 `failed`，报告标记红线未过，界面标红提示。
2. **基于现网实测的 7 项数据采集修正**：
   - **MR 设置单数路径修正**：`codehub.HTTPClient.GetRemoteMrSetting` 将路径由 `/projects/{id}/merge_requests/settings` 修正为 **`GET /projects/{id}/merge_requests/setting`**（单数，修复现网必报 `400` 缺陷）。
   - **主语言 `FlexibleLanguage` 兼容解析**：将 `RemoteRepoDetail.MainRepositoryLanguage` 改为自定义 `FlexibleLanguage` 类型（实现 `UnmarshalJSON`），同时兼容现网返回的数组 `["Go", "#00ADD8"]`（取首元素）、字符串及 `null`。
   - **仓库容量单位定标**：现网 `GET /projects/{id}?statistics=true` 返回的 `statistics.storage_size` 实测单位为 **MB**。`models.CodeHubConfig` 新增 `storage_size_unit`（默认 `"mb"`，保留 `"bytes"` 兼容直连原生 GitLab），无需对现网值再除以 `1024^2`。
   - **远端保护分支实时校验**：新增 `GetRemoteProtectedBranches(ctx, projectID)`，请求 `GET /projects/{id}/protected_branches`，解析 `{"total": N, "protected_branches": [...]}` 包装格式及内部权限布尔组（`developers/committer/master/maintainer/owner/no_one` × `can_push/can_merge`、`push_users[]`、`merge_users[]`、`actions[]`）；现网不存在独立 `allow_force_push` 字段，远端报错时对应 3 条规则置为 `unknown`。
   - **成员列表改调 `/members/all` 分页全量采集**：`GetRemoteRepoMembers` 路径改为 **`GET /projects/{id}/members/all?page={p}&per_page=100`**，严格按响应头 `x-next-page` 串行翻页（每次 `per_page <= 100`），解决 `/members` 漏掉组继承成员（大仓返回 0 条）的缺陷。
   - **Webhook 实时核验与防泄密**：`CheckWebhookRegistered` 改按 `x-next-page` 翻页解析裸数组 `[]struct{ID, URL}`（**丢弃明文 `token` 字段不存储不日志**），巡检发现远端与本地 `ManagedRepository.WebhookRegistered` 不一致时自动修正本地缓存；同步修复 `managed_approval_service.go` 注册失败仍写死 `true` 的缺陷。
   - **Merge Gate 双重校验**：彻底移除 `compliance_engine.go` 中的 `Passed = true` 硬编码。新增 `GetRemoteVerifyServices(ctx, projectID)`：先读 `merge_requests/setting.evaluation_merge_gate == true`，再调 `GET /api/v4/projects/{id}/mr_verify_services` 核验存在匹配本平台 `merge_gate_callback_url` 且 `active == true` 的记录，二者同时满足方判 `passed`。

### 2.3 保护分支规则判定真值表（无独立 `allow_force_push` 语义）

现网核实 CodeHub 保护分支响应中**不存在** `allow_force_push` 字段，推权限完全通过角色布尔组（`no_one_can_push`）与指定人名单（`push_users[]`）表达。针对目标默认分支（`default_branch` 或通配符 `*`）的判定真值表如下：

| 远端保护分支状态 | `default_branch_protected` | `force_push_disabled` | `mr_audit_required` | 说明与诊断建议 |
| :--- | :---: | :---: | :---: | :--- |
| 未查询到匹配规则 | `failed` | `failed` | `failed` | 默认分支未受保护 |
| 命中规则，但 `no_one_can_push=true && no_one_can_merge=true`（旧建仓空规则） | `passed` | `passed` | **`failed`** | 虽无人可推，但也无人能合入；提示「保护分支未配置可合并角色，请修复」 |
| 命中规则，但 `no_one_can_push=false` 或 `len(push_users) > 0` | `passed` | **`failed`** | **`failed`** | 允许直接 Push / 强推绕过 MR；`current_value` 展示允许直推的角色/用户名单 |
| 命中规则，且 `no_one_can_push=true && len(push_users)==0 && !no_one_can_merge` | `passed` | `passed` | `passed` | 严格禁止任何人直推，且存在受控可合并角色 |
| 查询 `/protected_branches` 报错 / 超时 | `unknown` | `unknown` | `unknown` | 远端采集异常，严禁 fallback 判通过 |

---

## 3. 异步巡检、有界并发与定时调度设计

### 3.1 异步全量巡检队列（脱离 HTTP 超时）

- 将 `POST /api/managed-repos/compliance/audit` 改为提交后台任务并立即返回 `202 Accepted` + `job_id`（写入 `pipeline_compliance_audit_jobs`）。
- **并发与限流参数（对齐现网实测与 `services/mr_fetcher.go`）**：
  - 后台 Worker 池并发信号量默认 `10`（通过 `compliance.audit_concurrency` 可配），单次远端请求 `timeout: 10s`，`retry_count: 2`；
  - 同一仓内部的分页请求（如 `/members/all`、`/hooks`）严格串行翻页，避免并发打同一端点；
  - 命中 `429` 或 `5xx` 时执行指数退避重试，重试耗尽后将该仓受影响检查项标 `unknown`，不阻塞其余仓库推进。

### 3.2 定时调度器与优雅停机

- 在 `services/container.go` 装配轻量级定时调度器（每日固定窗口触发，如凌晨 `02:00`，支持配置开关）。
- 调度顺序：**先执行全量分支健康审计（`BranchAuditor.AuditAllReposBranches`），再触发全量合规巡检（`ComplianceService.AuditAllReposCompliance`）**，保证分支卫生度数据新鲜。
- 在 `main.go` 的 `commonServer.Options.OnShutdown` 中触发调度器 `Stop()` 并等待在途任务退出。

### 3.3 按日快照保留策略（D-4 已拍板：保留 90 天）

- 修改 `ComplianceRepository.ReplaceRepoReport` 行为：
  - 写入前将该仓既有 `is_latest = true` 的记录置为 `is_latest = false`；
  - 若同一仓同一 `snapshot_date`（`YYYY-MM-DD`）已存在记录，则覆盖当日记录并设 `is_latest = true`；跨天则保留前一日历史快照；
  - 定时任务定期清理超过 `snapshot_retention_days`（默认 **90 天**）的非最新历史快照，支撑合规率趋势图同时控制表体积。

---

## 4. 三段式「一键合格」修复引擎（`Plan -> Apply -> Verify`）

### 4.1 交互与执行时序

```mermaid
sequenceDiagram
    participant U as Owner / Admin
    participant F as 前端诊断与修复弹窗
    participant S as RemediationService
    participant G as CodeHub api/v4 或 Proxy
    participant D as PostgreSQL

    U->>F: 点击「一键合格」
    F->>S: POST /api/managed-repos/:id/compliance/remediate/plan
    S->>G: 实时拉取 RepoDetail / MR setting / ProtectedBranches / Hooks / mr_verify_services / members/all
    S->>D: 查询本地元数据、流水线/CodeCheck绑定、Active Committer数
    S->>S: 计算 Diff (Before -> Target) + Pre-flight 预检 + 生成 plan_hash
    S-->>F: 返回 Plan (safe默认勾选 / blocking带警示 / guided引导 / manual说明)
    U->>F: 勾选确认项，点击「执行一键合格」
    F->>S: POST /api/managed-repos/:id/compliance/remediate/apply (带 plan_hash)
    S->>S: 获取单仓修复互斥锁 & 校验 plan_hash 未漂移
    S->>D: 写入 pipeline_compliance_remediation_logs (status=running, 脱敏 before_snapshot)
    S->>G: 按规则分组调用 api/v4 写接口 (识别 403 CH.00401008)
    S->>D: 回写每项执行结果 & 脱敏 after_snapshot
    S->>S: Verify: 自动触发 AuditSingleRepoByID
    S-->>F: 返回修复明细 + 最新合规报告
    opt 业务出现异常需回退
        U->>F: 点击「回滚本次配置」
        F->>S: POST .../remediate/:log_id/rollback
        S->>G: 按 before_snapshot 仅还原本次变更的字段
    end
```

### 4.2 现网适配的写执行规范与 6 项安全护栏

1. **MR 设置与项目级外层字段统一局部更新**：
   - `PUT /projects/{id}/merge_requests/setting`（单数路径，`PATCH` 返回 `404`）已实测为**局部更新语义**，全部 11 条 MR/质量/追溯/Merge Gate 开关（含外层 `only_allow_merge_if_pipeline_succeeds`、`only_allow_merge_if_all_discussions_are_resolved`）**统一收敛至 `PUT /projects/{id}/merge_requests/setting`** 单一端点下发，不与要求成对传参的 `PUT /projects/{id}` 混用。
2. **项目安全属性成对下发**：
   - `PUT /projects/{id}` 修改 `visibility` 或 `security` 时**必须成对传递两个合法字段**（例如 `{"visibility": "private", "security": "confidential"}`），禁止单传 `visibility`（报 `400`）或单传 `security`（被静默忽略）；合法枚举锁定为 `visibility` ∈ `{private, internal}`、`security` ∈ `{confidential, open_source}`。
   - `request_access_enabled` 可独立下发 `false`。
3. **保护分支两步新建与原地幂等更新**：
   - **新建规则**（当前未保护）：先 `POST /projects/{id}/protected_branches`（仅传 `{"name": defaultBranch}`，返回 `201`），再立即 `PUT /projects/{id}/repository/branches/protect` 写入 `access_level_string` 与 `push_user=""`（返回 `200`）；
   - **更新已有规则**：直接调用 `PUT /projects/{id}/repository/branches/protect` 原地局部更新，**无需 `DELETE + POST`**（彻底消除无保护时间窗口与 `409 CH.00404001` 冲突）；
   - 目标角色配置化（D-5 已锁定）：`codehub.protect_push_levels`（默认 `""` 即禁止直推）与 `codehub.protect_merge_levels`（默认 `"35,40,50"` 即 Committer + Maintainer + Owner，映射 `30=Developer, 35=Committer, 40=Maintainer, 50=Owner`），同时清零 `push_user=""`，并在 `Plan` 中向用户明确展示目标权限；
   - **空仓预检**：当 `remoteDetail.EmptyRepo == true` 时，`default_branch_protected` 等保护分支修复项在 Pre-flight 标明“空仓尚无分支，请先初始化代码后再保护”，避免远端报错。
4. **Merge Gate 两步组合修复与探活契约**：
   - **回调服务与探活对齐**：`pipeline_system.merge_gate_callback_url` 指向本服务已有的门禁根前缀（例如 `http://<host>:8082/api/merge-gate`），本服务已实现免密探活端点 `GET /api/merge-gate/verify`（`handlers/merge_gate.go` 返回 HTTP `200` `{"Status":"success","Message":""}`），**严禁把回调路径指向外部不可达或回环地址**；生产部署必须保证先启动本服务（含 `/verify`），再开启 `active: true`。
   - **修复决策树**：
     - 查 `GET /api/v4/projects/{id}/mr_verify_services`：若**不存在**匹配 `merge_gate_callback_url` 的记录 → `POST /api/v4/projects/{id}/mr_verify_services` 全量创建（`name:"default"`, `active:true`, `verify_url`, `applied_branches: defaultBranch` 或 `"main,master"`, `private_key:""`, `auth_user:""`）；
     - 若**已存在**匹配记录但 `active == false` 或 `applied_branches` 未覆盖 `default_branch` → **`PUT /api/v4/projects/{id}/mr_verify_services/{service_id}` 全量原地更新**（必须传全 `name/active/verify_url/applied_branches/private_key/auth_user`，合并保留已有分支并补齐 `default_branch`，避免缺 `applied_branches` 触发 `400 CH.00401999`）；
     - 最后调用 `PUT /projects/{id}/merge_requests/setting` 开启 `{"evaluation_merge_gate": true}`；
     - 回滚分支：若为本次新建记录则 `DELETE .../mr_verify_services/{id}`，若为原地更新则 `PUT` 还原原 `active`/`applied_branches`，并还原 `evaluation_merge_gate`。
5. **并发互斥锁、`plan_hash` 防漂移与精准字段级回滚**：
   - 引入按 `repo_id` 维度的互斥锁（单机 `sync.Map` 锁或 DB `running` 状态占位），防止同一仓库同时触发多个 `Apply`/`Rollback`；
   - `Plan` 基于当前远端配置状态生成 `plan_hash`；`Apply` 传入 `plan_hash`（可选校验），若期间远端关键配置已被他处修改则提示重新 `Plan`；
   - `Rollback` 严格读取 `remediation_log.selected_keys` 与 `before_snapshot`，**仅还原该次修复实际改动过的字段**（不覆盖修复后人工调整的无关字段）。
6. **敏感字段脱敏 & `403 CH.00401008` 精准识别**：
   - 快照落盘前强制移除 `hooks[].token` 与 `mr_verify_services[].private_key`；
   - 写接口返回 `403` 且业务码为 `CH.00401008` 时，精准标注失败原因为「平台服务账号无该仓写权限」，前端提示联系管理员将配置的服务账号（`codehub.service_account_name`，脱敏显示账号名而非 Token）加入目标仓库/组权限，**同时建议运维层用专用机器人服务账号替换现网个人账号 Token**，并严禁在后台调用需 SSO 的 `/codehub/v1/*` 网页 BFF 通道。

---

## 5. 建仓即合规与权限下放设计

### 5.1 审批建仓自动合规初始化 + 现有空保护规则修复

改造 `services/managed_approval_service.go` 中 `repo_create` 与 `protected_branch` 审批通过后的流程：
1. **修复现有保护分支空规则缺陷**：将建仓及保护分支审批中对 `codehubClient.ConfigureBranchProtection` 的调用，升级为 `POST /protected_branches` + `PUT /repository/branches/protect` 两步组合，确保新保护分支立即拥有合法 `push/merge` 权限角色（不再是全员无权）；
2. **默认注入 `safe` 低风险合规基线**：远程建仓并初始化默认分支后，自动调用修复引擎下发全局默认基线中的 `safe` 类项（`non_open_source_required`、`request_access_disabled`、`disable_merge_by_self`、`can_force_merge_disabled`、`reset_approvals_on_push`、`discussions_resolved_required`、`auto_delete_source_branch`、`webhook_registered`、`merge_gate_registered`），并将状态写入 `provision_status` / `provision_error`；
3. 强门禁项（`pipeline_succeed_required`、`mr_codecheck_enabled` 等）不在建空仓时强开，待绑定流水线执行方案时再开启。

### 5.2 仓库 Owner 自助权限校验（D-3 已拍板）

- 统一在 `ComplianceService` / Handler 层封装 `canOperateRepoCompliance(ctx, userID, roles, repo)`：
  - `super_admin` 或 `pipeline_admin` 放行；
  - `repo.OwnerID > 0 && repo.OwnerID == userID` 放行单仓巡检、Plan、Apply、Rollback（记录操作人与 P1/P2 审计日志）；
  - 其他普通用户仅允许只读查看单仓合规报告与修复记录，写操作返回 `403`。

---

## 6. CodeHub 与 GitLab v4 兼容适配层设计

1. **后端 `codehub.Client` 抽象扩展**：
   - 所有新增读写方法统一收口在 `services/clients/codehub/client.go` 与 `pipeline.Client` 接口中，严禁在 `services/` 业务层拼装 URL 或 HTTP 请求；
   - 严禁调用 `/codehub/v1/*` BFF 路径，全部走 `/api/v4`（`codehub.base_url`）网关，响应解析兼容裸 JSON 与 `{"status":"success","result":...}`。
2. **开发环境 `gitlab-proxy` 同步增强**：
   - 升级 `gitlab-proxy/proxy.go` 使离线联调与真实 CodeHub 100% 同构：
     - 支持 **`GET/PUT /api/v1/projects/:id/merge_requests/setting`**（单数路径，局部合并更新并内存持久化）；
     - 兼容 `GET /projects/:id` 的 `main_repository_language` 数组返回格式，以及 `statistics.storage_size` Bytes → MB 换算；
     - 支持 `GET /projects/:id/protected_branches` 返回 `{total, protected_branches[]}` 包装 + `PUT /projects/:id/repository/branches/protect` 局部更新角色；
     - 新增 `GET/POST/PUT/DELETE /projects/:id/mr_verify_services` 内存模拟（支持 `PUT` 全量字段校验缺失 `applied_branches` 返 `400 CH.00401999`，以及 `active=true` 时不可达地址返 `422 CH.00408040` / 探活失败返 `422 CH.00405174`）；
     - 完善 `GET /projects/:id/members/all` 分页响应头（`x-total`、`x-next-page`、`x-per-page <= 100`）。

### 6.3 CodeHub 业务错误码统一映射与后端接口/DI 装配设计

#### 1) 实测 CodeHub 业务错误码处理策略

`codehub` 客户端定义统一错误结构 `CodeHubAPIError{HTTPStatus int, Code string, Title string, Message string}`，供上层巡检与修复引擎精准识别：

| HTTP 状态码 | 业务码 `code` | 触发场景 | 引擎处理策略 |
| :---: | :--- | :--- | :--- |
| `403` | `CH.00401008` | 平台账号无该仓写权限 | 巡检读不受影响；修复项标 `failed` 并提示「平台服务账号缺少写权限，请联系管理员授权 `<SERVICE_ACCOUNT>`」 |
| `400` | `CH.00401999` | `PUT /mr_verify_services/{id}` 缺少 `applied_branches` 等必填参 | 客户端封装全量 DTO 强制填全参数，防御性捕获并标记前置参数错误 |
| `409` | `CH.00404001` | 保护分支规则已存在时误调 `POST /protected_branches` | 修复引擎自动降级/切换为 `PUT /repository/branches/protect` 原地更新 |
| `422` | `CH.00405174` | 注册/启用 Merge Gate 时 `{verify_url}/verify` 服务端探活失败 | 标失败并提示运维核查 `pipeline_system.merge_gate_callback_url` 从 CodeHub 侧可达性及 `/api/merge-gate/verify` 状态 |
| `422` | `CH.00408040` | `mr_verify_services.verify_url` 为 `127.0.0.1` 等非法/不可达地址 | 拒绝写入并提示检查回调 URL 配置 |

#### 2) `codehub.Client` 增量接口签名与 DTO

- `services/clients/codehub/repo.go`：
  - `FlexibleLanguage`（实现 `UnmarshalJSON`，兼容 `["Go","#00ADD8"]` / `"Go"` / `null`）；
  - `UpdateRemoteRepoSecurity(ctx context.Context, projectID string, payload RepoSecurityUpdatePayload) error`（`PUT /projects/{id}`，强制同时校验 `Visibility` 与 `Security` 成对或单独 `RequestAccessEnabled`）；
  - `UpdateRemoteMrSetting(ctx context.Context, projectID string, patch map[string]interface{}) error`（`PUT /projects/{id}/merge_requests/setting` 局部更新）；
  - `GetRemoteVerifyServices(ctx context.Context, projectID string) ([]RemoteVerifyService, error)`、`CreateRemoteVerifyService`、`UpdateRemoteVerifyService`、`DeleteRemoteVerifyService`。
- `services/clients/codehub/branch.go`：
  - `GetRemoteProtectedBranches(ctx context.Context, projectID string) ([]RemoteProtectedBranch, error)`；
  - `CreateEmptyProtectedBranch(ctx context.Context, projectID, branchName string) error`（`POST /projects/{id}/protected_branches`）；
  - `UpdateProtectedBranch(ctx context.Context, projectID string, req UpdateProtectedBranchInput) error`（`PUT /projects/{id}/repository/branches/protect`）。
- `services/clients/codehub/acl.go`：
  - `GetRemoteRepoMembers` 内部实现按 `x-next-page` 串行翻页（`GET /projects/{id}/members/all?page=%d&per_page=100`）。

#### 3) `services/container.go` 依赖注入升级

```text
Container
 ├── Compliance (ComplianceService)
 │    ├── 现有: complianceRepo, managedRepo, groupRepo, approvalRepo, codehubClient, cfg
 │    └── 增量: pipelineClient (Webhook实时校验), codeRepoRepo & pipelineRepo (Pre-flight查流水线/CodeCheck), committerRepo (Pre-flight查Active Committer数)
 ├── ComplianceScheduler (后台定时 + 异步任务池)
 │    └── 注入: complianceRepo, complianceSvc, branchAuditor, cfg (在 main.go OnShutdown 优雅停机)
 ├── ComplianceRemediation (ComplianceRemediationService)
 │    ├── 注入: complianceSvc, complianceRepo, managedRepo, codehubClient, pipelineClient, codeRepoRepo, pipelineRepo, committerRepo, cfg
 │    └── 内置: repoLocks sync.Map (单仓并发互斥) + ComputePlanHash()
 └── Approvals (ManagedApprovalService)
      └── 注入轻量接口 BaselineInitializer (由 ComplianceRemediation 实现，避免循环依赖)
```

---

## 7. 数据模型设计（严格遵循 ADR-01）

### 7.1 存量表增量扩展：`repo_compliance_reports`（表名锁定不变）

通过 GORM `AutoMigrate` 安全追加以下向后兼容列：

| 列名 | 类型 | 默认值 / 索引 | 说明 |
| :--- | :--- | :--- | :--- |
| `unknown_checks` | `integer` | `DEFAULT 0` | 采集失败/无权限导致状态未知的检查项数 |
| `exempted_checks` | `integer` | `DEFAULT 0` | 处于有效豁免期内的检查项数 |
| `is_latest` | `boolean` | `DEFAULT TRUE`, `INDEX` | 标识是否为该仓最新报告 |
| `snapshot_date` | `varchar(10)` | `DEFAULT ''`, `INDEX` | 按日快照日期（`YYYY-MM-DD`），保留 90 天用于趋势查询 |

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
    before_snapshot       JSONB NOT NULL DEFAULT '{}'::jsonb,   -- 修改前远端配置快照（已剥离 token/private_key）
    after_snapshot        JSONB NOT NULL DEFAULT '{}'::jsonb,   -- 修改后远端配置快照（已剥离 token/private_key）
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
     - 维度检查清单：按 8 大维度展示每项的 `status` 徽标、当前值、期望值、预检警示及单行动作入口（自动修复 / 编辑元数据跳转 / 清理已合并分支 / 通知责任人）；若发生 `CH.00401008` 无写权限，明确提示缺少该仓写权限及建议授权的平台服务账号名；
     - 底部折叠区：展示最近修复流水与「基于快照回滚」按钮。
3. **一键合格预览弹窗（`ComplianceRemediationModal.tsx`）**：
   - 复用 `@code/common` `<Modal>` 组件，展示三块分组：
     - **低风险安全项（默认勾选，遵循 D-1）**：展示 `当前值 → 期望值` Diff（含保护分支目标 push/merge 角色说明）；
     - **强门禁阻断项（带 Pre-flight 预检结果）**：未通过预检项默认禁用或置灰提示原因，通过预检项由用户显式勾选；
     - **不可自动修复项（只读指引）**：展示 `guided` / `manual` 项的快捷处理入口。
4. **Dashboard 深链打通（`ManagedDashboard.tsx`）**：
   - 底部「合规评分最低仓库 Top5」卡片点击跳转 `/managed-repos/hub?repo_id=<id>&tab=compliance`，并在 `useManagedReposData.ts` 识别 `tab=compliance` 自动展开「合规诊断」Tab；
   - 大盘触发全量巡检后轮询 `/api/managed-repos/compliance/audit-jobs/:job_id` 展示实时进度条。
