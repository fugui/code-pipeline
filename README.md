# Code Pipeline 流水线管理、代码仓管控与合规治理系统 (v1.0.0) 🚀

`code-pipeline` 是 CodeBench 微前端集成工作台下的**三方 CI/CD 流水线统一控制台、代码仓全生命周期管控与自动化合规治理**子系统（当前正式版本：**`v1.0.0`**）。系统支持通过 Vite Module Federation (模块联邦) 无缝嵌入 **CodeBench Portal** 宿主运行，也支持通过 OAuth2/OIDC 或本地密码登录**独立部署**双模运行。

---

## 🎯 核心特性与架构能力

### 1. 流水线与执行方案治理（三方双向同步 + 动态语言规则集）
- **流水线组与负载调度**：支持流水线组管理与组内最小负载调度（显式指定 `pipeline_id` 优先于 `group_id` 调度）。
- **执行方案在线管理与三方双向同步**：支持在线查看/修改执行方案（`ExecutionScheme`）名称、构建参数、MR 触发开关及分支、每日构建时间与编程语言；修改配置时自动联动三方 CI/CD 与代码检查服务，创建时智能复用匹配的代码检查任务，删除仓库最后一个方案时自动逆向级联清理远端检查任务。
- **差异比对与定向同步**：支持拉取远端配置差异比对（`SyncDiffModal`）及单条/批量确认同步，保证平台配置与三方系统一致。
- **日志穿透与免密上报**：实时代理透传三方构建运行日志与直达超链接；同时提供 `/api/report/*` 与 `/api/v1/report/*` 第三方执行与代码检查日志免密上报端点。
- **错峰调度、敏感参数脱敏与动态规则集**：每日构建在 `00:00` 至 `08:00` 间随机错峰打散；非管理员查看构建参数时自动对敏感凭据脱敏（`***`）；`pipeline_system.rule_sets` 驱动前端语言候选动态下发与只增不减校验；内置 `enable_apig_auth` 双轨开关及 `TokenManager`（1 小时缓存 + 过期前 5 分钟并发安全刷新）。

### 2. MR 实时看护、Committer 管理与 Merge Gate 门禁
- **MR 实时看护与全览**：免密接收托管平台 MR Webhook，自动识别 `.proto` / `pg/` 等关键接口文件变更；支持并发限流实时穿透托管平台查询活跃 MR 列表。
- **Committer 个体全生命周期管理**：支持 Committer 任免、状态流转、变更日志与部门子树级联筛选；支持 `super_admin` 触发 Star smartSheet 全量同步并联动 CodeBench iData 自动更新用户部门。
- **Merge Gate 实时门禁**：基于线程安全的 `CommitterCache` 内存缓存实时刷新与短路校验，为 CodeHub 提供免认证 Merge Gate 合入卡点校验（`/api/merge-gate/*`）及门禁拦截日志管理。

### 3. 被管代码仓全生命周期管控与审批闭环
- **层级化被管组治理**：支持树状嵌套被管组（`ManagedGroup`）与异步队列（`GroupSyncQueue`）递归同步、归档/隐藏切换、ACL 权限下发，以及删除根组时的原子级联清理。
- **独立审核人机制与建仓架构强制绑定**：审核人名单与作用域独立配置（与 `pipeline_admin` 角色解耦）；建仓审批支持树状选择父级与直接下级架构元素强制绑定；审批通过后自动远端建仓、两步配置保护分支角色并按基线注入安全策略实现“出生即合规”，支持建仓失败重试（`retry-provision`）与安全回滚。
- **CodeBench 单向接入与三端关联**：支持代码仓纳管/下线 CodeBench、批量元数据编辑、失败重试同步，以及三端关联汇总与跨子系统深链互跳。
- **分支健康度巡检与清理**：自动区分 `active`、`merged_stale`、`unmerged_stale` 状态，默认聚焦待清理仓库（支持数量倒序/字母序切换），支持通知分支负责人及已合并陈旧分支批量清理。

