# ADR-05：后端 `handlers` 与 `services` 按粗粒度业务域子包化重组

- **状态**：已采纳并实施 (Accepted & Implemented)
- **日期**：2026-12-10
- **关联文档**：[ADR-02](./02-backend-three-layer-di-refactoring.md) · [01-system-architecture.md](../02-design/01-system-architecture.md) · [02-backend-di-and-clients.md](../02-design/02-backend-di-and-clients.md) · [01-http-api-contract.md](../03-api/01-http-api-contract.md)

---

## 1. 背景与现状诊断

在 [ADR-02](./02-backend-three-layer-di-refactoring.md) 完成全面三层依赖注入（`Repository -> Service -> Handler`）改造与多轮业务迭代后，后端主要目录的实际体量（2026-12-10 统计）如下：

| 目录 | 实现文件数 | 实现行数 (LOC) | 测试文件数 | 测试行数 (LOC) | 总行数 | 现状评估 |
| :--- | :---: | :---: | :---: | :---: | :---: | :--- |
| `models/` | 10 | 1,427 | 0 | 0 | 1,427 | **平铺合理**，继续保持 |
| `repositories/` | 12 | 2,672 | 2 | 692 | 3,364 | **平铺合理**，统一由 `Store` 聚合 |
| `handlers/` | 23 | 3,656 | 15 | 4,184 | 7,840 | **接近临界点**，依赖边界与文件组织失焦 |
| `services/`（不含 `clients/`） | 29 | 14,828 | 19 | 6,854 | 21,682 | **核心痛点**，体量过大且业务/设施混杂 |

随着业务持续演进，当前全平铺策略暴露出 4 类真实工程问题：

1. **`services/` 体量过重且领域服务与基础设施客户端混杂**：
   - 外部客户端目录 `services/clients/` 已经存在 `codehub/` 与 `pipeline/`，但 `star_client.go`（161 行）、`bench_sync_client.go`（659 行）、`token_manager.go`（138 行）以及 `gorm_pipeline_store.go`（132 行）仍平铺在 `services/` 根目录，客户端收口不彻底。
   - 合规域体量远超其余模块：`compliance_engine.go`（1,681 行）+ `compliance_remediation.go`（2,181 行）+ `compliance_scheduler.go`（939 行）实现代码达 4,801 行，加上 3 个配套测试文件（3,492 行）合计 **8,293 行**，占整个 `services/` 根目录近 40%；若计入 `handlers/compliance.go`（665 行）及 4 个测试文件（965 行），合规模块总计 **9,923 行**。
2. **`handlers/` 单一上帝结构体与域前缀割裂**：
   - [handlers/handlers.go](../../handlers/handlers.go) 中所有 23 个文件的方法都挂在同一个 `*Handlers` 上，均可直接访问 `*services.Container` 内的全部 20+ 服务，包内缺少编译期的依赖隔离。
   - 同样归属代码仓治理的 Handler 命名割裂：有的带 `managed_` 前缀（`managed_repo.go`、`managed_approval.go`、`managed_committer.go`），有的不带（`compliance.go`、`committer_sync.go`、`merge_gate.go`），在目录树中散落各处。
   - `handlers/compliance.go` 单文件已膨胀至 665 行（28 个函数），配套散落 4 个测试文件。
3. **历史命名造成 `repo` vs `managed_repo` 语义歧义**：
   - `handlers/repo.go`（169 行）与 `services/repo_service.go`（382 行）虽然叫 `repo`，但实际仅服务于前端「流水线配置（`/repos`）」视图（见 [frontend/src/menu.ts](../../frontend/src/menu.ts)），承载的是**流水线关联代码仓**的查询、触发构建、最新执行日志、分支与 Webhook 注册；真正全生命周期的「代码仓治理与管控」反倒被迫带上了 `managed_` 修饰词。
4. **切忌按 HTTP URL Path 机械分包**：
   - 审视 [handlers/routes.go](../../handlers/routes.go) 可知，同一 URL 前缀 `/api/managed-repos/*` 下混杂了 **5 个不同子域**（被管仓 CRUD、分支巡检、合规基线与自愈、Committer 管理、Merge Gate 日志）；而同一业务域（如 Merge Gate）又横跨免密路径 `/api/merge-gate/*` 与管理态路径 `/api/managed-repos/merge-gate-logs`，OAuth 授权同样跨越免密回调 `/api/codehub/oauth/callback` 与登录态 `/api/codehub/oauth/*`。按 URL Path 机械切分会产生巨型杂烩目录并撕裂高内聚业务。

