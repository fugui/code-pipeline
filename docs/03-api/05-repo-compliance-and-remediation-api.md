# 代码仓合规检查与一键合格 HTTP API 契约及现网摸底清单 (`05-repo-compliance-and-remediation-api`)

- **状态**：草案 / 待现网 API 契约确认
- **日期**：2026-12-03
- **关联文档**：
  - [需求规格与 29 条规则治理矩阵](../01-features/02-repo-compliance-and-auto-remediation.md)
  - [系统技术设计](../02-design/08-repo-compliance-and-auto-remediation.md)
  - [TDD 实施任务卡](../04-tasks/09-repo-compliance-and-remediation-tasks.md)
  - [现网 CodeHub 成员接口参考样本](../07-references/codehub/list_member.json)

---

## 1. 内部 HTTP API 契约（`code-pipeline` 前后端）

### 1.1 端点总览（新增与扩展）

| 方法 | 路径 | 权限守卫 | 审计级别 | 阶段 | 说明 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `POST` | `/api/managed-repos/compliance/audit` | `pipeline_admin` / `super_admin` | P2 | Phase 1 | 提交全量异步合规巡检任务（`?async=true` 默认返 `202` + `job_id`） |
| `GET` | `/api/managed-repos/compliance/audit-jobs/:job_id` | `pipeline_admin` / `super_admin` | 只读 | Phase 1 | 查询异步巡检任务状态与实时进度 |
| `POST` | `/api/managed-repos/:id/compliance/audit` | 仓库 Owner / `pipeline_admin` / `super_admin` | P2 | Phase 1 | 触发单仓实时合规巡检（权限由 `RequireAdmin` 扩展放行 Owner） |
| `GET` | `/api/managed-repos/:id/compliance/report` | 登录全员 | 只读 | Phase 1 | 获取单仓最新合规报告（含四态 `status`、`error_reason`、`remediation_type`） |
| `GET` | `/api/managed-repos/compliance/reports` | 登录全员 | 只读 | Phase 1 | 全域合规台账列表（支持 `?grade=&failed_key=&department_id=&subsystem_id=&page=&page_size=`） |
| `GET` | `/api/managed-repos/:id/compliance/history` | 登录全员 | 只读 | Phase 1 | 获取单仓近 30/90 天按日合规评分趋势快照 |
| `POST` | `/api/managed-repos/:id/compliance/remediate/plan` | 仓库 Owner / `pipeline_admin` / `super_admin` | 只读 | Phase 2 | 生成「一键合格」Dry-Run Diff 计划与 Pre-flight 预检结果 |
| `POST` | `/api/managed-repos/:id/compliance/remediate/apply` | 仓库 Owner / `pipeline_admin` / `super_admin` | P1 | Phase 2 | 执行勾选的合规配置下发，落盘快照并自动复检 |
| `POST` | `/api/managed-repos/:id/compliance/remediate/:log_id/rollback` | 仓库 Owner / `pipeline_admin` / `super_admin` | P1 | Phase 2 | 基于 `before_snapshot` 一键回滚单次修复变更 |
| `GET` | `/api/managed-repos/:id/compliance/remediate/logs` | 登录全员 | 只读 | Phase 2 | 查询单仓修复与回滚历史流水 |
| `POST` | `/api/managed-repos/compliance/batch-remediate/plan` | `pipeline_admin` / `super_admin` | 只读 | Phase 3 | 批量「一键合格」影响评估预览 |
| `POST` | `/api/managed-repos/compliance/batch-remediate/apply` | `pipeline_admin` / `super_admin` | P1 | Phase 3 | 异步批量执行合规配置下发 |
| `GET` | `/api/managed-repos/:id/compliance/exemptions` | 登录全员 | 只读 | Phase 3 | 查询单仓规则豁免记录 |
| `POST` | `/api/managed-repos/:id/compliance/exemptions` | `pipeline_admin` / `super_admin` | P1 | Phase 3 | 新增/审批单仓规则豁免（含原因与失效时间） |
| `DELETE` | `/api/managed-repos/:id/compliance/exemptions/:exemption_id` | `pipeline_admin` / `super_admin` | P0 | Phase 3 | 撤销单仓规则豁免 |

