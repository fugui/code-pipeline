# 代码仓合规检查与一键合格需求规格 (`02-repo-compliance-and-auto-remediation`)

- **状态**：已定稿 (Accepted — Phase 0 全部技术契约与 D-1~D-5 已锁定)
- **日期**：2026-12-03
- **关联文档**：
  - [系统技术设计](../02-design/08-repo-compliance-and-auto-remediation.md)
  - [HTTP API 契约与现网实测归档](../03-api/05-repo-compliance-and-remediation-api.md)
  - [TDD 实施任务卡](../04-tasks/09-repo-compliance-and-remediation-tasks.md)
  - [现网功能边界矩阵](./01-feature-matrix.md)

---

## 1. 背景与现状 Gap 深度分析

当前 `code-pipeline` 已具备「代码仓合规基线配置」页面（`/managed-repos/compliance`）及初版巡检引擎骨架（`services/compliance_engine.go`），但从**「合规检查可信落地」**与**「一键合格自动治理」**两个核心视角审视，功能尚未形成可信赖的业务闭环，存在以下 11 项结构性 Gap（含 Phase 0 现网实测直接暴露的 4 项存量线上缺陷）：

### 1.1 视角一：合规检查侧（5 大 Gap）

1. **假合规（Fail-Open）陷阱导致结果失真**：
   - `services/compliance_engine.go`（L467-477）在调用 `GetRemoteRepoDetail`、`GetRemoteMrSetting`、`GetRemoteRepoMembers` 失败时直接静默吞错。
   - 后续 15 余条规则（L498-686）在远端响应为 `nil` 时，`else` 分支一律默认判 `Passed = true` 并填充伪造的合规文案（例如上游不通或 `403` 时仍显示 `禁止自审自合: true`）。
   - 当前结果模型仅有 `Passed: bool` 二态，缺乏 `unknown`（采集失败/权限不足）与 `exempted`（已审批豁免）语义。
2. **关键规则空壳、盲判及现网实测暴露的 4 项存量线上缺陷**：
   - **存量缺陷 1（MR 设置路径错误）**：`codehub/repo.go` 硬编码了复数路径 `GET /projects/{id}/merge_requests/settings`，现网实测必报 `400`（网关将 `settings` 解析为 `merge_request_iid`）；真实路径为单数 **`/merge_requests/setting`**，导致线上所有 MR 规则均落入上述 `nil` 假合规分支。
   - **存量缺陷 2（语言字段类型不匹配）**：`codehub/repo.go` 将 `RemoteRepoDetail.MainRepositoryLanguage` 定义为 `*string`，但现网 `GET /projects/{id}` 实际返回数组 `["Go", "#00ADD8"]`（语言名 + 色值），直接导致整个项目详情 JSON 反序列化失败。
   - **存量缺陷 3（成员接口漏检大仓）**：`codehub/acl.go` 调用 `GET /projects/{id}/members` 仅返回直加成员，组继承成员占比高的大仓实测返回 0 条；必须改用 **`GET /projects/{id}/members/all`** 并循环分页（`per_page <= 100`）。
   - **存量缺陷 4（建仓保护分支生成空规则）**：`codehub/branch.go` 与 `managed_approval_service.go` 仅调用 `POST /projects/{id}/protected_branches` 且期望通过配置模板传角色字段，现网实际忽略这些字段，导致新建保护规则呈“所有人无 push/merge 权限”的空规则状态；必须改为 `POST /protected_branches` + `PUT /repository/branches/protect` 两步组合。
   - **其他空壳/盲判项**：`merge_gate_registered`（L790-793）硬编码返回 `Passed = true`；保护分支 3 条规则未拉取远端 `GET /protected_branches`（`{total, protected_branches[]}` 包装）实时策略；`webhook_registered` 未调远端 `GET /hooks` 核验（且建仓注册失败时写死 `true`）；`repo_storage_limit` 已实测确认现网 `statistics.storage_size` 单位为 **MB**，需注意离线 `gitlab-proxy` 的 Bytes→MB 转换。