---

## 2. 架构决策

### D1：边界划定——分层保留平铺，双层镜像拆包

1. **`models/`、`repositories/`、`database/`、`utils/` 保持单包平铺不变**：体量克制（1,400~3,300 行），且 `repositories.Store` 与 `models` 的跨表关联天然需要共享包内模型，强行拆分收益为负。
2. **`services/` 与 `handlers/` 采用「镜像四域子包 + 极薄根门面」架构**：
   - `services/` 根包仅保留 `container.go` 作为装配门面（及容器级集成测试），内部按四大业务域拆分为独立子包，同时将全部三方客户端下沉至 `services/clients/`、领域错误收敛至 `services/svcerr/`。
   - `handlers/` 根包仅保留聚合门面 `handlers.go`、三层鉴权路由树 `routes.go`（`pub` / `authed` / `admin`）与全路由契约集成测试，内部按镜像四大业务域拆分为独立子包，并将共享响应/分页/上下文辅助函数抽出为 `handlers/httpx/`。
   - `main.go` 入口调用方式基本保持不变（仍为 `services.NewContainer(...)` 与 `handlers.New(...)` / `handlers.RegisterRoutes(...)`）。

---

### D2：四大业务域命名与以 `repo` 替代 `managed` 的专项决策

四大业务域统一采用简短、无冗余修饰的 Go 领域名词：**`auth`**、**`pipeline`**、**`repo`**、**`compliance`**。

#### 为何弃用 `managed` 而采用 `repo`？

1. **消除 `managed` 的形容词模糊性与 Go stutter**：
   - `managed` 是被动分词/形容词，不能准确表达业务边界；若按 `services/managed` 建包，包内结构体若保留 `ManagedRepoService` 会触发 `managed.ManagedRepoService` 的典型 Go naming stutter（命名口吃），去掉前缀变成 `managed.RepoService` 则表意更弱（"被管理的.仓库服务"）。
2. **还原两类“仓”的真实产品语义**：
   - 原 `handlers/repo.go` + `services/repo_service.go` 实质是「流水线配置（`/repos`）」下的**CI 关联仓触发与 Webhook 视图**（查询 `code_repositories`、手动触发流水线、查看最近日志、获取/注册仓 Webhook、拉取远端分支），在业务域上明确隶属于 `pipeline` 域。将其迁入 `pipeline` 域并重命名为 `ci_repo.go` / `ci_repo_service.go`（结构体 `CIRepoService`）后，职责立刻清晰。
   - 腾出正统的 **`repo`** 包名给真正的代码仓资产与治理域（代码仓大盘、嵌套组与异步同步队列、分支健康审计、建仓审批流与独立审核人配置、Committer 名单同步与治理、Merge Gate 合入门禁）。
   - 包内导出符号同步去 stutter，形成清晰可读的调用表达：
     - `repo.RepoService`（原 `ManagedRepoService`）
     - `repo.GroupService`（原 `ManagedGroupService`）
     - `repo.GroupSyncQueue`
     - `repo.BranchAuditor` / `repo.GormBranchAuditor`
     - `repo.ApprovalService`（原 `ManagedApprovalService`）
     - `repo.ApprovalReviewerService`
     - `repo.CommitterService`
     - `repo.MergeGateService` / `repo.MergeGateEngine` / `repo.CommitterCache`
3. **Committer 与 Merge Gate 暂归 `repo` 域的考量**：
   - `committer_service.go`（646 行）+ `merge_gate.go`（187 行）合计仅 833 行实现代码（对应 Handler 共 387 行），且两者强耦合（`CommitterService` 维护 `CommitterCache` 供 `MergeGateEngine` 做合入拦截，均围绕仓库准入与仓级 Committer 管控）。暂归 `repo` 域可避免出现只有 1~2 个文件的碎片化小包；是否单拆第 5 个域（如 `committer` 或 `gate`）作为评审开放议题交架构师拍板。

---

### D3：依赖拓扑 DAG 与四处跨领域解耦契约

经对当前全部 `services/*.go` 与 `handlers/*.go` 做静态符号引用扫描，确认 **`handlers/` 各域依赖天然 100% 正交**，而 `services/` 跨四大业务域的引用**仅有以下 4 处**，全部通过 Go 惯用的「消费者定义窄接口（Consumer-defined Narrow Interface）」或下沉共享 DTO 彻底解耦：