### 1.2 核心接口请求与响应契约示例

#### 1) 单仓合规报告：`GET /api/managed-repos/:id/compliance/report`

```json
{
  "id": 1088,
  "managed_repository_id": 101,
  "baseline_id": 1,
  "score": 82,
  "grade": "B",
  "total_checks": 29,
  "passed_checks": 23,
  "failed_checks": 4,
  "unknown_checks": 1,
  "exempted_checks": 1,
  "audited_at": "2026-12-03T02:00:12Z",
  "details": [
    {
      "check_key": "disable_merge_by_self",
      "dimension": "mr_review_security",
      "label": "禁止自己合并自己的 MR",
      "severity": "critical",
      "status": "failed",
      "passed": false,
      "current_value": "禁止自审自合: false",
      "expected_value": "必须开启禁止自审自合 (true)",
      "remediation_type": "auto",
      "risk_level": "safe",
      "error_reason": ""
    },
    {
      "check_key": "merge_gate_registered",
      "dimension": "engineering",
      "label": "Merge Gate 已注册",
      "severity": "important",
      "status": "unknown",
      "passed": false,
      "current_value": "远端采集失败",
      "expected_value": "Merge Gate 已注册",
      "remediation_type": "auto",
      "risk_level": "safe",
      "error_reason": "GET merge_gate returned 403 Forbidden"
    }
  ]
}
```

#### 2) 一键合格预览：`POST /api/managed-repos/:id/compliance/remediate/plan`

```json
{
  "repo_id": 101,
  "repo_name": "auth-service",
  "baseline_id": 1,
  "can_apply": true,
  "items": [
    {
      "check_key": "disable_merge_by_self",
      "label": "禁止自己合并自己的 MR",
      "remediation_type": "auto",
      "risk_level": "safe",
      "default_selected": true,
      "preflight_passed": true,
      "preflight_warning": "",
      "before_value": "false",
      "target_value": "true"
    },
    {
      "check_key": "pipeline_succeed_required",
      "label": "流水线成功才允许合入",
      "remediation_type": "auto",
      "risk_level": "blocking",
      "default_selected": false,
      "preflight_passed": false,
      "preflight_warning": "该仓库尚未在本平台绑定 CI 流水线与 MR 触发方案，开启后将导致所有 MR 无法合入",
      "before_value": "false",
      "target_value": "true"
    }
  ]
}
```

#### 3) 一键合格下发：`POST /api/managed-repos/:id/compliance/remediate/apply`

请求体：
```json
{
  "check_keys": ["disable_merge_by_self", "can_force_merge_disabled", "default_branch_protected"],
  "acknowledge_blocking": false
}
```
响应体：返回本次修复记录 `remediation_log`（含 `id`、`status`、`item_results`）以及 Verify 阶段自动触发的最新 `report`。

---

## 2. CodeHub 与标准 GitLab v4 API 一致性及差异对比矩阵

> 基于当前 `code-pipeline/services/clients/codehub/`、`gitlab-proxy/proxy.go` 及 `docs/07-references/codehub/list_member.json` 整理。**“待现网实测确认”**项是阻塞「真实合规检查」与「一键合格写下发」编码的关键依赖。

