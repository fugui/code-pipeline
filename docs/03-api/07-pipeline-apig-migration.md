# Pipeline / CodeCheck API 全量切换：网页 BFF → APIG 网关（规划）

- **日期**：2026-12-10（含 2026-12-07 现网首轮探测 + 2026-12-10 代码基线复核与现网二次复测精修）
- **状态**：规划稿（Batch 0 已零阻塞就绪；待最后两项真实 ID 复测闭环后推进 Batch 1/2；本文不含代码改动）
- **背景**：[06-codehub-apig-migration.md](./06-codehub-apig-migration.md) 已将 CodeHub 全量收敛到 APIG（`repo-api.example.com/api/v4`）。但 Pipeline（执行方案 / 执行计划 / 流水线元数据）与 CodeCheck（检查任务 CRUD）两域仍有大量调用走 CodeArts Web 域（浏览器 BFF），依赖透传的网页 SSO 会话（`Cookie` / `cftk`）。该通道对服务账号、后台定时任务（尤其是 [ADR-04](../05-adr/04-third-party-sync-reliability-and-apig-migration.md) 规划的 MR 绑定 / 执行方案后台对账 Worker）天然不可用，且存在 SSO 过期 → `302 → uniportal HTML → JSON 解析失败` 的既知故障模式（doc 06 已在 CodeHub 上踩坑一次）。本文结合 2026-12-07 现网首轮探测、2026-12-10 现网二次复测与代码基线精修，盘点全部外呼通道，给出配置收敛、分批迁移方案与现网待查勘清单。
- **关联文档**：[06-codehub-apig-migration.md](./06-codehub-apig-migration.md)、[03-template-placeholders.md](./03-template-placeholders.md)、[05-repo-compliance-and-remediation-api.md](./05-repo-compliance-and-remediation-api.md)、[ADR-04](../05-adr/04-third-party-sync-reliability-and-apig-migration.md)

---

## 一、通道盘点结论

> **统计口径说明**：下表及 §二 明确区分「配置项数」与「HTTP 能力 / 操作数」：
> - **配置项数**：`pipeline_system.*` 下 Web 域 URL 配置共 **14 项**（Pipeline 域 11 项含老分支 `create_mr_binding_url` + CodeCheck 域 3 项，另有 1 项 `link_checker_task_url` 为纯前端跳转链接）；
> - **HTTP 能力 / 操作数**：因部分配置项同时承载 GET/PUT/DELETE 多方法或派生路径，实际涉及 **13 项**三方能力（不含已迁移的 MR 绑定 CUD 与规则集 PUT）：其中 **11 项待迁至 APIG**，**2 项（每日构建计划创建/删除）明确保留 Web BFF 通道并在现方案上优化**。

| # | 主机 / 通道 | 性质 | 鉴权 | 结论 |
| :--- | :--- | :--- | :--- | :--- |
| 1 | `repo-api.example.com/api/v4` | CodeHub APIG 正式网关 | `X-Apig-AppCode` + `private-token`（服务账号可用） | ✅ 已全量迁移（doc 06） |
| 2 | `devuc.example.com/ssoproxysvr/v2/w3tokens` | APIG 统一账号 token 端点 | 账号密码（`TokenManager`，缓存 1h） | ✅ 通道已建 |
| 3 | `api-codeartsx.example.com/cd-cloud-pipeline-trigger/v2/config/mr` | 流水线触发 APIG | `x-auth-token` + `service_headers` appcode | ⚠️ 仅 MR 绑定 CUD 已迁 |
| 4 | `api-codeartsx.example.com/codecheck-portalservice-fusion/rest/v2/pipelineTask` | CodeCheck APIG | `x-auth-token` + `checker_task_headers` appcode | ⚠️ 仅规则集 PUT 已迁（`UpdateCheckerTaskAPIG`） |
| 5 | `codeartsx-web.example.com/*`（14 项配置） | CodeArts Web 域（浏览器 BFF） | 透传浏览器 `Cookie` / `cftk`（`handlers/helpers.go prepareRequestHeaders`） | ⚠️ **仅每日构建计划创建 / 删除保留 Web BFF（按 §4.3 优化），其余 11 项全量迁出（含老分支 `create_mr_binding_url` 清理）** |
| 6 | `star.example.com` | Star smartSheet 外部系统 | 浏览器 `Cookie` / `cftk` 透传（`handlers/committer_sync.go` → `services/star_client.go`） | ⚠️ **不迁移**（Phase 4 不可误删其透传依赖，见 §九） |
| 7 | `127.0.0.1:8000`（`bench_sync`） | 内网协同服务 | 内部服务体系 | 不涉及（见 §九） |

---

## 二、待迁移接口全量清单

### 2.1 流水线域（Web 域 `/pipeline/...`，11 个 URL 配置项含老分支 `create_mr_binding_url` / 10 项待处理能力）

| 配置项 | 调用代码 | HTTP Method | 业务场景 | 目标通道 / 路径 | 前置条件与说明 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `get_pipeline_url` | `pipeline/repo_hook.go FetchRemotePipelineInfo` | `GET` | 流水线同步录入元数据 | `GET /cd-cloud-pipeline-cache/v2/pipelinecache/pipelineDetail` | 路由已通（无需 `x-auth-token`，见 §5.1） |
| `get_execution_scheme_url` | `pipeline/scheme.go FetchRemoteExecutionSchemes` | `GET` | 执行方案同步 / 差分 | `GET /cd-cloud-pipeline-exeplan/v2/exescheme` | 路由已通 |
| `create_execution_scheme_url` | `scheme.go createExecutionSchemeStep` | `POST` | 执行方案创建 | `POST /cd-cloud-pipeline-exeplan/v2/exescheme` | 路由已通，待补权限 / 确认请求头（§5.4 & §6.3） |
| `create_execution_scheme_url`（派生 `/put`） | `scheme.go SyncUpdateExecutionSchemeRemote` | `PUT` | 执行方案更新 | `PUT /cd-cloud-pipeline-exeplan/v2/exescheme` | 路由已通，**需消除代码隐式拼接 `/put`** |
| `get_execution_scheme_url`（派生 `/delete`） | `scheme.go SyncDeleteExecutionSchemeRemote` | `DELETE` | 方案 / 计划级联删除 | `DELETE /cd-cloud-pipeline-exeplan/v2/exescheme` | 路由已通，**需消除 `/get`→`/delete` 隐式替换** |
| `get_execution_plan_url` | `pipeline/plan.go FetchRemoteExecutionPlans` | `GET` | 每日构建计划同步 | `GET /cd-cloud-pipeline-exeplan/v2/exeplan` | 路由已通 |
| `create_execution_plan_url` | `plan.go CreateExecutionPlanStep` | `POST` | 创建每日构建计划 | 保留 Web BFF（§5.3 确认 APIG 无此路由） | **明确不迁移，保留 Web BFF 并在现方案上做可靠性优化（2026-12-10 现网确认 APIG 无此路由且无法开通，见 §4.3）** |
| `get_execution_plan_url`（派生 `/delete`） | `plan.go SyncDeleteExecutionPlanRemote` | `DELETE` | 删除每日构建计划 | 保留 Web BFF（§5.3 确认 APIG 无此路由） | **明确不迁移，保留 Web BFF 并在现方案上做可靠性优化（2026-12-10 现网确认 APIG 无此路由且无法开通，见 §4.3）** |
| `run_execution_scheme_url` | `scheme.go SyncRunExecutionSchemeRemote` | `POST` | 一键执行方案 | `POST /cd-cloud-pipeline-exeplan/v2/schemes/execution` | 12-10 空体复测已过权限层达参数校验，需保留 `x-user-name` / `x-user-owner` 并用真实 `pipelineId`/`schemeId` 复测（通过可提前迁移） |
| `get_mr_bindings_url` | `pipeline/mr_binding.go FetchRemoteMRBindings` | `GET` | MR 绑定查询（**APIG 写路径内部也依赖它**） | `GET /cd-cloud-pipeline-trigger/v2/config/mr`（复用 `mr_binding_url`） | 路由已通，需适配无 `status` 信封差异（§5.5） |
| `create_mr_binding_url` | `pipeline/mr_binding.go CreateMRBindingStep / SyncUpdateMRBindingRemote`（老分支，派生 `/modify`） | `POST`/`PUT` | MR 绑定创建/更新（仅 `enable_apig_auth=false` 时使用） | 已有 `apig.mr_binding_url`（`CreateMRBindingAPIG` / `SyncUpdateMRBindingRemoteAPIG`） | 老双轨遗留 Web 域配置，**Phase 4 拆双轨时一并清理** |
| `repo_auth_check_url` | `pipeline/repo_hook.go CheckRepoAuthorized` | `GET` | 仓授权检查 → `credentialId`（MR 绑定与分支查询前置步骤） | `GET /cd-cloud-pipeline/v2/repo/authManage/list`（待运维确认） | **网关未开通**（12-10 复测仍 404，§5.3）+ `credentialId` 鉴权可行性待查勘（§六 Q6 & §6.3） |
| `get_branches_url` | `pipeline/repo_hook.go GetRepoBranchesRemote` | `GET` | 分支列表（建仓 / 方案向导） | `GET /cd-cloud-pipeline-assistant/v2/code/branches`（待 `authManage`/`credentialId` 闭环后切换；否则保留现有 Web BFF） | **已决议保留原有「活跃分支」语义，不切 CodeHub 全量分支**；12-10 复测证实空 `credentialId` 直接报 `CP.0013.1002`，该接口强依赖 `CheckRepoAuthorized` 返回合法 `credentialId`，待 Q6 / `authManage` 明确后决定迁 APIG 还是随 `CheckRepoAuthorized` 留 Web BFF（见 §六 Q7） |

