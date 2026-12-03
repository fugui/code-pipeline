# 代码仓合规检查与一键合格需求规格 (`02-repo-compliance-and-auto-remediation`)

- **状态**：草案 / 待现网 API 契约确认
- **日期**：2026-12-03
- **关联文档**：
  - [系统技术设计](../02-design/08-repo-compliance-and-auto-remediation.md)
  - [HTTP API 契约与现网采集清单](../03-api/05-repo-compliance-and-remediation-api.md)
  - [TDD 实施任务卡](../04-tasks/09-repo-compliance-and-remediation-tasks.md)
  - [现网功能边界矩阵](./01-feature-matrix.md)

---

## 1. 背景与现状 Gap 深度分析

当前 `code-pipeline` 已具备「代码仓合规基线配置」页面（`/managed-repos/compliance`）及初版巡检引擎骨架（`services/compliance_engine.go`），但从**「合规检查可信落地」**与**「一键合格自动治理」**两个核心视角审视，功能尚未形成可信赖的业务闭环，存在以下 11 项结构性 Gap：

### 1.1 视角一：合规检查侧（5 大 Gap）

1. **假合规（Fail-Open）陷阱导致结果失真**：
   - `services/compliance_engine.go`（L467-477）在调用 `GetRemoteRepoDetail`、`GetRemoteMrSetting`、`GetRemoteRepoMembers` 失败时直接静默吞错。
   - 后续 15 余条规则（L498-686）在远端响应为 `nil` 时，`else` 分支一律默认判 `Passed = true` 并填充伪造的合规文案（例如上游不通或 `403` 时仍显示 `禁止自审自合: true`）。
   - 当前结果模型仅有 `Passed: bool` 二态，缺乏 `unknown`（采集失败/权限不足）与 `exempted`（已审批豁免）语义。
2. **关键规则空壳、盲判与数据口径风险**：
   - `merge_gate_registered`（L790-793）硬编码返回 `Passed = true`（`"待接入仓库检查"`），完全未核验。
   - 分支保护 3 条规则（`default_branch_protected`、`force_push_disabled`、`mr_audit_required`，L425-459）未拉取远端 `protected_branches` 实时策略，仅查本地规则表，且查不到时只要分支监控缓存中 `IsProtected == true` 就盲判 `force_push_disabled` 与 `mr_audit_required` 通过。
   - `webhook_registered`（L785-788）仅读取本地 `ManagedRepository.WebhookRegistered` 布尔缓存，未调用已有的 `CheckWebhookRegistered` 核验远端 Hook 是否被人工误删；且 `managed_approval_service.go`（L827-862）在注册失败打日志后仍写死 `WebhookRegistered: true`。
   - `repo_storage_limit` 直接将 `remoteDetail.Statistics.StorageSize` 与 MB 阈值比较，未核实不同托管平台（如 GitLab 返回 Bytes vs CodeHub 返回 MB）的单位差异；`GetRemoteRepoMembers` 未显式分页，大仓存在漏检风险。
3. **前端下钻链路断裂（看得到基线，看不到单仓明细）**：
   - 后端已提供 `GET /api/managed-repos/:id/compliance/report` 与 `POST /api/managed-repos/:id/compliance/audit`，但前端 `frontend/src/api/compliance.ts` 未接入单仓接口。
   - 代码仓大盘 `RepoTable.tsx` 缺少合规评分/等级列与合规筛选条件；仓库管控抽屉 `RepoDetailDrawer.tsx` 只有「分支审计 / 权限同步 / 台账与架构」3 个 Tab，缺少「合规诊断」Tab，导致在 `ManagedDashboard.tsx` 点击“合规评分最低 Top5”跳转仓库后无法查看具体挂了哪些项。
4. **巡检触发纯手工、同步阻塞超时与无历史趋势**：
   - `main.go` 未挂载定时巡检任务，分支审计与全量合规巡检完全依赖管理员手工触发。
   - `TriggerComplianceAudit` 在 HTTP 请求内同步串行遍历所有活跃仓，仓数增多后极易撞上 `write_timeout: 120s` 或触发上游 429 限流，且前端无异步任务进度反馈。
   - `ReplaceRepoReport` 每次巡检直接物理删除旧报告再插入新记录，无法沉淀历史趋势与整改前后对比证据。
