# M1 作战卡：工程门禁、测试安全网与死代码清理

> 关联设计：[01-system-architecture.md](../02-design/01-system-architecture.md) · [04-database-schema.md](../02-design/04-database-schema.md) · [01-http-api-contract.md](../03-api/01-http-api-contract.md)

---

## 1. 目标与范围
1. 修齐本地质量门禁（`Makefile`、`ESLint`、`check-overlay-guard.mjs`、`gofmt`），让坏代码无法通过构建与测试。
2. 彻底清理已下线零引用的前端废弃页面、冗余壳文件、后端废弃路由与冗余种子管理员逻辑。
3. 解决执行日志落盘污染源码目录的问题，清理遗留 `handlers/logs/`。
4. 按领域拆分 `models/models.go` 并为 16 张存量自有表显式实现 `TableName()` 锁定现网表名。
5. 基于 `TEST_DB_DSN` 隔离 PostgreSQL 库跑通全部 15 个存量测试，并建立核心 API 契约快照测试（为 M2~M3 重构铺设防回归安全网）。

> **不在本阶段**：暂不改动既有生效业务 Handler 的三层 DI 结构与前端巨石组件拆解（留待 M2~M5）。

---

## 2. 任务清单

### 2.1 工程门禁与工具链
- [ ] 在 `frontend/package.json` 补齐 `eslint`、`@typescript-eslint/eslint-plugin`、`@typescript-eslint/parser`、`eslint-plugin-react-hooks`、`eslint-plugin-react-refresh` 开发依赖，并新增 `.eslintrc.cjs`（保持与 `code-contract` 同系列规则，使用 `npm install --no-package-lock`，严禁生成 `package-lock.json`）。
- [ ] 更新 `Makefile`：
  - `test` 目标对齐 `code-contract/Makefile`：自动占位 `frontend/dist`（如不存在），执行 `go fmt` 检查 + `go vet` + `go test -count=1 ./...`（排除 `frontend`）+ `cd frontend && npm test`；
  - `lint` 目标移除 `|| true`，明确执行 `cd frontend && ./node_modules/.bin/tsc --noEmit && npm run lint` 以及 `node ../code-common/scripts/check-overlay-guard.mjs frontend/src`；
  - （注：若当前存在 6 处 `ExecutionSchemeModal.tsx` 已知 overlay-guard 历史违规，为保证 M1 `make lint` 状态可验证，需评估是否在 M1 仅先将 `check-overlay-guard` 接入 `make lint` 并在 M1 或 M4 修复这 6 处；**推荐在 M1 一并先行修掉这 6 处高危弹层违规与 L1754 裸 `btn`，使 M1 结束时 `make lint` 即刻全绿**）。
- [ ] 修复 `handlers/arch_options_test.go` 与 `services/star_client.go` 的 `gofmt` 格式问题。

### 2.2 废弃死代码与冗余逻辑清理
- [ ] 删除前端零引用废弃页面：`frontend/src/pages/ManagedProtectedRules.tsx`、`frontend/src/pages/ManagedSyncBranch.tsx`。
- [ ] 删除前端冗余壳文件：`frontend/src/components/Drawer.tsx`、`frontend/src/components/Toast.tsx`，将全项目对 `./Drawer` / `./Toast` / `../components/Drawer` / `../components/Toast` 的导入改为直接从 `@code/common` 导入。
- [ ] 清理 `frontend/src/types.ts` 中仅被 `ManagedSyncBranch.tsx` 使用的废弃类型 `BatchRepoResult` / `ManagedBatchBranchLog`（核查无其他引用后删除）。
- [ ] 后端下线 4 条废弃路由（`main.go`）：`POST /managed-repos/batch-create-branch`、`GET /managed-repos/batch-branch-logs`、`GET /managed-repos/protected-rules`、`POST /managed-repos/protected-rules`，并删除 `handlers/managed_batch_branch.go`。
- [ ] 删除 `database/db.go`（L60-78）残留的硬编码 `admin@code-shield.com` / `admin123` 种子用户创建逻辑（统一由 `main.go` `commonAuth.EnsureSeedAdmin` 接管），同步清理多余的 `bcrypt` / `datatypes` 导入。

### 2.3 日志路径隔离与模型拆解锁定
- [ ] 在 `models/config.go` 中增加 `Server.ExecutionLogDir` 配置项（默认 `"logs"`），修改 `handlers/execution.go` 使用可配置目录而非硬编码相对路径 `"logs/build_logs"`；测试中统一使用 `t.TempDir()`，并清理 git 跟踪或遗留的 `handlers/logs/` 测试日志产物。
- [ ] 将 `models/models.go` 按域拆分为 `shared.go`、`pipeline.go`、`mr.go`、`execution.go`、`managed_repo.go`、`approval.go`、`compliance.go`、`committer.go`（保持所有结构体名与 JSON/GORM Tag 不变）。
- [ ] 为全部 **16 张存量自有业务表**显式实现 `TableName() string` 方法锁定现有表名（对照 [04-database-schema.md](../02-design/04-database-schema.md)）。

---

## 3. TDD 测试与验证清单（Red -> Green -> Refactor）

- [ ] **TDD-M1-01**：在 `database/db_test.go` 新增测试 `TestOwnModels_ExplicitTableNames`，断言 `database.OwnModels()` 中全部 16 个模型均实现 `Tabler` 接口且返回精确锁定表名。
- [ ] **TDD-M1-02**：在 `handlers/execution_test.go` 验证设置临时日志目录后，`ReportExecutionLog` 不再向 `handlers/logs/` 写入文件，而是写入指定临时目录。
- [ ] **TDD-M1-03**：新增 `handlers/contract_baseline_test.go`（使用 `testdb.SetupIsolatedDB`），覆盖核心现网契约基线，供 M2~M3 持续回归：
  - `GET /api/execution-schemes` 返回结构校验（包含 `branchs`、`custom_attributes` 等关键字段）；
  - `GET /api/merge-gate/...` 响应大写 `Status` / `Message` 及 HTTP 200；
  - `GET /api/repos`、`GET /api/managed-repos`、`GET /api/managed-repos/committers`、`GET /api/mr/hook` 响应分页结构；
  - 已下线路由（`POST /api/managed-repos/batch-create-branch` 等 4 条）返回 `404`。
- [ ] **TDD-M1-04**：确认本地 PostgreSQL 启用并在隔离库 `TEST_DB_DSN` 下运行 `make test`，确认全仓原有 15 个测试 + 新增测试 **0 SKIP 全 PASS**。

---

## 4. 阶段验收门禁（Exit Gate）
1. `TEST_DB_DSN='host=127.0.0.1 port=5432 user=postgres ... dbname=postgres sslmode=disable' make test` 全部 PASS，**0 SKIP**。
2. `make lint`（`tsc --noEmit` + `eslint` + `check-overlay-guard`）**0 警告、0 错误**。
3. `make build` 成功生成 `frontend/dist` 与 `code-pipeline` 二进制。
4. 工作区无 `package-lock.json`，无 `handlers/logs/` 残留，更新本任务卡勾选后单独 `git commit && git push`。
