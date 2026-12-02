# 特性与需求边界矩阵 (`code-pipeline`)

本文档冻结 `code-pipeline` 在本次全面重构中的**现网功能范围、废弃下线清单与非目标 (Non-Goals)**，作为验证“重构后功能零重大变化”的单一事实基准。

---

## 1. 现网生效功能矩阵（7 大业务域）

| 域编号 | 功能域 | 前端入口（菜单 / 页面） | 后端核心路由前缀 | 核心能力与不变约束 |
| :--- | :--- | :--- | :--- | :--- |
| **F-01** | **构建控制中心与执行日志上报** | `/dashboard` (`Dashboard.tsx`)、`ExecutionLogModal.tsx` | `/api/dashboard/stats`、`/api/report/*`、`/api/v1/report/*` | 展示方案总数、仓数、定时计划数、构建统计与高频失败仓库榜单；第三方免密上报构建/代码检查日志并更新 `ExecutionReport` |
| **F-02** | **流水线配置与执行方案同步** | `/repos` (`Repos.tsx`)、`/pipeline-config` (`PipelineConfig.tsx`)、`PipelineModal.tsx`、`ExecutionSchemeModal.tsx`、`SyncDiffModal.tsx` | `/api/repos*`、`/api/pipelines*`、`/api/pipeline-groups*`、`/api/execution-schemes*` | 仓库按产品/子系统/部门/是否绑定方案分页筛选；流水线组调度（指定 `pipeline_id` 优先于 `group_id` 最小负载调度）；执行方案 CRUD 与三方双向同步（代码检查任务、MR 绑定、每日构建计划）、差异对比与单条/批量确认同步、远端执行日志穿透触发 |
| **F-03** | **MR 实时看护与全览** | `/mr/list` (`RealtimeMrList.tsx`)、`/mr/hook` (`RealtimeMr.tsx`) | `/api/webhook`、`/api/mr/hook*`、`/api/mr/list` | 免密接收托管平台 MR Webhook，识别 `.proto` / `pg/` 接口文件变更；分页查询 Webhook 事件；并发穿透托管平台实时获取活跃 MR 列表（M2 增加并发上限限流） |
| **F-04** | **被管代码仓大盘与嵌套组治理** | `/managed-repos/dashboard` (`ManagedDashboard.tsx`)、`/managed-repos/hub` (`ManagedRepos.tsx`) | `/api/managed-groups*`、`/api/managed-repos*`、`/api/managed-acl` | 嵌套组引入、异步队列递归同步与分支统计；被管仓创建、单仓/批量编辑（部门/子系统清空传 `0` 哨兵）、归档/隐藏切换、ACL 权限下发、CodeBench 单向接入/下线/重试同步及三端关联汇总与深链跳转 |
| **F-05** | **审批管理中心** | `/managed-repos/approvals` (`ManagedApprovals.tsx`) | `/api/managed-approvals*` | 全员提交 `repo_create` / `protected_branch` 审批单；管理员审批通过时自动远端建仓/配置保护分支规则，并按 `SyncToBench` 自动触发 CodeBench 同步 |
| **F-06** | **Committer 管理与 Merge Gate 门禁** | `/managed-repos/committers` (`ManagedCommitters.tsx`) | `/api/managed-repos/committers*`、`/api/managed-repos/merge-gate-logs`、`/api/merge-gate/*` | Committer 任免/状态流转/变更日志、部门子树筛选；`super_admin` 触发 Star smartSheet 全量同步；免认证 Merge Gate 引擎短路校验与内存缓存实时刷新 |
| **F-07** | **代码仓合规基线与分支健康** | `/managed-repos/compliance` (`ManagedCompliance.tsx`)、`/managed-repos/branch-health` (`ManagedBranchHealth.tsx`) | `/api/managed-repos/compliance/*`、`/api/managed-repos/:id/branches_audit*`、`/api/managed-repos/:id/branches/cleanup` | 6 大维度合规基线配置与全仓/单仓巡检评分（A/B/C/D）；分支健康度分类（`active` / `merged_stale` / `unmerged_stale`）、负责人通知与已合并陈旧分支批量清理 |