5. **“一刀切”全局基线与业务多样性冲突**：
   - `ComplianceBaseline` 表虽预留了 `GroupIDs`，但 `ResolveBaselineForRepo` 与 `ManagedCompliance.tsx` 锁死单一全局基线，且无带审批与有效期的单仓规则豁免机制。核心产线仓、工具仓、文档仓适用同一套 29 条严格规则，容易产生大量误报。

### 1.2 视角二：一键合格（自动配置下发）侧（6 大 Gap）

1. **远端写接口严重缺失**：
   - `codehub.Client` 与 `pipeline.Client` 当前几乎只有只读接口，写接口仅有建仓、建/删分支、静态模板的 `ConfigureBranchProtection`、ACL 授权、Webhook 注册及硬编码的 `UpdateRepoSettings`。
   - 缺失 4 类核心写能力：① 修改项目基础安全属性（`visibility`、`security`、`request_access_enabled`）；② 修改 MR 评审与门禁设置（涉及 11 条 MR/质量/追溯规则）；③ 保护分支规则的查询与幂等原地更新；④ Merge Gate 门禁的查询与注册。同时服务账号 Token 在现网是否具备全部纳管仓的写权限尚未摸底确认。
2. **规则未按“可自动修复性”与“阻断风险”分级**：
   - 29 条规则中并非全部适合“一键修改”（如未合并僵尸分支不可自动删除、容量超限需清理大文件/GC、个人 Committer 直接移除会导致研发卡单），若不分类治理，一键操作既不完整也不安全。
3. **缺少变更预览（Dry-Run Diff）与防炸雷前置预检（Pre-flight Check）**：
   - 若仓库尚未绑定 CI 流水线或 CodeCheck 任务、或有效 Committer 人数不足，盲目下发 `pipeline_succeed_required`、`mr_codecheck_enabled`、`approval_min_approvers` 等强门禁，会导致该仓所有 MR 瞬间全部卡死、研发停摆。
4. **缺少修复任务状态机、改前快照与一键回滚**：
   - 一键合格涉及多个外部写接口组合调用，容易出现部分成功、部分失败；缺少修改前远端配置快照（Before Snapshot）、部分失败单独重试与出错后一键回滚能力。
5. **存量治理与增量建仓脱节（新建仓“出生即不合规”）**：
   - `managed_approval_service.go` 在 `repo_create` 审批通过后仅创建空仓、注册 Webhook 和极简设置，未复用合规基线初始化 MR 设置、默认分支保护与 Merge Gate。
6. **权限全锁在管理员，业务 Owner 无法自助**：
   - 单仓巡检与管控能力全部位于 `RequireAdmin` 路由组下，代码仓第一责任人（Owner）无法自助复检并推进自己仓库的整改。

---

## 2. 业务目标与核心设计原则

### 2.1 业务目标

1. **检查真实可信**：消除所有 Fail-Open 假合规逻辑，打通「大盘总览 → 仓库列表 → 合规诊断抽屉 → 历史趋势」闭环，做到定时巡检、真实可信、问题可定位。
2. **修复安全可控**：构建 `Plan（Diff 预览 + 预检）→ Apply（分项下发 + 快照留痕）→ Verify（自动复检）` 三段式「一键合格」引擎，并支持基于改前快照的一键回滚。
3. **源头出生即合规**：审批建仓通过时默认注入基线安全策略，做到新增代码仓零新增合规债。
4. **业务自助推进**：允许仓库 Owner 在权限边界内自助发起单仓复检与单仓一键合格，释放平台管理员瓶颈。

### 2.2 五大设计原则