```mermaid
flowchart TD
    Main["main.go"] --> HRoot["handlers (根门面: 组合与三层路由分发)"]
    Main --> SRoot["services (根门面: Container 装配)"]

    HRoot --> HAuth["handlers/auth"]
    HRoot --> HPipe["handlers/pipeline"]
    HRoot --> HRepo["handlers/repo"]
    HRoot --> HComp["handlers/compliance"]

    HAuth --> HTTPX["handlers/httpx"]
    HPipe --> HTTPX
    HRepo --> HTTPX
    HComp --> HTTPX

    HAuth --> SAuth["services/auth"]
    HPipe --> SPipe["services/pipeline"]
    HRepo --> SRepo["services/repo"]
    HComp --> SComp["services/compliance"]

    SRoot --> SAuth
    SRoot --> SPipe
    SRoot --> SRepo
    SRoot --> SComp

    SAuth --> Shared["models + repositories + services/svcerr + utils"]
    SPipe --> Shared
    SRepo --> Shared
    SComp --> Shared

    SAuth --> Clients["services/clients (codehub, pipeline, star, bench, token)"]
    SPipe --> Clients
    SRepo --> Clients
    SComp --> Clients
```

> **结构约束**：Layer 1 的四个业务域子包（`services/auth`、`services/pipeline`、`services/repo`、`services/compliance`）彼此之间 **0 互相 `import`**，仅通过 `services/container.go` 装配接口实现，编译器层面保证严格 DAG、零循环依赖。

#### 四处跨领域耦合的精确解耦方案

| 序号 | 现状跨文件引用 | 归属调整与解耦方式 | 精确接口 / 类型签名 |
| :---: | :--- | :--- | :--- |
| **1** | `compliance_scheduler.go` 调用 `BranchAuditor.AuditAllReposBranches` | `branch_audit.go` 归入 `services/repo/`；`services/compliance/scheduler.go` 本地定义消费端单方法接口 `BranchAuditor`，由 `Container` 注入 `repo.GormBranchAuditor` | `type BranchAuditor interface { AuditAllReposBranches(ctx context.Context) }` |
| **2** | `compliance_remediation.go` 持有 `*OAuthTokenManager` 并调用 `Enabled()` 与 `ResolveAccessToken(...)` | `oauth_token_manager.go` 归入 `services/auth/`；`services/compliance/` 本地定义消费端 2 方法接口 `OAuthTokenResolver`；同时将 `ErrOAuthUnavailable` 哨兵定义下沉至 `services/svcerr/errors.go`（`auth.ErrOAuthUnavailable` 保持同名转发），确保 `services/compliance` 零跨包引用 `services/auth` | `type OAuthTokenResolver interface { Enabled() bool; ResolveAccessToken(ctx context.Context, userID uint) (token, source string, err error) }`<br>⚠️ **`container.go` 装配防坑**：仅当 `oauthMgr != nil` 时调用 `SetOAuthTokenResolver(oauthMgr)`，严禁将 `(*auth.OAuthTokenManager)(nil)` 直接赋给接口，规避 Go typed-nil 陷阱 |
| **3** | `managed_approval_service.go` 依赖接口 `BaselineInitializer`（原定义在 `compliance_remediation.go`） | 将 `BaselineInitializer` 接口定义**下沉至消费者** `services/repo/approval_service.go`；`compliance.ComplianceRemediationService`（或 `compliance.RemediationService`）隐式实现 | `type BaselineInitializer interface { EnsureProtectedBranchTwoStep(ctx context.Context, projectID, branchName string) error; InitializeSafeBaselineForNewRepo(ctx context.Context, repo *models.ManagedRepository, operatorID uint) (string, error) }` |
| **4** | `committer_service.go` 复用 `system_options_service.go` 中定义的 `DeptOptionItem` | 将纯数据传输结构体 `DeptOptionItem` 上移至 `models/shared.go`，`services/auth` 与 `services/repo` 共同引用 `models.DeptOptionItem` | `models.DeptOptionItem`（字段与 JSON Tag 100% 不变） |

---

### D4：全量目录与文件映射表

#### 4.1 `services/` 映射（29 实现文件 + 19 测试文件 + 共享测试基座）

