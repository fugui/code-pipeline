# 系统总览架构 (`01-system-architecture`)

本文档描述 `code-pipeline` 在重整与三层 DI 改造后的整体运行时架构、双模部署拓扑、生命周期管理及质量门禁体系。

---

## 1. 系统定位与双模拓扑

`code-pipeline` 是 CodeBench 平台下负责**持续构建流水线编排、三方 CI/CD 与代码检查双向联动、MR 实时看护、被管代码仓治理、Committer Merge Gate 门禁及仓库合规巡检**的子系统。

```mermaid
flowchart LR
    Portal["code-bench Portal 宿主<br/>(Module Federation Host)"] -->|加载 ./App 与 ./menu| FE["code-pipeline 前端<br/>(React 18 + Vite 5 + Vanilla CSS)"]
    Browser["独立访问浏览器 (/pipeline/*)"] -->|单二进制 embed 静态资源| Server
    FE -->|"/pipeline/api/* 或 /api/* (JWT)"| Server["code-pipeline 后端<br/>(code-common/backend/server.Run)"]

    subgraph Backend["code-pipeline Go 服务（ADR-05 四域镜像子包）"]
        MW["Audit & Auth 中间件链"] --> Handlers["handlers 根门面 (handlers.go + routes.go)<br/>→ handlers/{auth,pipeline,repo,compliance} + handlers/httpx"]
        Handlers --> Services["services 根门面 (container.go)<br/>→ services/{auth,pipeline,repo,compliance} + services/svcerr"]
        Services --> Repos["repositories (Store 聚合 GORM 数据访问层)"]
        Services --> Clients["services/clients/{codehub,pipeline,star,bench,token}"]
    end

    Repos -->|共享 PostgreSQL 连接池| PG[("PostgreSQL<br/>(16 张自有表 + 5 张共享只读表)")]
    Clients --> ThirdCI["三方 CI/CD 与代码检查系统<br/>(支持直连 / APIG 双轨)"]
    Clients --> CodeHub["CodeHub Git 托管平台"]
    Clients --> Star["Star smartSheet (Committer 名单源)"]
    Clients --> Bench["code-bench 内部同步接口"]
    ThirdCI -->|"POST /api/webhook & /api/*/report/*"| Server
    CodeHub -->|"GET /api/merge-gate/*"| Server
```

### 双模运行契约
- **微前端嵌入模式**（`auth.standalone_mode: false`）：宿主页通过 `@originjs/vite-plugin-federation` 加载 `./App` 与 `./menu`；后端由 `commonServer.Run` 自动剥离 `/pipeline` 前缀；前端使用 `setupFetchInterceptor({ appPrefix: '/pipeline' })` 与 `./index.css`（首行 `@import '@code/common/src/styles/theme.css';`）防污染隔离。
- **独立部署模式**（`auth.standalone_mode: true`）：`embed.FS` 内嵌 `frontend/dist`，支持本地账号密码登录与 OAuth2/OIDC 单点登录，通过 `commonAuth.EnsureSeedAdmin(db, "pipeline_admin")` 保证至少存在管理员账号。

---

## 2. 后端运行时链路与生命周期治理

### 2.1 启动与依赖装配序列（`main.go`）
1. 加载 `config.yaml`（`models.LoadConfig`）与日志目录配置。
2. 初始化数据库连接（`database.InitDB`），仅对 16 张自有表执行 `AutoMigrate`，严禁生产环境迁移共享表。
3. 初始化全局审计引擎（`commonAudit.Init`）、种子管理员（`commonAuth.EnsureSeedAdmin`）、默认合规基线与 Committer 门禁缓存。
4. 构建可取消的根生命周期上下文 `rootCtx, rootCancel := signal.NotifyContext(...)`。
5. 按序实例化并装配 `services.Container`（`services/container.go`）：`Repositories -> External Clients (services/clients/{codehub,pipeline,star,bench,token}) -> Domain Services (services/{auth,pipeline,repo,compliance}) -> Workers -> Handlers (handlers/{auth,pipeline,repo,compliance})`。
6. 启动后台队列 Worker（`GroupSyncQueue.Start(...)`、`ComplianceScheduler.Start(...)`、`OAuthTokenManager.StartBackground(...)`）。
7. 注册全部 Gin 路由（`handlers/routes.go` 创建 `pub` / `authed` / `admin` 路由组并委派至四大业务域子包），并在 `commonServer.Options.OnShutdown` 中依次关闭后台调度与审计引擎（`commonAudit.Close(ctx)`）。