> `apig.service_headers` 已配置 `host: cloudpipeline01-internal.example.com` 的 appcode，说明流水线服务的 APIG 分组框架已存在，但具体子分组（`cache` / `exeplan` / `assistant` / `cd-cloud-pipeline`）是否复用同一 AppCode 与 Host 需现网二次核对（见 §6.3）。

### 2.2 CodeCheck 域（Web 域 `/codecheck/...`，3 个 URL 配置项 + 1 个跳转链接）

| 配置项 | 调用代码 | HTTP Method | 业务场景 | 目标通道 / 路径 | 前置条件与说明 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `create_checker_task_url` | `pipeline/checker.go CreateCheckerTaskStep`（**当前无 APIG 分支**，`enable_apig_auth=true` 时仍走 Web 域） | `POST` | 检查任务创建 | `POST /codecheck-portalservice-fusion/rest/v2/tasks` | 沿用模板内公共共享凭据（`authId` / `associatedAuthName`，见 Q2），**仅需给服务账号开通目标项目成员角色**（§5.4）；需实测成功响应 `result` 字段类型，并将创建后回查（`checker.go:130-144`）改为按 `info.Name == taskName` 精确匹配 |
| `query_checker_task_url` | `checker.go QueryCheckerTaskInfo` / `GetCheckerTaskName` | `GET` | 任务查询（两种模式都依赖，含创建后回查 ID） | **`GET /codecheck-portalservice-fusion/rest/v1/tasks?search=`**（非 `tasks-for-web`，§5.2 实测 200） | 路径切换 + 服务账号；注：`SyncUpdateCheckerTaskRemote`（`checker.go:178-201`）已实现 ID/Name 精确匹配，仅 `CreateCheckerTaskStep` 回查裸取 `infos[0].ID` 需改（`GetCheckerTaskName` L293-310 优先匹配 `taskID`、未命中回落 `infos[0].Name`） |
| `delete_checker_task_url` | `checker.go SyncDeleteCheckerTaskRemote`（无 APIG 分支） | `DELETE` | 任务删除 | `DELETE /codecheck-portalservice-fusion/v4/tasks/batch` | 路由已实测 200 幂等可用；**必须传 JSON Body `{"taskIds":["..."]}`**（query 传参报 `400 CC.10010231.400`；现网代码 `checker.go:322-325` 已符合，测试夹具与 mock 须遵循） |
| `link_checker_task_url` | 前端跳转链接模板 | — | 浏览器打开检查任务 | 无需迁移（纯前端 URL） | — |

---

## 三、现存结构性问题与代码基线隐患

1. **APIG 路径反向依赖浏览器通道**：`CreateMRBindingAPIG` 与 `SyncUpdateMRBindingRemoteAPIG`（`services/clients/pipeline/apig.go`）内部调用 `CheckRepoAuthorized` 与 `FetchRemoteMRBindings` 时传入的仍是 `userHeaders`（浏览器 Cookie）。已迁移的 APIG 写流程，其前置步骤一旦用户会话失效照样失败 —— 这是 Batch 0 / Phase 1 优先修复的断点。
2. **`enable_apig_auth` 双轨割裂**：仅 `CreateMRBindingStep`、`SyncUpdateMRBindingRemote`、`SyncDeleteMRBindingRemote`、`SyncUpdateCheckerTaskRemote` 四个方法有 APIG 分支；checker 的创建 / 查询 / 删除与 scheme / plan / run 全系方法均无，开关打开后约一半调用仍依赖用户登录态。
3. **Cookie 透传的固有脆弱性**：SSO 过期 → `302 → uniportal HTML` → JSON 解析失败（doc 06 同因故障）；后台定时任务无用户会话可用；`utils/http.go` 依赖 `x-login-url` / 空 cookie 启发式兜底，属补丁式方案。
   - **修正说明**：当前仓内已有的 `ComplianceScheduler` 与 `ComplianceService`（`services/compliance_engine.go` / `services/compliance_scheduler.go`）仅调用 `codehubClient`，已在 doc 06 完成 APIG 化，不依赖 Pipeline BFF；**真正被 Pipeline BFF 阻塞的后台任务是 [ADR-04](../05-adr/04-third-party-sync-reliability-and-apig-migration.md) 规划的 MR 绑定 / 执行方案后台对账 Worker**。
4. **🔴 安全项（建议立即修复）**：
   - `services/clients/pipeline/mr_binding.go`（`CreateMRBindingStep` 入口）与 `services/clients/pipeline/plan.go`（`CreateExecutionPlanStep` 入口）**两处**日志均将完整 `headers`（含用户 `Cookie`、`cftk`）明文打印入日志，应立即改为仅打印 `headersCount=%d`；
   - `config.yaml` 含 AppCode、token 账号密码、OAuth `client_secret`、AES `enc_key` 等敏感配置：本仓 `.gitignore` 已忽略 `config.yaml`（未入本仓 git）；若外部部署仓库或内部运维库有托管，按 §六 Q10 决议暂不轮换（内网环境，密钥长期不变）。
