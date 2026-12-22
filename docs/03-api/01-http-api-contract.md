# HTTP API 契约与兼容性基线 (`01-http-api-contract`)

本文档冻结 `code-pipeline` 在 `main.go` 中暴露的全部 HTTP 接口清单（前置路径统一为 `/api`，微前端嵌入模式经 `commonServer.Run` 自动剥离 `/pipeline` 前缀），作为 **M1 ~ M6 重构“现网零破坏”的契约基线**。

---

## 1. 现网零破坏核心兼容红线

在 M1~M3 后端三层 DI 与代码拆解过程中，以下历史契约细节**必须 100% 原样保留，不得私自“美化”或重命名**：
1. **历史 JSON 字段名锁定**：
   - `ExecutionScheme.Branch` 的 JSON Tag 保持为 `"branchs"`（非 `"branch"`）。
   - `ExecutionScheme` 返回结构继续保留现有字段（含 `password`、`custom_attributes` 等）。
   - `MergeGateResponse` 字段继续使用大写 `"Status"`（`"success"` / `"failed"`）与 `"Message"`，且无论参数校验成功或失败均返回 `HTTP 200`（CodeHub 平台契约要求）。
   - `GetRepoBranches` / `GetMrEvents` / `GetRepos` / `GetUsers` / `GetCommitters` / `GetMergeGateLogs` 等既定分页返回格式（`items`, `total`, `page`, `page_size` 或 `pageSize`, `totalPages`）保持原样。
2. **分页参数双兼容（M3 统一助手）**：
   - 统一分页解析同时支持 `?page_size=` 与 `?pageSize=`（缺省时统一默认 `25`，现网已有显式入参按入参执行）。
3. **免密/回调接口鉴权不变**：
   - `/api/webhook`、`/api/report/*`、`/api/v1/report/*`、`/api/merge-gate/*` 继续保持现网免认证模式，不新增破坏三方调用方的强制校验。

---

## 2. 免密公开与三方回调接口（无需 JWT）

| 方法 | 路径 | Handler | 审计策略 | 用途与契约说明 |
| :--- | :--- | :--- | :--- | :--- |
| `POST` | `/api/login` | `Login` | `SetAuditContext` (P2) | 本地账号密码登录（仅 `standalone_mode` 或 `password_login_enabled` 启用时放行） |
| `GET` | `/api/auth/config` | `GetAuthConfig` | 读接口 | 返回 `oauth2_enabled`、`password_login_enabled`、`dept_api_url` |
| `GET` | `/api/oauth2/authorize` | `StartOAuth2Flow` | 读接口 | 生成 OAuth2 State 并跳转企业 SSO |
| `GET` | `/api/oauth2/callback` | `OAuth2Callback` | `SetAuditContext` (P2) | 企业 SSO 回调换取用户信息并签发 Portal JWT |
| `POST` | `/api/webhook` | `HandleWebhook` | `commonAudit.Skip` | 接收 GitLab/CodeArts MR Hook，解析 `.proto`/`pg/` 变更并落库 `MrEvent` |
| `POST` | `/api/report/execution-log` | `ReportExecutionLog` | `commonAudit.Skip` | 三方构建/代码检查执行日志上报（详情见 [02-third-party-execution-log-api.md](./02-third-party-execution-log-api.md)） |
| `POST` | `/api/report/build-log` | `ReportExecutionLog` | `commonAudit.Skip` | 同上别名端点（缺省 `task_type=build`） |
| `POST` | `/api/report/code-check-log` | `ReportExecutionLog` | `commonAudit.Skip` | 同上别名端点（缺省 `task_type=code_check`） |
| `POST` | `/api/v1/report/execution-log` | `ReportExecutionLog` | `commonAudit.Skip` | 同上 `/v1` 前缀兼容端点 |
| `POST` | `/api/v1/report/build-log` | `ReportExecutionLog` | `commonAudit.Skip` | 同上 `/v1` 构建日志别名端点 |
| `POST` | `/api/v1/report/code-check-log` | `ReportExecutionLog` | `commonAudit.Skip` | 同上 `/v1` 代码检查日志别名端点 |
| `GET` | `/api/merge-gate/verify` | `MergeGateVerify` | 读接口 | Merge Gate 门禁健康检查（返回 `{"Status":"success","Message":""}`） |
| `GET` | `/api/merge-gate/projects/:project_id/merge_requests/:mr_iid/username/:username` | `CheckMergeGate` | 读+写 `MergeGateLog` | 执行拦截器链短路判定，fail-close 降级 |

