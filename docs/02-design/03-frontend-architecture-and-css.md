# 前端架构拆解与 100% Vanilla CSS 治理规范 (`03-frontend-architecture-and-css`)

本文档定义 `code-pipeline` 前端工程在 **M4 ~ M6** 阶段的模块化架构、统一 API 请求层、巨型组件拆解方案与样式债务彻底清零规范。

---

## 1. 微前端入口、样式基座与门禁修复（M4 优先）

### 1.1 微前端 CSS 加载顺序修复
- `frontend/vite.config.ts` 向宿主暴露 `./App`（`src/App.tsx`）与 `./menu`（`src/menu.ts`）。目前仅 `src/main.tsx` 导入了 `./index.css`，微前端嵌入模式下直接加载 `App.tsx` 存在样式顺序隐患。
- **修复要求**：必须在 `src/App.tsx` 顶部（早于任何页面和组件导入）显式 `import './index.css'`，保证 `@import '@code/common/src/styles/theme.css';` 的 `@layer` 优先级基准在双模下均先生效。

### 1.2 `frontend/src/index.css` 现存缺陷修复
1. **移除外网字体请求**：删除第 2 行 `@import url('https://fonts.googleapis.com/...')`，避免内网/无外网现网环境加载阻塞与控制台报错，直接沿用 `var(--font-family-sans)` / `var(--font-family-mono)`。
2. **修复 CSS 自引用失效**：第 18 行 `--text-secondary: var(--text-secondary);` 为无效自引用，修正为 `--text-secondary: var(--color-text-secondary);`。
3. **去重动画定义**：合并第 114 行与第 294 行重复定义的 `@keyframes fadeSlideUp`。

### 1.3 弹层规范门禁清零（`check-overlay-guard.mjs`）
当前 `src/components/ExecutionSchemeModal.tsx` 存在 **6 处合规门禁失败**：
- L807、L822：`position: 'fixed'` 手写全屏遮罩 -> 迁移至 `@code/common` 的 `<Modal>` 组件；
- L814、L831、L1684、L1784：硬编码高位 `zIndex`（1000、1001、1005、1002）-> 删除或使用 `--z-index-*` Token；
- L1754：裸 `className="btn"` -> 补齐语义变体（如 `className="btn btn-secondary"` 或 `btn-primary`）。

---

## 2. 路由化、统一 API 层与交互规范收口（M4）

### 2.1 `App.tsx` 路由与全局状态重构（913 行 -> <= 250 行）
- **标准 React Router 路由**：使用 `<Routes>` / `<Route>` + `<Navigate>` 替代原 `location.pathname` `if/else if` 字符串判断与 `currentView` state 同步。
- **路由与菜单对齐**：保留全部现有路径兼容（`/dashboard`、`/repos`、`/pipeline-config`、`/mr/list`、`/mr/hook`、`/managed-repos/dashboard`、`/managed-repos/hub`、`/managed-repos`、`/managed-repos/approvals`、`/managed-repos/committers`、`/managed-repos/branch-health`、`/managed-repos/compliance`）。
- **状态解耦**：将 `App.tsx` 中 24 个顶层 state 里属于“流水线/执行方案弹窗”的部分下沉至独立的 `PipelineSchemeContext` 或由 `Repos` / `PipelineConfig` 页面各自持有，消除无关页面间状态耦合。

### 2.2 统一 `src/api/` 请求层（替代 89 处散落 `fetch()`）
建立 `src/api/` 目录：
```text
frontend/src/api/
├── client.ts          # 统一 request<T>(path, options)：自动拼接 apiBase、注入 Authorization、统一 JSON 解析与 ApiError 抛出
├── auth.ts            # 登录、OAuth2 配置、/me、改密
├── options.ts         # /system-options、/users
├── pipeline.ts        # pipelines、pipeline-groups、execution-schemes、supported-languages、sync/diff
├── repos.ts           # /repos、filter-options、branches、webhook、trigger、latest-log
├── mr.ts              # /mr/hook、/mr/list
├── managedRepos.ts    # managed-groups、managed-repos、linkage-summary、onboard/offboard/retry、acl、branches
├── approvals.ts       # managed-approvals CRUD 与审批动作
├── compliance.ts      # compliance baselines、audit、dashboard stats
└── committers.ts      # committers CRUD/dismiss/reactivate/sync、merge-gate-logs
```

### 2.3 类型安全、交互提示与分页统一
- **清零 47 处 `any`**：完善 `src/types.ts`（或按域拆分 `src/types/`），补充 Catch 错误类型（`unknown` + 类型守卫）、表字段类型、API 响应接口与组件 Props，禁止 `: any` / `as any` / `<any>`（`ESLint` `@typescript-eslint/no-explicit-any` 设为 error）。
- **清零 32 处原生 `alert` / `confirm`**：全部替换为 `@code/common` 的 `useToast()` 与 `useConfirm()`（`<ToastProvider>` + `<ConfirmProvider>`）。
- **分页默认值统一为 25**：`ManagedRepos`、`ManagedApprovals`、`RealtimeMr`、`RealtimeMrList`、`Repos`、`ManagedCommitters` 全部对齐 `defaultPageSize: 25`（选项 `15 / 25 / 50 / 100`），同步 `useSearchParams` 状态。