3. **前端下钻链路断裂（看得到基线，看不到单仓明细）**：
   - 后端已提供 `GET /api/managed-repos/:id/compliance/report` 与 `POST /api/managed-repos/:id/compliance/audit`，但前端 `frontend/src/api/compliance.ts` 未接入单仓接口。
   - 代码仓大盘 `RepoTable.tsx` 缺少合规评分/等级列与合规筛选条件；仓库管控抽屉 `RepoDetailDrawer.tsx` 只有「分支审计 / 权限同步 / 台账与架构」3 个 Tab，缺少「合规诊断」Tab，导致在 `ManagedDashboard.tsx` 点击“合规评分最低 Top5”跳转仓库后无法查看具体挂了哪些项。
4. **巡检触发纯手工、同步阻塞超时与无历史趋势**：
   - `main.go` 未挂载定时巡检任务，分支审计与全量合规巡检完全依赖管理员手工触发。
   - `TriggerComplianceAudit` 在 HTTP 请求内同步串行遍历所有活跃仓，仓数增多后极易撞上 `write_timeout: 120s` 或触发上游限流，且前端无异步任务进度反馈。
   - `ReplaceRepoReport` 每次巡检直接物理删除旧报告再插入新记录，无法沉淀历史趋势与整改前后对比证据。
5. **“一刀切”全局基线与业务多样性冲突**：
   - `ComplianceBaseline` 表虽预留了 `GroupIDs`，但 `ResolveBaselineForRepo` 与 `ManagedCompliance.tsx` 锁死单一全局基线，且无带审批与有效期的单仓规则豁免机制。核心产线仓、工具仓、文档仓适用同一套 29 条严格规则，容易产生大量误报。

### 1.2 视角二：一键合格（自动配置下发）侧（6 大 Gap）

1. **远端写接口尚未接入客户端**：
   - `codehub.Client` 当前缺失项目安全属性修改（`PUT /projects/{id}` 且 `visibility`+`security` 必须成对传递）、MR 设置局部修改（`PUT /projects/{id}/merge_requests/setting`）、保护分支两步建规与原地更新（`PUT /projects/{id}/repository/branches/protect`）、Merge Gate 服务注册（`POST /api/v4/projects/{id}/mr_verify_services`）及 `403 CH.00401008` 无权限统一识别。
2. **规则未按“可自动修复性”与“阻断风险”分类**：
   - 29 条规则中并非全部适合“一键修改”（如未合并僵尸分支不可自动删除、容量超限需清理大文件/GC、个人 Committer 直接移除会导致研发卡单），若不分类治理，一键操作既不完整也不安全。
3. **缺少变更预览（Dry-Run Diff）与防炸雷前置预检（Pre-flight Check）**：
   - 若仓库尚未绑定 CI 流水线或 CodeCheck 任务、有效 Committer 人数不足、或为空仓（`empty_repo=true`），盲目下发 `pipeline_succeed_required`、`mr_codecheck_enabled`、`approval_min_approvers`、`default_branch_protected` 等开关，会导致该仓 MR 瞬间卡死或远端报错。
4. **缺少修复任务状态机、改前快照与一键回滚**：
   - 一键合格涉及多个外部写接口组合调用，容易出现部分成功、部分失败；缺少修改前远端配置快照（Before Snapshot）、防并发踩踏与漂移校验（`plan_hash`）、部分失败单独重试与出错后精准回滚能力。
5. **存量治理与增量建仓脱节（新建仓“出生即不合规”）**：
   - `managed_approval_service.go` 在 `repo_create` 审批通过后仅创建空仓、注册 Webhook 和极简设置，未复用合规基线初始化 MR 设置、带权限角色的默认分支保护与 Merge Gate。
6. **权限全锁在管理员，业务 Owner 无法自助**：
   - 单仓巡检与管控能力目前全部位于 `RequireAdmin` 路由组下，代码仓第一责任人（Owner）无法自助复检并推进自己仓库的整改。

---

## 2. 业务目标与核心设计原则