---

## 3. 受保护全员接口（`AuthMiddleware` 登录可访问）

### 3.1 账号与系统字典
| 方法 | 路径 | Handler | 审计要求 | 用途说明 |
| :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/me` | `GetMe` | 读接口 | 返回当前登录用户信息、角色列表与关联部门 |
| `PATCH` | `/api/password` | `UpdatePassword` | `SetAuditContext` (P1) | 独立模式修改当前用户密码 |
| `GET` | `/api/system-options` | `GetSystemOptions` | 读接口 | 返回 `users`、`departments`、`products`、`subsystems` 下拉全集字典 |
| `GET` | `/api/users` | `GetUsers` | 读接口 | 用户分页模糊搜索（支持 `department_id` 子树筛选，`pageSize` 上限兼容至 `1000`） |

### 3.2 MR 看护与构建看板
| 方法 | 路径 | Handler | 审计要求 | 用途说明 |
| :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/mr/hook` | `GetMrEvents` | 读接口 | 分页查询 `MrEvent`（支持 `repo` / `author` 模糊筛选） |
| `GET` | `/api/mr/hook/:id` | `GetMrEventDetail` | 读接口 | 查询单条 MR Webhook 事件详情（含原始 `payload`） |
| `GET` | `/api/mr/list` | `GetMrListFromGit` | 读接口 | 并发穿透托管平台获取实时 MR 列表（M2 增加并发上限信号量限流） |
| `GET` | `/api/dashboard/stats` | `GetDashboardStats` | 读接口 | 控制中心统计卡片、成功率、最近执行报告与高频失败仓榜单 |