1. **Fail-Closed 四态原则**：采集失败或无权限一律标记 `unknown`，绝不默认判定通过；支持 `passed` / `failed` / `unknown` / `exempted` 四态模型。
2. **风险分级与防误伤原则**：明确区分「低风险安全配置（`safe`）」「合入阻断类强门禁（`blocking`）」「人工整改项（`high_risk`）」；阻断类开关必须通过 Pre-flight 预检且默认提示确认。
3. **Read-Modify-Write 防覆写原则**：调用远端设置更新接口前必须先拉取远端全量当前配置，仅覆写用户勾选的合规字段后再写回，严禁发送残缺载荷把业务已有设置清零。
4. **不可逆与强人工项边界原则**：严禁自动删除未合并分支、严禁自动移出个人 Committer、严禁越过 Pre-flight 强开阻断门禁。
5. **双模联调与契约锁定原则**：面向 `codehub.Client` 接口编程，同步升级开发环境 `gitlab-proxy` 支撑离线端到端集成测试。

---

## 3. 29 条合规规则全量治理矩阵

以下矩阵与 `services/compliance_engine.go` 中 `DefaultComplianceRules()` 的全部 **29 个 `check_key`** 严格对齐：

| # | `check_key` | 所属维度 | 中文名 | 默认严重度 | 权威数据源 | 修复类型 | 风险等级 | 前置预检（Pre-flight Check） | 修复 / 治理方式 |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 1 | `private_repo_required` | `global_config` | 私有代码仓 | `critical` | 远端项目详情 (`visibility`) | `auto` | `blocking` | 若当前为 `public`，提示外部克隆/公开依赖影响 | 远端更新 `visibility="private"`（或配置目标值） |
| 2 | `non_open_source_required` | `global_config` | 非开源受控仓 | `critical` | 远端项目详情 (`security`) | `auto` | `safe` | 确认远端 API 支持更新 `security` 且 Token 有权 | 远端更新 `security` 为非开源值（如 `private`/`inner_source`） |
| 3 | `request_access_disabled` | `global_config` | 禁止随意申请权限 | `important` | 远端项目详情 (`request_access_enabled`) | `auto` | `safe` | 无特殊前置依赖 | 远端更新 `request_access_enabled=false` |
| 4 | `has_description` | `global_config` | 仓库有描述信息 | `suggestion` | 远端详情 & 本地 `description` | `guided` | `safe` | 需人工填写有意义的描述 | 引导跳转「编辑仓库元数据」，支持同步远端描述 |
| 5 | `has_language` | `global_config` | 仓库有语言标识 | `suggestion` | 远端 `main_repository_language` & 本地 `language` | `guided` | `safe` | 需人工确认主语言 | 引导跳转「编辑仓库元数据」补齐语言标识 |
| 6 | `repo_storage_limit` | `global_config` | 仓库容量 ≤ 阈值(MB) | `suggestion` | 远端 `statistics.storage_size` | `manual` | `high_risk` | 需人工排查大文件/历史对象 | 仅展示容量超限详情与 `git gc`/LFS 清理指南，不自动执行 |
| 7 | `disable_merge_by_self` | `mr_review_security` | 禁止自己合并自己的 MR | `critical` | 远端 MR 设置 (`disable_merge_by_self`) | `auto` | `safe` | 无 | 远端 MR 设置更新为 `true`（Read-Modify-Write） |
| 8 | `can_force_merge_disabled` | `mr_review_security` | 严禁开启特权强制合并 | `critical` | 远端 MR 设置 (`can_force_merge`) | `auto` | `safe` | 无 | 远端 MR 设置更新为 `false` |
| 9 | `reset_approvals_on_push` | `mr_review_security` | 新代码推送重置 Approvals | `important` | 远端 MR 设置 (`reset_approvals_on_push`) | `auto` | `safe` | 无 | 远端 MR 设置更新为 `true` |
| 10 | `discussions_resolved_required` | `mr_review_security` | 合入前解决所有评审意见 | `important` | 远端 MR 设置 / 项目详情 | `auto` | `safe` | 无 | 远端更新 `only_allow_merge_if_all_discussions_are_resolved=true` |
| 11 | `approval_min_approvers` | `mr_review_security` | 法定审核人门槛 ≥ 阈值 | `important` | 远端 MR 设置 (`approval_required_approvers`) | `auto` | `blocking` | 检查仓库内 Active Committer 人数是否 ≥ 阈值 | 预检通过后更新 `approval_required_approvers` 为目标阈值 |
| 12 | `pipeline_succeed_required` | `quality_gate` | 流水线成功才允许合入 | `critical` | 远端 MR 设置 / 项目详情 | `auto` | `blocking` | 检查本平台是否已关联有效流水线及 MR 绑定方案 | 预检通过后更新 `only_allow_merge_if_pipeline_succeeds=true` |
| 13 | `must_pass_quality_gate` | `quality_gate` | 必须通过质量门禁 | `important` | 远端 MR 设置 (`must_pass_quality_gate`) | `auto` | `blocking` | 检查关联流水线/质量门禁配置是否存在 | 预检通过后更新 `must_pass_quality_gate=true` |
| 14 | `mr_codecheck_enabled` | `quality_gate` | 必须开启代码静态检查 | `important` | 远端 MR 设置 (`mr_codecheck`) | `auto` | `blocking` | 检查是否已创建并关联 CodeCheck 任务 | 预检通过后更新 `mr_codecheck=true` |
| 15 | `forced_rebuild_required` | `quality_gate` | 合并前强制重新触发构建 | `suggestion` | 远端 MR 设置 (`forced_rebuild_pipeline_before_merge`) | `auto` | `blocking` | 检查是否已绑定 CI 构建流水线 | 预检通过后更新 `forced_rebuild_pipeline_before_merge=true` |
| 16 | `must_relate_issue` | `traceability` | MR 必须关联需求/缺陷工作项 | `important` | 远端 MR 设置 (`must_relate_issue`) | `auto` | `blocking` | 提示需确认项目已在平台绑定需求/缺陷项目空间 | 确认后更新 `must_relate_issue=true` |
| 17 | `issues_check_passed_required` | `traceability` | 关联工作项必须状态校验通过 | `suggestion` | 远端 MR 设置 (`need_all_issues_check_passed`) | `auto` | `blocking` | 检查 `must_relate_issue` 已开启且工作项校验可用 | 确认后更新 `need_all_issues_check_passed=true` |
| 18 | `auto_delete_source_branch` | `traceability` | 合入后自动删除源特性分支 | `suggestion` | 远端 MR 设置 (`delete_source_branch_when_merged`) | `auto` | `safe` | 无 | 远端 MR 设置更新为 `true` |
| 19 | `default_branch_protected` | `branch_protection` | 默认分支已设置保护 | `critical` | 远端 `protected_branches`（实时查询） | `auto` | `safe` | 检查非空仓且 `default_branch` 在远端存在 | 远端新增默认分支保护规则，并同步写回本地规则表 |
| 20 | `force_push_disabled` | `branch_protection` | 禁止 Force Push | `critical` | 远端 `protected_branches` (`allow_force_push`) | `auto` | `safe` | 确认默认分支已存在 | 幂等更新远端保护规则 `allow_force_push=false` |
| 21 | `mr_audit_required` | `branch_protection` | 强制 MR 审核 | `important` | 远端 `protected_branches` (`push_access_level` / `code_review_required`) | `auto` | `safe` | 确认默认分支已存在 | 幂等更新远端保护规则 `push_access_level=0` 且开启 MR 审核 |
| 22 | `stale_unmerged_limit` | `branch_hygiene` | 僵死未合并分支数 ≤ 阈值 | `important` | `managed_branch_monitors` + 远端分支审计 | `manual` | `high_risk` | 绝不可自动删除未合并代码 | 引导进入「分支审计」Tab 通知作者确认或手工清理 |
| 23 | `stale_merged_limit` | `branch_hygiene` | 已合并待清理分支数 ≤ 阈值 | `suggestion` | `managed_branch_monitors` + 远端分支审计 | `guided` | `safe` | 剔除保护分支与默认分支，展示待删列表二次确认 | 弹窗确认后调用现有 `POST .../branches/cleanup` 清理 |
| 24 | `has_owner` | `ownership` | 有明确负责人 | `critical` | 本地 `managed_repositories.owner_id` | `guided` | `safe` | 需选定在职有效用户 | 引导编辑元数据设置 `owner_id` 并同步 `code-bench` |
| 25 | `has_department` | `ownership` | 已归属部门 | `important` | 本地 `managed_repositories.department_id` | `guided` | `safe` | 可根据负责人所属部门推荐默认值 | 引导编辑元数据填充部门并同步 `code-bench` |
| 26 | `has_subsystem` | `ownership` | 已归属子系统 | `suggestion` | 本地 `managed_repositories.subsystem_id` | `guided` | `safe` | 可从已绑定的 `architecture_elements` 自动反推 | 引导绑定架构元素或编辑元数据填充子系统 |
| 27 | `committer_group_required` | `ownership` | Committer 必须来自群组受控 | `important` | 远端全量成员 (`GetRemoteRepoMembers` 分页) | `manual` | `high_risk` | 直接移除个人 Committer 会阻断合入 | 仅列出非群组 Committer 名单与引导转入受控群组 |
| 28 | `webhook_registered` | `engineering` | Webhook 已注册 | `important` | 远端 `CheckWebhookRegistered` 实时校验 | `auto` | `safe` | 确认 `webhook_callback_url` 已配置 | 调用 `RegisterWebhook` 幂等补注册并回写本地缓存 |
| 29 | `merge_gate_registered` | `engineering` | Merge Gate 已注册 | `important` | 远端 Merge Gate 状态实时查询 | `auto` | `safe` | 确认本平台 `/api/merge-gate/verify` 可被远端访问 | 调用远端接口注册 Merge Gate 回调地址 |