> **重点修复项**：原 `main.go` 将 `context.Background()` 传入 `services.StartGroupSyncQueue`，导致进程关闭时同步队列无法优雅停机；且原 `StartBranchAuditTimer` 仅输出日志无实际定时器，M2 将其直接清理。

### 2.2 中间件链路与权限分层
1. **全局审计中间件**：`commonAudit.Middleware("pipeline")`。
   - 自动化外部回调（`HandleWebhook`、`ReportExecutionLog`）显式调用 `commonAudit.Skip(c)`；
   - 所有人工写接口（`POST`/`PUT`/`PATCH`/`DELETE`）在 Handler 中必须通过 `commonAudit.SetAuditContext(...)` 注入实体与 Diff 摘要。
2. **认证中间件**：`commonAuth.AuthMiddleware` 验证 JWT（`MergeDBRoles: true`），并在首次登录或字段变化时回调注入后的 `AuthHandler.ProvisionPipelineUser` / `SyncPipelineUser`。
3. **管理员守卫**：管理路由组挂载 `commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin)`（放行 `super_admin` 与 `pipeline_admin`）；其中 `POST /api/managed-repos/committers/sync` 额外校验 `super_admin`。

### 2.3 并发与 IO 可靠性治理
- **有界并发扇出**：原 `handlers/mr.go` 的 `GetMrListFromGit` 对所有活跃仓库无上限并发起 Goroutine，M2 改由 Service 层使用带上限信号量（如 `maxConcurrency = 10`）与 `errgroup`/WaitGroup 并发池执行，防止仓库数增长打爆远端或本地连接池。
- **执行日志落盘目录可配置与测试隔离**：原 `handlers/execution.go` 硬编码写相对路径 `"logs/build_logs"` 导致单测污染源码目录（已遗留 `handlers/logs/`）。重构后将上报日志根目录抽为可配置选项（默认 `"logs"`），测试显式注入 `t.TempDir()`，同时严格保持单测清理与 `.gitignore` 规则。
- **后端域子包边界隔离**（详见 [ADR-05](../05-adr/05-backend-domain-package-reorganization.md)）：`handlers/` 与 `services/` 采用镜像四域子包（`auth` / `pipeline` / `repo` / `compliance`）+ 极薄根门面架构，四个业务域子包间在编译期保持严格 DAG、零互相 `import`；测试公共基座统一收敛于 `internal/testutil/db.go`。

---

## 3. 全链路质量门禁体系

为杜绝后续再累积“带病运行”的技术债，M1 即补全与对齐工作区标准的四大硬性门禁：

| 门禁 | 执行命令 | 检查内容 | 通过标准 |
| :--- | :--- | :--- | :--- |
| **后端静态与单测** | `TEST_DB_DSN=... make test` | `go fmt` 检查 + `go vet` + `go test -count=1 ./...`（连隔离 PostgreSQL）+ 前端 `npm test` | **0 格式差异、0 vet 告警、0 SKIP、全 PASS** |
| **前端类型与代码规范** | `make lint` | `tsc --noEmit` + `eslint . --ext ts,tsx --max-warnings 0` + `check-overlay-guard.mjs` | **0 TS 错误、0 ESLint 警告/错误、0 弹层与高 z-index 违规** |
| **双模全量构建** | `make build` | `npm run build`（生成 `frontend/dist` 与模块联邦 `remoteEntry.js`）+ `go build -o code-pipeline` | **单二进制编译零报错** |
| **静态债务红线扫描** | 详见 [06-ops/01-verification-and-deployment-guide.md](../06-ops/01-verification-and-deployment-guide.md) | 扫描 `_ =`、`database.DB`、前端 `any`、裸 `fetch()`、`alert/confirm`、硬编码色值、JS hover、内联 `style` | **M6 终验全部归零** |
