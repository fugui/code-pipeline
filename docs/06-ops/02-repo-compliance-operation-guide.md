# 代码仓合规治理与一键合格操作指南 (`02-repo-compliance-operation-guide`)

本文档面向管理员、仓库负责人（Owner）与研发成员，说明 `code-pipeline` 代码仓合规检查、分层基线配置、三段式「一键合格」修复、快照回滚、规则豁免、批量修复与常见问题排查的标准操作流程。

> 相关设计、规则与接口文档：
> - 需求规格与规则矩阵：[02-repo-compliance-and-auto-remediation.md](../01-features/02-repo-compliance-and-auto-remediation.md)
> - 系统技术设计：[08-repo-compliance-and-auto-remediation.md](../02-design/08-repo-compliance-and-auto-remediation.md)
> - API 契约与 CodeHub 摸底清单：[05-repo-compliance-and-remediation-api.md](../03-api/05-repo-compliance-and-remediation-api.md)

---

## 1. 功能概览与角色权限矩阵

代码仓合规治理体系覆盖 **29 条规则**（涵盖全局安全边界、MR 评审防线、质量门禁、过程追溯、分支保护、分支卫生、架构归属与工程接入），支持分层基线匹配、异步全量巡检、三段式「一键合格」（`Plan -> Apply -> Verify`）、基于脱敏快照精准回滚、建仓即合规、规则豁免闭环以及关键红线配置漂移预警。

| 操作能力 | 普通成员 | 仓库负责人（Owner） | 管理员（`pipeline_admin` / 超级管理员） |
| --- | :---: | :---: | :---: |
| 查看合规基线、大盘统计、单仓诊断报告、90 天趋势、修复流水与豁免记录 | ✅ | ✅ | ✅ |
| 触发单仓「立即复检」 | ❌ | ✅ | ✅ |
| 单仓「一键合格」（Plan / Apply）与「基于快照回滚」 | ❌ | ✅ | ✅ |
| 管理全局/代码组分层基线（增删改、绑定代码组） | ❌ | ❌ | ✅ |
| 触发异步全量合规巡检、查询巡检任务进度 | ❌ | ❌ | ✅ |
| 多仓批量「一键合格」（API）与新增/撤销单仓规则豁免（API） | ❌ | ❌ | ✅ |

---

## 2. 部署与前置配置（`config.yaml`）

上线或启用定时巡检前，请对照 [config.yaml.example](../../config.yaml.example) 核对以下核心配置项：

```yaml
pipeline_system:
  webhook_callback_url: "http://<平台地址>:8082/api/webhook"       # Webhook 检查与自动注册依赖
  merge_gate_callback_url: "http://<平台地址>:8082/api/merge-gate" # Merge Gate 检查与一键启用依赖

codehub:
  base_url: "http://<CodeHub地址>/api/v1"
  storage_size_unit: "mb"             # 现网 CodeHub 为 "mb"；直连原生 GitLab 可设为 "bytes"
  protect_push_levels: ""             # 默认保护分支允许直推的角色等级（"" 表示禁止任何人直推）
  protect_merge_levels: "35,40,50"    # 默认允许合入角色（30=Dev, 35=Committer, 40=Maintainer, 50=Owner）
  service_account_name: "svc-bot"     # 遇 403 CH.00401008 时在界面提示管理员加权的服务账号名（不含密钥）
  rate_limit_per_minute: 300          # CodeHub 远端接口全局调用速率上限（次/分钟，默认 300；设 -1 可关闭分钟限流）
  rate_limit_per_hour: 4800           # CodeHub 远端接口全局每小时严格上限（次/小时，默认 4800，约为单用户 6000/h 的 80%；设 -1 可关闭小时限流）
  rate_limit_hour_burst: 0            # 小时令牌桶突发额度（0 表示自动计算，耗尽后自动平滑降至稳态速率）

compliance:
  audit_concurrency: 10               # 全量合规巡检并发 Worker 数上限（默认 10）
  snapshot_retention_days: 90         # 合规报告非最新按日历史快照保留天数（默认 90）
  scheduler_enabled: false            # 是否启用每日定时巡检（含分支健康审计 + 全量合规巡检 + 过期快照清理）
  schedule_time: "02:00"              # 每日定时巡检触发时间 (HH:MM，默认 02:00)
```