### 3.3 流水线、代码仓镜像与执行方案（全员只读/触发）
| 方法 | 路径 | Handler | 审计要求 | 用途说明 |
| :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/repos` | `GetRepos` | 读接口 | 分页及多维筛选代码仓镜像（`product_id`/`subsystem_id` 联动、`has_scheme`、`owner_name`） |
| `GET` | `/api/repos/filter-options` | `GetRepoFilterOptions` | 读接口 | 代码仓筛选项字典 |
| `GET` | `/api/repos/:id` | `GetRepoDetails` | 读接口 | 单仓镜像详情 |
| `POST` | `/api/repos/:id/trigger` | `TriggerRepo` | **M3 补齐 Audit (P1)** | 触发仓库对应分支执行方案 |
| `GET` | `/api/repos/:id/latest-log` | `GetRepoLatestLog` | 读接口 | 获取仓库最近一条执行报告日志 |
| `GET` | `/api/repos/:id/branches` | `GetRepoBranches` | 读接口 | 穿透三方平台获取代码仓分支列表 |
| `GET` | `/api/repos/:id/webhook` | `CheckRepoWebhook` | 读接口 | 检查仓库 Webhook 注册状态 |
| `GET` | `/api/pipeline-groups` | `GetPipelineGroups` | 读接口 | 查询流水线组及组内流水线负载 |
| `GET` | `/api/pipelines` | `GetPipelines` | 读接口 | 查询物理流水线列表 |
| `GET` | `/api/execution-schemes` | `GetExecutionSchemes` | 读接口 | 查询执行方案列表（附带 `WebURL` 与 `CodeCheckerTaskWebURL`） |
| `GET` | `/api/execution-schemes/supported-languages` | `GetSupportedLanguages` | 读接口 | 读取 `rule_sets` 配置的支持编程语言列表 |
| `POST` | `/api/execution-schemes/:id/run` | `RunExecutionScheme` | **M3 补齐 Audit (P1)** | 手动触发执行方案 |

### 3.4 被管代码仓、审批、合规与 Committer（全员只读/申请）
| 方法 | 路径 | Handler | 审计要求 | 用途说明 |
| :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/managed-groups` | `GetManagedGroups` | 读接口 | 获取嵌套被管组全量树节点 |
| `GET` | `/api/managed-repos` | `GetManagedRepos` | 读接口 | 多维过滤分页获取被管代码仓列表（支持部门子树、产品/子系统联动） |
| `GET` | `/api/managed-repos/linkage-summary` | `GetManagedReposLinkageSummary` | 读接口 | 被管仓与 CodeBench 三端关联统计汇总 |
| `GET` | `/api/managed-repos/:id/branches_audit` | `GetManagedRepoBranchAudit` | 读接口 | 读取单仓缓存分支健康状态列表 |
| `POST` | `/api/managed-repos/:id/branches_audit/notify` | `NotifyBranchOwner` | **M3 补齐 Audit (P2)** | 通知分支负责人清理陈旧分支 |
| `GET` | `/api/managed-approvals` | `GetManagedApprovals` | 读接口 | 查询审批单列表（非管理员仅看本人申请） |
| `POST` | `/api/managed-approvals` | `CreateManagedApproval` | **M3 补齐 Audit (P1)** | 提交建仓或保护分支审批申请 |
| `GET` | `/api/managed-repos/compliance/baseline` | `GetGlobalComplianceBaseline` | 读接口 | 获取全局默认合规基线 |
| `GET` | `/api/managed-repos/compliance/baselines` | `GetComplianceBaselines` | 读接口 | 获取合规基线模板列表 |
| `GET` | `/api/managed-repos/compliance/baselines/:id` | `GetComplianceBaseline` | 读接口 | 获取单个合规基线模板 |
| `GET` | `/api/managed-repos/compliance/default-rules` | `GetDefaultComplianceRules` | 读接口 | 获取内置默认合规检查规则集 |
| `GET` | `/api/managed-repos/:id/compliance/report` | `GetRepoComplianceReport` | 读接口 | 获取单仓最新合规报告快照 |
| `GET` | `/api/managed-repos/dashboard/stats` | `GetManagedDashboardStats` | 读接口 | 被管仓合规大盘统计（KPI、等级分布、僵死分支 Top5、整改清单） |
| `GET` | `/api/managed-repos/committers` | `GetCommitters` | 读接口 | 分页查询 Committer 列表（支持部门子树与多字段排序） |
| `GET` | `/api/managed-repos/committers/filter-options` | `GetCommitterFilterOptions` | 读接口 | Committer 岗位类型与部门树筛选项 |
| `GET` | `/api/managed-repos/committers/:id` | `GetCommitter` | 读接口 | Committer 详情与任免变更日志 |
| `GET` | `/api/managed-repos/merge-gate-logs` | `GetMergeGateLogs` | 读接口 | 分页查询 Merge Gate 门禁拦截日志 |

---

## 4. 管理员专属接口（`RequireAdmin(RolePipelineAdmin)`）

### 4.1 审批核准与 Webhook
| 方法 | 路径 | Handler | 审计要求 | 用途说明 |
| :--- | :--- | :--- | :--- | :--- |
| `POST` | `/api/managed-approvals/:id/approve` | `ApproveManagedApproval` | **M3 补齐 Audit (P1)** | 核准审批单并自动执行远程建仓/Bench 同步或保护分支配置 |
| `POST` | `/api/managed-approvals/:id/reject` | `RejectManagedApproval` | **M3 补齐 Audit (P1)** | 驳回审批单 |
| `POST` | `/api/repos/:id/webhook` | `RegisterRepoWebhook` | **M3 补齐 Audit (P1)** | 注册代码仓 Webhook 与仓配置 |

