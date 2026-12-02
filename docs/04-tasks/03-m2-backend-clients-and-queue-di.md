# M2 作战卡：后端外部客户端拆解、并发限流与队列优雅停机

> 关联设计：[01-system-architecture.md](../02-design/01-system-architecture.md) · [02-backend-di-and-clients.md](../02-design/02-backend-di-and-clients.md)

---

## 1. 目标与范围
1. 拆解超大型外部客户端文件 `services/pipeline_client.go`（1,805 行）、`services/pipeline_client_apig.go`（384 行）与 `services/codehub_client.go`（861 行）至 `services/clients/pipeline/` 与 `services/clients/codehub/`。
2. 将 `TokenManager`、`StarClient`、`BenchSyncClient` 全部封装为带配置与依赖注入的结构体/接口，消除对全局 `models.AppConfig` 与 `database.DB` 的硬编码依赖。
3. 重构 `GroupSyncQueue` 支持可取消 `context` 与优雅退出并接入 `main.go` `OnShutdown`；清理已停用的空函数 `StartBranchAuditTimer`。
4. 修复 `handlers/mr.go` 无界并发扇出，加入信号量限流。
5. 清零本阶段涉及文件中的所有 `_ =` 忽略错误。

---

## 2. 任务清单

### 2.1 `services/clients/pipeline/` 拆解与接口化
- [x] 新建 `services/clients/pipeline/` 子包（或等价可导出结构）：
  - `client.go`：定义 `Client` 接口与 `HTTPClient` 实现（注入 `PipelineSystemConfig`、`TokenProvider`、`Store`、`*http.Client`）；
  - `operator.go`：`ResolveOperatorIdentifier`；
  - `checker.go`：CodeChecker 任务创建/更新/查询/名称获取/删除；
  - `scheme.go`：执行方案获取/创建/更新/级联删除/执行触发；
  - `mr_binding.go`：MR 绑定获取/创建/更新/删除；
  - `plan.go`：每日构建执行计划获取/创建/删除；
  - `repo_hook.go`：流水线信息、仓鉴权、分支查询、Webhook 检查/注册、仓设置更新；
  - `apig.go`：APIG 双轨请求与响应解析收口。
- [x] 删除原巨型文件 `services/pipeline_client.go` 与 `services/pipeline_client_apig.go`（通过 `services/default_clients.go` 保持 M2 过渡期兼容性，待 M3 完成 Handler/Service DI）。

### 2.2 `services/clients/codehub/` 与其他客户端结构体化
- [x] 新建 `services/clients/codehub/`：`client.go`、`group.go`、`repo.go`、`branch.go`、`mr.go`、`acl.go`，定义 `Client` 接口与注入配置的 `HTTPClient` 实现；删除原 `services/codehub_client.go`。
- [x] `services/token_manager.go`：消除全局单例隐式读取 `models.AppConfig`，支持由构造器注入 `models.APIGConfig` 与 `*http.Client`。
- [x] `services/star_client.go`：封装 `StarClient` 接口与结构体注入 `StarSmartSheetConfig` 与 `*http.Client`。
- [x] `services/bench_sync_client.go`：封装 `BenchSyncClient` 接口与结构体，将写回 `bench_sync_status` 与仓查询抽离为 `BenchSyncStore`（`GormBenchSyncStore` 注入 `*gorm.DB`），消除对全局 `database.DB` 的直接调用。

### 2.3 后台队列优雅停机与并发限流
- [x] 重构 `services/group_sync_queue.go` 为 `GroupSyncQueue` 结构体（注入 `*gorm.DB`、`codehub.Client`、`BenchSyncClient`、`BranchAuditor` 与节流时延），实现 `Start(ctx context.Context)`、`Stop()` 与 `Wait()` 优雅退出机制；在 `main.go` 通过 `OnShutdown` 触发停止并等待进行中同步任务收尾。
- [x] 移除无实际功能的 `services.StartBranchAuditTimer` 及 `main.go` 中的空调用；将 `services/branch_audit.go` 封装为 `BranchAuditor` / `GormBranchAuditor`。
- [x] 抽离有界并发抓取 MR 逻辑（`services/mr_fetcher.go`，`DefaultMRMaxConcurrency = 10` 信号量池），替换 `GetMrListFromGit` 无界 goroutine 扇出。
- [x] 清理本阶段全部涉及文件中的 `_ =` 忽略错误。

---

## 3. TDD 测试与验证清单（Red -> Green -> Refactor）

- [x] **TDD-M2-01**：迁移并扩充原 `pipeline_client_test.go`、`pipeline_client_apig_test.go` 至 `services/clients/pipeline/*_test.go`，基于注入的 `httptest.Server` 并发跑通全部用例（`t.Parallel()` 无全局状态竞争）。
- [x] **TDD-M2-02**：迁移并扩充 `codehub_client_test.go`、`star_client_test.go`、`bench_sync_client_test.go`、`token_manager_test.go`，覆盖正常、401/5xx、缺失配置与单飞并发刷新分支。
- [x] **TDD-M2-03**：`services/group_sync_test.go` 增加队列优雅停机用例（`TestGroupSyncQueue_GracefulShutdown`）：入队任务执行期间取消队列，验证 `Stop()/Wait()` 正常退出且无 goroutine 泄漏。
- [x] **TDD-M2-04**：新增并发限流测试（`services/mr_fetcher_test.go` Mock 30 个仓库调用 `FetchReposMRsConcurrently`），断言同一时刻最大在途并发请求数 `<= 10` 且聚合降序结果与原行为一致。

---

## 4. 阶段验收门禁（Exit Gate）
1. `TEST_DB_DSN=... make test` 全绿，**0 SKIP**。
2. `make lint` 零警告，`make build` 成功。
3. 验证 `services/pipeline_client.go`、`services/codehub_client.go` 已拆细且无任何全局 `models.AppConfig` 直接引用残留于新客户端内部。
4. 更新本任务卡勾选状态并单独 `git commit && git push`。
