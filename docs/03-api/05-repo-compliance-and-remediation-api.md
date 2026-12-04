# 代码仓合规检查与一键合格 HTTP API 契约及现网实测归档 (`05-repo-compliance-and-remediation-api`)

- **状态**：已定稿 (Accepted — Phase 0 全部技术契约与 D-1~D-5 已锁定)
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
| `POST` | `/api/managed-repos/compliance/audit` | `pipeline_admin` / `super_admin` | P2 | Phase 1 | 提交全量异步合规巡检任务（默认异步返回 `202` + `job_id`） |
| `GET` | `/api/managed-repos/compliance/audit-jobs/active` | `pipeline_admin` / `super_admin` | 只读 | Phase 1 | 查询当前运行中/排队中的全量异步巡检任务（无活跃任务返回 `{"job": null}`） |
| `GET` | `/api/managed-repos/compliance/audit-jobs/:job_id` | `pipeline_admin` / `super_admin` | 只读 | Phase 1 | 查询异步巡检任务状态与实时进度 |
| `POST` | `/api/managed-repos/compliance/audit-jobs/:job_id/cancel` | `pipeline_admin` / `super_admin` | P2 | Phase 1 | 手动取消排队中或执行中的全量异步巡检任务（幂等，已结束任务返回 `409`） |
| `POST` | `/api/managed-repos/:id/compliance/audit` | 仓库 Owner / `pipeline_admin` / `super_admin` | P2 | Phase 1 | 触发单仓实时合规巡检（权限由 `RequireAdmin` 扩展放行 Owner） |
| `GET` | `/api/managed-repos/:id/compliance/report` | 登录全员 | 只读 | Phase 1 | 获取单仓最新合规报告（含四态 `status`、`error_reason`、`remediation_type`） |
| `GET` | `/api/managed-repos/compliance/reports` | 登录全员 | 只读 | Phase 1 | 全域合规台账列表（支持 `?grade=&failed_key=&department_id=&subsystem_id=&page=&page_size=`） |
| `GET` | `/api/managed-repos/:id/compliance/history` | 登录全员 | 只读 | Phase 1 | 获取单仓近 90 天按日合规评分趋势快照 |
| `POST` | `/api/managed-repos/:id/compliance/remediate/plan` | 仓库 Owner / `pipeline_admin` / `super_admin` | 只读 | Phase 2 | 生成「一键合格」Dry-Run Diff 计划、Pre-flight 预检与 `plan_hash` |
| `POST` | `/api/managed-repos/:id/compliance/remediate/apply` | 仓库 Owner / `pipeline_admin` / `super_admin` | P1 | Phase 2 | 执行勾选的合规配置下发，落盘脱敏快照并自动复检 |
| `POST` | `/api/managed-repos/:id/compliance/remediate/:log_id/rollback` | 仓库 Owner / `pipeline_admin` / `super_admin` | P1 | Phase 2 | 基于 `before_snapshot` 按本次变更字段精准回滚 |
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
      "error_reason": "GET mr_verify_services timeout"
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
  "plan_hash": "sha256:9f86d081...",
  "can_apply": true,
  "service_account_hint": "<SERVICE_ACCOUNT>",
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
  "plan_hash": "sha256:9f86d081...",
  "check_keys": ["disable_merge_by_self", "can_force_merge_disabled", "default_branch_protected"],
  "acknowledge_blocking": false
}
```
响应体：返回本次修复记录 `remediation_log`（含 `id`、`status`、`item_results`）以及 Verify 阶段自动触发的最新 `report`。若遇到无写权限 `403 CH.00401008`，对应项失败详情给出明确加权指引与 `service_account_hint`。

### 1.3 `config.yaml` 新增配置项一览

| 配置键 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `codehub.storage_size_unit` | `"mb"` | `statistics.storage_size` 单位（现网为 `"mb"`，离线直连原生 GitLab 可设 `"bytes"`） |
| `codehub.protect_push_levels` | `""` | 默认保护分支允许直推的角色等级串（`""` 表示禁止任何人直推） |
| `codehub.protect_merge_levels` | `"35,40,50"` | 默认保护分支允许合入的角色等级串（`30=Developer, 35=Committer, 40=Maintainer, 50=Owner`） |
| `codehub.service_account_name` | `""` | 仅用于 `403 CH.00401008` 无权写仓时前端提示加权的账号名（不含密钥） |
| `pipeline_system.merge_gate_callback_url` | `""` | 本平台对外暴露的 Merge Gate 回调根前缀（如 `http://<host>:8082/api/merge-gate`，CodeHub 启用时会自动回调 `{verify_url}/verify` 探活） |
| `compliance.audit_concurrency` | `10` | 全量巡检 Worker 池并发信号量上限（对齐 `mr_fetcher`） |
| `compliance.snapshot_retention_days` | `90` | 合规报告按日历史快照保留天数（遵循 D-4） |

---

## 2. CodeHub 与标准 GitLab v4 API 一致性及差异对比矩阵