### 4.2 被管组与被管代码仓管控
| 方法 | 路径 | Handler | 审计要求 | 用途说明 |
| :--- | :--- | :--- | :--- | :--- |
| `POST` | `/api/managed-groups` | `CreateManagedGroup` | **M3 补齐 Audit (P1)** | 引入顶层被管根组（远程校验 GroupID） |
| `POST` | `/api/managed-groups/:id/sync` | `SyncManagedGroup` | **M3 补齐 Audit (P1)** | 入队递归同步被管组子树与分支审计 |
| `POST` | `/api/managed-groups/:id/toggle-hide` | `ToggleGroupHide` | **M3 补齐 Audit (P1)** | 隐藏/恢复显示被管组 |
| `DELETE` | `/api/managed-groups/:id` | `DeleteManagedGroup` | **M3 补齐 Audit (P0)** | 原子级联清理根组及其下属子组、被管仓、分支监控、保护规则与 ACL |
| `POST` | `/api/managed-repos` | `CreateManagedRepo` | **M3 补齐 Audit (P1)** | 在远程与本地创建被管代码仓 |
| `PATCH` | `/api/managed-repos/batch` | `BatchUpdateManagedRepos` | `SetAuditContext` (P1) | 批量更新被管仓归属元数据（含 `0` 哨兵清空） |
| `PATCH` | `/api/managed-repos/:id` | `UpdateManagedRepo` | `SetAuditContext` (P1) | 更新单个被管仓元数据；若在 CodeBench 存在在管台账（活跃或归档）则自动单向同步（已移除 `sync_to_bench` 开关字段） |
| `POST` | `/api/managed-repos/onboard-bench` | — | — | **已下线（返回 404）**。存量仓统一通过 `arch_bind` 审批流绑定架构模块后自动纳管至 CodeBench |
| `POST` | `/api/managed-repos/offboard-bench` | `OffboardManagedReposFromBench` | `SetAuditContext` (P1) | 批量通知 CodeBench 软停用代码仓（以 `repositories.is_active=false` 为唯一事实源；支持未回填 `project_id` 存量仓按 `bench_repo_ids` 兜底） |
| `POST` | `/api/managed-repos/:id/retry-sync` | `RetrySyncManagedRepoToBench` | `SetAuditContext` (P1) | 重试或立即同步单仓至 CodeBench（仅允许在管台账仓或上次同步失败仓） |
| `POST` | `/api/managed-repos/:id/branches` | `CreateManagedBranch` | **M3 补齐 Audit (P1)** | 在远程新建分支 |
| `POST` | `/api/managed-repos/:id/toggle-archive` | `ToggleRepoArchive` | **M3 补齐 Audit (P1)** | 归档/解档被管仓 |
| `POST` | `/api/managed-repos/:id/toggle-hide` | `ToggleRepoHide` | **M3 补齐 Audit (P1)** | 隐藏/显示被管仓 |
| `POST` | `/api/managed-acl` | `ConfigureManagedACL` | **M3 补齐 Audit (P1)** | 下发并记录组/仓成员或群组 ACL 权限 |
| `POST` | `/api/managed-repos/:id/branches_audit/trigger` | `TriggerManagedRepoBranchAudit` | **M3 补齐 Audit (P2)** | 即时触发单仓分支审计缓存刷新 |
| `POST` | `/api/managed-repos/:id/branches/cleanup` | `CleanupManagedBranches` | **M3 补齐 Audit (P0)** | 物理清理指定已合并陈旧分支 |

### 4.3 合规与 Committer 管控
| 方法 | 路径 | Handler | 审计要求 | 用途说明 |
| :--- | :--- | :--- | :--- | :--- |
| `PUT` | `/api/managed-repos/compliance/baseline` | `UpdateGlobalComplianceBaseline` | **M3 补齐 Audit (P1)** | 更新全局合规基线规则 |
| `POST` | `/api/managed-repos/compliance/baselines` | `CreateComplianceBaseline` | **M3 补齐 Audit (P1)** | 创建合规基线模板 |
| `PUT` | `/api/managed-repos/compliance/baselines/:id` | `UpdateComplianceBaseline` | **M3 补齐 Audit (P1)** | 更新指定合规基线模板 |
| `DELETE` | `/api/managed-repos/compliance/baselines/:id` | `DeleteComplianceBaseline` | **M3 补齐 Audit (P0)** | 删除非默认合规基线模板 |
| `POST` | `/api/managed-repos/compliance/audit` | `TriggerComplianceAudit` | **M3 补齐 Audit (P2)** | 触发全量被管仓合规巡检 |
| `POST` | `/api/managed-repos/:id/compliance/audit` | `TriggerSingleRepoComplianceAudit` | **M3 补齐 Audit (P2)** | 触发单仓合规巡检 |
| `POST` | `/api/managed-repos/:id/compliance/remote-check` | `TriggerRepoRemoteProtectionCheck` | **M3 补齐 Audit (P2)** | 刷新单仓远端保护分支状态检查 |
| `POST` | `/api/managed-repos/committers` | `CreateCommitter` | **M3 补齐 Audit (P1)** | 手工新增/任命 Committer 并刷新门禁缓存 |
| `PUT` | `/api/managed-repos/committers/:id` | `UpdateCommitter` | **M3 补齐 Audit (P1)** | 更新 Committer 信息 |
| `DELETE` | `/api/managed-repos/committers/:id` | `DeleteCommitter` | **M3 补齐 Audit (P0)** | 删除 Committer 并刷新门禁缓存 |
| `POST` | `/api/managed-repos/committers/:id/dismiss` | `DismissCommitter` | **M3 补齐 Audit (P1)** | 免职 Committer 并刷新门禁缓存 |
| `POST` | `/api/managed-repos/committers/:id/reactivate` | `ReactivateCommitter` | **M3 补齐 Audit (P1)** | 重新激活 Committer 并刷新门禁缓存 |
| `POST` | `/api/managed-repos/committers/sync` | `SyncCommitters` | **M3 补齐 Audit (P0)** | `super_admin` 专属：从 Star smartSheet 全量同步 Committer |
| `DELETE` | `/api/managed-repos/merge-gate-logs` | `ClearMergeGateLogs` | **M3 补齐 Audit (P0)** | 清空门禁拦截日志 |

