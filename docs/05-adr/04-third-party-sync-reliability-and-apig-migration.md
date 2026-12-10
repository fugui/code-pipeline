# ADR-04：执行方案三方同步可靠性治理与 BFF 接口全量切换 APIG

- **状态**：提议 (Proposed)，待现网 APIG 接口清单确认
- **日期**：2026-12-07
- **关联文档**：[02-backend-di-and-clients.md](../02-design/02-backend-di-and-clients.md) · [05-pipeline-group-design.md](../02-design/05-pipeline-group-design.md) · [03-template-placeholders.md](../03-api/03-template-placeholders.md) · [06-codehub-apig-migration.md](../03-api/06-codehub-apig-migration.md) · [07-pipeline-apig-migration.md](../03-api/07-pipeline-apig-migration.md)

---

## 1. 背景

现网三方流水线 / APIG 接口稳定性较差，尤其是 `APIGCreateMRBinding` 等请求超时频繁，导致执行方案关联的 MR 触发绑定（`MRBinding`）经常出现两类故障：
- **漏建（不触发）**：本地执行方案已显示启用 MR 触发，但远端并未建成绑定，提 MR 时不触发流水线。
- **漏删 / 重复触发**：本地已关闭 MR 触发或重新编辑分支，但远端仍残留旧绑定或存在多条绑定，导致 MR 仍被反复触发。

逐项核查现有实现后，确认以下根因：

1. **关闭 MR 触发时删除失败后永久漏删**：`services/execution_scheme_service.go` 中的 `UpdateScheme` 先将 `mr_trigger=false` 落库，随后才调用 `SyncDeleteMRBindingRemote` 删除远端绑定；删除失败时仅记录 Warning 日志。下次再编辑该方案时，旧值已为 `false`，`mrTriggerToggledOff` 永不成立，且没有后台补偿逻辑继续清理，造成远端长期残留绑定。
2. **远端列表查询失败被静默吞掉并触发重复创建**：`services/clients/pipeline/mr_binding.go` 中的 `SyncUpdateMRBindingRemote` 与 `services/clients/pipeline/apig.go` 中的 `SyncUpdateMRBindingRemoteAPIG` 均吞掉了 `FetchRemoteMRBindings` 的错误，将其等同于 `existsOnRemote=false` 后直接发起 POST 新建，导致同一方案在远端产生多条重复绑定；后续删除仅按本地记录的单个 `mr_binding_id` 删除，其余绑定会持续反复触发。
3. **修改方案时创建/更新失败仅打日志**：`UpdateScheme` 中 `SyncUpdateMRBindingRemote` 失败时仅打印 Warning 日志，数据库保留 `mr_trigger=true` 且 `mr_binding_id=""`，接口仍向前端返回成功，只有等用户再次手动编辑才可能补建。
4. **新建方案时绑定失败回滚不彻底且易留孤儿**：`services/clients/pipeline/scheme.go` 中的 `SyncCreateExecutionSchemeRemote` 在步骤 3（创建 MR 绑定）失败时会回滚整条方案；但若 `APIGCreateMRBinding` 因超时失败，远端可能实际已创建成功而本地未拿到 `MRBindingID`，回滚不会按 `schemeId` 清理该孤儿绑定，且回滚本身依赖同源不稳定接口，容易回滚失败。
5. **删除接口非幂等且未按 `schemeId` 清理**：`SyncDeleteMRBindingAPIG` 未将远端返回的 `404` 或「记录不存在」视作删除成功（第一次超时实际已删掉时，重试会报错）；同时删除仅按本地单一 `mr_binding_id` 发起，无法清理同一 `schemeId` 下的全部重复绑定。
6. **串行同步绑定请求生命周期与超时配置受限**：修改执行方案时串行执行仓库授权检查、绑定列表查询、绑定创建/修改、执行计划同步等远程调用，且直接绑定 `c.Request.Context()`——前端或网关超时断连会直接取消进行中的远端操作；同时单次请求复用通用 `pipeline_system.http_timeout`（现网配置为 `30s`，代码默认 `60s`），缺乏 APIG 独立超时控制。
7. **关键鉴权约束（纯后台对账的前置阻塞）**：即便当前开启了 `enable_apig_auth=true`，`FetchRemoteMRBindings`（`get_mr_bindings_url`）与 `CheckRepoAuthorized`（`repo_auth_check_url`）等接口仍然透传用户浏览器的 `Cookie` / `cftk`（见 `handlers/helpers.go` 的 `prepareRequestHeaders`）。后台定时任务没有用户会话上下文，因此在全量切换至 APIG 统一账号 Token 之前，无法直接运行无用户态的纯后台对账。

---

## 2. 决策

### D1：将 BFF 透传 Cookie 的三方接口尽可能全量切换至 APIG 统一账号 Token 接口

盘点当前 `services/clients/pipeline/` 中全部三方接口调用，梳理如下（目标 APIG 接口待现网核实后回填）：