### 4. 四态代码仓合规巡检与「一键合格」自动修复引擎
- **8 大维度 29 条合规规则**：覆盖 `global_config`（全局安全边界）、`mr_review_security`（MR 评审防线）、`quality_gate`（质量门禁）、`traceability`（过程追溯）、`branch_protection`（分支保护）、`branch_hygiene`（分支卫生）、`ownership`（架构归属）与 `engineering`（工程接入）。
- **Fail-Closed 四态模型**：支持 `passed` / `failed` / `unknown` / `exempted` 四态语义；采集失败、403 无权限或限流一律标记为 `unknown`，彻底杜绝假合规。
- **异步巡检队列与按日快照**：Worker 池并发执行全量合规巡检，支持实时进度查询、手动取消及服务重启自动清理中断任务；支持每日定时巡检与按日历史趋势快照（默认保留 90 天）。
- **分层基线、豁免闭环与漂移预警**：支持全局默认基线 + 按被管组匹配的分层基线、带审批原因与有效期的单仓规则豁免，以及配置漂移预警。
- **三段式「一键合格」与精准回滚**：`Plan（Dry-Run Diff 预览 + Pre-flight 阻断预检 + plan_hash 防并发漂移）→ Apply（局部更新下发 + 改前脱敏快照 + P1 审计）→ Verify（自动复检）`，支持单仓精准回滚与批量修复；仓库 Owner 可自助发起单仓复检与单仓一键合格。

### 5. CodeHub OAuth 用户身份授权与双层平滑限流
- **CodeHub OAuth 授权码模式**：通过 `codehub_oauth.enabled` 灰度开关控制，支持个人级授权/状态查询/解除授权；凭证采用 AES-256-GCM 加密落库、到期前后台主动刷新及短期 CI Token 换发，实现用户身份级代码仓权限管控。
- **双层平滑限流与客户端统一收口**：`codehub.Client` 统一收敛仓库、分支、MR、ACL、Webhook 与仓设置接口，内置每分钟 + 每小时双层令牌桶平滑限流与前后台优先级隔离；配套 `gitlab-proxy` 本地同构转换代理，支持对接原生 GitLab 离线联调与端到端测试。

### 6. 工程化底座与质量门禁
- **后端三层 DI 与全量审计**：严格采用 `repositories -> services/clients -> handlers` 依赖注入架构，写接口全量接入字段级 Diff 审计，支持优雅停机、隔离 PostgreSQL 测试库（`TEST_DB_DSN`）及统一版本指纹（`-version` / `/api/version`）。
- **前端工程规范与双模门禁**：基于 React 18 + Vite 5 + React Router + `@code/common` 组件与双模主题 Token，100% Vanilla CSS 零内联样式债，内置 `check-overlay-guard.mjs` 弹层门禁与 `version.json` 构建指纹探针。

---

## 🧩 架构设计与数据流

```mermaid
graph TD
    Host["code-bench Portal 宿主"] -- "模块联邦加载 (/pipeline)" --> CP_Web["code-pipeline 前端 (React + Vite)"]
    CP_Web -- "API 请求 (JWT / OAuth)" --> CP_API["code-pipeline 后端 (Go + Gin)"]
    CP_API -- "GORM + 审计日志" --> PG[("PostgreSQL 共享数据库")]
    CP_API -- "OAuth / 双层限流 API" --> CodeHub["CodeHub / GitLab (或 gitlab-proxy)"]
    CP_API -- "日志穿透 / 远程同步" --> ThirdParty_CI["三方 CI/CD & CodeCheck 服务"]
    CP_API -- "单向仓同步 / iData" --> CodeBench["code-bench 后端"]
    CP_API -- "Committer 全量同步" --> Star["Star smartSheet"]
    Engine["合规巡检与一键合格引擎"] -- "按日快照 / 修复日志" --> PG
```

---

## ⚙️ 系统配置指南 (config.yaml)

以下为精简核心结构，完整配置项与字段注释请参见 [config.yaml.example](./config.yaml.example)：