### 4.4 流水线组、流水线与执行方案管控
| 方法 | 路径 | Handler | 审计要求 | 用途说明 |
| :--- | :--- | :--- | :--- | :--- |
| `POST` | `/api/pipeline-groups` | `CreatePipelineGroup` | `SetAuditContext` (P1) | 创建流水线组 |
| `PUT` | `/api/pipeline-groups/:id` | `UpdatePipelineGroup` | `SetAuditContext` (P1) | 更新流水线组 |
| `DELETE` | `/api/pipeline-groups/:id` | `DeletePipelineGroup` | `SetAuditContext` (P1) | 删除空流水线组 |
| `POST` | `/api/pipeline-groups/:id/pipelines` | `AttachDetachPipelinesToGroup` | **M3 补齐 Audit (P1)** | 批量挂载/解绑组内物理流水线 |
| `POST` | `/api/pipelines` | `CreatePipeline` | `SetAuditContext` (P1) | 创建物理流水线 |
| `PUT` | `/api/pipelines/:id` | `UpdatePipeline` | `SetAuditContext` (P1) | 更新物理流水线 |
| `DELETE` | `/api/pipelines/:id` | `DeletePipeline` | `SetAuditContext` (P1) | 删除物理流水线 |
| `GET` | `/api/pipelines/fetch-info` | `FetchPipelineInfoFromRemote` | 读接口 | 从三方拉取流水线元数据 |
| `POST` | `/api/execution-schemes` | `CreateExecutionScheme` | `SetAuditContext` (P1) | 创建执行方案并编排远端同步 |
| `PUT` | `/api/execution-schemes/:id` | `UpdateExecutionScheme` | `SetAuditContext` (P1) | 更新执行方案及远端联动 |
| `DELETE` | `/api/execution-schemes/:id` | `DeleteExecutionScheme` | `SetAuditContext` (P1) | 删除执行方案并逆向清理远端对象 |
| `POST` | `/api/execution-schemes/sync` | `SyncExecutionSchemes` | `SetAuditContext` (P0) | 远端全量覆盖同步本地执行方案 |
| `POST` | `/api/execution-schemes/diff` | `CalculateExecutionSchemeDiff` | 读对比 | 计算本地与远端执行方案差异 |
| `POST` | `/api/execution-schemes/sync-confirm` | `ConfirmSyncExecutionSchemes` | `SetAuditContext` (P0) | 确认执行方案差异同步 |
| `POST` | `/api/execution-schemes/sync-item` | `SyncSingleExecutionSchemeItem` | **M3 补齐 Audit (P0)** | 单条执行方案双向差异同步 |

---

## 5. M1 下线废弃路由清单

以下 4 条路由随对应废弃前端页面一并在 **M1** 下线，同时移除 `handlers/managed_batch_branch.go`：

- `POST /api/managed-repos/batch-create-branch`（原 `BatchCreateManagedBranches`）
- `GET /api/managed-repos/batch-branch-logs`（原 `GetManagedBatchBranchLogs`）
- `GET /api/managed-repos/protected-rules`（原 `GetProtectedBranchRules`）
- `POST /api/managed-repos/protected-rules`（原 `CreateProtectedBranchRule`）