### 2.1 业务目标

1. **检查真实可信**：消除所有 Fail-Open 假合规逻辑并修复 4 项现网对接缺陷，打通「大盘总览 → 仓库列表 → 合规诊断抽屉 → 历史趋势」闭环，做到定时巡检、真实可信、问题可定位。
2. **修复安全可控**：构建 `Plan（Diff 预览 + 预检）→ Apply（分项下发 + 快照留痕）→ Verify（自动复检）` 三段式「一键合格」引擎，并支持基于改前快照的精准回滚。
3. **源头出生即合规**：审批建仓通过时默认注入基线安全策略与完整保护分支角色，做到新增代码仓零新增合规债。
4. **业务自助推进**：允许仓库 Owner 在权限边界内自助发起单仓复检与单仓一键合格，释放平台管理员瓶颈。

### 2.2 五大设计原则

1. **Fail-Closed 四态原则**：采集失败、403 无权限或限流一律标记 `unknown`，绝不默认判定通过；支持 `passed` / `failed` / `unknown` / `exempted` 四态模型。
2. **风险分级与防误伤原则**：明确区分「低风险安全配置（`safe`）」「合入阻断类强门禁（`blocking`）」「人工整改项（`high_risk`）」；阻断类开关必须通过 Pre-flight 预检且默认提示确认。
3. **局部更新与精确快照回滚原则**：现网 `PUT /merge_requests/setting` 与 `PUT /repository/branches/protect` 已实测为局部更新语义，写操作只下发变更字段；`PUT /projects/{id}` 严格成对传递 `visibility+security`；回滚仅还原本次实际修改过的字段，避免误覆盖业务后改配置。
4. **不可逆与凭据安全红线原则**：严禁自动删除未合并分支、严禁自动移出个人 Committer、严禁越过 Pre-flight 强开阻断门禁；**严禁将远端返回的明文 `hooks[].token`、`mr_verify_services[].private_key` 等敏感凭据落库快照或打印到日志**。
5. **双模联调与契约锁定原则**：只调用 `api/v4` 网关（严禁在后台调用需 SSO 的网页 BFF `/codehub/v1/*`），面向 `codehub.Client` 接口编程，同步升级开发环境 `gitlab-proxy` 支撑离线端到端集成测试。

---

## 3. 29 条合规规则全量治理矩阵

以下矩阵与 `services/compliance_engine.go` 中 `DefaultComplianceRules()` 的全部 **29 个 `check_key`** 及现网实测契约严格对齐：