| 能力 | 现有配置项 | 当前鉴权方式（`enable_apig_auth=true` 时） | 目标 APIG 接口（待确认） |
| :--- | :--- | :--- | :--- |
| 流水线基础信息查询 | `get_pipeline_url` | Cookie/cftk 透传 | 待现网确认（GET，APIG Token） |
| 执行方案列表查询 | `get_execution_scheme_url` | Cookie/cftk 透传 | 待现网确认 |
| 执行方案创建 / 修改 | `create_execution_scheme_url` | Cookie/cftk 透传 | 待现网确认 |
| 执行方案删除 | `get_execution_scheme_url` 派生 `/delete` | Cookie/cftk 透传 | 待现网确认 |
| 手动触发运行方案 | `run_execution_scheme_url` | Cookie/cftk 透传 | 待现网确认 |
| MR 绑定列表查询 | `get_mr_bindings_url` | **Cookie/cftk 透传（纯后台对账关键阻塞）** | 待现网确认（如 `GET mr_binding_url?pipelineId=`） |
| MR 绑定创建 / 修改 / 删除 | `apig.mr_binding_url`（老轨 `create_mr_binding_url` / `get_mr_bindings_url`） | APIG Token（`POST`/`PUT`/`DELETE`） | 已走 APIG Token，需核实是否有同源 `GET` 列表接口 |
| 仓库授权检查 | `repo_auth_check_url` | **Cookie/cftk 透传（创建/修改 MR 绑定前置依赖）** | 待现网确认（或确认 APIG 创建接口是否无需 `credentialId`） |
| 仓库分支列表查询 | `get_branches_url` | Cookie/cftk 透传 | 待现网确认 |
| 代码检查任务查询 | `query_checker_task_url` | Cookie/cftk 透传 | 待现网确认 |
| 代码检查任务创建 | `create_checker_task_url` | Cookie/cftk 透传 | 待现网确认 |
| 代码检查任务规则集更新 | `apig.checker_task_url` | APIG Token（`PUT`） | 已走 APIG Token |
| 代码检查任务删除 | `delete_checker_task_url` | Cookie/cftk 透传 | 待现网确认 |
| 每日构建执行计划查询 / 创建 / 删除 | `get_execution_plan_url`、`create_execution_plan_url` | Cookie/cftk 透传 | `GET` 已确认走 APIG（`GET /cd-cloud-pipeline-exeplan/v2/exeplan`）；`POST / DELETE` 经 2026-12-10 现网确认 APIG 无此路由且无法开通，保留 Web BFF 并在现有方案上优化 |

由负责人核实上述接口在现网 APIG 网关的可用性、请求路径、方法、鉴权头及响应结构后，更新本表并进入下一阶段设计。

### D2：新增独立配置 `pipeline_system.apig.timeout`（默认 `60s`）

- 新增配置项 `pipeline_system.apig.timeout`（YAML 字段 `apig.timeout`），默认值为 `60s`，现网由当前 `30s` 调整为 `60s`。
- 该超时仅作用于 APIG 通道调用（Token 获取、MR 绑定创建/修改/删除、代码检查任务规则集修改等），其他非 APIG 三方接口继续沿用 `pipeline_system.http_timeout`。
- 当同步逻辑改为异步对账后，即使单次 APIG 超时放宽至 `60s`，也不会阻塞用户 HTTP 请求返回。

### D3：MR 绑定（及执行计划）演进为「本地期望状态 + 幂等对账」模型

1. **模型状态扩展**：在存量表 `execution_schemes` 中新增同步状态字段：`mr_sync_status`（`synced` / `pending` / `failed`）、`mr_sync_error`、`mr_sync_attempts`、`mr_next_retry_at`。（本改动属于在 [ADR-01](./01-legacy-table-preservation-and-prefix-policy.md) 锁定的存量业务表上增量加列，不涉及表名变更或破坏既有字段。）
2. **以远端列表按 `schemeId` 匹配为唯一事实源**：
   - 每次对账先查询流水线维度的远端 MR 绑定列表；**列表查询失败即中止本轮对账，严禁退化为直接 POST 新建**。
   - 当本地期望开启（`mr_trigger=true`）：远端匹配 `schemeId` 为 0 条时创建；为 1 条且分支等配置不一致时修改；大于 1 条时保留 1 条并删除其余多余绑定。
   - 当本地期望关闭（`mr_trigger=false`）：删除该 `schemeId` 下的全部远端绑定；远端返回 `404` 或「不存在」视作删除成功（幂等）。
   - `POST` 创建请求超时不盲目立即重试，交给下一轮对账先查列表——若远端已落成则直接回填 `mr_binding_id`，避免重复创建。