| 能力域 | 标准 GitLab v4 API | 当前 `code-pipeline` / CodeHub 已知实现 | 一致性与主要差异 | 状态 |
| :--- | :--- | :--- | :--- | :--- |
| **项目详情读取** | `GET /projects/:id?statistics=true` | `GET /projects/{id}`（支持直接返回或 `{"status":"success","result":...}`） | GitLab 无 `security` / `is_kia` / `main_repository_language` / `branch_count`；`statistics.storage_size` GitLab 为 **Bytes**，CodeHub 疑似为 **MB** | ⚠️ 单位与枚举待现网实测确认 |
| **项目基础安全修改** | `PUT /projects/:id`（`visibility`、`request_access_enabled` 等） | `pipelineClient.UpdateRepoSettings` 调 `PUT /projects/{id}/settings`（`gitlab-proxy` 再转 `PUT /projects/{id}`） | 路径不一致（`/settings` vs 根路径）；GitLab 无 `security`（非开源）属性修改字段 | 🔴 **写接口待现网确认** |
| **MR 设置读取** | 仅基础开关在 `/projects/:id`（无独立 `/merge_requests/settings`，EE 另在 `/approvals`） | `GET /projects/{id}/merge_requests/settings`，返回 20+ 企业级门禁字段 | **核心差异点**：CodeHub 独有企业级扁平接口，当前 `gitlab-proxy` 用静态 `mock_mr_setting` 模拟 | ✅ 读已对接，字段完整性待核对 |
| **MR 设置修改** | `PUT /projects/:id` + `POST/PATCH /projects/:id/approvals` | **尚未实现** | 不确定是 `PUT` 还是 `PATCH`、**局部更新还是全量覆盖**、是否存在字段间互斥校验 | 🔴 **核心阻塞，待现网实测** |
| **保护分支读取** | `GET /projects/:id/protected_branches` | **合规引擎未调用**，仅建仓/审批时 `POST` 写入 | GitLab 字段为 `allow_force_push`、`push_access_levels[]`、`merge_access_levels[]`；CodeHub 使用 `code_review_required` 等 | 🔴 **读格式待现网采样** |
| **保护分支修改/幂等** | `PATCH /projects/:id/protected_branches/:name`（11.9+）；低版本需 `DELETE` + `POST` | `POST /projects/{id}/protected_branches`（模板写死，无更新能力） | 重复 `POST` 可能报 `409/422`；需确认 CodeHub 是否支持 `PUT/PATCH` 原地修改或仅能删后重建 | 🔴 **幂等策略待现网实测** |
| **Webhook 读写** | `GET/POST /projects/:id/hooks`（字段 `url`、`merge_requests_events`） | `GetWebhooksURL`（`/hooks?page=1`）解析 `[]struct{URL}`；`CreateWebhookBody` 用 `webhookUrl` + `events` | 请求体字段命名不同（`webhookUrl` vs `url`）；需确认现网 `GET` 是否包 `status/result` 及是否超过 1 页 | ⚠️ 返回结构待现网实测 |
| **Merge Gate 查与配** | GitLab 原生无此概念（需自研拦截或 Webhook/PushRule） | 本地提供 `/api/merge-gate/*`；`compliance_engine.go` 硬编码 `Passed=true` | **完全未知**：现网 CodeHub 配置外部 Merge Gate 回调的 API 路径、字段、开关方式尚未记录 | 🔴 **完全缺失，待现网抓包** |
| **成员与 Committer 列表** | `GET /projects/:id/members/all`（Header `X-Next-Page` 分页） | `GET /projects/{id}/members`；返回 `domain_group`、`committer_system_from`、`new_member_roles` | 字段差异大（参考 `list_member.json`）；当前客户端**未做分页循环**，大仓会漏检 | ⚠️ 分页参数待现网确认 |
| **响应包装与鉴权限流** | 裸 JSON 数组/对象，`PRIVATE-TOKEN`，Header 限流头 | 兼容裸 JSON 与 `{"status":"success","result":...}`，自定义 `codehub.headers` | 需摸底服务账号 Token 写权限范围及平台 QPS 限流阈值 | 🔴 **权限与限流边界待确认** |

---

## 3. 现网（CodeHub）信息采集核对清单（Actionable Checklist）

为确保下一步进入编码阶段后一次性对齐现网契约、避免返工，请按以下 **6 大采集项**从现网 CodeHub 抓包或通过脱敏 `curl` 获取真实请求/响应样本（建议脱敏后存入 `docs/07-references/codehub/`，与已有 `list_member.json` 并列）。