| # | `check_key` | 所属维度 | 中文名 | 默认严重度 | 权威数据源 | 修复类型 | 风险等级 | 前置预检（Pre-flight Check） | 修复 / 治理方式 |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 1 | `private_repo_required` | `global_config` | 私有代码仓 | `critical` | `GET /projects/{id}` (`visibility`) | `auto` | `blocking` | 若当前为公开/内部可见，提示外部克隆与跨仓依赖影响 | `PUT /projects/{id}` **成对传** `visibility="private"` + 当前合法 `security` |
| 2 | `non_open_source_required` | `global_config` | 非开源受控仓 | `critical` | `GET /projects/{id}` (`security`) | `auto` | `safe` | 确认目标 `security` 枚举为 `confidential`（非 `open_source`） | `PUT /projects/{id}` **成对传** 当前合法 `visibility` + `security="confidential"` |
| 3 | `request_access_disabled` | `global_config` | 禁止随意申请权限 | `important` | `GET /projects/{id}` (`request_access_enabled`) | `auto` | `safe` | 无特殊前置依赖 | `PUT /projects/{id}` 更新 `request_access_enabled=false` |
| 4 | `has_description` | `global_config` | 仓库有描述信息 | `suggestion` | 远端详情 & 本地 `description` | `guided` | `safe` | 需人工填写有意义的描述 | 引导跳转「编辑仓库元数据」，支持同步远端描述 |
| 5 | `has_language` | `global_config` | 仓库有语言标识 | `suggestion` | 远端 `main_repository_language`（`["Go","#00ADD8"]` 数组）& 本地 `language` | `guided` | `safe` | 需人工确认主语言 | 引导跳转「编辑仓库元数据」补齐语言标识 |
| 6 | `repo_storage_limit` | `global_config` | 仓库容量 ≤ 阈值(MB) | `suggestion` | `GET /projects/{id}?statistics=true` (`statistics.storage_size`，单位 **MB**) | `manual` | `high_risk` | 需人工排查大文件/历史对象 | 仅展示容量超限详情与 `git gc`/LFS 清理指南，不自动执行 |
| 7 | `disable_merge_by_self` | `mr_review_security` | 禁止自己合并自己的 MR | `critical` | `GET /merge_requests/setting` (`disable_merge_by_self`) | `auto` | `safe` | 无 | `PUT /merge_requests/setting` 局部更新为 `true` |
| 8 | `can_force_merge_disabled` | `mr_review_security` | 严禁开启特权强制合并 | `critical` | `GET /merge_requests/setting` (`can_force_merge`) | `auto` | `safe` | 无 | `PUT /merge_requests/setting` 局部更新为 `false` |
| 9 | `reset_approvals_on_push` | `mr_review_security` | 新代码推送重置 Approvals | `important` | `GET /merge_requests/setting` (`reset_approvals_on_push`) | `auto` | `safe` | 无 | `PUT /merge_requests/setting` 局部更新为 `true` |
| 10 | `discussions_resolved_required` | `mr_review_security` | 合入前解决所有评审意见 | `important` | `GET /merge_requests/setting` (`only_allow_merge_if_all_discussions_are_resolved`) | `auto` | `safe` | 无 | 统一走 `PUT /merge_requests/setting` 局部更新为 `true` |
| 11 | `approval_min_approvers` | `mr_review_security` | 法定审核人门槛 ≥ 阈值 | `important` | `GET /merge_requests/setting` (`approval_required_approvers`) | `auto` | `blocking` | 通过 `/members/all` 分页核验 Active Committer 数 ≥ 阈值 | `PUT /merge_requests/setting` 局部更新 `approval_required_approvers` |
| 12 | `pipeline_succeed_required` | `quality_gate` | 流水线成功才允许合入 | `critical` | `GET /merge_requests/setting` (`only_allow_merge_if_pipeline_succeeds`) | `auto` | `blocking` | 检查本平台是否已关联有效流水线及 MR 绑定方案 | 预检通过后统一走 `PUT /merge_requests/setting` 更新为 `true` |
| 13 | `must_pass_quality_gate` | `quality_gate` | 必须通过质量门禁 | `important` | `GET /merge_requests/setting` (`must_pass_quality_gate`) | `auto` | `blocking` | 检查关联流水线/质量门禁配置是否存在 | `PUT /merge_requests/setting` 局部更新 `must_pass_quality_gate=true` |
| 14 | `mr_codecheck_enabled` | `quality_gate` | 必须开启代码静态检查 | `important` | `GET /merge_requests/setting` (`mr_codecheck`) | `auto` | `blocking` | 检查是否已创建并关联 CodeCheck 任务 | `PUT /merge_requests/setting` 局部更新 `mr_codecheck=true` |
| 15 | `forced_rebuild_required` | `quality_gate` | 合并前强制重新触发构建 | `suggestion` | `GET /merge_requests/setting` (`forced_rebuild_pipeline_before_merge`) | `auto` | `blocking` | 检查是否已绑定 CI 构建流水线 | `PUT /merge_requests/setting` 局部更新 `forced_rebuild_pipeline_before_merge=true` |
| 16 | `must_relate_issue` | `traceability` | MR 必须关联需求/缺陷工作项 | `important` | `GET /merge_requests/setting` (`must_relate_issue`) | `auto` | `blocking` | 提示确认项目已在平台绑定需求/缺陷工作项空间 | `PUT /merge_requests/setting` 局部更新 `must_relate_issue=true` |
| 17 | `issues_check_passed_required` | `traceability` | 关联工作项必须状态校验通过 | `suggestion` | `GET /merge_requests/setting` (`need_all_issues_check_passed`) | `auto` | `blocking` | 检查 `must_relate_issue` 已开启且工作项校验可用 | `PUT /merge_requests/setting` 局部更新 `need_all_issues_check_passed=true` |
| 18 | `auto_delete_source_branch` | `traceability` | 合入后自动删除源特性分支 | `suggestion` | `GET /merge_requests/setting` (`delete_source_branch_when_merged`) | `auto` | `safe` | 无 | `PUT /merge_requests/setting` 局部更新为 `true` |
| 19 | `default_branch_protected` | `branch_protection` | 默认分支已设置保护 | `critical` | `GET /protected_branches`（`{total, protected_branches[]}`） | `auto` | `safe` | 检查非空仓（`!empty_repo`）且 `default_branch` 在远端存在 | **两步建规**：`POST /protected_branches`（201）+ `PUT /repository/branches/protect`（200 写角色 `push=""`, `merge="35,40,50"`） |
| 20 | `force_push_disabled` | `branch_protection` | 禁止 Force Push / 禁直推 | `critical` | `GET /protected_branches`（无独立 `allow_force_push`，基于 `no_one_can_push==true && len(push_users)==0` 判定） | `auto` | `safe` | 确认默认分支已存在 | `PUT /repository/branches/protect` 原地局部更新：`push_access_levels=""` 且 `push_user=""` |
| 21 | `mr_audit_required` | `branch_protection` | 强制 MR 审核 | `important` | `GET /protected_branches`（`no_one_can_push==true && len(push_users)==0 && !no_one_can_merge`） | `auto` | `safe` | 确认默认分支已存在；防旧建仓“全员无权空规则”被误判合格 | `PUT /repository/branches/protect` 置 `push_access_levels=""`、`merge_access_levels="35,40,50"` |
| 22 | `stale_unmerged_limit` | `branch_hygiene` | 僵死未合并分支数 ≤ 阈值 | `important` | `managed_branch_monitors` + 远端分支审计 | `manual` | `high_risk` | 绝不可自动删除未合并代码 | 引导进入「分支审计」Tab 通知作者确认或手工清理 |
| 23 | `stale_merged_limit` | `branch_hygiene` | 已合并待清理分支数 ≤ 阈值 | `suggestion` | `managed_branch_monitors` + 远端分支审计 | `guided` | `safe` | 剔除保护分支与默认分支，展示待删列表二次确认 | 弹窗确认后调用现有 `POST .../branches/cleanup` 清理 |
| 24 | `has_owner` | `ownership` | 有明确负责人 | `critical` | 本地 `managed_repositories.owner_id` | `guided` | `safe` | 需选定在职有效用户 | 引导编辑元数据设置 `owner_id` 并同步 `code-bench` |
| 25 | `has_department` | `ownership` | 已归属部门 | `important` | 本地 `managed_repositories.department_id` | `guided` | `safe` | 可根据负责人所属部门推荐默认值 | 引导编辑元数据填充部门并同步 `code-bench` |
| 26 | `has_subsystem` | `ownership` | 已归属子系统 | `suggestion` | 本地 `managed_repositories.subsystem_id` | `guided` | `safe` | 可从已绑定的 `architecture_elements` 自动反推 | 引导绑定架构元素或编辑元数据填充子系统 |
| 27 | `committer_group_required` | `ownership` | Committer 必须来自群组受控 | `important` | `GET /members/all` 分页全量成员（`per_page<=100`） | `manual` | `high_risk` | 直接移除个人 Committer 会阻断合入 | 仅列出非群组 Committer 名单与引导转入受控群组 |
| 28 | `webhook_registered` | `engineering` | Webhook 已注册 | `important` | `GET /hooks`（裸数组 + `x-next-page` 分页） | `auto` | `safe` | 确认 `webhook_callback_url` 已配置 | 调用 `RegisterWebhook` 幂等补注册并回写本地缓存 |
| 29 | `merge_gate_registered` | `engineering` | Merge Gate 已注册 | `important` | **双重校验**：`evaluation_merge_gate==true` 且 `GET /mr_verify_services` 存在匹配回调且 `active==true` | `auto` | `safe` | 确认 `merge_gate_callback_url` 可被 CodeHub 回调 `{verify_url}/verify` 探活（防 `422 CH.00405174` / `CH.00408040`） | **两步修复**：无则 `POST`、已有则 `PUT /mr_verify_services/{id}` 全量原地更新（必传 `applied_branches` 且 `active=true`）+ `PUT /merge_requests/setting {"evaluation_merge_gate":true}` |