3. **取消新建方案时的全量级联回滚**：新建执行方案时若步骤 3（MR 绑定）失败，不再回滚整个执行方案，而是保留已建成的本地与远端方案主体，将 `mr_sync_status` 标记为 `pending` 交由对账流程补齐。
4. **每日构建执行计划复用同类模式（读走 APIG、写留会话内幂等优化）**：`ExecutionPlan` 存在相同的局部失败与漏删/漏建风险；鉴于 2026-12-10 已确认 `POST/DELETE` 无法脱离用户 Cookie 迁至 APIG，仅其**读对账**（差异识别、创建前查重、创建后回查）走 APIG 通道，写侧采用阶段 1B 模式（用户会话内幂等重试、SSO 过期透出 401 重登提示、本地脏状态修复及前端告警与一键重推），不纳入无会话纯后台自动写对账。

### D4：分阶段实施路径

- **阶段 0（不依赖 APIG 接口盘点，可优先实施止血）**：
  - 止血修复：`FetchRemoteMRBindings` 失败直接报错中止，不再走新建分支；删除接口对 `404`/不存在保持幂等，并支持按 `schemeId` 清理全部匹配绑定；关闭 MR 触发且删除失败时持久化待删除标记（或阻断落库返回错误，防止悄然漏删）；新建方案绑定失败时按 `schemeId` 清理可能残留的孤儿绑定。
  - 请求上下文隔离：远端同步调用使用 `context.WithoutCancel` 配合单次超时控制，避免前端断连中断同步。
  - 新增并生效 `pipeline_system.apig.timeout`（默认 `60s`）。
  - 修改方案接口若远端 MR 同步失败，向前端返回明确告警而非静默成功。
- **阶段 1A（若现网确认 APIG 可覆盖 MR 绑定列表与仓库授权检查）**：
  - 实现纯后台定时对账 Worker（生命周期对齐 [compliance_scheduler.go](../../services/compliance_scheduler.go) 与 [group_sync_queue.go](../../services/group_sync_queue.go)，接入服务启动与优雅停机）。
  - 写库后立即触发一次异步对账；失败按指数退避重试（`30s` -> `2m` -> `10m`，上限 `1h`），并配合周期扫表（处理 `pending`/`failed` 与历史存量对账）。
  - 多实例部署时通过数据库行锁或条件抢占更新（`UPDATE ... WHERE ...`）防止并发重复对账。
- **阶段 1B（若部分前置接口短期内仍无法脱离用户 Cookie）**：
  - 采用混合内存异步对账兜底：请求落库并标记 `pending` 后立即返回，在内存中携带本次请求头异步执行对账（**严禁将用户 Cookie/cftk 持久化到数据库**）；前端展示同步状态与失败原因，并提供「重试同步」按钮以最新用户会话触发。
- **前端可观测性**：在执行方案列表展示 MR 触发的同步状态（同步中 / 已同步 / 同步失败及失败原因），消除静默不一致。

---

## 3. 备选方案与权衡

| 方案 | 优点 | 缺点与风险 | 结论 |
| :--- | :--- | :--- | :--- |
| **A. 维持请求内同步调用，仅增加超时与盲目重试** | 改动最小，无需扩展状态字段 | `POST` 创建接口非幂等，网络超时后盲目重试会放大重复绑定；同步耗时叠加仍会拖垮用户请求 | 放弃 |
| **B. 纯后台定时对账（阶段 1A）** | 彻底解耦用户请求与三方稳定性，支持自动恢复、防重与历史巡检 | 依赖 MR 绑定列表查询与仓库授权检查接口全部脱离 Cookie，改走 APIG Token | **优先目标**（待现网接口清单确认后推进） |
| **C. 混合内存异步 + 手动重试（阶段 1B）** | 无需等待全量接口迁完 APIG，不落库敏感 Cookie，立即改善用户体验 | 若进程重启或用户在 Cookie 有效期内未打开页面重试，后台无法自动巡检兜底 | **兜底过渡方案**（若现网确认部分接口无法切 APIG 时采用） |

---

## 4. 待确认事项

实施阶段 1 前，需完成以下现网核查：
1. 确认表 D1 中所有 Cookie 透传接口是否存在对应 APIG 接口，并明确各接口的 **URL、HTTP Method、所需 APIG 网关 Header、请求体与响应体格式**。
2. 重点核实 `FetchRemoteMRBindings`（如 `GET mr_binding_url?pipelineId=`）与 `CheckRepoAuthorized` 是否支持使用 APIG Token 调用，以及 APIG 创建 MR 绑定是否必须传入 `credentialId`。
3. 确认现网配置中是否同意先执行阶段 0 止血及将 `apig.timeout` 调整为 `60s`。

---

## 5. 约束与后续影响

- **测试红线**：涉及 `execution_schemes` 状态字段读写与抢占逻辑的 Go 单测，必须使用 `code-common/backend/testdb.SetupIsolatedDB(t)` 在隔离库中验证。
- **审计合规**：执行方案状态及用户触发的同步修复操作，需按规范接入 `code-common/backend/audit` 记录字段级 Diff 审计。
- **配置与文档同步**：新增 `pipeline_system.apig.timeout` 时须同步更新 `config.yaml.example` 注释；本 ADR 由「提议」转为「已采纳」后，按 SDD 流程补齐 `02-design/` 技术设计与 `04-tasks/` TDD 实施任务卡。