> 全部 10 项能力已于 2026-12-03 在现网 `api/v4` 网关（`https://repo-api.example.com/api/v4`）实测确认；网页 BFF 通道（`/codehub/v1/*`）需 SSO 鉴权，后台服务账号一律不走 BFF。

| 能力域 | 标准 GitLab v4 API | CodeHub 现网 `api/v4` 实测契约 | 一致性与主要差异 | 状态 |
| :--- | :--- | :--- | :--- | :--- |
| **项目详情读取** | `GET /projects/:id?statistics=true` | `GET /projects/{id}?statistics=true`（裸 JSON） | `statistics.storage_size` 现网实测单位为 **MB**（非 Bytes）；`main_repository_language` 为数组 `["Go", "#00ADD8"]`；含 `security` 字段 | ✅ 已实测确认 |
| **项目基础安全修改** | `PUT /projects/:id` | `PUT /projects/{id}`（200） | **必须 `visibility` + `security` 成对传递**（单传 `visibility` 报 400，单传 `security` 被忽略）；合法枚举：`visibility` ∈ `{private, internal}`（`public` 非法），`security` ∈ `{confidential, open_source}`（`inner_source` 非法）；`request_access_enabled` 可单独改 | ✅ 已实测确认 |
| **MR 设置读取** | 仅基础开关在 `/projects/:id` | **`GET /projects/{id}/merge_requests/setting`（单数）** | 复数 `settings` 必报 `400`；返回 `merge_request_setting`（72 个字段）及 4 个外层项目级字段 | ✅ 已实测确认 |
| **MR 设置修改** | `PUT /projects/:id` + `/approvals` | **`PUT /projects/{id}/merge_requests/setting`**（`PATCH` 报 404） | **局部更新语义，无全量覆盖风险**；实测确认 72 个内层字段及外层 `only_allow_merge_if_pipeline_succeeds` / `only_allow_merge_if_all_discussions_are_resolved` 均可在该端点单独局部更新 | ✅ 已实测确认 |
| **保护分支读取** | `GET /projects/:id/protected_branches`（裸数组） | `GET /projects/{id}/protected_branches`（单条：`GET .../protected_branches/{name}`） | 返回 `{"total": N, "protected_branches": [...]}` 包装；**无独立 `allow_force_push` 字段**，基于布尔组（`no_one_can_push` + `push_users[]`）与 `*_can_merge` 判定 | ✅ 已实测确认 |
| **保护分支创建与更新** | `POST` + `PATCH /protected_branches/:name` | 新建：`POST /protected_branches`（`{"name":...}` 201）→ `PUT /repository/branches/protect`（200）；修改：直接 `PUT /repository/branches/protect` | 重复 `POST` 报 `409 CH.00404001`；`PUT /repository/branches/protect` 角色字段须放在 `access_level_string` 对象内（顶层同名字段会被服务端误解），支持局部更新且无需先删后建；等级为 `30/35(Committer)/40/50`（默认保护 `push=""`、`merge="35,40,50"`） | ✅ 已实测确认 |
| **Webhook 读写** | `GET/POST /projects/:id/hooks` | `GET /projects/{id}/hooks`（裸数组 + `x-total`/`x-page`/`x-next-page`）；`POST .../hooks`（201）；`DELETE .../hooks/{id}`（204） | URL 字段名为 `url`（无 `status/result` 包装）；`GET` 返回明文 `token`，解析时需立即丢弃防泄漏 | ✅ 已实测确认 |
| **Merge Gate 查与配** | GitLab 原生无此能力 | 读：`GET /projects/{id}/mr_verify_services` + `evaluation_merge_gate`；写：`POST` 或 **`PUT /mr_verify_services/{id}`** + `PUT .../setting` | 两者为「服务注册 + 总开关」组合；**`PUT` 必须全量传参（缺 `applied_branches` 报 `400 CH.00401999`）**；`active:true` 时实时回调 `{verify_url}/verify` 探活（失败返 `422 CH.00405174` / URL 非法返 `422 CH.00408040`） | ✅ 已实测确认 |
| **成员与 Committer 列表** | `GET /projects/:id/members/all` | **`GET /projects/{id}/members/all?page={p}&per_page=100`** | 原 `/members` 只返直加成员（大仓返 0 条）；必须用 `/members/all`，`per_page` 上限 `100`（超限静默截断），按 `x-next-page` 翻页 | ✅ 已实测确认 |
| **鉴权与业务错误码** | `PRIVATE-TOKEN` + 429 | 读接口全部 `200` 开放；无写权限仓统一 `403 CH.00401008`；`429`/5xx 退避重试 | 合规巡检（纯读）不受成员关系限制；一键合格遇到 `CH.00401008` 精准识别为缺写权限 | ✅ 已实测确认 |

---

## 3. 现网（CodeHub）实测结论归档与编码前复核细项

### 3.1 6 大采集项实测归档（脱敏版）