---

## 4. 角色与权限矩阵（D-3 已拍板）

| 操作能力 | 普通登录成员 | 仓库 Owner（`repo.owner_id == uid`） | 管理员（`pipeline_admin` / `super_admin`） | 审计等级 |
| :--- | :---: | :---: | :---: | :--- |
| 查看全域基线规则说明 | ✅ | ✅ | ✅ | 只读 |
| 查看单仓合规报告、历史趋势与修复日志 | ✅ | ✅ | ✅ | 只读 |
| 触发单仓实时合规巡检 | ❌ | ✅ | ✅ | P2 |
| 触发单仓「一键合格」Plan / Apply / 回滚 | ❌ | ✅ | ✅ | P1 |
| 触发全量合规巡检 & 查看异步任务进度 | ❌ | ❌ | ✅ | P2 |
| 批量「一键合格」Plan / Apply | ❌ | ❌ | ✅ | P1 |
| 编辑合规基线模板（启停/阈值/分组绑定） | ❌ | ❌ | ✅ | P1 |
| 审批/管理单仓规则豁免（`exemptions`） | ❌ | 申请（Phase 3） | ✅ | P1 / P0 |

---

## 5. 分阶段演进路线与 Non-Goals

### 5.1 演进路线（Phase 0 ~ Phase 3）