> **安全红线**：所有回传与入库样本**严禁包含真实 Token、Cookie、密码、内网真实密钥或敏感业务源码**；账号/邮箱/仓库名请做匿名化脱敏（如 `u00000001`、`projectA`）。

### 采集项 1：项目基础信息与安全属性（读 + 写）

- **为什么采**：决定 `storage_size` 是否需要除以 `1024*1024`、决定 `private_repo_required` / `non_open_source_required` / `request_access_disabled` 一键合格调用哪个路径与字段。
- **采集方法**：
  ```bash
  # 1. 查询一个非开源私有仓和一个开源/公开仓（如有）的详情
  curl -sS -H "<AUTH_HEADER>" "<CODEHUB_BASE_URL>/projects/<TEST_REPO_ID>" | jq .
  ```
  同时在 CodeHub 网页端打开测试仓的 **「设置 → 通用/安全设置」**，修改一次「仓库可见性 / 开源属性 / 允许申请权限」，用浏览器 **F12 → Network → Copy as cURL** 记录实际发出的请求。
- **需要回传的内容**：
  1. `GET /projects/{id}` 脱敏 JSON（建议保存为 `docs/07-references/codehub/project_detail.json`），并人工确认该测试仓实际占用容量（确认 `statistics.storage_size` 是 **MB** 还是 **Bytes**）；
  2. 修改项目安全设置的 **真实 HTTP Method、URL 路径、Request Body 与 Response Body**；
  3. `visibility` 与 `security` 的全部合法枚举值（例如 `private` / `internal` / `public`、`inner_source` / `open_source` 等）。

### 采集项 2：MR 评审与质量门禁设置（读 + 写）— *最核心*

- **为什么采**：29 条规则中有 **11 条**（含 `disable_merge_by_self`、`can_force_merge`、`approval_required_approvers`、`mr_codecheck`、`must_relate_issue` 等）全部落在该接口上。必须确认写接口是否会“覆盖未传字段”。
- **采集方法**：
  ```bash
  # 1. 查询当前 MR 设置
  curl -sS -H "<AUTH_HEADER>" "<CODEHUB_BASE_URL>/projects/<TEST_REPO_ID>/merge_requests/settings" | jq .
  ```
  在 CodeHub 网页端打开测试仓 **「设置 → 合并请求（MR）设置」**，只改动其中 1 个开关并点击保存，F12 抓取请求。
- **需要回传的内容**：
  1. `GET .../merge_requests/settings` 脱敏 JSON（建议保存为 `docs/07-references/codehub/mr_settings.json`）；
  2. 保存设置时的 **Method（`PUT` / `PATCH` / `POST`）、完整 URL、Request Body 和 Response Body**；
  3. **关键行为确认**：若仅传部分字段（如只传 `{"disable_merge_by_self": true}`），未传字段是保持原值还是会被重置为 `false/0`？如果开启 `approval_required_approvers` 或 `must_relate_issue`，是否必须同时传 `review_mode` 等伴随字段才不报错？

### 采集项 3：保护分支规则（读 + 写 + 修改/删除）

- **为什么采**：消除当前“仅查本地表、盲判 `force_push_disabled` 和 `mr_audit_required`”的假合规漏洞，并支撑保护分支一键补齐与幂等更新。
- **采集方法**：
  ```bash
  curl -sS -H "<AUTH_HEADER>" "<CODEHUB_BASE_URL>/projects/<TEST_REPO_ID>/protected_branches" | jq .
  ```
  在 CodeHub 网页端修改一次已有保护分支的「禁止 Force Push / 允许推送角色 / 强制 MR 审核」，F12 抓包。
- **需要回传的内容**：
  1. `GET .../protected_branches` 脱敏 JSON（建议保存为 `docs/07-references/codehub/protected_branches.json`），明确标注字段名（如 `allow_force_push`、`push_access_level`、`code_review_required` 等）；
  2. 修改已存在保护分支的接口形式（是否支持 `PUT`/`PATCH .../protected_branches/{name_or_id}` 原地修改，还是会触发冲突需先 `DELETE` 再 `POST`）。

