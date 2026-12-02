# M3 作战卡：后端全面三层 DI 收口、写接口审计与错误/分页清零

> 关联设计：[02-backend-di-and-clients.md](../02-design/02-backend-di-and-clients.md) · [01-http-api-contract.md](../03-api/01-http-api-contract.md)

---

## 1. 目标与范围
1. 建立完整的 `repositories/` 层（面向接口的 GORM 数据访问实现），彻底消除业务层对全局 `database.DB` 的依赖。
2. 将所有胖 Handler（尤其是 `pipeline_sync.go` 1,127L、`managed_repo.go` 788L、`pipeline.go` 756L、`managed_repo_sync.go` 718L、`managed_committer.go` 584L 等）的核心业务逻辑全部下沉至 `services/` 领域服务。
3. 在 `main.go` 完成统一三层 DI 容器装配（`Repositories -> Clients -> Services -> Handlers -> Router`）。
4. 补齐全部剩余写接口的 `commonAudit.SetAuditContext` 字段级审计；统一分页助手（默认 `25`、双兼容 `page_size`/`pageSize`）；清零全 Go 代码库 59 处 `_ =` 忽略错误。

---

## 2. 任务清单

### 2.1 `repositories/` 接口与 GORM 实现
- [x] 新建 `repositories/` 包，按域定义接口及 `Gorm*Repository` 实现（全部注入 `*gorm.DB`）：
  - `user_dept_repo.go`（`User`、`Department`、`Subsystem`）
  - `repo_repo.go`（`Repository`）
  - `pipeline_repo.go`（`PipelineGroup`、`Pipeline`、`ExecutionScheme`）
  - `managed_group_repo.go`（`ManagedGroup`、`ManagedMemberAccess`）
  - `managed_repo_repo.go`（`ManagedRepository`、`ManagedBranchMonitor`、`ManagedProtectedBranchRule`）
  - `approval_repo.go`（`ManagedRepoApproval`）
  - `compliance_repo.go`（`ComplianceBaseline`、`RepoComplianceReport`）
  - `committer_repo.go`（`ManagedCommitter`、`MergeGateLog`）
  - `mr_execution_repo.go`（`MrEvent`、`ExecutionReport`）

### 2.2 领域服务层下沉 (`services/`)
- [x] `services/pipeline_sync_service.go`：承接 `handlers/pipeline_sync.go`（1,127L）全部同步、Diff 计算、批量/单条确认同步与远端回填逻辑。
- [x] `services/pipeline_service.go` & `services/execution_scheme_service.go`：承接 `handlers/pipeline.go`（756L）调度（`pipeline_id` 优先于 `group_id`）、语言校验、远端创建/更新/回滚与链接生成逻辑；整合 `services/pipeline_group.go`。
- [x] `services/managed_group_service.go` & `services/managed_repo_service.go`：承接 `handlers/managed_repo.go`（788L）与 `handlers/managed_repo_sync.go`（718L）的组管理、原子级联删组、建仓、归档/隐藏、单仓/批量更新（`0` 哨兵清空）、Onboard/Offboard/Retry、LinkageSummary 聚合、ACL 下发与分支清理逻辑。
- [x] `services/managed_approval_service.go`：承接 `handlers/managed_approval.go`（331L）建仓/保护分支核准与驳回逻辑。
- [x] `services/committer_service.go` & `services/committer_sync_service.go`：承接 `handlers/managed_committer.go`（584L）与 `handlers/committer_sync.go`（230L），集成 `MergeGateEngine` 缓存刷新。
- [x] 改造 `services/compliance_engine.go`（679L）、`services/branch_audit.go`（169L）、`services/merge_gate.go`（117L）、`services/languages.go`（102L）：全部改为结构体服务并注入所需 Repository/Client。
- [x] `services/repo_service.go`、`services/mr_service.go`、`services/execution_service.go`、`services/auth_service.go`、`services/system_options_service.go`：承接对应 Handler 业务。

### 2.3 瘦 Handler 层与 `main.go` DI 装配
- [x] 将 `handlers/` 下全部文件改造为注入 Service 接口的 Handler 结构体（例如 `PipelineHandler`、`PipelineSyncHandler`、`ManagedRepoHandler` 等），Handler 方法仅负责参数绑定、权限/Header 提取、调用 Service、注入 Audit 与返回 HTTP JSON。
- [x] 新建路由注册装配函数 `RegisterRoutes(r *gin.Engine, container *AppContainer)`（或置于 `main.go`/`server`），便于集成测试直接复用完整真实路由树。
- [x] 删除全部业务层对 `database.DB` 的直接调用，确保 `grep -rn 'database\.DB' handlers/ services/ repositories/` 结果为 **0**。

### 2.4 横向规范彻底收口
- [x] **审计全覆盖**：对照 [02-backend-di-and-clients.md 第 4.2 节](../02-design/02-backend-di-and-clients.md#42-写接口操作审计全覆盖矩阵)，为全部剩余写接口补齐 `commonAudit.SetAuditContext`。
- [x] **忽略错误清零**：全量扫描并修复全部 **59 处 `_ =`**，确保不忽略任何数据库、JSON 编解码、IO、类型断言与远端回滚错误。
- [x] **统一分页解析**：在 `handlers/helpers.go` 实现 `ParsePagination(c *gin.Context, defaultSize, maxSize int)`（默认 `25`、双兼容 `page_size` 与 `pageSize`），全量替换 `mr.go`、`repo.go`、`managed_repo.go`、`managed_committer.go`、`system_options.go` 中各自重复的 `strconv.Atoi` 逻辑。

---

## 3. TDD 测试与验证清单（Red -> Green -> Refactor）

- [x] **TDD-M3-01**：新增 `services/pipeline_sync_service_test.go`（纯 Mock Repo + Mock PipelineClient）：覆盖 `CalculateDiff`（新增/修改/仅远端/已同步四象限）、`ConfirmSync` 与 `SyncSingleItem` 边界与错误分支。
- [x] **TDD-M3-02**：新增/升级 `services/execution_scheme_service_test.go`、`services/managed_approval_service_test.go`、`services/committer_service_test.go`：验证组调度/直连优先级、审批通过后自动 Bench 同步失败隔离、Committer 任免联动门禁缓存刷新。
- [x] **TDD-M3-03**：全量迁移并运行 `handlers/*_test.go`（注入基于 `testdb.SetupIsolatedDB` 初始化的真实 DI Container）：
  - `arch_options_test.go`、`dept_subtree_test.go`、`execution_test.go`、`managed_committer_test.go`、`managed_repo_sync_test.go`、`pipeline_group_test.go`、`contract_baseline_test.go`、`database/db_hide_test.go` 全部 **0 SKIP PASS**。
- [x] **TDD-M3-04**：新增 `handlers/audit_and_pagination_test.go`：
  - 验证新增审计的写接口（审批、Committer、合规基线、被管仓/组删除）在 `sys_audit_logs` 中均有准确记录；
  - 验证分页接口同时支持 `?page_size=15` 与 `?pageSize=15` 且默认返回 `25`。

---

## 4. 阶段验收门禁（Exit Gate）
1. `TEST_DB_DSN=... make test` 全仓 **0 SKIP 全绿**。
2. 静态检查：`grep -rnE '^\s*_\s*=|,\s*_\s*:?=' --include='*.go' --exclude='*_test.go' .` 为 **0**（或仅允许无返回 error 的非错忽略外全零）；`grep -rn 'database\.DB' handlers/ services/ repositories/` 为 **0**。
3. `make lint` 零警告，`make build` 成功。
4. 更新本任务卡勾选状态并单独 `git commit && git push`。