- **Phase 0（现网契约摸底与定标）**：✅ 6 大采集项、全部技术细项及 D-1 ~ D-5 决策已 100% 锁定（历史 JSON 样本缺失不影响推进，单测直接按实测 Schema 构造 Mock Fixture）。
- **Phase 1（把合规检查做真、做准、做可见 — MVP 1）**：修复 4 项存量对接缺陷 + 四态 Fail-Closed 引擎 + 后台 Worker 池异步巡检与定时调度 + 90 天按日历史快照 + 前端「合规诊断」Tab 与大盘列/筛选闭环。
- **Phase 2（上线安全可控的「单仓一键合格」+「建仓即合规」— MVP 2）**：远端写客户端 + `gitlab-proxy` 适配 + `Plan -> Apply -> Verify` 修复引擎 + Before 快照精准回滚 + 仓库 Owner 自助化 + 审批建仓修复空保护分支缺陷并默认注入安全基线。
- **Phase 3（规模化治理与长效运营）**：多套分层基线（按组/标签绑定）+ 带审批有效期的单仓规则豁免 + 批量一键合格 + 定时巡检配置漂移（Drift）主动预警。

### 5.2 明确不做的事项（Non-Goals & 红线约束）

1. **绝不静默自动删除未合并僵尸分支**（`stale_unmerged_limit` 仅通知引导，防止误删研发未合入代码）。
2. **绝不静默移除个人 Committer**（`committer_group_required` 仅展示违规明细并引导迁入受控群组）。
3. **绝不绕过 Pre-flight 预检强行批处理开启阻断门禁**，避免造成业务仓 MR 集体卡死。
4. **绝不落库或打印敏感凭据**：`GET /hooks` 返回的明文 `token` 与 `GET /mr_verify_services` 返回的 `private_key` 必须在采集解析后立刻丢弃/脱敏，不得进入快照表或系统日志。
5. **不修改现网 16 张存量物理表名**（严格遵守 [ADR-01](../05-adr/01-legacy-table-preservation-and-prefix-policy.md)）。
