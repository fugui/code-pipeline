# M4 作战卡：前端底座修复、Router 化、统一 API 层与弹层门禁

> 关联设计：[03-frontend-architecture-and-css.md](../02-design/03-frontend-architecture-and-css.md)

---

## 1. 目标与范围
1. 修复微前端样式加载顺序（`App.tsx` 首行导入 `./index.css`）与 `index.css` 中 3 处 CSS 缺陷。
2. 清零 `ExecutionSchemeModal.tsx` 6 处 `check-overlay-guard.mjs` 违规与 1 处裸 `className="btn"`。
3. 建立 `frontend/src/api/` 统一请求层，替换全项目 **89 处散落原生 `fetch()`**；清零 **47 处 `any`**。
4. 重构 `App.tsx`（913 行 -> <= 250 行）：使用 React Router `<Routes>` 替代手写 pathname 判断，下沉业务弹窗状态。
5. 清零全项目 **32 处原生 `alert()` / `window.confirm()`**（全量替换为 `@code/common` `useToast` / `useConfirm`）；全量分页页面默认每页统一为 **25 条**。

---

## 2. 任务清单

### 2.1 样式基座与弹层门禁清零
- [ ] `frontend/src/App.tsx` 顶部（先于所有页面/组件导入）添加 `import './index.css'`。
- [ ] 修复 `frontend/src/index.css`：
  - 删除第 2 行外网 `fonts.googleapis.com` `@import`；
  - 修复第 18 行 `--text-secondary: var(--text-secondary);` 自引用为 `--text-secondary: var(--color-text-secondary);`；
  - 合并删除第 294 行重复的 `@keyframes fadeSlideUp`。
- [ ] 修复 `frontend/src/components/ExecutionSchemeModal.tsx`：
  - 将 L807/L822 手写 `position: 'fixed'` 全屏遮罩及 L814/L831/L1684/L1784 硬编码高位 `zIndex`（1000~1005）改造为 `@code/common` `<Modal>` 或使用 `var(--z-index-*)` Token；
  - 修复 L1754 裸 `className="btn"` 为语义化按钮类（如 `btn btn-secondary`）。

### 2.2 类型系统与统一 `src/api/` 层
- [ ] 完善 `frontend/src/types.ts`（或按域拆分为 `src/types/*.ts` 并由 `src/types.ts` 统一导出），消除全项目 **47 处 `any`**（含 `App.tsx` 8 处、`ExecutionSchemeModal.tsx` 19 处、`SyncDiffModal.tsx` 6 处、`ManagedRepos.tsx` 6 处、`PipelineConfig.tsx` 2 处、`ManagedApprovals.tsx` 2 处、`Dashboard.tsx` / `ManagedBranchHealth.tsx` / `types.ts` 各 1 处）。
- [ ] 新建 `frontend/src/api/client.ts` 及按域 API 模块（`auth.ts`、`options.ts`、`pipeline.ts`、`repos.ts`、`mr.ts`、`managedRepos.ts`、`approvals.ts`、`compliance.ts`、`committers.ts`）。
- [ ] 全量替换各页面与组件中的 **89 处散落 `fetch()`**，统一通过 `src/api/*` 发起请求与错误捕获。

### 2.3 `App.tsx` 路由化、弹窗提示与分页统一
- [ ] `App.tsx` 改用 React Router `<Routes>` / `<Route>` 声明式路由（全量兼容既有路径与微前端挂载，保持 `isEmbedded` 下路径匹配一致），移除手写 `location.pathname` 分支与冗余 `currentView` state。
- [ ] 将 `App.tsx` 中不属于全局登录态的 `pipelines`/`schemes`/`ExecutionSchemeModal`/`PipelineModal` 状态抽离为独立 `PipelineSchemeProvider` 或下沉至对应路由模块，精简 `App.tsx` 至 250 行以内。
- [ ] 替换全项目 **32 处原生 `alert()` / `confirm()`**（`App.tsx` 9 处、`PipelineConfig.tsx` 16 处、`ManagedRepos.tsx` 4 处、`ManagedCommitters.tsx` 1 处、`ManagedBranchHealth.tsx` 1 处等）为 `@code/common` `useToast` / `useConfirm`。
- [ ] 统一 `ManagedRepos.tsx`、`ManagedApprovals.tsx`、`RealtimeMr.tsx`、`RealtimeMrList.tsx`、`Repos.tsx`、`ManagedCommitters.tsx` 的 `usePagination` 与 `<Pagination>` 为 `defaultPageSize: 25`（选项 `15/25/50/100`）。

---

## 3. TDD 测试与验证清单（Red -> Green -> Refactor）

- [ ] **TDD-M4-01**：新增 `frontend/src/api/client.test.ts`（基于 `node:test` + Mock `globalThis.fetch`）：验证 `apiBase` 前缀拼接、Bearer Token 自动注入、非 2xx JSON 错误解析（提取 `error`/`message`）与 401 回调行为。
- [ ] **TDD-M4-02**：更新 `frontend/package.json` 的 `npm test` 脚本以运行 `src/**/*.test.ts`，确保现有 `managedRepoLinkage.test.ts`（6 个用例）与新增 API 客户端测试全绿。
- [ ] **TDD-M4-03**：静态扫描验证：
  - `any` = `0`
  - 散落 `fetch(`（除 `src/api/client.ts` 外）= `0`
  - 原生 `alert(`/`confirm(` = `0`
  - `check-overlay-guard.mjs` = `0` 违规
  - 裸 `className="btn"` = `0`

---

## 4. 阶段验收门禁（Exit Gate）
1. `make lint`（`tsc --noEmit` + `eslint --max-warnings 0` + `check-overlay-guard.mjs`）**全绿零警告**。
2. `TEST_DB_DSN=... make test` 全部 Go + 前端测试 **全绿 0 SKIP**。
3. `make build` 成功生成 `frontend/dist` 与单二进制 `code-pipeline`。
4. 更新本任务卡勾选状态并单独 `git commit && git push`。