---

## 4. 角色与权限矩阵

| 操作能力 | 普通登录成员 | 仓库 Owner（`repo.owner_id == uid`） | 管理员（`pipeline_admin` / `super_admin`） | 审计等级 |
| :--- | :---: | :---: | :---: | :--- |
| 查看全域基线规则说明 | ✅ | ✅ | ✅ | 只读 |
| 查看单仓合规报告、历史趋势与修复日志 | ✅ | ✅ | ✅ | 只读 |
| 触发单仓实时合规巡检 | ❌ | ✅ | ✅ | P2 |
| 触发单仓「一键合格」Plan / Apply / 回滚 | ❌ | ✅ | ✅ | P1 |
| 触发全量合规巡检 & 查看异步任务进度 | ❌ | ❌ | ✅ | P2 |
| 批量「一键合格」Plan / Apply | ❌ | ❌ | ✅ | P1 |
| 编辑合规基线模板（启停/阈值/分组绑定） | ❌ | ❌ | ✅ | P1 |
| 审批/管理单仓规则豁免（`exemptions`） | ❌ | 申请（规划） | ✅ | P1 / P0 |

---

## 5. 分阶段演进路线与 Non-Goals

### 5.1 演进路线（Phase 0 ~ Phase 3）

- **Phase 0（现网契约摸底与定标）**：核实 CodeHub 真实读写 API、Token 权限与 QPS 限流，采集脱敏响应样本归档至 `docs/07-references/codehub/`，最终确认 4 项业务策略。
- **Phase 1（把合规检查做真、做准、做可见 — MVP 1）**：四态 Fail-Closed 引擎 + 补齐远端真实数据源 + 后台 Worker 池异步巡检与定时任务 + 按日历史快照 + 前端「合规诊断」Tab 与大盘列/筛选闭环。
- **Phase 2（上线安全可控的「单仓一键合格」+「建仓即合规」— MVP 2）**：远端写客户端 + `gitlab-proxy` 适配 + `Plan -> Apply -> Verify` 修复引擎 + Before 快照回滚 + 仓库 Owner 自助化 + 审批建仓默认合规初始化。
- **Phase 3（规模化治理与长效运营）**：多套分层基线（按组/标签绑定）+ 带有效期审批的规则豁免 + 批量一键合格 + 定时巡检配置漂移（Drift）主动预警。

### 5.2 明确不做的事项（Non-Goals）

1. **绝不静默自动删除未合并僵尸分支**（`stale_unmerged_limit` 仅通知引导，防止误删研发未合入代码）。
2. **绝不静默移除个人 Committer**（`committer_group_required` 仅展示违规明细并引导迁入受控群组）。
3. **绝不绕过 Pre-flight 预检强行批处理开启阻断门禁**，避免造成业务仓 MR 集体卡死。
4. **不修改现网 16 张存量物理表名**（严格遵守 [ADR-01](../05-adr/01-legacy-table-preservation-and-prefix-policy.md)）。