> **提示**：
> - `codehub.rate_limit_per_minute`（默认 `300/min`）与 `codehub.rate_limit_per_hour`（默认 `4800/h`）串联成双层平滑令牌桶对所有 CodeHub 远端读写调用全局生效：短时小批量操作可使用小时突发额度维持高速响应，全量巡检或批量同步在突发耗尽后自动平滑降至小时稳态速率（默认 `70 次/分钟`），保证任意连续 60 分钟不超过小时上限；
> - 共享限流器默认预留 15% 小时突发额度给前台交互请求，并优先放行人工交互调用；任一远端请求返回 `429` 时自动进入全局冷却窗口并触发单仓短路重试；
> - 全量巡检调度器会自动根据并发数与有效稳态速率为单仓超时追加令牌排队预算，降低大批量巡检触发远端限流（429）或误超时的概率。
> - 如需在本地通过原生 GitLab 进行联调验证，可参考 [gitlab-proxy/README.md](../../gitlab-proxy/README.md) 启动本地同构转换代理。

---

## 3. 管理员操作指南

### 3.1 配置分层合规基线模板

页面入口：左侧菜单 **管理中心 → 代码仓合规基线配置**（路由 `/managed-repos/compliance`）。

1. **编辑全局默认兜底基线**：
   - 系统首次启动自动初始化名为「通用合规基线」（带 `默认` 标签）的全局模板，作为未绑定专属模板仓库的兜底基线。
   - 按维度卡片勾选/取消启用规则，并配置带阈值的 4 项规则参数：
     - `repo_storage_limit`：仓库容量上限（默认 `2048 MB`）
     - `approval_min_approvers`：法定审核人门槛（默认 `1 位`）
     - `stale_unmerged_limit`：僵死未合并分支上限（默认 `5 个`）
     - `stale_merged_limit`：已合并待清理分支上限（默认 `10 个`）
   - 修改后点击右上角 **保存当前基线 \*** 生效；如需还原内置配置，可点击 **恢复默认** 后再保存。
2. **创建与绑定代码组专属基线**：
   - 点击 **新建基线**，填写模板名称、模板说明，并在「绑定被管代码组」列表中勾选目标代码组。
   - **分层匹配优先级**：巡检与修复时按仓库所属代码组的**祖先链由近及远**匹配（特定子组基线 > 父组基线 > 全局默认基线）。
   - 非默认基线支持通过 **编辑模板与绑定组** 调整绑定范围或切换为默认基线，也可点击 **删除基线**（删除后原绑定组自动回退继承上级父组基线或全局默认基线；默认基线禁止删除）。

### 3.2 执行全量合规巡检与进度监控

页面入口：**代码仓与分支管控 → 管控 Dashboard**（`/managed-repos/dashboard`）或 **代码仓合规基线配置** 页右上角。

1. 点击 **立即合规巡检**（基线配置页为 **全量合规巡检**），后端立即返回 `202 Accepted` 并创建异步任务（若当前已有 `pending`/`running` 任务，则幂等复用已有任务并返回 `already_running: true`）。
2. 在 **管控 Dashboard** 顶部进度条实时查看任务执行进度（`已完成 / 总仓数`、成功数、失败数）；页面刷新或重新打开会自动挂载当前运行中任务，管理员也可在进度条右侧点击 **取消巡检** 手动中止任务。巡检结束后，大盘 KPI 卡片、合规等级分布条形图与「合规评分最低仓库 Top5」自动刷新。
3. 若应用曾发生非正常终止（如强杀进程或宕机），服务重启初始化 `ComplianceScheduler` 时会自动将上次进程遗留的 `pending`/`running` 僵尸任务标记为 `cancelled`（记录中断原因），重启后即可直接重新发起全量巡检，无需人工清理数据库。
4. 点击 **合规评分最低仓库 Top5** 中的任意仓库卡片，可直接深链跳转至该仓的「合规诊断」抽屉页签。

### 3.3 建仓即合规（自动初始化）

通过 **审批管理中心** 审批通过并由平台自动创建新代码仓时，系统会自动触发建仓初始化：对新仓下发当前匹配基线中所有已启用的 `safe` 低风险自动修复项（若为空仓，则自动跳过 `default_branch_protected` / `force_push_disabled` / `mr_audit_required` 3 项，待首次推送初始化分支后再修复），并落盘一条动作类型为 `建仓初始化 (init_on_create)` 的修复流水记录。

---

