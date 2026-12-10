# 后端全面三层 DI 架构与客户端拆分设计 (`02-backend-di-and-clients`)

本文档定义 `code-pipeline` Go 后端在 **M2 ~ M3** 阶段建立并经 **[ADR-05](../05-adr/05-backend-domain-package-reorganization.md)** 演进定型的全面依赖注入 (Dependency Injection) 分层与粗粒度业务域子包架构、巨型文件拆解蓝图、错误/审计/分页统一治理规范。

---

## 1. 分层原则与依赖方向红线

重构后后端严格遵守单向依赖方向与四域子包隔离：

```text
handlers/ (根门面 handlers.go + 三层路由 routes.go)
   │  handlers/{auth,pipeline,repo,compliance} 各自仅注入本域 Service，
   │  共享 HTTP 响应/分页/上下文辅助收敛于 handlers/httpx/
   ▼
services/ (根装配门面 container.go，领域错误收敛于 services/svcerr/)
   │  services/{auth,pipeline,repo,compliance} 四域子包彼此 0 互相 import，
   │  跨域协作通过消费者窄接口（BranchAuditor / OAuthTokenResolver / BaselineInitializer）解耦
   ├──▶ repositories/ (数据访问层，Store 聚合注入 *gorm.DB，封装 GORM 查询与事务)
   └──▶ services/clients/{codehub,pipeline,star,bench,token} (外部集成客户端层)
   ▼
models/ (领域实体、配置结构体、共享 DTO)
```

### 硬性红线
1. **业务代码全局状态清零**：`handlers/`、`services/`、`repositories/` 中严禁出现 `database.DB`（仅 `main.go` / `database` 初始化与兼容过渡期允许，M3 结束后业务引用必须为 `0`），严禁在业务逻辑内部直接读取全局 `models.AppConfig`（改为构造注入所需 Config 结构体或配置读取器）。
2. **禁止跳过 Error**：清零全部 **59 处 `_ =` 忽略错误**；若确有不阻断主流程的次要操作（如日志写盘、回滚清理），必须显式接收 `err` 并记录结构化警告日志（`log.Printf`），禁止使用 `_ =`。
3. **100% 保持 HTTP JSON 契约**：所有重构仅发生在内部边界，对外路由路径、HTTP 状态码、JSON 字段命名与结构完全遵照 [03-api/01-http-api-contract.md](../03-api/01-http-api-contract.md)。

---

## 2. 外部客户端拆解与接口设计（M2 核心）

### 2.1 `PipelineClient`（拆解 `services/pipeline_client.go` 1,805L + `pipeline_client_apig.go` 384L）
将原 2,189 行包级函数按外部接口子域拆分至 `services/clients/pipeline/`：

| 目标文件 | 承担职责 | 对应原函数 |
| :--- | :--- | :--- |
| `client.go` | `Client` 接口定义、`HTTPClient` 实现、Config 注入、通用模板渲染与鉴权头装配 | 全局配置读取、Header 透传 |
| `operator.go` | `ResolveOperatorIdentifier`（注入用户查询仓储或回调，不直连全局 DB） | `ResolveOperatorIdentifier` |
| `checker.go` | 代码检查任务创建、更新、查询、名称解析、删除 | `buildCheckerTaskPayloadMap`、`createCheckerTaskStep`、`SyncUpdateCheckerTaskRemote`、`QueryCheckerTaskInfo`、`GetCheckerTaskName`、`SyncDeleteCheckerTaskRemote` |
| `scheme.go` | 执行方案抓取、创建、更新、级联删除、触发执行 | `FetchRemoteExecutionSchemes`、`createExecutionSchemeStep`、`SyncCreateExecutionSchemeRemote`、`SyncUpdateExecutionSchemeRemote`、`SyncDeleteExecutionSchemeRemote`、`SyncRunExecutionSchemeRemote` |
| `mr_binding.go` | MR 绑定抓取、创建、更新、删除（含 APIG 双轨分支统一收口） | `FetchRemoteMRBindings`、`CreateMRBindingStep`、`SyncUpdateMRBindingRemote`、`SyncDeleteMRBindingRemote` |
| `plan.go` | 每日构建执行计划抓取、创建、删除 | `FetchRemoteExecutionPlans`、`CreateExecutionPlanStep`、`SyncDeleteExecutionPlanRemote` |
| `repo_hook.go` | 流水线信息抓取、仓鉴权、分支查询、Webhook 检查/注册、仓设置更新 | `FetchRemotePipelineInfo`、`CheckRepoAuthorized`、`GetRepoBranchesRemote`、`CheckWebhookRegistered`、`RegisterWebhook`、`UpdateRepoSettings` |
| `apig.go` | APIG 规范分支实现（与 `TokenManager` 接口协作） | 原 `pipeline_client_apig.go` 全部函数 |