```yaml
server:
  port: ":8082"
  gin_log: true
  worker_count: 4
  sandbox_dir: "./workspace"
  execution_log_dir: "./logs"

database:
  driver: "postgres"
  host: "127.0.0.1"
  port: 5432
  user: "postgres"
  password: "YOUR_POSTGRES_PASSWORD"
  dbname: "code_shield"
  sslmode: "disable"

auth:
  standalone_mode: false                  # false: 微前端模式；true: 独立部署运行
  jwt_secret: "YOUR_SHARED_JWT_SECRET_KEY"
  password_login_enabled: true
  oauth2:
    enabled: false

pipeline_system:
  enable_apig_auth: false                 # true: APIG 统一账号 Token 认证；false: 透传方案
  rule_sets:                              # 编程语言 -> 静态检查规则集映射（自动下发前端）
    GO: "rule_id_go_1"
    PYTHON: "rule_id_py_1"
    JAVASCRIPT: "rule_id_js_1"
  merge_gate_callback_url: "http://192.168.56.18:8082/api/merge-gate"

codehub:
  base_url: "http://192.168.56.18:9080/api/v1"
  webhook_callback_url: "http://192.168.56.18:8082/api/webhook"
  storage_size_unit: "mb"
  rate_limit_per_minute: 300
  rate_limit_per_hour: 4800

star_smart_sheet:
  query_url: "https://star.sicarrier.com/smartSheet/services/api/dynamic/businessapi/querybusinesslist/{PAGE_SIZE}/{PAGE_NUMBER}"

bench_sync:
  base_url: "http://127.0.0.1:8000"       # code-bench 后端基地址，留空则跳过推送

compliance:
  audit_concurrency: 10                   # 全量合规巡检并发 Worker 上限
  snapshot_retention_days: 90             # 按日历史快照保留天数
  scheduler_enabled: false                # 是否启用每日定时合规与分支巡检
  schedule_time: "02:00"

codehub_oauth:
  enabled: false                          # CodeHub 用户级 OAuth 授权灰度开关
  redirect_url: "http://127.0.0.1:8082/api/codehub/oauth/callback"
  enc_key: ""                             # AES-256-GCM 凭证加密密钥
```

---

## 🛠️ 快速开始与质量验证

### 1. 一键全系统构建与版本查看
```bash
# 安装前端依赖、打包 frontend/dist/，并注入版本指纹编译 Go 单二进制
make build

# 查看构建注入的版本号、Commit Hash 与构建时间
./code-pipeline -version
```

### 2. 运行服务
```bash
make run
```
默认监听 `:8082` 端口；如需离线联调本地 GitLab，可另行编译 `make gitlab-proxy`。

### 3. 质量门禁与隔离库测试
```bash
# 前端 TypeScript 类型检查 + ESLint 零警告 + OverlayGuard 弹层门禁
make lint

# 隔离 PostgreSQL 测试库下执行 gofmt / go vet / Go 全量单测 / 前端单测
TEST_DB_DSN='host=127.0.0.1 port=5432 user=postgres dbname=postgres sslmode=disable' make test
```

### 4. 前端独立开发
```bash
cd frontend
npm install --no-package-lock
npm run dev
```

---

## 📁 目录结构