### 采集项 4：Merge Gate 门禁与 Webhook（读 + 写）

- **为什么采**：当前 `merge_gate_registered` 完全是空壳硬编码通过；`webhook_registered` 尚未核验真实返回包装格式。
- **采集方法**：
  ```bash
  # 1. 查询 Webhook 列表
  curl -sS -H "<AUTH_HEADER>" "<CODEHUB_BASE_URL>/projects/<TEST_REPO_ID>/hooks?page=1&per_page=100" | jq .
  ```
  在 CodeHub 网页端查看并保存一次 **「Merge Gate / 合并门禁」**（配置回调指向 `code-pipeline` 的 `/api/merge-gate/...`）以及 **「Webhook」**，F12 抓包。
- **需要回传的内容**：
  1. `GET .../hooks` 脱敏返回样本（确认是裸数组还是 `status/result` 包装，确认 URL 字段名与分页方式）；
  2. Merge Gate 的 **查询接口 + 开启/注册接口 + 关闭/删除接口** 的 URL、HTTP Method、Request/Response 样本（`evaluation_merge_gate` 布尔开关与外部回调 URL 分别在哪个接口配置？）。

### 采集项 5：成员/Committer 接口分页与大仓表现

- **为什么采**：`docs/07-references/codehub/list_member.json` 已有单页样本，但大仓成员数 > 20 时，若不明确分页参数与总数头，会导致 `committer_group_required` 和 `approval_min_approvers` 预检漏掉第 2 页成员。
- **采集方法**：
  ```bash
  curl -i -sS -H "<AUTH_HEADER>" "<CODEHUB_BASE_URL>/projects/<LARGE_REPO_ID>/members?page=1&per_page=100"
  ```
- **需要回传的内容**：确认 `page` / `per_page` 参数是否生效、响应头是否包含 `X-Total` / `X-Total-Pages`（或 `result` 内分页结构）以及单页最大 `per_page` 上限。

### 采集项 6：现网服务账号 Token 权限边界与限流策略

- **为什么采**：决定「一键合格」是否会大面积 `403`、以及后台巡检 Worker 池并发度应设为多少。
- **需要回传的内容**：
  1. `code-pipeline` 现网 `config.yaml` 中 `codehub.headers` 使用的服务账号/Token 在 CodeHub 属于**全局管理员**还是**普通项目成员/机器人**？是否具备修改所有被管仓设置与 MR 设置的权限？若仅部分仓有权，无权限时真实 HTTP 状态码与 JSON 错误体是什么？
  2. CodeHub 平台是否有明确 API 限流（例如多少 QPS 或 RPM），触发限流时返回 `429` 还是自定义业务错误码？

---

## 4. 待同步确认的 4 项业务决策

在回传上述现网信息时，建议一并拍板以下产品策略（便于锁定 Phase 1 / Phase 2 实现细节）：

| 编号 | 决策项 | 推荐默认方案 |
| :--- | :--- | :--- |
| **D-1** | **首批“一键合格”默认勾选边界** | 仅默认勾选**低风险安全项（`safe`）**；CI/CodeCheck/工作项/审核人数等**阻断门禁（`blocking`）**必须先过 Pre-flight 预检并由用户显式勾选确认 |
| **D-2** | **基线粒度演进顺序** | Phase 1~2 先用**全局统一基线**快速跑通检查与一键合格闭环；Phase 3 再开启多套基线模板（按 Group 绑定）+ 带审批有效期的单仓豁免 |
| **D-3** | **业务自助操作权限** | 放开**代码仓第一责任人（Owner）**执行单仓复检与单仓「一键合格」/回滚（操作全量进 P1/P2 审计），批量治理与基线配置保留给管理员 |
| **D-4** | **合规历史快照保留周期** | 每日巡检保留按日快照（如保留最近 90 天），单仓同一天内多次手工复检仅覆盖当天最新记录 |