| 目标包 | 原文件 (`services/...`) | 目标文件 | 说明 / 核心类型 |
| :--- | :--- | :--- | :--- |
| **根包 `services/`** | `container.go` | `container.go` | 瘦身为纯 DI 装配与生命周期门面（`Container` / `ContainerOptions` / `NewContainer`） |
| **根包 `services/`** | `types.go` | *(移除)* | 原类型别名不再跨包中转，各子包按需直引 `services/clients/codehub` |
| **根包 `services/`** | `container_tls_test.go`<br>`domain_services_test.go`<br>`testmain_test.go` | *(留在根包)* | 容器级装配、TLS、跨领域集成测试继续在根包守护全局行为 |
| **`internal/testutil`** | `test_helpers_test.go` | `internal/testutil/db.go` | 将 `SetupIsolatedTestDB(t, prefix)` 提升为公共测试辅助函数，供所有子包复用 |
| **`services/svcerr`** | `errors.go` | `errors.go` | `ServiceError`、`NewServiceError`、`WrapServiceError`、`AsServiceError` |
| **`services/clients/pipeline`** | `gorm_pipeline_store.go` | `gorm_store.go` | 与现有 `services/clients/pipeline/` 内 `client.go`、`apig.go` 等客户端实现归并 |
| **`services/clients/star`** | `star_client.go`<br>`star_client_test.go` | `client.go`<br>`client_test.go` | `StarClient`、`NewStarClient`、`StarCommitterData`、`ExtractEmployeeDigits` |
| **`services/clients/bench`** | `bench_sync_client.go`<br>`bench_sync_client_test.go` | `client.go`<br>`client_test.go` | `BenchSyncClient`、`HTTPBenchSyncClient`、`BenchSyncStore`、`NewGormBenchSyncStore` |
| **`services/clients/token`** | `token_manager.go`<br>`token_manager_test.go` | `manager.go`<br>`manager_test.go` | `TokenManager`、`NewTokenManager`、`APIGTokenResponse`（APIG 服务间令牌管理） |
| **`services/auth`** | `auth_service.go`<br>`system_options_service.go`<br>`oauth_token_manager.go`<br>`oauth_token_manager_test.go` | `auth_service.go`<br>`system_options_service.go`<br>`oauth_token_manager.go`<br>`oauth_token_manager_test.go`<br>`testmain_test.go` | `AuthService`、`SystemOptionsService`、`OAuthTokenManager`（用户态 CodeHub OAuth2 授权与加解密刷新） |
| **`services/pipeline`** | `pipeline_service.go`<br>`pipeline_sync_service.go`<br>`execution_scheme_service.go`<br>`execution_service.go`<br>`repo_service.go`<br>`mr_service.go`<br>`mr_fetcher.go`<br>`languages.go`<br>`pipeline_group_test.go`<br>`pipeline_sync_service_test.go`<br>`execution_scheme_service_test.go`<br>`mr_service_test.go`<br>`mr_fetcher_test.go`<br>`languages_test.go` | `pipeline_service.go`<br>`pipeline_sync_service.go`<br>`execution_scheme_service.go`<br>`execution_service.go`<br>`ci_repo_service.go`<br>`mr_service.go`<br>`mr_fetcher.go`<br>`languages.go`<br>`pipeline_group_test.go`<br>`pipeline_sync_service_test.go`<br>`execution_scheme_service_test.go`<br>`mr_service_test.go`<br>`mr_fetcher_test.go`<br>`languages_test.go`<br>`testmain_test.go` | `PipelineService`、`PipelineSyncService`、`ExecutionSchemeService`、`ExecutionService`、`CIRepoService`（原 `RepoService`）、`MRService`、`LanguageService` |
| **`services/repo`** | `managed_repo_service.go`<br>`managed_group_service.go`<br>`group_sync_queue.go`<br>`branch_audit.go`<br>`managed_approval_service.go`<br>`approval_reviewer_service.go`<br>`committer_service.go`<br>`merge_gate.go`<br>`group_sync_test.go`<br>`merge_gate_test.go` | `repo_service.go`<br>`group_service.go`<br>`group_sync_queue.go`<br>`branch_audit.go`<br>`approval_service.go`<br>`approval_reviewer_service.go`<br>`committer_service.go`<br>`merge_gate.go`<br>`group_sync_test.go`<br>`merge_gate_test.go`<br>`testmain_test.go` | `RepoService`、`GroupService`、`GroupSyncQueue`、`BranchAuditor`、`ApprovalService`、`ApprovalReviewerService`、`CommitterService`、`MergeGateService`、`MergeGateEngine`、`CommitterCache` |
| **`services/compliance`** | `compliance_engine.go`<br>`compliance_scheduler.go`<br>`compliance_remediation.go`<br>`compliance_engine_test.go`<br>`compliance_scheduler_test.go`<br>`compliance_remediation_test.go` | 详见 D5 同包内拆细方案：<br>`engine.go`、`baseline.go`、`exemption.go`、`report.go`、<br>`scheduler.go`、<br>`remediation.go`、`remediation_snapshot.go`、`remediation_plan.go`、`remediation_apply.go`、`remediation_rollback.go`、`remediation_init.go`<br>`*_test.go` + `testmain_test.go` | `ComplianceService`、`ComplianceScheduler`、`RemediationService`（或保留 `ComplianceRemediationService` 别名） |