5. **🔴 代码基线隐式假设（2026-12-10 复核新增，只改配置 URL 必踩坑）**：
   - **路径隐式字符串改写不兼容 APIG RESTful 风格**：`services/clients/pipeline/scheme.go`（`SyncUpdateExecutionSchemeRemote`）会把不以 `/put` 结尾的 URL 强行替换或拼接 `+/put`（若直接切到 `.../v2/exescheme` 会发出 `PUT .../v2/exescheme/put` 导致 404）；同文件 `SyncDeleteExecutionSchemeRemote` 与 `plan.go`（`SyncDeleteExecutionPlanRemote`）存在 `/get` → `/delete` 字符串替换；`mr_binding.go` 老分支存在拼接 `/modify`、`/delete`。切换 APIG 必须改为显式路径/路由派生，消除猜测性字符串改写。
   - **APIG 网关头域串味隐患**：`apig.go`（`UpdateCheckerTaskAPIG`）当前先调用 `getAPIGHeaders(ctx)`（内部已混入 `ServiceHeaders`，即 Pipeline 域头）再用 `CheckerTaskHeaders` 覆盖。一旦 `ServiceHeaders` 新增字段或 `Host`/`host` 大小写不一致，会污染 CodeCheck 请求；同时 `cd-cloud-pipeline-cache` 组已实测无需 `x-auth-token`。需拆出仅取 `x-auth-token` 的基底接口，按服务域独立组装 Header。
   - **`RunScheme` 已在传递 `x-user-name` / `x-user-owner`**：`services/execution_scheme_service.go`（`RunScheme`）已向 `SyncRunExecutionSchemeRemote` 注入 `x-user-name`（工号）与 `x-user-owner`（流水线 `OwnerID`）。切换 APIG 时若直接覆写为 `GetAPIGHeaders` 会丢失这两个头，进而可能引发权限报错或审计归属异常；同时这极可能直接解释 §5.4 中 `POST /v2/schemes/execution` 的 `no permission!`（需现网补测验证）。
   - **MR 绑定列表查询错误被吞掉导致重复建绑定**：`apig.go`（`SyncUpdateMRBindingRemoteAPIG`）及 `mr_binding.go`（`SyncUpdateMRBindingRemote`）在 `FetchRemoteMRBindings` 返回错误时静默视作不存在并直接发起 `POST` 创建（ADR-04 根因 #2），应在本次联动修复：列表查询失败立即报错中止。
   - **CodeCheck 创建响应 `result` 类型与回查匹配风险**：`checker.go`（`CreateCheckerTaskStep`）当前将响应 `result` 强映射为 `string`（`Message string \`json:"result"\``）。若 APIG `POST /rest/v2/tasks` 成功时 `result` 返回 JSON 对象，反序列化会直接失败；此外 `SyncUpdateCheckerTaskRemote`（`checker.go:178-201`）已实现按 ID/Name 精确匹配与多结果保护，**真正裸取 `infos[0].ID` 的仅 `CreateCheckerTaskStep`（`checker.go:130-144`）创建后回查一处**，切换时仅需将该处改为按 `info.Name == taskName` 精确过滤（未命中再报错）。

---

## 四、配置收敛与分批迁移方案

### 4.1 配置层收敛方案（效仿 doc 06，避免 URL 膨胀）

参考 [06-codehub-apig-migration.md](./06-codehub-apig-migration.md) 以 `codehub.base_url` 作为单一事实源的做法，建议在 `pipeline_system.apig` 下收口配置结构，**不在 `apig.*` 下膨胀出 13 个独立的 `*_url` 字段**：