### 2.2 `CodeHubClient`（拆解 `services/codehub_client.go` 861L）
按 Git 平台资源域拆分至 `services/clients/codehub/`：

| 目标文件 | 承担职责 | 对应原函数 |
| :--- | :--- | :--- |
| `client.go` | `Client` 接口、配置注入（`CodeHub` + `GitPlatform`）、公共请求封装 | `InitGitPlatform`、公共请求模板 |
| `group.go` | 群组详情查询、子组拉取、群组下项目列表 | `GetRemoteGroupDetails`、`GetRemoteSubgroups`、`GetRemoteProjects` |
| `repo.go` | 远端建仓、仓详情、MR 设置、Tag 格式化 | `CreateRemoteRepo`、`GetRemoteRepoDetail`、`GetRemoteMrSetting`、`FormatTagList` |
| `branch.go` | 分支创建、删除、保护分支配置、分支计数与详情分页 | `CreateRemoteBranch`、`DeleteRemoteBranch`、`ConfigureBranchProtection`、`GetRemoteProjectBranchCount`、`GetRemoteBranchesDetail` |
| `mr.go` | 实时 MR 列表拉取 | `GetMrListFromGitRemote` |
| `acl.go` | 成员与权限下发、仓成员列表读取 | `ConfigureRemoteACL`、`GetRemoteRepoMembers`、`IsCommitter` |

### 2.3 其他客户端与后台队列结构体化（已收口至 `services/clients/` 与 `services/repo/`）
- `TokenManager`（`services/clients/token/manager.go`）：注入 `APIGConfig` 与 `*http.Client`，消除包级全局变量与 `GetAPIGHeaders` 对全局配置的直接依赖。
- `StarClient`（`services/clients/star/client.go`）：封装为结构体注入 `StarSmartSheet` 配置与 `*http.Client`。
- `BenchSyncClient`（`services/clients/bench/client.go`）：封装为结构体，通过 `BenchSyncStore` 写回 `bench_sync_status` 与 `bench_synced_at`，彻底解耦全局 `database.DB`。
- `GormPipelineStore`（`services/clients/pipeline/gorm_store.go`）：收口至 `services/clients/pipeline/`，实现 `pipeline.Store` 接口。
- `GroupSyncQueue`（`services/repo/group_sync_queue.go`）：封装为结构体，注入 `*gorm.DB`、`codehub.Client`、`bench.BenchSyncClient`、`BranchAuditor`，提供 `Start(ctx)`、`Stop()` 与 `Wait()` 优雅停机（接入 `main.go` `OnShutdown`）。

---

## 3. Repository 与 Service 层设计（M3 核心）

### 3.1 `repositories/` 接口划分（按领域聚合）
| 仓储文件 | 负责模型与核心职责 |
| :--- | :--- |
| `user_dept_repo.go` | `User`、`Department`、`Subsystem`（用户按 Email/ID 查询与自动注册同步、部门子树查询、产品/子系统字典查询） |
| `repo_repo.go` | `Repository`（只读代码仓镜像表多维筛选分页查询、按归一化 URL 映射、触发查询） |
| `pipeline_repo.go` | `PipelineGroup`、`Pipeline`、`ExecutionScheme`（含事务内最小负载调度、批量方案替换与关联 Preload） |
| `managed_group_repo.go` | `ManagedGroup`、`ManagedMemberAccess`（嵌套组树查询、递归隐藏、根组原子级联删除事务） |
| `managed_repo_repo.go` | `ManagedRepository`、`ManagedBranchMonitor`、`ManagedProtectedBranchRule`（多条件分页与排序、分支审计缓存更新、Bench 同步状态写回） |
| `approval_repo.go` | `ManagedRepoApproval`（审批单条件过滤与状态更新） |
| `compliance_repo.go` | `ComplianceBaseline`、`RepoComplianceReport`（默认基线初始化、报告保存与大盘统计聚合） |
| `committer_repo.go` | `ManagedCommitter`、`MergeGateLog`（Committer 多维筛选排序、Active 名单加载、门禁日志写入与分页/清理） |
| `mr_execution_repo.go` | `MrEvent`、`ExecutionReport`（Webhook 事件写入与分页、执行报告 Upsert 与 Dashboard 统计聚合） |

### 3.2 镜像四域子包与合规拆细清单（ADR-05 实施落地）

`services/` 与 `handlers/` 已进一步按四大业务域拆分为镜像子包（`auth` / `pipeline` / `repo` / `compliance`），并将大文件按职责拆细：