---

#### 4.2 `handlers/` 映射（23 实现文件 + 15 测试文件）

每个业务域子包内定义独立的 `Handler` 结构体（**仅注入本域所需 Service**）以及 `RegisterRoutes(pub, authed, admin *gin.RouterGroup)`；根包 `handlers/routes.go` 统一挂载全局鉴权中间件并构造 `pub` / `authed` / `admin` 三个路由组传入各子包。

| 目标包 | 原文件 (`handlers/...`) | 目标文件 | 注入依赖（彻底隔离上帝容器） | 配套测试文件归属 |
| :--- | :--- | :--- | :--- | :--- |
| **根包 `handlers/`** | `handlers.go`<br>`routes.go` | `handlers.go`<br>`routes.go` | 组合 4 个子包 `Handler`，创建 `pub` / `authed` / `admin` 路由组并委派 `RegisterRoutes` | **全路由集成与契约测试留在根包**：<br>`contract_baseline_test.go`、`audit_and_pagination_test.go`、`dept_subtree_test.go`、`arch_options_test.go`、`testmain_test.go` |
| **`handlers/httpx`** | `respond.go`<br>`helpers.go`<br>`pagination.go` | `respond.go`<br>`helpers.go`<br>`pagination.go` | 仅依赖 `services/svcerr` + `utils` + `code-common/backend/auth` | 导出 `RespondServiceError`、`HandleSSOExpired`、`ParsePagination`、`PrepareRequestHeaders`、`GetCurrentUserID`、`ExtractCallerBearerToken`、`RequireSuperAdmin` |
| **`handlers/auth`** | `auth.go`<br>`oauth_user.go`<br>`system_options.go` | `handler.go` *(新)*<br>`auth.go`<br>`oauth_user.go`<br>`system_options.go` | `*auth.AuthService`<br>`*auth.SystemOptionsService`<br>`*auth.OAuthTokenManager`<br>`*models.Config`、`*commonAuth.StateStore` | `oauth_user_test.go` + `testmain_test.go` |
| **`handlers/pipeline`** | `pipeline.go`<br>`pipeline_group.go`<br>`pipeline_sync.go`<br>`execution.go`<br>`languages.go`<br>`repo.go`<br>`mr.go`<br>`webhook.go` | `handler.go` *(新)*<br>`pipeline.go`<br>`pipeline_group.go`<br>`pipeline_sync.go`<br>`execution.go`<br>`languages.go`<br>`ci_repo.go`<br>`mr.go`<br>`webhook.go` | `*pipeline.PipelineService`<br>`*pipeline.ExecutionSchemeService`<br>`*pipeline.PipelineSyncService`<br>`*pipeline.ExecutionService`<br>`*pipeline.LanguageService`<br>`*pipeline.CIRepoService`<br>`*pipeline.MRService`<br>`*models.Config` | `execution_test.go`、`pipeline_group_test.go` + `testmain_test.go` |
| **`handlers/repo`** | `managed_repo.go`<br>`managed_repo_sync.go`<br>`managed_approval.go`<br>`managed_committer.go`<br>`committer_sync.go`<br>`merge_gate.go` | `handler.go` *(新)*<br>`repo.go`<br>`repo_sync.go`<br>`approval.go`<br>`committer.go`<br>`committer_sync.go`<br>`merge_gate.go` | `*repo.RepoService`<br>`*repo.GroupService`<br>`*repo.ApprovalService`<br>`*repo.ApprovalReviewerService`<br>`*repo.CommitterService`<br>`*repo.MergeGateService` | `managed_approval_workflow_test.go`（可重命名为 `approval_workflow_test.go`）、`managed_committer_test.go`、`managed_repo_sync_test.go` + `testmain_test.go` |
| **`handlers/compliance`** | `compliance.go` (665 行) | `handler.go` *(新)*<br>`baseline.go`<br>`audit.go`<br>`remediation.go`<br>`exemption.go` | `*compliance.ComplianceService`<br>`*compliance.ComplianceScheduler`<br>`*compliance.RemediationService` | `compliance_test.go`、`compliance_job_test.go`、`compliance_phase3_test.go`、`compliance_remediation_test.go` + `testmain_test.go` |