```text
code-pipeline/
├── config.yaml.example           # 服务配置模板与全量字段注释
├── main.go                       # 程序入口、DI 装配、定时调度与优雅停机
├── database/                     # 数据库连接与 21 张自有业务表 AutoMigrate
├── models/                       # 按域拆分的 GORM 实体模型（含显式 TableName）
│   ├── shared.go                 # 共享只读模型声明（User / Department / Subsystem / Repository）
│   ├── config.go                 # 服务配置、CodeHub / APIG / OAuth / Compliance 配置结构
│   ├── pipeline.go               # Pipeline / PipelineGroup / ExecutionScheme
│   ├── execution.go / mr.go      # ExecutionReport / MrEvent
│   ├── managed_repo.go           # ManagedGroup / ManagedRepository / MemberAccess / BranchMonitor
│   ├── approval.go               # ManagedRepoApproval / ApprovalReviewer / ProtectedRule / BatchBranchLog
│   ├── compliance.go             # Baseline / Report / AuditJob / RemediationLog / Exemption
│   ├── committer.go              # ManagedCommitter / MergeGateLog
│   └── oauth.go                  # UserOAuthToken（AES-256-GCM 加密凭证）
├── repositories/                 # 数据访问仓储层（注入 *gorm.DB，统一 WithContext）
│   ├── store.go                  # Repos 聚合容器与 TxManager 事务管理器
│   ├── user_dept_repo.go         # 用户、部门子树与架构元素查询
│   ├── repo_repo.go              # 代码仓与筛选选项查询
│   ├── pipeline_repo.go          # 流水线、流水线组与执行方案仓储
│   ├── managed_group_repo.go     # 被管组仓储与级联隐藏/删除
│   ├── managed_repo_repo.go      # 被管代码仓与分支审计仓储
│   ├── approval_repo.go          # 审批单仓储
│   ├── approval_reviewer_repo.go # 独立审核人配置仓储
│   ├── compliance_repo.go        # 合规基线、巡检任务、按日快照、豁免与修复日志仓储
│   ├── committer_repo.go         # Committer 与 Merge Gate 日志仓储
│   ├── oauth_repo.go             # CodeHub OAuth 用户凭证仓储
│   └── mr_execution_repo.go      # MR Hook 与执行报告仓储
├── services/                     # 核心业务服务层（纯领域逻辑，全面 DI）
│   ├── container.go              # 服务 DI 容器装配
│   ├── errors.go / types.go      # 领域错误与 DTO 定义
│   ├── clients/
│   │   ├── pipeline/             # 三方 CI/CD、CodeCheck 与 APIG 客户端拆解子包
│   │   └── codehub/              # CodeHub 客户端（仓库/分支/MR/ACL/Webhook/流控）
│   ├── pipeline_service.go / execution_scheme_service.go / pipeline_sync_service.go
│   ├── managed_group_service.go / group_sync_queue.go / managed_repo_service.go
│   ├── managed_approval_service.go / approval_reviewer_service.go
│   ├── compliance_engine.go / compliance_remediation.go / compliance_scheduler.go
│   ├── committer_service.go / merge_gate.go / star_client.go / bench_sync_client.go
│   ├── oauth_token_manager.go / token_manager.go / mr_fetcher.go / languages.go
├── handlers/                     # 薄 HTTP 适配层（参数校验、RBAC、审计与错误映射）
│   ├── handlers.go / routes.go   # Handler 容器与集中路由注册
│   ├── pagination.go / respond.go# 统一分页解析与领域错误映射
│   └── *.go                      # 各领域路由处理器与契约/集成测试
├── utils/                        # AES-GCM 加密、双层令牌桶限流、模板引擎与 HTTP/URL 工具
├── gitlab-proxy/                 # 本地 GitLab -> CodeHub 同构转换代理（离线联调与测试）
├── frontend/                     # React 18 + Vite 5 + TS 微前端工程（接入 @code/common）
│   └── src/
│       ├── api/                  # 统一请求客户端（client.ts）与领域 API 模块
│       ├── contexts/             # PipelineSchemeContext 共享弹窗与调度状态
│       ├── routes/               # React Router 声明式路由表（兼容嵌入与独立双模）
│       ├── components/           # 通用与模块化拆解组件（execution-scheme/、sync-diff/ 等）
│       ├── pages/                # 模块化业务页面（managed-repos/、managed-approvals/ 等）
│       └── utils/                # 纯函数工具与单元测试
├── docs/                         # SDD/TDD 文档知识库（总索引见 docs/README.md）
└── Makefile                      # 自动化构建、测试、Lint、版本注入与 OverlayGuard 门禁
```

> 更多架构设计、API 契约与运维手册请查阅 [docs/README.md](./docs/README.md) 及 [代码仓合规治理与一键合格操作指南](./docs/06-ops/02-repo-compliance-operation-guide.md)。

---

## 🏷️ 版本历史

### v1.0.0 (2026-12-05)
*   **四态代码仓合规巡检与「一键合格」闭环**：
    - 升级至 Fail-Closed 四态模型（`passed` / `failed` / `unknown` / `exempted`），落地 8 大维度 29 条合规规则，修复远端采集错误静默放行及现网契约兼容缺陷。
    - 新增异步合规巡检队列与 Worker 池调度器、实时进度反馈与手动取消、服务启动自清理中断任务、每日定时巡检与 90 天按日历史趋势快照。
    - 落地分层基线匹配（按被管组匹配）、带原因与有效期的单仓规则豁免、配置漂移预警与大盘合规下钻抽屉。
    - 实现 `Plan → Apply → Verify` 三段式「一键合格」自动修复引擎，支持 Dry-Run Diff 预览、Pre-flight 阻断预检、基于改前脱敏快照的精准回滚、批量修复及仓库 Owner 自助复检/整改，并实现建仓审批通过即合规初始化。