> 公共鉴权与基础字典能力（**F-00**）：`/api/login`、`/api/auth/config`、`/api/oauth2/*`、`/api/me`、`/api/password`、`/api/system-options`、`/api/users`，支持微前端共享 JWT 与独立部署 OAuth2/本地密码双模运行。

---

## 2. 已确认清理与下线清单（M1 执行）

以下历史遗留功能已在菜单与前端入口中下线且全前端零引用，经确认在 **M1** 中前后端一并彻底清理：

| 类别 | 清理对象 | 原位置 | 处置方式 | 依赖关联说明 |
| :--- | :--- | :--- | :--- | :--- |
| **前端废弃页面** | 保护分支规则独立页 | `frontend/src/pages/ManagedProtectedRules.tsx`（271 行） | 删除文件 | 全前端零引用，保护分支由审批中心与建仓流程统一管理 |
| **前端废弃页面** | 跨仓同步分支独立页 | `frontend/src/pages/ManagedSyncBranch.tsx`（401 行） | 删除文件 | 全前端零引用，不在 `menu.ts` 与 `App.tsx` 路由中 |
| **前端冗余壳文件** | `Drawer.tsx` / `Toast.tsx` | `frontend/src/components/Drawer.tsx`、`Toast.tsx` | 删除文件 | 仅 1~2 行 re-export `@code/common`，改为直接从 `@code/common` 导入 |
| **后端废弃接口** | `POST /api/managed-repos/batch-create-branch` | `handlers/managed_batch_branch.go`、`main.go` | 下线路由与 Handler | 原挂在非管理员全员组且无并发限制 |
| **后端废弃接口** | `GET /api/managed-repos/batch-branch-logs` | `handlers/managed_batch_branch.go`、`main.go` | 下线路由与 Handler | 与 `ManagedSyncBranch.tsx` 配套的废弃接口 |
| **后端废弃接口** | `GET /api/managed-repos/protected-rules`、`POST /api/managed-repos/protected-rules` | `handlers/managed_batch_branch.go`、`main.go` | 下线路由与 Handler | 与 `ManagedProtectedRules.tsx` 配套的废弃接口 |
| **后端冗余种子逻辑** | `admin@code-shield.com` 默认用户种子 | `database/db.go`（L60-78） | 删除冗余块 | 与 `main.go` 调用的 `commonAuth.EnsureSeedAdmin` 重复 |

**重要保留说明**：
- `models.ManagedProtectedBranchRule`（表 `managed_protected_branch_rules`）**必须保留**，因为 `handlers/managed_approval.go`（审批通过自动建规则）、`handlers/compliance.go` / `services/compliance_engine.go`（合规检查）与 `handlers/managed_repo.go`（删除根组级联清理）仍在使用。
- `models.ManagedBatchBranchLog`（表 `managed_batch_branch_logs`）在 M1 仅清理无用路由与前端 TS 类型引用，**严禁在生产数据库执行 `DROP TABLE`**。

---

## 3. 重构非目标（Non-Goals & 兼容铁律）

为保证现网平滑演进与 zero-regression，本次重构明确**不做**以下变更：

1. **不改变现网生效接口鉴权策略**：Webhook（`/api/webhook`）、执行日志上报（`/api/*/report/*`）、Merge Gate（`/api/merge-gate/*`）继续保持现有免密/信任模式，不新增破坏三方调用方的强制 Token 校验。
2. **不改动或脱敏现有 API 响应字段**：保持 `ExecutionScheme` 现有 JSON 返回字段（包含 `password`、`custom_attributes`、`branchs` 拼写）、`MergeGateResponse` 大写 `Status`/`Message`、`ExecutionReport` 字段结构等 100% 向后兼容。
3. **不重命名存量数据表**：16 张存量自有表通过 `TableName()` 锁定既有物理表名（详见 [ADR-01](../05-adr/01-legacy-table-preservation-and-prefix-policy.md)）。
4. **不做 UI 视觉改版**：前端组件拆分与 Vanilla CSS 迁移必须等比还原现有界面布局、颜色语义（双模主题下保持一致风格）、按钮文案与交互流程，不顺手重设计页面。
5. **不引入与重构无关的新业务特性**：所有新功能需求均在 M1~M6 清理重构闭环完成后，基于重构后的清晰底座再按 SDD + TDD 启动。