#### 路由委派机制示意（`handlers/routes.go`）

```go
func RegisterRoutes(r *gin.Engine, h *Handlers) {
    pub := r.Group("/api")

    authed := r.Group("/api")
    authed.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
        JWTSecretGetter: func() string { return h.cfg.Auth.JWTSecret },
        DB:              h.authDB,
        MergeDBRoles:    true,
        OnUserNotFound:  authhandler.ProvisionPipelineUser,
        OnUserSynced:    authhandler.SyncPipelineUser,
    }))

    admin := authed.Group("")
    admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))

    h.Auth.RegisterRoutes(pub, authed, admin)
    h.Pipeline.RegisterRoutes(pub, authed, admin)
    h.Repo.RegisterRoutes(pub, authed, admin)
    h.Compliance.RegisterRoutes(pub, authed, admin)
}
```

> 注：该方式把三层安全策略（免密 / 登录态 / `pipeline_admin`）集中在根包 `handlers/routes.go` 强制声明，各子包只需将具体路径注册到正确的 `pub`、`authed` 或 `admin` 分组中，兼顾“全局安全审计一眼可见”与“业务域路由内聚维护”。

---

### D5：Phase 4——`compliance` 超大文件同包内拆细方案

针对最庞大的合规域，在包拆分的同时对其大文件按内聚职责拆细（纯同包内文件切分，不新增跨包接口）：

#### 1. `handlers/compliance/`（原 665 行，28 个函数）

| 目标文件 | 承担职责 | 归属 Handler 方法 |
| :--- | :--- | :--- |
| `handler.go` | 构造器与 `RegisterRoutes` | `NewHandler`、`RegisterRoutes` |
| `baseline.go` | 全局/自定义基线 CRUD 与默认规则 | `GetGlobalComplianceBaseline`、`UpdateGlobalComplianceBaseline`、`GetComplianceBaselines`、`GetComplianceBaseline`、`CreateComplianceBaseline`、`UpdateComplianceBaseline`、`DeleteComplianceBaseline`、`GetDefaultComplianceRules` |
| `audit.go` | 巡检任务、报告查询、历史与远端检查 | `TriggerComplianceAudit`、`GetComplianceAuditJob`、`GetActiveComplianceAuditJob`、`CancelComplianceAuditJob`、`TriggerSingleRepoComplianceAudit`、`ListComplianceReports`、`GetRepoComplianceHistory`、`GetRepoComplianceReport`、`GetManagedDashboardStats`、`TriggerRepoRemoteProtectionCheck` |
| `remediation.go` | 单仓/批量自愈 Plan、Apply、Rollback 与日志 | `PlanRepoComplianceRemediation`、`ApplyRepoComplianceRemediation`、`RollbackRepoComplianceRemediation`、`ListRepoComplianceRemediationLogs`、`BatchPlanComplianceRemediation`、`BatchApplyComplianceRemediation` |
| `exemption.go` | 合规豁免规则管理与有效期解析 | `parseExemptionExpiresAt`、`ListRepoComplianceExemptions`、`CreateRepoComplianceExemption`、`DeleteRepoComplianceExemption` |

#### 2. `services/compliance/`（原 4,801 行实现）

| 原文件 | 目标文件 | 职责边界 |
| :--- | :--- | :--- |
| `compliance_engine.go` (1,681 行) | `engine.go` | `ComplianceService` 结构体与构造、认证失败缓存、单仓/全量巡检执行与规则评估引擎 |
| 同上 | `baseline.go` | 默认基线初始化、基线 CRUD 与仓库生效基线解析（`ResolveBaselineForRepo`） |
| 同上 | `exemption.go` | 操作权限判断（`CanOperateRepoCompliance`）与豁免规则 CRUD |
| 同上 | `report.go` | 最新报告分页列表、历史趋势、管控看板统计与远端保护状态检查 |
| `compliance_remediation.go` (2,181 行) | `remediation.go` | `RemediationService` 结构体、请求/快照 DTO、用户身份解析与仓级互斥锁（`acquireRepoLock`） |
| 同上 | `remediation_snapshot.go` | 远端无凭据快照采集（`captureSnapshot`）与前置预检（`collectPreflightInfo`） |
| 同上 | `remediation_plan.go` | 单仓与批量 `Plan` / `BatchPlan`、规则差异比对（`buildPlanItems`） |
| 同上 | `remediation_apply.go` | 单仓与批量 `Apply` / `BatchApply`、逐项执行与 Merge Gate 修复 |
| 同上 | `remediation_rollback.go` | `Rollback` 幂等回滚编排、Merge Gate 回滚与修复日志查询（`ListLogs`） |
| 同上 | `remediation_init.go` | 审批建仓保护分支两步初始化（`EnsureProtectedBranchTwoStep`）与新仓安全基线初始化（`InitializeSafeBaselineForNewRepo`） |
| `compliance_scheduler.go` (939 行) | `scheduler.go` | 定时巡检任务调度器、并发作业状态机与漂移告警 |