| 业务域 | `handlers/` 子包文件 | `services/` 子包文件 | 核心职责 |
| :--- | :--- | :--- | :--- |
| **`auth`** | `handler.go`、`auth.go`、`oauth_user.go`、`system_options.go` | `auth_service.go`、`system_options_service.go`、`oauth_token_manager.go` | 登录鉴权、SSO、用户态 CodeHub OAuth2、系统下拉字典 |
| **`pipeline`** | `handler.go`、`pipeline.go`、`pipeline_group.go`、`pipeline_sync.go`、`execution.go`、`languages.go`、`ci_repo.go`、`mr.go`、`webhook.go` | `pipeline_service.go`、`pipeline_sync_service.go`、`execution_scheme_service.go`、`execution_service.go`、`ci_repo_service.go`、`mr_service.go`、`mr_fetcher.go`、`languages.go` | 流水线组与节点编排、同步 Diff、执行方案、CI 关联仓触发、MR 看护与上报 |
| **`repo`** | `handler.go`、`repo.go`、`repo_sync.go`、`approval.go`、`committer.go`、`committer_sync.go`、`merge_gate.go` | `repo_service.go`、`group_service.go`、`group_sync_queue.go`、`branch_audit.go`、`approval_service.go`、`approval_reviewer_service.go`、`committer_service.go`、`merge_gate.go` | 被管组/仓治理、分支巡检、建仓/保护分支审批流、Committer 治理与 Merge Gate |
| **`compliance`** | `handler.go`、`baseline.go`、`audit.go`、`remediation.go`、`exemption.go` | `engine.go`、`baseline.go`、`exemption.go`、`report.go`、`scheduler.go`、`remediation.go`、`remediation_snapshot.go`、`remediation_plan.go`、`remediation_apply.go`、`remediation_rollback.go`、`remediation_init.go` | 合规基线、异步巡检调度、豁免管理、合规报告与三段式一键自愈/回滚 |

---

## 4. 统一横向规范（M3 收口 & ADR-05 公共层）

### 4.1 统一分页与 HTTP 辅助函数（`handlers/httpx/`）
原 `handlers/helpers.go` / `respond.go` / `pagination.go` 已统一抽离至 `handlers/httpx/`（导出 `ParsePagination`、`RespondServiceError`、`HandleSSOExpired`、`PrepareRequestHeaders`、`GetCurrentUserID`、`ExtractCallerBearerToken`、`RequireSuperAdmin`）：
- **双参数兼容**：优先读取 `page_size`，为空时回退读取 `pageSize`；
- **统一默认值与边界**：默认 `page = 1`，默认 `pageSize = 25`，上限 `100`（`GetUsers` 如前端大下拉传 `pageSize > 100` 且现网需兼容时，单独传 `maxPageSize = 1000` 选项以保持现网兼容）。

### 4.2 写接口操作审计全覆盖矩阵
目前全项目 62 个写路由（下线 2 个废弃写路由后剩 60 个，再扣除免密/回调与登录登出）中，仅有 `auth.go`、`pipeline.go`、`pipeline_group.go`、`pipeline_sync.go`、`managed_repo_sync.go` 部分接入了 `commonAudit.SetAuditContext`。M3 必须补齐以下**全部剩余写接口**的审计记录：

| 模块 | 必须补齐 `commonAudit.SetAuditContext` 的接口 |
| :--- | :--- |
| **代码仓触发与 Webhook** | `POST /api/repos/:id/trigger`、`POST /api/repos/:id/webhook` |
| **执行方案触发** | `POST /api/execution-schemes/:id/run` |
| **被管组与被管仓治理** | `POST /api/managed-groups`、`POST /api/managed-groups/:id/sync`、`POST /api/managed-groups/:id/toggle-hide`、`DELETE /api/managed-groups/:id`、`POST /api/managed-repos`、`POST /api/managed-repos/:id/branches`、`POST /api/managed-repos/:id/toggle-archive`、`POST /api/managed-repos/:id/toggle-hide`、`POST /api/managed-acl`、`POST /api/managed-repos/:id/branches_audit/trigger`、`POST /api/managed-repos/:id/branches_audit/notify`、`POST /api/managed-repos/:id/branches/cleanup` |
| **审批单流转** | `POST /api/managed-approvals`、`POST /api/managed-approvals/:id/approve`、`POST /api/managed-approvals/:id/reject` |
| **合规基线与巡检** | `PUT /api/managed-repos/compliance/baseline`、`POST /api/managed-repos/compliance/baselines`、`PUT /api/managed-repos/compliance/baselines/:id`、`DELETE /api/managed-repos/compliance/baselines/:id`、`POST /api/managed-repos/compliance/audit`、`POST /api/managed-repos/:id/compliance/audit`、`POST /api/managed-repos/:id/compliance/remote-check` |
| **Committer 与门禁日志** | `POST /api/managed-repos/committers`、`PUT /api/managed-repos/committers/:id`、`DELETE /api/managed-repos/committers/:id`、`POST /api/managed-repos/committers/:id/dismiss`、`POST /api/managed-repos/committers/:id/reactivate`、`POST /api/managed-repos/committers/sync`、`DELETE /api/managed-repos/merge-gate-logs` |
