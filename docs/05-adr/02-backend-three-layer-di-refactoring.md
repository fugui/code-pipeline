# ADR-02：后端全面三层 DI 重构与零接口破坏兼容边界

- **状态**：已采纳 (Accepted)
- **日期**：2026-12-02
- **关联文档**：[02-backend-di-and-clients.md](../02-design/02-backend-di-and-clients.md) · [01-http-api-contract.md](../03-api/01-http-api-contract.md)

---

## 1. 背景

当前 `code-pipeline` Go 后端约 19,500 行，存在严重耦合问题：
1. **全局状态泛滥**：`handlers/` 与 `services/` 直接调用全局 `database.DB` 与全局 `models.AppConfig`，导致 `handlers/` 与 `database/` 测试高度依赖外部环境且无法并行隔离测试（当前 15 个单测中 14 个因无 `TEST_DB_DSN` 被静默 SKIP）。
2. **胖 Handler 与巨型客户端**：`handlers/pipeline_sync.go`（1,127 行，单函数达 394 行）将 JSON 解析、差异比对算法、三方 HTTP 调用与数据库写入全写在 Gin Handler 中；`services/pipeline_client.go`（1,805 行）与 `services/codehub_client.go`（861 行）把十余组远端接口全部写成包级函数。
3. **可靠性与合规缺口**：59 处 `_ =` 忽略错误、近半数写接口缺失 `commonAudit.SetAuditContext`、`StartGroupSyncQueue` 使用 `context.Background()` 无法优雅停机、`handlers/mr.go` 无界并发扇出、测试日志直接写入源码 `handlers/logs/` 目录。

同时，该系统已在现网长期稳定运行，存在三方系统回调、CodeBench 宿主联动与存量前端契约依赖。

---

## 2. 决策

1. **采用全面三层依赖注入 (`Repository -> Service -> Handler`) 架构**：
   - `repositories/`：面向接口封装全部 GORM 操作并注入 `*gorm.DB`；
   - `services/clients/`：将 `PipelineClient`、`CodeHubClient`、`StarClient`、`BenchSyncClient`、`TokenManager` 按子域拆细并全部结构体化/接口化，通过构造器注入各自 Config 与 `*http.Client`；
   - `services/`：承接全部领域编排、Diff 计算、调度优先级与队列 Worker，依赖 Repository 与 Client 接口，可纯 Mock 单测；
   - `handlers/`：瘦身为注入 Service 接口的结构体方法，仅负责参数校验、Audit 上下文填充与 HTTP JSON 映射；
   - `main.go`：集中构建 `AppContainer` 并管理 `rootCtx` 优雅停机生命周期。
2. **锁定现网接口零破坏边界**：
   - 保持全部生效接口的 URL、鉴权策略（含免密 Webhook/日志上报/Merge Gate）与 JSON 字段结构（含历史字段 `branchs`、`password`、大写 `Status`/`Message`）100% 不变；
   - 分页辅助函数同时兼容 `page_size` 与 `pageSize`，默认 `25`；
   - 仅做内部无感知加固（信号量并发限流、日志目录可配置与测试隔离、全写接口补齐操作审计、清零 `_ =` 忽略错误）。

---

## 3. 备选方案与权衡

| 方案 | 优点 | 缺点 | 结论 |
| :--- | :--- | :--- | :--- |
| **A. 仅按文件拆分，保留全局 `database.DB` 与包级函数** | 改动文件签名少 | 仍无法对 Handler/Sync 逻辑做无 DB Mock 单测，新功能极易继续回到全局耦合老路 | 放弃 |
| **B. 全面三层 DI + 接口契约基线锁死** | 彻底解耦持久层、外部客户端与业务逻辑，后续新增功能可按标准 SDD+TDD 独立开发测试 | 改造覆盖面大，需分 M2/M3 两阶段推进并配合契约基线测试防回归 | **采纳** |

---

## 4. 约束与实施保障

- **契约基线先于重构**：在 M1 先落地 `handlers/contract_baseline_test.go`，锁定所有关键路由与响应 JSON 结构后再动 M2/M3。
- **阶段验收零 SKIP**：M2/M3 提交前必须在真实隔离 PostgreSQL（`TEST_DB_DSN`）下全量跑通所有测试且 0 SKIP。