---

### D6：测试体系与现网零破坏红线

1. **测试基座统一**：
   - 将 `SetupIsolatedTestDB` 迁至 `internal/testutil/db.go`，避免各业务子包重复复制建库辅助函数。
   - 凡包含数据库集成测试的子包（`services/auth`、`services/pipeline`、`services/repo`、`services/compliance`、`handlers/auth`、`handlers/pipeline`、`handlers/repo`、`handlers/compliance` 及各自根包）均放置 12 行标准 `testmain_test.go`（调用 `testdb.RunMain(m)`）。
2. **现网零破坏铁律（Zero-Breaking Contract）**：
   - 全部 HTTP URL 路径（含历史 `/api/repos/*`、`/api/managed-repos/*`、`/api/merge-gate/*`、`/api/v1/report/*`）、HTTP Method、鉴权层级、操作审计上下文（`commonAudit.SetAuditContext`）、请求/响应 JSON 字段（含历史拼写与大小写风格）以及 PostgreSQL 表名与列定义 **100% 保持不变**。
   - 根包 `handlers/contract_baseline_test.go` 与 `handlers/audit_and_pagination_test.go` 作为全链路契约守门员，必须在每个重构阶段无修改或仅做构造器适配后 100% 通过。

---

## 3. 备选方案与权衡

### 3.1 总体组织方式对比

| 方案 | 具体做法 | 优点 | 缺点与风险 | 结论 |
| :--- | :--- | :--- | :--- | :--- |
| **A. 仅统一文件前缀，保持平铺** | 不新建子包，只把 `handlers/` 和 `services/` 文件名按前缀改名并拆分大文件 | 零跨包导出噪音，测试夹具无需迁移 | 仍共享上帝 `*Handlers` 与 `services/` 混杂根包，无法编译期隔离域依赖 | 放弃 |
| **B. 镜像四域粗粒度子包 + `clients` 收口 + `compliance` 拆细** | 本 ADR 方案（`auth` / `pipeline` / `repo` / `compliance`） | 编译期强制单向 DAG、彻底消除上帝 Handler、目录映射清晰、兼顾重构成本 | 需补 `svcerr`/`httpx` 及 3 处消费者接口，约 34 个测试文件需迁包并补 `testmain_test.go` | **采纳** |
| **C. 按 HTTP URL Path 机械分包** | 如按 `/api/managed-repos` 建单一巨包 | 看似与路由字符串一致 | `/api/managed-repos` 下混杂 5 种业务且割裂 Merge Gate / OAuth，严重违背高内聚 | 放弃 |
| **D. 重度垂直切片（`internal/modules/<domain>/{handler,service,repo}`）** | 连同 `repositories/` 和 `models/` 一并纵向切开 | 域级物理隔离最彻底 | 当前 `Compliance` 跨读 7 张表、`Approvals` 联动多组仓模型，强切会产生大量反腐层与胶水代码 | 放弃（过度设计） |

### 3.2 `repo` 域命名与边界权衡

| 备选命名 / 边界 | 优点 | 缺点 | 结论 |
| :--- | :--- | :--- | :--- |
| `services/managed` + `handlers/managed` | 与旧前缀 `managed_*` 一致，搜索替换简单 | 形容词做包名不符合 Go 规范，易引发 `managed.ManagedRepoService` 口吃 | 放弃 |
| `services/repogov` + `handlers/repogov` | 显式表达“代码仓治理” | 略显生僻冗长，不如名词 `repo` 简洁 | 备选 |
| **`services/repo` + `handlers/repo`**（同时将 CI 关联仓更名为 `CIRepo` 归入 `pipeline`） | 语义纯正、Go 命名自然（`repo.RepoService`、`repo.ApprovalService`），彻底理顺两类仓的命名冲突 | 需明确区分 `pipeline.CIRepoService` 与 `repo.RepoService` | **采纳** |
| **是否把 Committer + Merge Gate 单拆第 5 域（`committer` 或 `gate`）** | `repo` 域边界更聚焦于仓/组/分支/审批生命周期 | 新增包仅有 2 个 Service（833 行），且与仓治理强关联 | **待架构师评审拍板** |