1. **项目基础与安全属性**：`GET /projects/{id}?statistics=true` 裸 JSON，`storage_size` 单位为 **MB**，`main_repository_language` 为 `["Go", "#00ADD8"]` 数组。`PUT /projects/{id}` 修改安全属性须成对传 `visibility`（`private`/`internal`）与 `security`（`confidential`/`open_source`），`request_access_enabled` 可单独修改。
2. **MR 评审与质量门禁**：真实路径为单数 `/projects/{id}/merge_requests/setting`，`PUT` 为局部更新语义（`PATCH` 404），29 条规则涉及的 MR/质量/追溯字段全部存在且支持独立开启。
3. **保护分支规则**：`GET /protected_branches` 返回 `{total, protected_branches[]}`；新建规则为两步（`POST /protected_branches` 建规则 + `PUT /repository/branches/protect` 写角色），已有规则直接 `PUT /repository/branches/protect` 原地更新，无需 `DELETE+POST`；角色等级 `30=Developer, 35=Committer, 40=Maintainer, 50=Owner`。
4. **Merge Gate 与 Webhook**：`GET /hooks` 为裸数组并带 `x-next-page` 分页头（返回含明文 `token` 需丢弃）；Merge Gate 由 `GET/POST/DELETE /api/v4/projects/{id}/mr_verify_services`（`verify_url` 须内网可达，否则 `422 CH.00408040`）与 `merge_requests/setting.evaluation_merge_gate` 两部分构成。
5. **成员/Committer 分页**：必须使用 `GET /projects/{id}/members/all` + 分页循环（`per_page <= 100`，依据 `x-next-page` 终止），修复原 `/members` 漏掉组继承成员的问题。
6. **权限与限流边界**：当前 `config.yaml` Token 为个人账号（建议后续运维替换为专用服务机器人账号）；无成员关系的仓读全 `200`、写统一返回 `403`（`code: "CH.00401008"`）；无公开 QPS 文档，并发采用信号量 `10`、`retry_count: 2`、`timeout: 10s` 与 `429`/5xx 指数退避，分页接口严格串行翻页。

### 3.2 技术未决项清零声明与部署期运维前置清单

**技术契约已 100% 锁定，零编码阻塞项**（此前复审提出的所有技术细项已全部实测确认；历史 JSON 样本文件未落盘不影响研发，单元与契约测试直接按照已确认 Schema 构造 Mock Fixtures 即可）：

1. **保护分支已确认无独立 `allow_force_push` 字段**：严格按 `no_one_can_push == true && len(push_users) == 0` 判定，修复目标锁定 `push_access_levels=""`、`merge_access_levels="35,40,50"`。
2. **MR 外层项目级字段已确认收敛至 `PUT /merge_requests/setting`**：与内层 72 个字段统一走单数局部更新端点。
3. **Merge Gate 原地更新与探活机制已闭环**：已存在记录时走 `PUT /mr_verify_services/{id}` 全量传参（必含 `applied_branches`），且 `active:true` 触发 CodeHub 回调 `{verify_url}/verify`（对接本服务 `GET /api/merge-gate/verify`）。

上线阶段仅需运维配合以下 **2 项部署配置**（与代码实现解耦）：
- **O-1 正式回调地址**：确定生产环境 `pipeline_system.merge_gate_callback_url`，保证 CodeHub 服务端内网可达 `{verify_url}/verify`，且发布顺序为「先上线 `code-pipeline`（含 `/verify` 端点）→ 再对仓库启用 Merge Gate」。
- **O-2 专用服务机器人 Token**：申请专用服务机器人账号 Token 替换现网 `config.yaml` 中个人账号 Token（仅修改配置，无需改代码），避免人员变动失效及跨组写 `403 CH.00401008`。

---

## 4. 业务决策（D-1 ~ D-5）拍板归档

| 编号 | 决策项 | 约定方案 | 拍板结果 |
| :--- | :--- | :--- | :--- |
| **D-1** | **首批“一键合格”默认勾选边界** | 仅默认勾选**低风险安全项（`safe`）**；CI/CodeCheck/工作项/审核人数等**阻断门禁（`blocking`）**必须先过 Pre-flight 预检并由用户显式勾选确认 | ✅ 已确认同意（2026-12-03） |
| **D-2** | **基线粒度演进顺序** | Phase 1~2 先用**全局统一基线**快速跑通检查与一键合格闭环；Phase 3 再开启多套基线模板（按 Group 绑定）+ 带审批有效期的单仓豁免 | ✅ 已确认同意（2026-12-03） |
| **D-3** | **业务自助操作权限** | 放开**代码仓第一责任人（Owner）**执行单仓复检与单仓「一键合格」/回滚（操作全量进 P1/P2 审计），批量治理与基线配置保留给管理员 | ✅ 已确认同意（2026-12-03） |
| **D-4** | **合规历史快照保留周期** | 每日巡检保留按日快照（保留最近 **90 天**），单仓同一天内多次手工复检仅覆盖当天最新记录 | ✅ 已确认同意（2026-12-03） |
| **D-5** | **默认保护分支目标权限** | 默认保护规则设定 `push_access_levels=""`（严禁直推/强推）、`merge_access_levels="35,40,50"`（Committer+Maintainer+Owner），支持在 `config.yaml` 中覆写 | ✅ 依现网实测锁定（2026-12-03） |
