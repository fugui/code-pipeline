# 任务卡：代码仓创建独立审核人机制与架构元素强制绑定 (`08-repo-approval-and-arch-binding-tasks`)

> 关联设计：[07-repo-creation-approval-and-arch-binding.md](../02-design/07-repo-creation-approval-and-arch-binding.md) · 接口契约：[04-repo-approval-and-reviewer-api.md](../03-api/04-repo-approval-and-reviewer-api.md)

---

## M1：`code-bench` 事务化同步与架构元素绑定

- [x] **Red**：在 `code-bench/handlers/repo_sync_test.go` 编写单测，覆盖 `existing` 单/多节点绑定、已绑节点冲突回滚事务、重复重试幂等、`create` 新建 `module`/`group` 绑定、非法/重名回滚事务。
- [x] **Green**：扩展 `code-bench/handlers/repo_sync.go`（`ManagedRepoSyncItem.ArchBinding`、`ManagedRepoSyncResult.BoundArchElementIDs`、`db.Transaction` 原子 Upsert + 绑定/新建）。
- [x] **Gate**：`TEST_DB_DSN=... make test`、`make lint`、`make build` 全绿，提交并推送 `code-bench`。

## M2：`code-pipeline` 后端 — 审核人配置、强绑定与状态机

- [x] **Red**：
  - 更新 `database/db_test.go`（17 张自有模型及 `pipeline_approval_reviewers` 表名校验）。
  - 更新 `handlers/contract_baseline_test.go`（断言 `POST /api/managed-repos` 返回 `404`）。
  - 新增 `handlers/managed_approval_workflow_test.go`（覆盖审核人 CRUD/RBAC、独立审核人审批 + 内部服务 JWT、作用域分流、禁止自审、非名单 `pipeline_admin` 越权 403、`super_admin` 兜底、架构强绑定校验、占位防冲突、撤回释放、分步失败与 `retry-provision` 幂等补偿、保护分支审核）。
- [x] **Green**：
  - 模型与迁移：`models/approval.go`、`database/db.go`、`internal/testutil/testutil.go`。
  - 仓储层：`repositories/approval_reviewer_repo.go`、`repositories/approval_repo.go`、`repositories/managed_repo_repo.go`、`repositories/store.go`。
  - 跨服务客户端：`services/bench_sync_client.go`（内部服务 JWT 透传架构绑定）。
  - 领域服务：`services/approval_reviewer_service.go`、`services/managed_approval_service.go`、`services/container.go`。
  - 路由与处理器：`handlers/managed_approval.go`、`handlers/routes.go`；清理下线的 `CreateManagedRepo` 死代码。
- [x] **Gate**：`TEST_DB_DSN=... make test` 零 SKIP 全绿。

## M3：`code-pipeline` 前端 — 建仓强绑定、审批中心与审核人配置

- [x] **Red**：新增 `frontend/src/utils/approvalHelpers.test.ts`，覆盖架构树索引/占用判定、子系统自动反推、单子系统一致性校验、提单 Payload 构建与重提表单提取。
- [x] **Green**：
  - 类型与 API：`src/types.ts`、`src/api/approvals.ts`、`src/api/managedRepos.ts`、`src/api/index.ts`。
  - 建仓抽屉：`src/pages/managed-repos/hooks/useManagedReposData.ts`、`useManagedRepoActions.ts`、`CreateRepoModal.tsx`、`ManagedReposPage.tsx`（强制绑定已有/同步新建架构节点、强制纳管提示、支持从驳回/撤回单重提）。
  - 审批中心与配置：`src/pages/ManagedApprovals.tsx`、`src/pages/managed-approvals/ReviewerConfigPanel.tsx`、`src/pages/ManagedApprovals.css`（基于 `getApprovalCapabilities` 与单据 `can_review`/`can_withdraw`/`can_retry_provision` 渲染，抽屉展示架构绑定全路径与补偿重试按钮；审核人配置页签含启停/删除/新增编辑抽屉）。
  - 侧边栏待办角标：`src/App.tsx`、`src/components/AppSidebar.tsx`、`src/index.css`（`pending_review_count > 0` 显示徽标）。
- [x] **Gate**：`make test`、`make lint`（`tsc` + `eslint --max-warnings 0` + `check-overlay-guard.mjs`）全绿。

## M4：全量终验、静态门禁与双仓交付

- [x] 执行 [01-verification-and-deployment-guide.md](../06-ops/01-verification-and-deployment-guide.md) 全部隔离库测试、静态债务扫描、`make lint` 与 `make build`。
- [x] 核对 `git status` / `git diff` 并更新任务卡勾选状态，`git commit` + `git push`。