---

## 4. 分阶段实施路线与门禁（Phase 1 ~ Phase 5）

采用「自底向上、每步可编译全绿独立提交」的渐进策略，确保每阶段均可随时安全回退：

| 阶段 | 核心任务 | 前置依赖 | 阶段退出门禁（硬性要求） |
| :--- | :--- | :--- | :--- |
| **Phase 1：公共底座与 Clients 收口** | 1. 新建 `services/svcerr/`（迁入 `errors.go`）<br>2. 将 `DeptOptionItem` 迁至 `models/shared.go`<br>3. 将 `SetupIsolatedTestDB` 迁至 `internal/testutil/db.go`<br>4. 将 `star_client`、`bench_sync_client`、`token_manager`、`gorm_pipeline_store` 迁入 `services/clients/{star,bench,token,pipeline}` | 本 ADR 评审通过 | `gofmt` 零差异、`go vet ./...` 零告警、`TEST_DB_DSN=... go test -count=1 ./...` 0 SKIP 全绿 |
| **Phase 2：`services/` 四大业务域迁出** | 1. 迁出 `services/auth`、`services/pipeline`、`services/repo`、`services/compliance`<br>2. 落地 3 处消费者窄接口（`BranchAuditor`、`OAuthTokenResolver`、`BaselineInitializer`）<br>3. `services/container.go` 改为纯装配门面并移除 `types.go`<br>4. 同步更新 `handlers/` 中的引用类型 | Phase 1 完成 | 同上 + 验证各业务子包互不 import（`go list -f '{{.Imports}}' ./services/...`） |
| **Phase 3：`handlers/` 公共层与四域迁出** | 1. 抽出 `handlers/httpx/`<br>2. 迁出 `handlers/auth`、`handlers/pipeline`、`handlers/repo`、`handlers/compliance`（不含结构重写，保持行为一致）<br>3. `handlers/handlers.go` 与 `handlers/routes.go` 改为组合 + `pub`/`authed`/`admin` 委派注册<br>4. 迁移对应域单测，根包保留契约与审计全路由测试 | Phase 2 完成 | 同上 + `contract_baseline_test.go` 与 `audit_and_pagination_test.go` 100% 通过 |
| **Phase 4：`compliance` 超大文件同包拆细** | 1. 按 D5 将 `handlers/compliance` 拆为 5 个小文件<br>2. 将 `services/compliance` 的 `engine` 与 `remediation` 拆分为 10 个职责内聚文件 | Phase 3 完成 | 同上 + 测试覆盖无遗漏、`make backend` 编译通过 |
| **Phase 5：架构文档回写与终验** | 1. 同步更新 `01-system-architecture.md` 与 `02-backend-di-and-clients.md` 中的包结构图与路径引用<br>2. 全量执行 `make test`、`make lint`、`make build` | Phase 4 完成 | 全门禁全绿、零遗留引用与零工作区脏文件 |

---

## 5. 架构师评审检视清单（Open Questions）

请架构师团队在评审时重点确认以下 5 项设计决策，确认后即可将本 ADR 状态更新为 `已采纳 (Accepted)` 并启动实施：

1. **Domain 粒度（4 域 vs 5 域）**：`Committer`（646 行）与 `Merge Gate`（187 行）是合并归入 `repo` 域，还是单独拆出第 5 个域 `gate`（或 `committer`）？
2. **`pipeline` 域内原 `repo_service.go` 的重命名**：更名为 `CIRepoService`（`ci_repo_service.go`）是否准确，还是更倾向 `PipelineRepoService` / `BoundRepoService`？
3. **根包 `services/` 是否保留过渡期类型别名**：本方案建议直接让调用方引用子包类型（如 `repo.RepoService`）并删除 `services/types.go`，避免双入口心智负担；确认无外部 Go 仓库直接 `import "code-pipeline/services"` 依赖旧符号名。
4. **双 Token 设施边界**：`services/clients/token`（APIG 服务间网关令牌）与 `services/auth/oauth_token_manager.go`（用户态 CodeHub OAuth2 凭证生命周期）分别归入客户端层与认证业务域，该切分是否符合团队对“基础设施 vs 领域凭证”的界定？
5. **Phase 4 `compliance` 拆细粒度**：`services/compliance/` 拆分为 `engine` / `baseline` / `exemption` / `report` / `scheduler` / `remediation_{snapshot,plan,apply,rollback,init}` 共 11 个文件是否适中，有无需要合并或调整的边界？