## 4. 代码仓排查与单仓「一键合格」指南（Owner / 管理员）

### 4.1 在代码仓大盘筛选定位不合规仓库

页面入口：**代码仓与分支管控 → 代码仓大盘**（`/managed-repos/hub`）。

1. 使用工具栏新增的两个合规筛选项快速缩小范围：
   - **合规等级**：`A 级 (≥90分)`、`B 级 (70-89分)`、`C 级 (50-69分)`、`D 级 (<50分)`、`未巡检`
   - **缺失合规规则**：按具体某条未通过规则（如「缺失：禁止自己合并自己的 MR」）筛选
2. 点击目标仓库对应操作打开管控抽屉，切换到 **合规诊断** 页签。

### 4.2 读懂四态诊断报告与计分规则

- **四态检查结果**：
  - `通过 (passed)`：满足基线期望值，计入得分。
  - `未通过 (failed)`：不满足基线期望值，不计分。
  - `采集异常 (unknown)`：远端接口不可达、限流、403 无权限或必要配置缺失。遵循 **Fail-Closed 策略**，不误判为通过；抽屉顶部显示黄色提示条，单项展示具体「异常原因」。
  - `已豁免 (exempted)`：仓库存在审批生效中且未过期的豁免记录，豁免期内计为通过得分。
- **加权计分与定级**：
  - 仅统计当前基线中**已启用**的规则，按严重度加权：`红线 (critical) = 3`、`重要 (important) = 2`、`建议 (suggestion) = 1`。
  - `合规得分 = (通过与豁免规则权重之和 × 100) / 启用规则总权重`。
  - 等级映射：`A (≥90)`、`B (70–89)`、`C (50–69)`、`D (<50)`。
- **趋势与复检**：
  - 抽屉顶部展示近 90 天按日快照趋势（同日多次复检覆盖更新当日快照）。
  - 线下完成手动整改后，仓库 Owner 或管理员可点击 **立即复检** 实时刷新单仓报告。

### 4.3 执行三段式「一键合格」（Plan -> Apply -> Verify）

在「合规诊断」页签点击 **一键合格**，弹出 Dry-Run Diff 预览与下发窗口：

1. **Plan（Dry-Run 预览与 Pre-flight 预检）**：
   - 系统实时采集远端最新配置并计算防并发漂移校验值 `plan_hash`，将未达标规则分为三组展示「当前值 → 目标值」Diff：
     - **低风险安全配置（`safe`，12 项，默认推荐勾选）**：不影响日常合规 MR 提交，包括非开源受控仓、禁止主动申请权限、禁止自己合并、禁用特权强合、推送重置 Approvals、解决所有评审意见、合入后自动删源分支、保护默认分支、禁止 Force Push、强制 MR 审核、注册 Webhook、启用 Merge Gate。
     - **阻断类强门禁（`blocking`，8 项，默认不勾选）**：开启后会直接拦截 MR 合入或外部访问（如私有仓切换、法定审核人数门槛、流水线成功门禁、质量门禁、CodeCheck、强制重跑构建、关联工作项及工作项状态核验）。
       - **Pre-flight 拦截**：前置条件未满足的 `blocking` 项会自动禁用并提示原因，禁止强开导致全仓 MR 卡死。
       - **显式确认**：勾选通过预检的 `blocking` 项后，必须勾选底部的 **「我已明确知晓所选阻断类强门禁（blocking）的合入校验影响，并确认下发」** 确认框才可提交。
     - **人工 / 引导整改项（`guided` / `manual`，9 项，只读指引）**：涉及元数据、分支代码或架构归属决策，不可静默自动修改：
       - 元数据缺失（描述/语言/负责人/部门/子系统）→ 点击行内 **编辑元数据** 补齐；
       - 分支卫生超标（已合并/未合并僵死分支）→ 点击 **分支清理** 跳转至「分支审计」Tab 二次确认或通知作者；
       - 仓库容量超限、Committer 群组化 → 按指引线下整改。
2. **Apply & Verify（安全下发与自动复检）**：
   - 点击 **执行一键合格** 后，后端获取单仓互斥锁并校验 `plan_hash`，先落盘**脱敏修改前快照**，再顺序下发远端配置并在结束后自动执行一次 Verify 复检，弹窗内直接展示新旧得分对比与逐项执行结果（全部成功 / 部分失败 / 失败），全过程记入 **P1 级审计日志**。

