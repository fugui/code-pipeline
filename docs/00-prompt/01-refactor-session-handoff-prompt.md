# 新会话接力提示词：执行 `code-pipeline` M1 ~ M6 清理与重构

> 使用方式：在新的会话中直接复制下方代码块内容发送（建议配合 `/goal` 命令开启长程自动交付模式）。

```markdown
/goal 请接手 `/home/ubuntu/codes/code-pipeline` 的全面代码清理与重构任务。项目已完成 M0（SDD + TDD 文档建制），现在请你严格按照 SDD + TDD 流程依次实施 **M1 -> M2 -> M3 -> M4 -> M5 -> M6**，直至所有阶段门禁与量化清零指标全部达标。

### 第一步：必读上下文（按顺序阅读，严禁跳过）
1. 阅读工作区规范 `/home/ubuntu/codes/AGENTS.md`
2. 阅读文档总索引 `docs/README.md`
3. 阅读特性边界与红线 `docs/01-features/01-feature-matrix.md`
4. 阅读架构设计文档：
   - `docs/02-design/01-system-architecture.md`
   - `docs/02-design/02-backend-di-and-clients.md`
   - `docs/02-design/03-frontend-architecture-and-css.md`
   - `docs/02-design/04-database-schema.md`
5. 阅读接口契约与 ADR：
   - `docs/03-api/01-http-api-contract.md`
   - `docs/05-adr/01-legacy-table-preservation-and-prefix-policy.md`
   - `docs/05-adr/02-backend-three-layer-di-refactoring.md`
   - `docs/05-adr/03-frontend-de-monolith-and-vanilla-css.md`
6. 阅读路线图与验证手册：
   - `docs/04-tasks/01-roadmap.md`
   - `docs/06-ops/01-verification-and-deployment-guide.md`

### 第二步：必须严守的 7 项重构铁律
1. **现网功能零破坏**：除 M1 明确下线的废弃页面/路由（`ManagedProtectedRules.tsx`、`ManagedSyncBranch.tsx`、`/managed-repos/batch-create-branch`、`/managed-repos/batch-branch-logs`、`/managed-repos/protected-rules`）外，**所有生效接口的 URL、鉴权模式、JSON 请求/响应字段（含历史字段名如 `branchs`、大写 `Status`/`Message`、`ExecutionScheme` 现有字段）保持 100% 不变**。
2. **存量数据表锁定**：`models/` 中 16 张存量自有表必须显式实现 `TableName()` 锁定现网既有表名，严禁重命名或删除存量表；后续所有新增业务表必须带 `pipeline_` 前缀。严禁在生产启动时对 `users`、`departments`、`architecture_elements`、`repositories`、`sys_audit_logs` 共享表执行 `AutoMigrate`。
3. **后端全面三层 DI**：彻底消除业务层对全局 `database.DB` 和包级外部客户端函数的依赖，统一改为 `Repository -> Service -> Handler` 面向接口依赖注入，并在 `main.go` 集中装配；补齐所有写接口 `commonAudit.SetAuditContext` 审计；清零 59 处 `_ =` 忽略错误；`StartGroupSyncQueue` 接入优雅停机；无界并发加信号量限流。
4. **前端彻底去巨石与统一层**：拆解 `ManagedRepos.tsx`、`ExecutionSchemeModal.tsx`、`PipelineConfig.tsx`、`ManagedCommitters.tsx`、`Repos.tsx`、`SyncDiffModal.tsx` 及 `App.tsx`；用 React Router `<Routes>` 替代手写 `location.pathname` 分发；抽离统一 `src/api/` 层替代 89 处裸 `fetch()`；清零 47 处 `any` 与 32 处原生 `alert/confirm`（改用 `@code/common` `useToast`/`useConfirm`）。
5. **100% Vanilla CSS 与主题双模**：修通 `App.tsx` 首行引入 `./index.css` 及 `index.css` 已知缺陷；清零 6 处 `check-overlay-guard.mjs` 违规与裸 `className="btn"`；清零 317 处硬编码色值、44 处 JS `onMouseEnter`/`onMouseLeave` hover 改写；将全项目 1,620 处内联 `style={{}}`（除纯动态计算值外）全部迁移至外部 `.css` 文件；**同时严格保证现网 UI 布局、文案与交互行为零改版**。
6. **分页统一对齐**：全量分页列表默认每页统一为 **25 条**（选项 `15/25/50/100`），后端统一分页助手双兼容 `page_size` 与 `pageSize`。
7. **禁止提交 `package-lock.json`**：前端依赖安装如涉及 `npm install`，严格使用 `npm install --no-package-lock` 并保持 `frontend/.npmrc` 配置 `package-lock=false`。

### 第三步：严格按 Milestone TDD 节奏逐段推进（严禁跳阶段）
按 `docs/04-tasks/02-m1...` -> `03-m2...` -> `04-m3...` -> `05-m4...` -> `06-m5...` -> `07-m6...` 顺序逐个实施：
1. 读取当前 Milestone 任务卡，按卡内 **TDD 测试清单** 先写/补测试（Red），再做结构重构与实现（Green），再清理优化（Refactor）。
2. 每个 Milestone 结束时，必须执行并通过以下**硬性验收门禁**（隔离库测试严禁 SKIP，注意测试前检查本机 PostgreSQL 连接并设置安全白名单 `TEST_DB_DSN`，禁止指向生产/共享业务库）：
   - `TEST_DB_DSN='host=127.0.0.1 port=5432 user=postgres password=<按本地环境> dbname=postgres sslmode=disable' make test`（Go + 前端测试全部 PASS 且 **0 SKIP**）
   - `make lint`（`tsc --noEmit` + `eslint` + `check-overlay-guard.mjs` 全部零警告通过）
   - `make build`（前后端全量单二进制构建成功，清理或保留符合 `.gitignore`）
   - 核对并更新当前 Milestone 任务卡中的完成勾选状态
3. 验收全绿后，清理临时后台进程/日志，按 Conventional Commits 立即执行 `git commit` 与 `git push`，再推进下一个 Milestone。

### 第四步：M6 终验量化清零检查
全部 6 个 Milestone 完成后，按 `docs/06-ops/01-verification-and-deployment-guide.md` 执行全仓静态债扫描命令，验证：
- Go 忽略错误 `_ =` = `0`
- 缺失审计写接口 = `0`
- 业务层全局 `database.DB` 引用 = `0`
- Go 测试 `SKIP` = `0`
- 前端 `any` = `0`、原生 `alert/confirm` = `0`、散落 `fetch()` = `0`（仅 `src/api/` 底层客户端保留）、硬编码十六进制色值 = `0`、JS 模拟 hover = `0`、非动态内联 `style={{}}` = `0`、弹层门禁违规 = `0`、裸 `className="btn"` = `0`
确认全部归零并推送远端后汇报最终结果。
```