- 新增 `pipeline_system.apig.base_url`（如 `https://api-codeartsx.example.com`）：未单独覆写时，各 APIG 路由基于 `base_url` + 固定资源路径自动派生，同时保留按需覆写能力；
- 合入 [ADR-04 D2](../05-adr/04-third-party-sync-reliability-and-apig-migration.md#52-68) 的 `pipeline_system.apig.timeout`（默认 `60s`），与旧通道 `http_timeout` 隔离；
- 按网关服务域拆分 Header 组装：`TokenManager` 提供纯净的 `GetToken(ctx)`，由客户端按 `pipeline`（`x-auth-token` + `service_headers`）、`pipeline_cache`（无需 `x-auth-token`）、`codecheck`（`x-auth-token` + `checker_task_headers`）各自组装，消除域间串味；
- **本地开发与单测兼容**：当前仓库本地 `config.yaml.example` 默认 `enable_apig_auth: false` 并指向本地 mock（`192.168.56.18` / `gitlab-proxy`）。Phase 4 拆双轨时须同步更新本地 mock 路由与 `services/clients/pipeline/*_test.go` 契约，避免拆轨后本地调试与单测失效。

### 4.2 分批迁移节奏（按「零运维阻塞优先」推进，联动 ADR-04）

> 原规划按“域”串行等待运维开通全量路由会拉长整体周期。调整为按依赖阻塞程度分批推进：**先把零运维阻塞的 7 个已通接口与 ADR-04 阶段 0 止血项落地，再消化需补权与待确认的接口**。

#### Batch 0 — 零运维阻塞先行 + ADR-04 阶段 0 止血（可立即实施）

1. **安全与可靠性止血**：
   - 修复 `mr_binding.go`（`CreateMRBindingStep`）与 `plan.go`（`CreateExecutionPlanStep`）两处完整 `headers` 日志泄露；
   - 联动 ADR-04 阶段 0：修复 `SyncUpdateMRBindingRemoteAPIG` / `SyncUpdateMRBindingRemote` 吞掉 `FetchRemoteMRBindings` 报错并直接 POST 重复建绑定的问题；`SyncDeleteMRBindingAPIG` 对 `404` / 不存在保持幂等；合入 `apig.timeout`；
   - **轻量 `401` 清缓存接线**：`services/token_manager.go:42` **已实现 `ResetTokenCache()`**（当前全仓零调用点），无需新造方法——只需在 `pipeline.TokenProvider` 暴露该方法，并在 APIG 调用收到 `401`（或 `DEV.00000001`）时完成接线（幂等 `GET` 可选自动重试 1 次，写操作直接返回错误），防止服务端提前失效或同账号互踢导致缓存 1 小时持续失败；
   - 拆出域级 APIG Header 组装逻辑，消除 `ServiceHeaders` 与 `CheckerTaskHeaders` 串味，并去除 `scheme.go` / `plan.go` 中的 `/put`、`/delete` 字符串猜测改写。
2. **迁移 7 项路由已通且无权限缺口的接口**：
   - `FetchRemotePipelineInfo` → `GET /cd-cloud-pipeline-cache/v2/pipelinecache/pipelineDetail`（无需 `x-auth-token`）；
   - `FetchRemoteExecutionSchemes` / `SyncUpdateExecutionSchemeRemote` / `SyncDeleteExecutionSchemeRemote` → `GET`/`PUT`/`DELETE /cd-cloud-pipeline-exeplan/v2/exescheme`；
   - `FetchRemoteExecutionPlans` → `GET /cd-cloud-pipeline-exeplan/v2/exeplan`；
   - `FetchRemoteMRBindings` → `GET /cd-cloud-pipeline-trigger/v2/config/mr`（兼容 APIG 无 `status` 字段响应信封，见 §5.5），并同步让 `SyncUpdateMRBindingRemoteAPIG` 内部调用脱离 `userHeaders`；
   - `QueryCheckerTaskInfo` / `SyncDeleteCheckerTaskRemote` → `GET /codecheck-portalservice-fusion/rest/v1/tasks?search=` 与 `DELETE /codecheck-portalservice-fusion/v4/tasks/batch`（注意：单元测试与本地 mock 的删除契约须用 JSON Body `{"taskIds":[...]}`；`QueryCheckerTaskInfo` 可顺带对 HTTP 200 时 `status` 为空做防御性容错）。
   - **顺带候选**：`SyncRunExecutionSchemeRemote`（`POST /v2/schemes/execution`）在 12-10 空体复测已过权限层，若用真实 `pipelineId`/`schemeId` 复测通过，可提前至 Batch 0 末尾迁移。
3. **验证项**：脱 Cookie 验证上述 7 个只读/更新/删除接口及 `MR binding GET + PUT + DELETE` 链路在测试环境跑通。

#### Batch 1 — 待现网真实 ID 复测与资源级权限核实（2–3 项）

1. **先做现网低成本验证（聚焦资源级权限）**：用**真实 `pipelineId` / `schemeId`**（带上 `x-user-name`、`x-user-owner`）分别补测 `POST /cd-cloud-pipeline-exeplan/v2/schemes/execution` 与 `POST /cd-cloud-pipeline-exeplan/v2/exescheme`，确认 §5.4 `no permission!` 的资源级权限模型（详见 §5.4 & §6.3 P0-2）；
2. 运维确认流水线资源对服务账号的可见性授权模型（如仍需），并为服务账号开通 CodeCheck 目标项目成员角色（解除 `CC.10010226.403`）；
3. 迁移：`createExecutionSchemeStep`（`POST .../v2/exescheme`）、`SyncRunExecutionSchemeRemote`（`POST .../v2/schemes/execution`，若未提前至 Batch 0；保留服务端由已鉴权 `ctx` 注入的 `x-user-name` 与 `x-user-owner`）、`CreateCheckerTaskStep`（`POST .../rest/v2/tasks`，沿用公共共享凭据 Q2，实测并兼容 `result` 字段结构，将 `checker.go:130-144` 创建后回查改为 `info.Name == taskName` 精确匹配）。
4. **验证项**：测试仓走通「创建检查任务（含回查 ID）→ 更新规则集 → 创建执行方案 → 一键执行 → 删除方案与检查任务」全链路（服务账号，无浏览器 Cookie）。

#### Batch 2 — 待现网二次查勘与剩余 1 条网关缺口收敛（2 项）

1. **仓授权检查（`CheckRepoAuthorized`）与 `credentialId` 语义（关键瓶颈）**：
   - 先查勘 `GET /cd-cloud-pipeline/v2/repo/authManage/list` 对应的真实 APIG 路径，以及 `filterType=allTeam` 下服务账号能否查回团队共享 `credentialId`（详见 §6.3 P0 问题）；
   - 若确认可用服务账号查回并正常触发 MR：全量脱 Cookie，[ADR-04](../05-adr/04-third-party-sync-reliability-and-apig-migration.md) 可顺利推进至**阶段 1A（纯后台对账）**；
   - 若三方强制要求「当前访问用户个人凭据」且无用户级 Token 换发机制：必须保留用户会话透传，ADR-04 对账需对应停留在**阶段 1B（内存异步 + 手动重试）**，不可强行宣布全链路脱会话。
2. **分支列表（`GetRepoBranchesRemote`）**：
   - **已决议保留原有活跃分支查找，不切 CodeHub APIG**：若 `CheckRepoAuthorized`（`authManage`）迁至 APIG 且可提供合法 `credentialId`，则切换至 `GET /cd-cloud-pipeline-assistant/v2/code/branches`（并做集合对照）；若 `authManage` 短期无解，则随 `CheckRepoAuthorized` 保留既有 Web BFF 通道，不阻塞其他接口拆双轨。

### 4.3 每日构建计划写操作（Web BFF 保留通道）专项优化方案

> 2026-12-10 与现网确认：`POST / DELETE /cd-cloud-pipeline-exeplan/v2/exeplan` 在 APIG 网关不存在且无法开通，因此 `CreateExecutionPlanStep` 与 `SyncDeleteExecutionPlanRemote` **继续保留 Web BFF 通道**，并在现有代码上实施以下 6 项可靠性优化（其读接口 `FetchRemoteExecutionPlans` 仍按 Batch 0 切至 APIG）：

1. **读回查切 APIG 减半会话依赖**：`CreateExecutionPlanStep`（`services/clients/pipeline/plan.go`）在 `POST` 创建成功后的 3 次回查调用 `FetchRemoteExecutionPlans`，随 Batch 0 切换 APIG 后天然脱离 Cookie，避免「创建成功但回查时 SSO 过期导致本地拿不到 `execution_plan_id`」的撕裂；
2. **`POST` 前置幂等查重**：利用已切 APIG 的 `FetchRemoteExecutionPlans`，在发起 Web BFF `POST` 创建前先按 `schemeName` / `schemeId` 查重——若上次请求超时但远端已落成，直接回填 `execution_plan_id`，杜绝重复创建每日构建计划；
3. **修复 `DAILY_BUILD_TIME` 模板占位符空值 bug**：`services/clients/pipeline/plan.go`（L66–L81）中当 `scheme.DailyBuildTime` 为空时生成了随机 `dailyTimeStr` 用于计算 `STOP_TIME`，但渲染 `DAILY_BUILD_TIME` 仍错用了空的 `scheme.DailyBuildTime`，需统一改为 `dailyTimeStr`；
4. **删除 404 幂等化与明文日志清理**：`SyncDeleteExecutionPlanRemote`（`services/clients/pipeline/plan.go` L155–L160）预期状态码补充 `http.StatusNotFound`（404 视作已删除成功，解决重试报错问题）；移除 `plan.go` L45 明文打印 `headers=%v` 的日志泄露；
5. **消除 `UpdateScheme` 静默吞错与半成功脏状态**（`services/execution_scheme_service.go` L349–L394）：
   - 修改触发时间时先删旧计划再建新计划：旧计划删除成功后应立即清空本地 `execution_plan_id` / `execution_plan_name`，避免后续新建失败导致 DB 残留已失效 ID；
   - 当删除或创建返回 `utils.ErrSSOExpired` 时不再被 `log.Printf("Warning: ...")` 静默吞掉，应向上透出触发 `HandleSSOExpired`（401 `SSO_EXPIRED`）提示用户重登；非 SSO 类远端失败时持久化待同步状态或向前端返回显式告警，并依托已有 `SyncSingleItem`（`category="execution_plan"`）提供一键重试；
6. **请求上下文隔离**：对执行方案创建/修改中的远端同步调用采用 `context.WithoutCancel` 配合独立超时控制，避免前端或网关超时断连中断进行中的远端写操作（对齐 `handlers/pipeline_sync.go` 已落地的做法）。

#### Phase 4 — 拆除双轨与边界收敛（每批跑通即拆）

> **节奏已确认（§六 Q9）：不并轨长跑。** 每批迁移验证跑通后立即拆除该批的双轨分支，不留长观察期；`enable_apig_auth` 仅作为切换当日的紧急回退手段。

1. 删除 `enable_apig_auth` 开关及 `mr_binding.go` / `checker.go` 中的老透传分支，同步更新本地 mock（`gitlab-proxy`）与客户端单测；
2. **精准收敛 `prepareRequestHeaders` 作用域**：
   - 从除每日构建计划写操作外的全部 Pipeline / CodeCheck / CodeHub 路径移除浏览器会话透传依赖；
   - **禁止删除 `prepareRequestHeaders` 与 `utils/http.go` 中的 `ErrSSOExpired` / `HandleSSOExpired`**：目前明确仍有**两类非 APIG 入口**依赖浏览器 Cookie/cftk 透传与 SSO 过期检测——① `star_smart_sheet`（`handlers/committer_sync.go` → `services/star_client.go`）；② 每日构建计划写操作（`CreateExecutionPlanStep` / `SyncDeleteExecutionPlanRemote` 所在入口）。建议按职责清晰收敛透传入口，防止被其他已迁 APIG 模块误用；
   - 用户身份在 Pipeline APIG 域仅保留 `ResolveOperatorIdentifier`（工号审计 / `x-user-name`）。
3. 清理 `pipeline_system.*` 下已迁出及老双轨遗留的 Web 域 URL 配置项（含 `create_mr_binding_url`；保留 `pipeline_link_template`、`link_checker_task_url` 以及确认留用的 `create_execution_plan_url` / `get_execution_plan_url` 派生删除配置和未迁移项）；
4. 清理 doc 06 / 本文档中标记 `[兼容别名]` 的配置回落逻辑。

---

## 五、APIG 路由现网实测（2026-12-07 首轮 + 2026-12-10 复测）

### 5.1 网关与鉴权形态（实测确认）

- 入口 `https://api-codeartsx.example.com`：内网 DNS（`<APIG 内网网关 IP>`）指向 APIG 网关，TLS 证书为 `*.apic.<region>.huaweicloudapis.com`，与访问域名**不匹配**；现网 Go 客户端在 `utils/http.go` 已全局 `InsecureSkipVerify=true` 才得以连通（安全债务，另行跟踪）。
- 鉴权分两档（实测区分）：
  - `cd-cloud-pipeline-cache` 组：**仅 `x-apig-appcode` + `host` 覆写即可**（无需 `x-auth-token`）；
  - `cd-cloud-pipeline-trigger` / `cd-cloud-pipeline-exeplan` / `cd-cloud-pipeline-assistant` / `codecheck-portalservice-fusion` 组：需 **`x-auth-token`（w3tokens 服务账号）+ `x-apig-appcode` + `host`**，缺 token 时返回 `401 {"error_code":"DEV.00000001","error_msg":"未识别到用户认证信息"}`；
- w3tokens 响应 `result.token` 与 `result.newToken` 同值（512 字符），现有 `TokenManager` 解析 `token` 字段兼容；
- 路由风格：**同一资源路径 + HTTP 方法区分操作**（如 `PUT/DELETE /cd-cloud-pipeline-exeplan/v2/exescheme`），非 Web 域的 `/get` `/post` `/delete` 后缀风格。

### 5.2 适配矩阵（✅ 可直接适配 / ⚠️ 路由通但权限或请求头缺口 / ❌ 网关未开通）

| 现网能力 | APIG 路由（实测） | 实测结果 | 结论 |
| :--- | :--- | :--- | :--- |
| 流水线详情（pipelineDetail） | `GET /cd-cloud-pipeline-cache/v2/pipelinecache/pipelineDetail?pipelineId=` | 200；`jobId` **非必填**；含 `id/pipelineName/serviceId/serviceName/workspaceId/ownerId/owner` 全部所需字段 | ✅ Batch 0 |
| 执行方案 GET | `GET /cd-cloud-pipeline-exeplan/v2/exescheme?pipelineId=` | 200，`entities[]` 结构与现网解析一致 | ✅ Batch 0 |
| 执行方案创建 | `POST /cd-cloud-pipeline-exeplan/v2/exescheme` | 路由通，业务返回 `{"result":"failed","message":"no permission!"}` | ⚠️ Batch 1（需补权限/核对 `x-user-name`） |
| 执行方案更新 | `PUT /cd-cloud-pipeline-exeplan/v2/exescheme` | 路由通（空体 400 Bad Request，待正体验证） | ✅ Batch 0（需消去 `/put` 拼接） |
| 执行方案删除 | `DELETE /cd-cloud-pipeline-exeplan/v2/exescheme?id=` | 路由通，业务返回 `Scheme not exist`（探测用不存在 ID） | ✅ Batch 0（需消去 `/get`→`/delete`） |
| 执行计划 GET | `GET /cd-cloud-pipeline-exeplan/v2/exeplan?pipelineId=` | 200，`entities[]` 一致 | ✅ Batch 0 |
| 执行计划创建 | `POST /cd-cloud-pipeline-exeplan/v2/exeplan`（含 `/post`、PUT 变体） | `APIG.0101` 路由未发布 | 🚫 确认不迁移（APIG 无且无法开通，保留 Web BFF 并按 §4.3 优化） |
| 执行计划删除 | `DELETE /cd-cloud-pipeline-exeplan/v2/exeplan`（含 `/delete` 变体） | `APIG.0101` | 🚫 确认不迁移（APIG 无且无法开通，保留 Web BFF 并按 §4.3 优化） |
| 一键执行 | `POST /cd-cloud-pipeline-exeplan/v2/schemes/execution` | 12-07 空体返回 `no permission!`；**12-10 复测（带/不带 `x-user-name`/`x-user-owner`）均返回 `200 {"result":"failed","message":"pipelineId or schemeIds invalid."}`（已达参数校验层）** | ⚠️ 待真实 `pipelineId`/`schemeId` 复测，通过即可提前迁移（可并入 Batch 0 末尾） |
| MR 绑定 GET（读） | `GET /cd-cloud-pipeline-trigger/v2/config/mr?pipelineId=` | 200，`result` 直接是绑定数组（12-10 对无效 ID 报 `getPipelineBasicInfo failed:Index 0 out of bounds`） | ✅ Batch 0（**信封缺 `status`**，见 §5.5） |
| MR 绑定 CUD（写） | `POST/PUT/DELETE /cd-cloud-pipeline-trigger/v2/config/mr`（已迁移） | — | ✅（Batch 0 补吞错/幂等修复） |
| 仓授权检查 | `GET /cd-cloud-pipeline/v2/repo/authManage/list` | `APIG.0101`（12-10 复测仍 404） | ❌ Batch 2（待运维确认路径 + Q6 查勘） |
| 分支列表 | `GET /cd-cloud-pipeline-assistant/v2/code/branches?queryType=new&credentialId=&codeUrl=&repositorySystem=CodeHubGreen` | 12-07 记录 200 匹配；**12-10 复测空 `credentialId`（`git@` 与 `https://` 均测）直接返回 `200 CP.0013.1002 wsf_credentialId is illegal`** | ⚠️ 已决议保留活跃分支语义，强依赖合法 `credentialId`/`authManage`（待 Q6 闭环后决定迁 APIG 或留 Web BFF） |
| 检查任务创建 | `POST /codecheck-portalservice-fusion/rest/v2/tasks` | 路由通，12-10 复测仍返回 `CC.10010226.403 操作权限不足,请在项目内的设置-成员管理确认成员角色` | ⚠️ Batch 1（需开项目角色 + 实测响应 `result` 结构） |
| 检查任务查询 | `GET /codecheck-portalservice-fusion/rest/v1/tasks?search=`（**非 `tasks-for-web`**） | ✅ 200，`{status/httpStatus, result:{info:[...], total}}` 结构匹配（12-10 复测可用） | ✅ Batch 0（路径需改） |
| 检查任务规则集更新 | `PUT /codecheck-portalservice-fusion/rest/v2/pipelineTask/{id}` | 路由通（不存在 ID 返回 `CC.10010204.400 任务不存在`） | ✅（已迁移，仅拆分域 Header） |
| 检查任务删除 | `DELETE /codecheck-portalservice-fusion/v4/tasks/batch` | 200 `{"result":"批量删除任务成功"}`（**必须传 JSON Body `{"taskIds":[...]}`**，query 传参报 `400 CC.10010231.400`） | ✅ Batch 0 |

> 探测均使用空 Body / 不存在的 ID，未产生任何现网数据变更。

### 5.3 网关缺口（2026-12-10 复核后，剩余待运维确认 1 项 + 确认不迁移 2 项）

- **剩余待运维确认（1 项）**：
  - `GET /cd-cloud-pipeline/v2/repo/authManage/list`（仓授权检查）—— 整条 `/list` 路径未发布；已枚举前缀（cache/assistant/repo/auth…）、版本（v1/v3）、路径变体均 404。**注意**：`POST /v2/repo/authManage`（无 `/list`）已发布，但为「创建授权」语义（需 `name` 字段），不是查询；查询接口是否以其他路径发布**待运维确认**（阻塞 Batch 2 仓授权与 MR 绑定脱 Cookie 闭环）。
- **已确认 APIG 无此路由且无法开通，转保留 Web BFF 优化（2 项）**：
  1. `POST /cd-cloud-pipeline-exeplan/v2/exeplan`（每日构建计划创建）—— 路径已发布（GET 正常），但 **POST 方法未发布**；已试 `/post` `/add` `/save` `/create` `/schedule`、`v1/v3` 版本、复数形态、query 参与匹配均 `APIG.0101`；
  2. `DELETE /cd-cloud-pipeline-exeplan/v2/exeplan`（每日构建计划删除）—— 同上，**DELETE 方法未发布**；已试 `/delete` 后缀、`?scheduleId=` 等均 404。

**PUT 专项结论（2026-12-07 复核 Postman「修改执行计划」样例 + 2026-12-10 现网确认）：**

- 按 JSON 集合**完全照做**（`x-apig-appcode` + `host` + `x-user-name` + 完整真实 body + HTTP/1.1 + 路径/query 变体）实测：`PUT /v2/exeplan` 仍稳定返回 `APIG.0101 method PUT not found`；同组 `PUT/DELETE /v2/exescheme` 均 200 正常 —— 证明网关方法匹配机制本身没问题，**是 `exeplan` 这条 API 只发布了 GET**；
- **PUT 在语义上也无法替代 POST/DELETE**：样例 body 含 `id` 与 `createTime`/`changeTime`/`toDelete` 等既有字段，属「**更新**」语义；`DELETE` 的 `scheduleId` 删除语义无法由 PUT 承担；
- 另：样例中存在的数据 ID 在其 `pipelineId` 的现网 319 条计划列表中**不存在**（历史/测试数据），不能作为「路由已发布」的证据；
- **最终结论（2026-12-10）**：已与现网确认 APIG 上确实没有每日构建计划写接口且无法开通，不再等待开通，按 §4.3 对现有 Web BFF 通道做可靠性优化。

> ~~`GET /codecheck-portalservice-fusion/rest/v1/tasks-for-web`~~ **已排除**：实际查询路由发布为 `GET /rest/v1/tasks?search=`（第三轮实测 200，结构匹配），无需开通。

### 5.4 权限缺口（路由已通、资源级授权 / 角色缺口，共 2 类）

1. `<服务账号>` 在流水线服务（**12-10 复测修正判断**）：
   - 12-10 用无效 `pipelineId=TEST` 探测 `GET /v2/exescheme`、`GET /v2/exeplan` 同样返回 `200 {"result":"failed","message":"no permission!","entities":[]}`（而有效 `pipelineId` 在 12-07 实测均返回 200 正常列表）；MR 绑定 GET 对无效 ID 则返回 `getPipelineBasicInfo failed:Index 0 out of bounds`；
   - **结论**：`no permission!` 高度疑似**资源级权限（服务账号对该 `pipelineId` 资源归属不可见/无权）**，而非网关路由或接口级未授权；同时 `POST /v2/schemes/execution` 在 12-10 空体复测已通过权限层到达参数校验（`pipelineId or schemeIds invalid.`）。需用真实 `pipelineId`/`schemeId`（带 `x-user-name` / `x-user-owner`）复测并核实流水线资源级授权模型；
2. `<服务账号>` 在 CodeCheck：12-10 复测建任务仍返回 `CC.10010226.403` 项目角色不足 —— 对应 §六 Q2，需给服务账号在目标项目开成员角色。

### 5.5 响应信封差异（切换时需代码适配，已知 1 处 + 待实测确认 1 处）

| 接口 | Web 域信封 | APIG 信封 | 现有代码影响 |
| :--- | :--- | :--- | :--- |
| MR 绑定 GET | `{"status":"success","result":[...]}` | `{"result":[...]}`（**无 `status` 字段**） | `FetchRemoteMRBindings` 校验 `status != "success"` 会误判失败，需改为容错（`status` 为空且返回结果合法视为成功） |
| 检查任务创建 `POST /rest/v2/tasks` | `{"status":"success","result":"..."}` | 待开通项目权限后实测 | `CreateCheckerTaskStep` 将 `result` 强映射为 `string`，若 APIG 返回 JSON 对象会导致 unmarshal 失败，**Batch 1 实施前需实测确认** |
| pipelineDetail | 同左 | `{"result":"success","message":null,"entity":{...}}` | `FetchRemotePipelineInfo` 不校验 `status`，仅取 `entity.result`，**无需改动** |
| exescheme / exeplan / branches / codecheck query | — | 与现网结构一致 | 无需改动 |

### 5.6 实测结论

13 项原待迁 Web 域能力中：**10 项路由已通**（其中 7 项可直接纳入 Batch 0 适配，3 项需解决服务账号权限/请求头后进 Batch 1）；**1 项网关未发布待运维确认**（`authManage` 查询路径）；**2 项已确认 APIG 无路由且无法开通**（`exeplan` 的 POST/DELETE 方法），明确留用 Web BFF 并按 §4.3 做可靠性优化。分支列表已决议保留活跃分支语义，随 `CheckRepoAuthorized` / `authManage` 同步决策。**CodeCheck 查询已确认可用（路径为 `/rest/v1/tasks`，非 `tasks-for-web`）**；Batch 0 所需的全部读取、方案更新/删除、MR 绑定 GET 均已就绪。

### 5.7 Postman 集合补充核对（2026-12-07 第二轮，依据 `Pipeline.postman_collection(1).json`）

对同事提供的 Postman 集合逐条核对，与 §5.2 交叉验证结果：

**与现网实现交叉一致（无需改动）：**

| Postman 请求 | 与现网对照结论 |
| :--- | :--- |
| MR 触发「创建/修改/删除/查询」 | 参数风格与 `apig.go` 已迁移实现**完全一致**（POST/PUT 带 `?isSingle=true`，DELETE 带 `configId` + `isSingle=true` + `pipelineId`），body 模板与 `config.yaml create_mr_binding_body` 字段一一对应 |
| w3token 获取 | 与现网 `token_url` / `token_headers` / `result.newToken` 解析一致 |
| 执行方案 GET/POST/PUT、执行计划 GET | 与 §5.2 实测结果一致 |
| pipelineDetail | 与 §5.2 实测结果一致 |

**集合新增披露、第一轮未探测的路由（第二轮已补测）：**

| 路由 | 实测结果 | 现网代码是否使用 |
| :--- | :--- | :--- |
| `POST /cd-cloud-pipeline/PipelineService/v2/pipeline/start`（触发流水线） | 路由已开通：缺 `x-user-name` 头时报 `CP.0020001.400`，补头后到达业务层（探测用假 pipelineId 返回参数格式错误，未真实触发） | ❌ 未使用（现网执行走 `/v2/schemes/execution`） |
| `GET /cd-cloud-pipeline/v3/pipelines/{id}/parameters`（流水线参数） | ✅ 200，返回 `entities[]` 参数列表 | ❌ 未使用 |
| `GET /cd-cloud-pipeline/v2/pipelines/{id}/history`（执行历史） | ✅ 200，返回 `{total, list[]}` | ❌ 未使用 |
| `GET /octopus-pipelineplatformservice/v2/pipelineservice/job/getjobdetail?jobName=`（JOB 运行状态） | ✅ 200；注意 `result` 字段是**JSON 转义字符串**（需二次 unmarshal） | ❌ 未使用 |
| `GET /cd-cloud-pipeline/PipelineService/v2/pipeline/getPipelines`（流水线列表） | ✅ 200（需带全部 query 参数含空值，返回 `total_count` + `entity[]`） | ❌ 未使用 |
| `GET /cd-cloud-pipeline/PipelineService/v2/pipeline/taskDetailUrl` | 路由通，但补齐 `pipelineId`/`jobId`/`x-user-name` 后仍返回 `Miss Servlet Request Parmater!`，**必填参数待向服务方确认** | ❌ 未使用 |

**矛盾项复核：**

- 集合中「修改执行计划」`PUT /cd-cloud-pipeline-exeplan/v2/exeplan` **第二轮实测仍为 `APIG.0101` 路由未发布** —— Postman 样例大概率是「待开通后预录入」，与 §5.3 缺口清单结论一致，不改变结论。

**新发现的安全风险（沿用集合内注释）：**

- `POST .../pipeline/start`、`getPipelines` 等接口依赖请求头 **`x-user-name` 指定操作者身份**，且服务端以传入值做鉴权归属（集合作者已标注「这个参数可能有越权问题」）。若未来现网迁移 start 类接口（以及当前 `RunScheme` 已传入的 `x-user-name` / `x-user-owner`），**必须由服务端校验 `x-auth-token` 与 `x-user-name` 的绑定关系，且在本平台后端严禁透传前端自定义 `x-user-name`（仅由服务端从已鉴权上下文生成）**，否则存在水平越权风险（记为 Q11）。

> 本节 6 条新路由现网代码均未使用，不影响 Batch 0-2 排期；但可作为后续能力（如巡检查询执行历史、JOB 状态）迁移时的已验证通道储备。

---

## 六、开放问题决议与待现网查勘清单

### 6.1 已有决议与代码基线复核批注（2026-12-07 决议 + 2026-12-10 复核）

| # | 问题 | 2026-12-07 决议 | 2026-12-10 代码复核批注 |
| :-- | :--- | :--- | :--- |
| Q1 | APIG 路由开通清单与 AppCode 配额 | 路由清单已实测明确（§5.2/§5.3，剩 3 条待运维处理）；**流控按 Q8 简化，不做专门配额评估** | 2026-12-10 更新：2 条 `exeplan` 写路由确认无法开通，实际剩 1 条 `authManage` 待运维确认；需补确认各 APIG 子分组 AppCode/Host 复用关系（见 §6.3） |
| Q2 | CodeCheck 公共共享凭据归属 | **公共共享凭据，保持现状，不做替换**。服务账号缺项目角色的 403（§5.4）仍需运维开权限 | 与 `checker.go` 模板逻辑一致；开通角色后需实测 `POST /rest/v2/tasks` 的 `result` 类型 |
| Q3 | APIG 响应结构一致性 | 已实测（§5.5）：仅 MR 绑定 GET 缺 `status` 字段需容错，其余一致 | 需同步补测 `POST /rest/v2/tasks` 成功态响应体 |
| Q4 | MR 绑定 GET 经 APIG 可用性 | 已实测通过（§5.2） | 可在 Batch 0 立即迁移 |
| Q5 | `x-auth-token` TTL 与 401 刷新策略 | **不需要定时刷新机制：走 APIG 后 401 直接报错即可，与用户 Token 刷新无关**。`TokenManager` 现有 1h 缓存维持现状 | ⚠️ **仅需轻量 401 接线**：`services/token_manager.go:42` **已有 `ResetTokenCache()`**（当前无调用点）。建议在 APIG 调用收到 401 时调用它清缓存（幂等 GET 可选重试 1 次），防止服务端 TTL < 1h 或互踢导致连续失败 55 分钟（不改变"不定时刷新"决议） |
| Q6 | `credentialId` 语义 | **保持现有语义**：`credentialId` 是「当前访问用户」的凭据 ID。`CheckRepoAuthorized` 经 APIG 时必须透传当前用户 `x-auth-token`，不得换成服务账号身份查询 | 🔴 **架构冲突（P0 待查勘）**：当前前后端从未采集也不存在"当前用户的 `x-auth-token`"（浏览器仅带门户 Cookie/JWT）。若 `CheckRepoAuthorized` 必须用当前用户身份，则「不带 Cookie 跑通 MR 绑定」与 ADR-04 阶段 1A 均无法成立；需查勘 `filterType=allTeam` 下服务账号能否查回可用 `credentialId` |
| Q7 | 分支列表：活跃子集还是保留现有 API | 现网返回的是代码仓分支的「**活跃子集**」。**可以尝试切换到 APIG 分支接口**（已实测可通且解析匹配，§5.2），切换时 A/B 对照分支集合差异；差异不可接受则回退 codehub 客户端 | ✅ **2026-12-10 业务最终决议：保留原有活跃分支查找，不改走 CodeHub 全量分支**。因 12-10 复测空 `credentialId` 报 `CP.0013.1002`，该接口与 `CheckRepoAuthorized` / `authManage` 绑定决策（APIG 闭环则切 `assistant/v2/code/branches`，否则留 Web BFF） |
| Q8 | 限流基线 | **手工操作流量不大，简化处理**：不为 pipeline 客户端补限流器 | 可接受；上线后关注 429/流控错误码 |
| Q9 | 灰度与回滚窗口 | **激进策略：不并轨长跑**。每批跑通即切、切完即拆双轨（Phase 4 节奏已同步调整）；`enable_apig_auth` 仅留作切换当日紧急回退 | 需注意拆双轨时同步改造本地 mock 与单测；若 `exeplan` 写路由滞后，需单独局部保留 |
| Q10 | 现网密钥轮换 | **不处理**：内网环境密钥长期不变（`mr_binding.go` 日志打印 Cookie 单独修复） | 代码复核补充：`plan.go:45` 同样存在 `headers=%v` 泄露，一并修复；本仓 `config.yaml` 未入 git |
| Q11 | `x-user-name` 头越权风险 | **先不管**（现网代码未使用相关接口；未来迁移 start/列表类接口时再评估） | 🔴 **事实修正**：`services/execution_scheme_service.go`（`RunScheme`）**已向 `SyncRunExecutionSchemeRemote` 注入 `x-user-name` 与 `x-user-owner`**。切换 APIG 时不可丢弃该逻辑，且严禁接受前端透传 |

### 6.2 剩余运维前置动作（待运维/服务方处理）

1. **确认并开通 `authManage` 查询接口**：确认 `GET /cd-cloud-pipeline/v2/repo/authManage/list` 在 APIG 的发布形态（目前枚举路径全部 404，仅 `POST /v2/repo/authManage`「创建授权」可用）；
2. **给服务账号补充业务权限**：流水线 `POST /v2/exescheme`、`POST /v2/schemes/execution` 的 `no permission!`（§5.4-1），CodeCheck 目标项目成员角色（§5.4-2）。

### 6.3 待现网同事查勘的疑惑清单（按优先级排序）

#### P0 — 阻塞架构决策与 Batch 1/2 设计（必须先查清）

1. **【Q6】`CheckRepoAuthorized` 的 `credentialId` 归属与 `authManage` 真实路径**
   - **疑惑**：现网代码调用参数为 `filterType=allTeam`，且浏览器并不向后端传用户的 `x-auth-token`。① 用不同个人账号与服务账号查询 `allTeam` 时，返回的 `credentialId` 是团队公共凭据还是个人私有凭据？② MR 绑定创建接口写入服务账号查回的 `credentialId`（或团队公共凭据）后，CodeHub 提 MR 时能否正常触发流水线？③ `authManage` 查询接口在 APIG 网关上实际发布在哪个分组/路径下？
   - **影响**：直接决定 MR 绑定全链路能否真正脱离浏览器 Cookie，以及 [ADR-04](../05-adr/04-third-party-sync-reliability-and-apig-migration.md) 能否走阶段 1A（纯后台对账）还是必须退回阶段 1B。
2. **【§5.4 & Q11】`POST /v2/schemes/execution` 与 `POST /v2/exescheme` 的资源级权限模型**
   - **疑惑**（12-10 复测更新）：无效 `pipelineId=TEST` 调 `GET /v2/exescheme` / `GET /v2/exeplan` 也返回 `no permission!`，而 `POST /v2/schemes/execution` 空体已达参数校验层。① 服务账号在目标项目/流水线下的**资源级授权模型**是什么（仅需把服务账号加入项目，还是必须配合有权限真实操作人的 `x-user-name` 才能通过资源归属校验）？② 服务方是否允许在 APIG 网关侧校核 `x-auth-token` 与 `x-user-name` 的绑定关系？
   - **验证动作**：现网同事用**真实 `pipelineId` / `schemeId`**（带上 `x-user-name`、`x-user-owner`）各补测 1 发 `POST /v2/schemes/execution` 与 `POST /v2/exescheme` 即可直接闭环。
3. **✅ 已闭环（2026-12-10 现网确认）【§5.3】每日构建计划 `POST/DELETE /v2/exeplan` 的替代或开通计划**
   - **结论**：已与现网同事确认，APIG 网关上不存在该组写接口且无法开通（12-10 复测亦确认 POST/PUT/DELETE 均仍 404）；明确保留现有 Web BFF 通道，并按 §4.3 方案在既有代码上做可靠性与幂等性优化（`FetchRemoteExecutionPlans` 读接口仍随 Batch 0 切至 APIG）。

#### P1 — 影响方案取舍与实现细节（Batch 0/1 动工前需核对）

4. **✅ 方案已定（保留活跃分支）·【§6.1 Q7 & §5.2】待用真实 `credentialId` 复测 `assistant/v2/code/branches`**
   - **状态**：2026-12-10 已确认保留原有活跃分支查找，不改走 CodeHub 全量分支。因 12-10 复测显示空 `credentialId` 直接报 `CP.0013.1002`，现仅需请现网同事用**真实 `credentialId`** 复测一次 `GET /cd-cloud-pipeline-assistant/v2/code/branches`，确认该报错是现网参数收紧的新行为还是首轮探测差异，并随 P0-1（`authManage`）同步决定迁 APIG 还是留 Web BFF。
5. **【§2.1 & §4.1】APIG 各子分组（`cache` / `exeplan` / `trigger` / `assistant` / `cd-cloud-pipeline`）的 `X-Apig-AppCode` 与 `Host` 是否完全一致**
   - **疑惑**：目前 `config.yaml` 仅配置了一组 `service_headers`（`host: cloudpipeline01-internal.example.com`）与 `checker_task_headers`（`host: codecheck01-internal.example.com`）。§5.2 中能通的 `cd-cloud-pipeline-cache` / `exeplan` / `assistant` 是否共用同一组 `service_headers`（同一 AppCode 与 Host），还是某些分组需要独立的 AppCode 或 Host 覆写？
6. **【§5.5】`POST /codecheck-portalservice-fusion/rest/v2/tasks` 成功态响应体格式**
   - **疑惑**：目前（含 12-10 复测）仅测到 403，未看到 200 成功体。成功响应里的 `result` 字段到底是 `string` 还是 JSON 对象（或直接包含 `taskId`）？若已直接返回 `taskId`，是否可省去创建后的 `QueryCheckerTaskInfo` 回查步骤？
7. **【§6.1 Q5】`w3tokens` Token 的真实有效期与并发互踢机制**
   - **疑惑**：现网 `devuc.example.com/ssoproxysvr/v2/w3tokens` 签发的 `x-auth-token` 真实 TTL 是多久（1 小时、2 小时还是更短）？如果测试环境与生产环境（或多实例）共用同一个 `<服务账号>` 反复换取 token，旧 token 会立即失效互踢还是多 token 并存有效？

---

## 七、风险与回滚

- **回退开关**：`enable_apig_auth` 在切换当日保留为紧急回退手段（按 Q9 决议不并轨长跑，每批验证跑通即拆；拆除后回滚需 revert 代码）。
- **`credentialId` 语义与鉴权冲突**（Q6）：若在查勘未闭环前误用服务账号替代当前用户查询，可能导致 MR 绑定写入错误凭据或触发失败（`credential invalid`），Batch 2 实施前必须先在测试流水线实测验证。
- **响应结构差异**（Q3，已知 MR 绑定 GET 缺 `status` + 待测 CodeCheck 创建 `result` 类型）：切换时对 `status` 缺失做容错，并对 CodeCheck 创建响应做兼容解析。
- **路径隐式改写风险**：清理 `scheme.go` / `plan.go` 中的 `/put`、`/get`→`/delete` 字符串替换时，需同步核对所有配置模板与测试夹具，避免旧通道回归失败。
- **Star 与每日构建写操作透传误伤风险**：Phase 4 严禁删除 `star_smart_sheet` 与每日构建计划写操作所需的浏览器 Cookie/cftk 透传及 `ErrSSOExpired` 检测。
- **分支接口与 `authManage` 强耦合风险**（Q7）：已决议保留原有活跃分支查找（不改走 CodeHub 全量分支），而 12-10 复测证实 `assistant/v2/code/branches` 拒绝空 `credentialId`（`CP.0013.1002`）；若 `CheckRepoAuthorized` / `authManage` 无法在 APIG 闭环，分支列表将随 `CheckRepoAuthorized` 一起保留现有 Web BFF 通道。
- **配额超限**：按 Q8 简化，不补限流器；若上线后遇到 APIG 限流（429/流控错误码），再按实际用量评估。

---

## 八、切换后验证清单

1. **Batch 0 验证（测试流水线，无浏览器会话）**：`pipelineDetail` 读取、执行方案 GET/PUT/DELETE、执行计划 GET、MR 绑定 GET/PUT/DELETE、CodeCheck 查询（`/rest/v1/tasks`）与删除（`/v4/tasks/batch`）全部走通；`FetchRemoteMRBindings` 失败时不误触发重复 POST；
2. **Batch 1 验证（服务账号，无浏览器会话）**：检查任务创建（含回查 ID）→ 更新规则集 → 删除任务；执行方案创建 → 一键执行（确认工号/Owner 审计与权限正常）；
3. **Batch 2 与保留通道验证**：MR 绑定「查 → 建 → 改 → 删」全链路、分支列表返回集合对照；每日构建计划全链路（读走 APIG + 创建前置查重 / 回查 + 删除 404 幂等 + SSO 过期透出 401）；
4. **后台无会话任务验证**：验证 [ADR-04](../05-adr/04-third-party-sync-reliability-and-apig-migration.md) 规划的 MR 绑定 / 执行方案后台对账流程在无用户会话状态下跑通（不再出现 SSO 302 / HTML 解析错误）；
5. **入口与周边回归**：从除每日构建写操作与 Star 同步外的全部入口移除 `prepareRequestHeaders` 透传后回归测试；同时验证 `handlers/committer_sync.go`（Star 同步）与每日构建计划创建/修改/删除仍正常透传 Cookie 并保留 SSO 过期 401 提示；
6. **日志与测试门禁**：日志审计确认 `mr_binding.go` 与 `plan.go` 无 Cookie/cftk 明文泄漏；本地 `gitlab-proxy` 与后端隔离库单测（`TEST_DB_DSN`）全绿。

---

## 九、明确不迁移项

- 每日构建计划写操作（`create_execution_plan_url` POST 与 `get_execution_plan_url` 派生 DELETE）：2026-12-10 现网确认 APIG 无此路由且无法开通，保留 Web BFF 透传并按 §4.3 优化（`FetchRemoteExecutionPlans` 读接口仍迁 APIG）；
- `star_smart_sheet`（`star.example.com`，外部系统，无 APIG 通道，**继续保留专属浏览器 Cookie/cftk 透传及 SSO 过期处理**）；
- `bench_sync`（内网服务 `127.0.0.1:8000`）；
- `pipeline_link_template` / `link_checker_task_url`（纯前端跳转链接模板）；
- 入站方向：`codehub.webhook_callback_url` 与 `pipeline_system.merge_gate_callback_url` 目前经 `<内网中转网关>` 中转（`codehub-webhook?orignUrl=...`），属入站回调，后续可评估改走 APIG 入口网关，**非本期范围**（另注：`merge_gate_callback_url` 待运维提供正式地址，见 [06-codehub-apig-migration.md](./06-codehub-apig-migration.md) §3.3）。