### 4.4 基于脱敏快照精准回滚

如需撤销某次一键合格或建仓初始化下发的配置：

1. 在仓库「合规诊断」页签底部展开 **修复与快照回滚历史流水**。
2. 找到状态为「全部成功」或「部分失败」的 `一键合格` / `建仓初始化` 流水，点击右侧 **基于快照回滚**。
3. 系统仅将该次流水**实际变更过的字段**恢复至修改前快照值（不覆盖修复后人工调整的其他字段），完成后自动重新复检并生成一条新的 `快照回滚 (rollback)` 审计流水。

---

## 5. 进阶运维能力（管理员 API）

「单仓规则豁免」与「多仓批量一键合格」已完成后端闭环与权限校验（需要超级管理员或 `pipeline_admin` Token），可通过 API 直接调用：

### 5.1 单仓规则豁免（查询 / 新增 / 撤销）

- **新增豁免**（到期后自动判定为 `expired`，不再计为豁免通过；`expires_at` 支持 `YYYY-MM-DD` 或 RFC3339 格式）：
  ```bash
  curl -X POST "http://<HOST>/api/managed-repos/<REPO_ID>/compliance/exemptions" \
    -H "Authorization: Bearer <ADMIN_TOKEN>" \
    -H "Content-Type: application/json" \
    -d '{"check_key":"must_relate_issue","reason":"历史迁移仓暂未接入工作项","expires_at":"2026-12-31"}'
  ```
- **查询单仓豁免记录**（全员可读）：
  ```bash
  curl "http://<HOST>/api/managed-repos/<REPO_ID>/compliance/exemptions" \
    -H "Authorization: Bearer <TOKEN>"
  ```
- **提前撤销豁免**（管理员专属，P0 审计）：
  ```bash
  curl -X DELETE "http://<HOST>/api/managed-repos/<REPO_ID>/compliance/exemptions/<EXEMPTION_ID>" \
    -H "Authorization: Bearer <ADMIN_TOKEN>"
  ```

### 5.2 多仓批量「一键合格」（单次最多 200 仓）

1. **批量 Dry-Run 影响评估**：
   ```bash
   curl -X POST "http://<HOST>/api/managed-repos/compliance/batch-remediate/plan" \
     -H "Authorization: Bearer <ADMIN_TOKEN>" \
     -H "Content-Type: application/json" \
     -d '{"repo_ids":[101,102,103]}'
   ```
2. **批量并发下发**（不传 `check_keys` 时，系统自动仅对各仓下发通过 Pre-flight 预检的 `safe` 项，并发受 `compliance.audit_concurrency` 信号量与 `codehub.rate_limit_per_minute` 全局限流保护）：
   ```bash
   curl -X POST "http://<HOST>/api/managed-repos/compliance/batch-remediate/apply" \
     -H "Authorization: Bearer <ADMIN_TOKEN>" \
     -H "Content-Type: application/json" \
     -d '{"repo_ids":[101,102,103]}'
   ```

---

## 6. 常见问题与故障排查（FAQ）

| 现象 / 报错 | 常见原因 | 排查与处理方式 |
| --- | --- | --- |
| 报错含 `403 CH.00401008` | 平台服务账号对目标代码仓缺少读/写权限 | 由平台或项目组管理员将 `codehub.service_account_name` 对应的服务账号加入目标仓或父组的 Maintainer/Owner 后重试 |
| 报告中出现 `采集异常 (unknown)` | 远端接口超时、5xx、429 限流或平台配置缺失（如未配置 `merge_gate_callback_url`） | 查看该检查项「异常原因」及后端 HTTP 错误日志（含请求方法与完整 URL）；若触发远端限流，可调低 `codehub.rate_limit_per_minute` |
| 勾选 `blocking` 项被 Pre-flight 禁用 | 前置条件未就绪（空仓无分支、未绑定流水线执行方案、未关联 CodeCheck 任务、活跃 Committer 数小于门槛、未先开启 `must_relate_issue`、回调 URL 未配置） | 按行内黄色预检提示补齐前置条件后，点击弹窗底部的 **重新生成预览** |
| 提交一键合格提示计划已过期或并发冲突 | 预览期间仓库配置已被他人修改（`plan_hash` 失效），或同一仓库正在执行修复/回滚 | 关闭弹窗后重新打开「一键合格」生成最新预览再提交 |
| 后端日志出现 `[ComplianceDrift]` 告警 | 全量或定时巡检比对前一日快照，发现某仓 `critical` 红线规则从 `passed` 劣化为 `failed` | 根据日志中的 `repo_id` / `repo_name` 进入该仓「合规诊断」页签核查是否被人为关闭配置，必要时执行「一键合格」恢复 |