*   **代码仓全生命周期审批与架构治理**：
    - 落地代码仓创建独立审核人机制与建仓树状架构元素强制绑定，支持建仓失败重试（`retry-provision`）与安全回滚。
    - 接入 CodeBench 单向同步（纳管/下线/批量编辑/重试同步）、三端关联汇总与深链互跳；优化分支健康页默认聚焦待清理仓库与排序切换体验。
*   **CodeHub OAuth 用户身份授权、双层限流与网关升级**：
    - 接入 CodeHub OAuth 授权码模式，支持 AES-256-GCM 凭证加密落库、到期前自动刷新、短期 CI Token 换发与仓权限管控。
    - 将 Webhook 与仓设置收口至 `codehub.Client`，升级每分钟 + 每小时双层平滑令牌桶限流并支持前后台优先级隔离；新增本地 `gitlab-proxy` 同构转换代理支撑离线测试。
*   **Committer 个体管理、Merge Gate 门禁与动态语言规则集**：
    - 升级 Committer 个体任免管理与部门子树级联筛选，接入 Star smartSheet 全量同步并联动 CodeBench iData 自动更新用户部门。
    - 实现 Merge Gate 实时缓存门禁拦截与日志管控；支持 `pipeline_system.rule_sets` 动态下发语言列表与只增不减校验。
*   **全面 SDD/TDD 工程化重构与双模门禁收口**：
    - 完成后端三层 DI 重构与写接口字段级 Diff 审计全覆盖、外部客户端子域拆解、队列优雅停机与隔离库零 SKIP 测试体系。
    - 完成前端 6 大巨石组件拆解、React Router 路由统一与 `/pipeline` 前缀导航封装、100% Vanilla CSS 与 `@code/common` 主题/弹层门禁清零，并接入统一版本指纹机制（`-version`、`/api/version`、`version.json`）。

### v0.9.0 (2026-08-14)
*   **执行方案在线修改与三方双向同步**：
    - 全面解锁执行方案弹窗中的在线编辑功能，支持修改方案名称、构建参数、MR 触发配置、每日构建时间及编程语言。
    - 引入 `SyncUpdateCheckerTaskRemote`，修改编程语言时自动向三方发起 `PUT` 请求联动更新远程代码检查任务。
    - 修复创建执行方案时代码检查任务复用失效与任务名称为空缺陷。
    - 删除代码仓最后一个执行方案时，自动逆向级联删除三方关联的代码检查任务。
*   **敏感参数安全脱敏**：非管理员查看方案时自动对敏感构建参数值进行脱敏模糊（`***`）处理。
*   **数据一致性与事务原子性加固**：全面修复 Code Review 提出的 15 项数据一致性、事务原子性与并发改名隐患。
*   **全量接入 `code-common`**：后端下沉 `User`、`DatabaseConfig`，清场重复的 `PortalClaims`；前端统一接入 `@code/common` 组件与 Token 常量。
*   **被管仓根组级联清理**：支持删除根组时原子级联清理所有底层被管仓库与分支规则。

### v0.8.0 (2026-08-09)
*   **代码仓合规性巡检体系与看板**：
    - 新增多维度指标的合规巡检引擎（[compliance_engine.go](./services/compliance_engine.go)）。
    - 新增全局统一合规基线管理与 Dashboard 页面，展示 KPI、等级分布与僵死分支 Top5。
*   **每日构建时间错峰打散**：每日构建时间在 `00:00` 至 `08:00` 间随机打散触发，防止高峰期并发构建拥堵。
*   **模板引擎增强**：支持 `{CURRENT_TIME}` 格式化时间戳占位符。

### v0.7.0 (2026-08-01)
*   **被管代码仓与分支管控**：引入嵌套组结构的被管仓管理、分支健康度分类、保护分支规则与审批单流转。
*   **跨仓批量分支同步**：支持多仓批量拉起特性分支并记录执行日志。

### v0.6.0 (2026-07-28)
*   **APIG 统一账号 Token 认证**：新增 `enable_apig_auth` 双轨控制与 `TokenManager` 自动刷新机制。
