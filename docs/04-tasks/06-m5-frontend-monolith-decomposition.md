# M5 作战卡：前端 6 大巨石组件拆解（功能与交互零改版）

> 关联设计：[03-frontend-architecture-and-css.md](../02-design/03-frontend-architecture-and-css.md)

---

## 1. 目标与范围
1. 将超过 800 行的 **6 个前端巨型组件/页面**按领域子组件 + Hook + 独立 `.css` 彻底拆细（目标单文件控制在 <= 350~400 行左右，状态聚合清晰）。
2. 在拆解同时，对这 6 个模块自身原有的内联 `style={{}}`、硬编码色值与 JS hover 一并迁入各自新建的 `.css` 文件（加速 M6 清零进度）。
3. 严守**视觉与交互零改版**：所有表单校验规则、按钮文案、筛选联动、深链跳转、表格列顺序与模态框交互与拆解前完全一致。

---

## 2. 任务清单

### 2.1 `ManagedRepos.tsx` 拆解（3,925 行 / 82 `useState` -> `pages/managed-repos/`）
- [ ] 抽离状态与数据 Hook：`hooks/useManagedReposData.ts`（分组树、列表分页、筛选项、联动汇总加载、深链参数解析）、`hooks/useManagedRepoActions.ts`（同步、归档/隐藏、Onboard/Offboard/Retry、ACL、审计触发）。
- [ ] 拆出侧栏与筛选栏：`components/GroupTreeSidebar.tsx`、`components/RepoFilterToolbar.tsx`、`components/LinkageSummaryBar.tsx`。
- [ ] 拆出列表与详情抽屉：`components/RepoTable.tsx`、`components/RepoDetailDrawer.tsx`（内部拆出概览/分支监控/合规报告/关联信息子面板）。
- [ ] 拆出弹窗：`components/CreateGroupModal.tsx`、`components/CreateRepoModal.tsx`、`components/EditRepoModal.tsx`、`components/BatchEditModal.tsx`、`components/AclModal.tsx`。
- [ ] 主容器 `ManagedReposPage.tsx` 负责组合协调（并保留 `pages/ManagedRepos.tsx` 重导出或更新路由导入），配套 `ManagedRepos.css` 迁移其 323 处内联样式与 43 处色值、8 处 JS hover。

### 2.2 `ExecutionSchemeModal.tsx` 拆解（2,249 行 / 25 `useState` -> `components/execution-scheme/`）
- [ ] 抽离表单状态与提交校验 Hook：`hooks/useExecutionSchemeForm.ts`。
- [ ] 拆出分区子组件：`components/BasicSchemeSection.tsx`、`components/LanguageRulesSection.tsx`、`components/TriggerScheduleSection.tsx`、`components/CustomAttributesSection.tsx`。
- [ ] 精简主弹窗 `ExecutionSchemeModal.tsx` 并配套 `ExecutionSchemeModal.css`（迁移 148 处内联样式、43 处色值、2 处 JS hover）。

### 2.3 `PipelineConfig.tsx`、`ManagedCommitters.tsx`、`Repos.tsx`、`SyncDiffModal.tsx` 拆解
- [ ] `pages/PipelineConfig.tsx`（1,399 行 -> `pages/pipeline-config/`）：拆出 `PipelineGroupSection.tsx`、`PipelineGroupModal.tsx`、`PipelineListSection.tsx`、`GroupPipelinesModal.tsx` 与 `PipelineConfig.css`（迁移 193 处内联样式、30 处色值、2 处 JS hover）。
- [ ] `pages/ManagedCommitters.tsx`（1,043 行 -> `pages/managed-committers/`）：拆出 `CommitterFilterBar.tsx`、`CommitterTable.tsx`、`CommitterFormModal.tsx`、`CommitterDetailDrawer.tsx`、`MergeGateLogsTab.tsx` 与 `ManagedCommitters.css`（迁移 121 处内联样式、13 处色值、6 处 JS hover）。
- [ ] `pages/Repos.tsx`（982 行 -> `pages/repos/`）：拆出 `RepoFilterBar.tsx`、`RepoRowSchemes.tsx` 与 `Repos.css`（迁移 83 处内联样式、15 处色值、10 处 JS hover）。
- [ ] `components/SyncDiffModal.tsx`（817 行 -> `components/sync-diff/`）：拆出 `DiffCategoryTable.tsx`、`DiffAttributeChanges.tsx` 与 `SyncDiffModal.css`（迁移 146 处内联样式、40 处色值）。

---

## 3. TDD 测试与验证清单（Red -> Green -> Refactor）

- [ ] **TDD-M5-01**：新增 `frontend/src/components/execution-scheme/schemeFormUtils.test.ts`（提取自表单校验与自定义属性 JSON 序列化/反序列化纯函数）：验证创建与编辑态语言非空校验、时间格式与 `custom_attributes` 合并逻辑。
- [ ] **TDD-M5-02**：新增 `frontend/src/components/sync-diff/syncDiffUtils.test.ts`：验证四类差异分组计算与批量勾选状态联动纯函数。
- [ ] **TDD-M5-03**：保留并扩展 `frontend/src/utils/managedRepoLinkage.test.ts`，确保拆解后 `ManagedRepos` 深链解析、单个/批量编辑 payload 构建（含 `0` 哨兵值）100% 通过。
- [ ] **TDD-M5-04**：确认所有 6 个拆分域单文件均可读可控，且 `tsc --noEmit` / `eslint` / `check-overlay-guard.mjs` 全绿。

---

## 4. 阶段验收门禁（Exit Gate）
1. `make lint`（`tsc --noEmit` + `eslint --max-warnings 0` + `check-overlay-guard.mjs`）**全绿零警告**。
2. `TEST_DB_DSN=... make test` 全仓 Go + 前端测试 **全绿 0 SKIP**。
3. `make build` 成功生成 `frontend/dist` 与单二进制 `code-pipeline`。
4. 更新本任务卡勾选状态并单独 `git commit && git push`。