---

## 7. 附录：29 条合规检查规则速查表

规则定义与分类元数据以 [compliance_engine.go](../../services/compliance_engine.go) 为准：

| 维度 | `check_key` | 规则名称 | 严重度 | 修复类型 | 风险等级 | 默认阈值 |
| --- | --- | --- | --- | --- | --- | --- |
| `global_config` | `private_repo_required` | 私有代码仓 | `critical` | `auto` | `blocking` | - |
| `global_config` | `non_open_source_required` | 非开源受控仓 | `critical` | `auto` | `safe` | - |
| `global_config` | `request_access_disabled` | 禁止随意申请权限 | `important` | `auto` | `safe` | - |
| `global_config` | `has_description` | 仓库有描述信息 | `suggestion` | `guided` | `safe` | - |
| `global_config` | `has_language` | 仓库有语言标识 | `suggestion` | `guided` | `safe` | - |
| `global_config` | `repo_storage_limit` | 仓库容量 ≤ 阈值(MB) | `suggestion` | `manual` | `high_risk` | `2048` |
| `mr_review_security` | `disable_merge_by_self` | 禁止自己合并自己的 MR | `critical` | `auto` | `safe` | - |
| `mr_review_security` | `can_force_merge_disabled` | 严禁开启特权强制合并 | `critical` | `auto` | `safe` | - |
| `mr_review_security` | `reset_approvals_on_push` | 新代码推送重置 Approvals | `important` | `auto` | `safe` | - |
| `mr_review_security` | `discussions_resolved_required` | 合入前解决所有评审意见 | `important` | `auto` | `safe` | - |
| `mr_review_security` | `approval_min_approvers` | 法定审核人门槛 ≥ 阈值 | `important` | `auto` | `blocking` | `1` |
| `quality_gate` | `pipeline_succeed_required` | 流水线成功才允许合入 | `critical` | `auto` | `blocking` | - |
| `quality_gate` | `must_pass_quality_gate` | 必须通过质量门禁 | `important` | `auto` | `blocking` | - |
| `quality_gate` | `mr_codecheck_enabled` | 必须开启代码静态检查 | `important` | `auto` | `blocking` | - |
| `quality_gate` | `forced_rebuild_required` | 合并前强制重新触发构建 | `suggestion` | `auto` | `blocking` | - |
| `traceability` | `must_relate_issue` | MR 必须关联需求/缺陷工作项 | `important` | `auto` | `blocking` | - |
| `traceability` | `issues_check_passed_required` | 关联工作项必须状态校验通过 | `suggestion` | `auto` | `blocking` | - |
| `traceability` | `auto_delete_source_branch` | 合入后自动删除源特性分支 | `suggestion` | `auto` | `safe` | - |
| `branch_protection` | `default_branch_protected` | 默认分支已设置保护 | `critical` | `auto` | `safe` | - |
| `branch_protection` | `force_push_disabled` | 禁止 Force Push | `critical` | `auto` | `safe` | - |
| `branch_protection` | `mr_audit_required` | 强制 MR 审核 | `important` | `auto` | `safe` | - |
| `branch_hygiene` | `stale_unmerged_limit` | 僵死未合并分支数 ≤ 阈值 | `important` | `manual` | `high_risk` | `5` |
| `branch_hygiene` | `stale_merged_limit` | 已合并待清理分支数 ≤ 阈值 | `suggestion` | `guided` | `safe` | `10` |
| `ownership` | `has_owner` | 有明确负责人 | `critical` | `guided` | `safe` | - |
| `ownership` | `has_department` | 已归属部门 | `important` | `guided` | `safe` | - |
| `ownership` | `has_subsystem` | 已归属子系统 | `suggestion` | `guided` | `safe` | - |
| `ownership` | `committer_group_required` | Committer 必须来自群组受控 | `important` | `manual` | `high_risk` | - |
| `engineering` | `webhook_registered` | Webhook 已注册 | `important` | `auto` | `safe` | - |
| `engineering` | `merge_gate_registered` | Merge Gate 已注册 | `important` | `auto` | `safe` | - |