---

## 3. 6 大巨型组件拆解蓝图（M5 核心）

> 拆解铁律：仅拆分代码结构，**保持渲染出的 DOM 结构、文案、表单校验规则、按钮权限与后端请求交互 100% 不变**。

| 源巨型文件 | 当前规模 | 目标目录与子模块拆分方案 |
| :--- | :---: | :--- |
| `pages/ManagedRepos.tsx` | **3,925 行 / 82 `useState`** | `pages/managed-repos/`：`ManagedReposPage.tsx`（主装配）+ `hooks/useManagedReposData.ts` + `hooks/useManagedRepoActions.ts` + `components/GroupTreeSidebar.tsx` + `components/RepoFilterToolbar.tsx` + `components/RepoTable.tsx` + `components/RepoDetailDrawer.tsx`（含概览/分支/合规/关联 Tab）+ `components/CreateGroupModal.tsx` + `components/CreateRepoModal.tsx` + `components/EditRepoModal.tsx` + `components/BatchEditModal.tsx` + `components/AclModal.tsx` + `ManagedRepos.css` |
| `components/ExecutionSchemeModal.tsx` | **2,249 行 / 25 `useState`** | `components/execution-scheme/`：`ExecutionSchemeModal.tsx`（主弹窗壳与提交流程）+ `hooks/useExecutionSchemeForm.ts` + `components/BasicSchemeSection.tsx` + `components/LanguageRulesSection.tsx` + `components/TriggerScheduleSection.tsx` + `components/CustomAttributesSection.tsx` + `ExecutionSchemeModal.css` |
| `pages/PipelineConfig.tsx` | **1,399 行 / 18 `useState`** | `pages/pipeline-config/`：`PipelineConfigPage.tsx` + `components/PipelineGroupSection.tsx` + `components/PipelineGroupModal.tsx` + `components/PipelineListSection.tsx` + `components/GroupPipelinesModal.tsx` + `PipelineConfig.css` |
| `pages/ManagedCommitters.tsx` | **1,043 行 / 24 `useState`** | `pages/managed-committers/`：`ManagedCommittersPage.tsx` + `components/CommitterFilterBar.tsx` + `components/CommitterTable.tsx` + `components/CommitterFormModal.tsx` + `components/CommitterDetailDrawer.tsx` + `components/MergeGateLogsTab.tsx` + `ManagedCommitters.css` |
| `pages/Repos.tsx` | **982 行 / 11 `useState`** | `pages/repos/`：`ReposPage.tsx` + `components/RepoFilterBar.tsx` + `components/RepoRowSchemes.tsx` + `Repos.css` |
| `components/SyncDiffModal.tsx` | **817 行 / 4 `useState`** | `components/sync-diff/`：`SyncDiffModal.tsx` + `components/DiffCategoryTable.tsx` + `components/DiffAttributeChanges.tsx` + `SyncDiffModal.css` |

其余中型页面（`ManagedApprovals.tsx` 668L、`RealtimeMr.tsx` 577L、`Dashboard.tsx` 477L、`RealtimeMrList.tsx` 450L、`ManagedCompliance.tsx` 398L、`ManagedBranchHealth.tsx` 319L、`ManagedDashboard.tsx` 285L、`PipelineModal.tsx` 274L、`ExecutionLogModal.tsx` 104L）保持职责聚合，但在 M6 全部完成 CSS 外提与规范清零。

---

## 4. 100% Vanilla CSS 与双模主题清零规则（M6 核心）

### 4.1 样式清零原则（零视觉改版）
1. **外提静态内联样式（1,620 -> 0）**：
   - 将所有非动态的 `style={{ ... }}` 迁移至同级 `.css` 文件或 `index.css` 公共工具类（采用 `.code-pipeline-{module}-{element}--{modifier}` 扁平 BEM 命名）；
   - **唯一允许保留的内联 `style`（白名单）**：运行时动态计算的数值，如树节点缩进 `paddingLeft: \`${depth * 16}px\``、进度条宽度 `width: \`${pct}%\``、动态网格列宽或动态传入的颜色标识（若无固定 Token 映射）。
2. **清零硬编码十六进制色值（317 -> 0）**：
   - 全部替换为 `code-common/frontend/src/styles/theme.css` 定义的双模语义 Token（如 `--color-bg-surface`、`--color-bg-muted`、`--color-bg-input`、`--color-bg-hover`、`--color-text-primary`、`--color-text-secondary`、`--color-text-muted`、`--color-text-white`、`--color-border-primary`、`--color-primary`、`--color-success`、`--color-warning`、`--color-danger`、`--color-info` 及其 `*-subtle` / `*-border` 变体），保证亮暗双主题下可读性与视觉一致。
3. **清零 JS 模拟 hover（44 -> 0）**：
   - 删除所有 `onMouseEnter` / `onMouseLeave` 直接修改 `e.currentTarget.style.*` 的代码，全部改为原生 CSS `:hover` 伪类规则。
4. **复用 `@code/common` 样式与组件**：
   - 优先使用 `.btn btn-primary` / `btn-secondary` / `btn-danger`、`Drawer`、`Modal`、`Pagination`、`EmptyState`、`MultiMemberSearchSelect` 等公共资产。
