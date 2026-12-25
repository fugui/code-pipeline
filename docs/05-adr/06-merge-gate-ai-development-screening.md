# ADR-06：基于 Merge Gate 的 MR AI 开发方式异步初筛架构与规则体系

- **状态**：提议 (Proposed)，待管理口径对齐与 CodeHub MR/Commit 接口现网核实
- **日期**：2026-12-25
- **关联文档**：[ADR-01](./01-legacy-table-preservation-and-prefix-policy.md) · [ADR-02](./02-backend-three-layer-di-refactoring.md) · [ADR-05](./05-backend-domain-package-reorganization.md) · [01-system-architecture.md](../02-design/01-system-architecture.md) · [04-database-schema.md](../02-design/04-database-schema.md) · [01-http-api-contract.md](../03-api/01-http-api-contract.md) · [06-codehub-apig-migration.md](../03-api/06-codehub-apig-migration.md)

---

## 1. 背景、诉求与现状诊断

### 1.1 业务诉求

团队主管希望了解每个合入的 Merge Request（MR）是 **AI 开发** 还是 **手工开发**，并期望先利用现有的 **Merge Gate 合入门禁** 切入，做一轮**低成本、不要求特别准确**的初筛，用于观察 AI 开发渗透率趋势、辅助识别高风险大变更 MR 的评审投入，并为后续更精细的治理或工具规范提供数据基线。

### 1.2 仓库现有架构约束与关键事实

结合 `code-pipeline` 当前实现（已按 [ADR-05](./05-backend-domain-package-reorganization.md) 完成域子包重组），在 Merge Gate 链路接入初筛必须面对以下 6 项硬约束：

1. **Merge Gate 回调参数极简且响应契约已锁定**
   - [handlers/repo/merge_gate.go](../../handlers/repo/merge_gate.go) 暴露的免认证端点为：
     `GET /api/merge-gate/projects/:project_id/merge_requests/:mr_iid/username/:username`
   - 请求中**仅携带 `project_id`、`mr_iid`、`username` 三个路径参数**，不包含 MR 标题、描述、Labels、Commits 或 Diff 内容。
   - 响应契约锁定为 **永远返回 HTTP 200** + 大写 JSON 字段 `{"Status":"success|failed","Message":"..."}`（由 `handlers/contract_baseline_test.go` 中的 `TestContractBaseline_MergeGate` 守卫）。
2. **同步拦截链严禁引入慢速远端 I/O**
   - [services/repo/merge_gate.go](../../services/repo/merge_gate.go) 中的 `MergeGateService.Check` 处于开发者点击「合并」按钮的**同步阻塞路径**。
   - 当前唯一拦截器 `CommitterInterceptor` 基于 `CommitterCache` 执行纯内存 `O(1)` 判定，毫秒级返回。若在同步链路中调用 CodeHub 拉取 MR/Commits/Diff，一旦远端抖动、超时或触发限流，将直接拖慢甚至阻断全员正常代码合入。
3. **`username` 是合入操作人（Committer），不是 MR 作者（Author）**
   - 回调中的 `username` 代表执行合入操作且已获任命的 Committer。若直接将 `username` 用于 AI 开发分布统计，会导致归因严重失真。统计与看板归因**必须**以从 CodeHub 拉回的 MR `author`（结合 Commits 作者）为准。
4. **`merge_gate_logs` 不可直接作为 MR 维度汇总源**
   - 存量表 `merge_gate_logs`（见 [models/committer.go](../../models/committer.go)）按“每次门禁校验事件”追加记录，同一个 MR 在被拦截、重试或重新点击合并时会产生多条日志。直接对日志表聚合会造成严重重复计数。
5. **私有仓鉴权受限与双层限流共享**
   - CodeHub 平台服务 Token 在部分私有代码仓可能遭遇 `403 CH.00401008`（`ErrCodeNoWritePermission`）。后台只读拉取需要复用 [services/clients/codehub/identity.go](../../services/clients/codehub/identity.go) 提供的 `DelegatedOAuthResolver` 多授权顺延委托兜底机制。
   - 全系统与 CodeHub 的交互共享双层令牌桶限流器 `codehubLimiter`（`rate_limit_per_minute` / `rate_limit_per_hour`），初筛任务不得挤占用户交互请求与合规主流程配额。
6. **算法与组织治理边界**
   - 经人工微调后的 AI 代码在静态文本层面与手工代码高度趋同，**事后纯启发式检测存在天然误差上限**（假阳性与假阴性并存）。
   - 若直接作为黑盒定性结论或与个人绩效惩罚挂钩，必然导致开发者规避标注甚至对抗规则，最终使数据彻底失去参考价值。

---

## 2. 目标与非目标 (Goals & Non-Goals)

### 2.1 目标 (Goals)

1. **合入链路零阻塞**：同步 Merge Gate 判定耗时保持不变（纯内存 O(1) 校验），不因初筛逻辑、CodeHub 抖动或限流而延迟/阻断正常合入。
2. **现网契约零破坏**：不改变 `/api/merge-gate/*` 的路径、请求参数、HTTP 状态码及 `Status`/`Message` JSON 契约，不破坏存量 `merge_gate_logs` 结构与语义。
3. **可解释的多信号初筛**：输出分档结论 + 综合分值 + 命中证据明细 + 规则版本号，支持抽样复核与阈值迭代，而非黑盒 `true/false`。
4. **Fail-Closed 可信状态模型**：远端鉴权失败、限流放弃、纯非代码变更或拉取超时一律标记为 `unknown`，避免将采集故障误计入“手工开发”。
5. **可平滑演进**：在不推翻一期架构的前提下，预留向「工具自动 Trailer 约定 → 声明式软门禁 → 企业 AI 网关 / Git Notes 采纳率统计」演进的扩展点。

### 2.2 非目标 (Non-Goals)

1. **一期不做基于启发式分值的同步合入阻断**（严禁“疑似 AI 代码直接拒绝合入”）。
2. **不做重型 LLM 鉴伪服务或代码内容外发**：不引入外部大模型调用对源码做逐行鉴伪（既不准确又带来源码安全/合规与成本风险）。
3. **不做端侧 IDE / 按键 / 剪贴板监控**。
4. **不作为个人绩效考核或惩罚依据**：初筛结果仅面向管理趋势洞察与评审风险分级。
5. **一期不改动 `merge_gate_logs` 既有记录结构与清理策略**。

---

## 3. 架构决策 (D1 ~ D8)

### D1：执行模式——「同步零阻塞 + 异步旁路初筛 (Shadow Mode)」+ 可选声明卡点演进位

```mermaid
flowchart LR
    CodeHub["CodeHub 合入回调"] --> Handler["CheckMergeGate Handler"]
    Handler --> SyncGate["MergeGateEngine (同步内存 O(1) 校验)"]
    SyncGate -->|"HTTP 200 Status/Message"| CodeHub
    SyncGate -->|"Passed == true 非阻塞入队"| Queue["有界内存队列 (按 project_id + mr_iid 去重)"]
    Queue -->|"队列满时丢弃并告警"| DropLog["指标与告警日志"]
    Queue --> Worker["后台初筛 Worker 池 (并发 2)"]
    Worker -->|"受 codehubLimiter 与 ExecBudget 约束"| CHAPI["CodeHub 只读 API (MR / Commits / Changes)"]
    Worker -->|"服务 Token 403 时委托兜底"| OAuth["DelegatedOAuthResolver"]
    Worker --> Screener["分层规则打分引擎 (Tier 1/2/3 + 噪音过滤)"]
    Screener --> DB[("pipeline_mr_ai_screenings (唯一键 upsert)")]
    DB --> API["管理查询 / 趋势汇总 / 人工复核 API"]
```

核心运行机制如下：

1. **默认仅在 `Passed == true` 时入队**：未通过 Committer 门禁的请求往往处于反复重试中，一期仅对已通过门禁即将合入的 MR 触发旁路初筛（可通过配置开关 `screen_on_rejected` 按需调整）。
2. **有界队列 + 绝对不反压**：采用固定容量内存 channel（默认 `512`），使用非阻塞 `select { case ch <- task: default: drop++ }` 入队。队列满时直接丢弃并记录限频告警日志与丢弃计数，**绝不阻塞同步合入请求**。
3. **接入优雅停机生命周期**：初筛器实现标准 `Start(ctx)` / `Stop()` / `Wait()` 方法，与 `main.go` 中现有的 `MR`、`OAuthTokenManager`、`ComplianceScheduler`、`Governance`、`GroupSyncQueue` 保持一致，在 `OnShutdown` 阶段尽量排空在途任务后退出。
4. **冷却去重与 SHA/版本变更重筛**：
   - **内存短冷却去重**：同一 `(project_id, mr_iid)` 在冷却窗口（默认 `10m`）内不重复入队（除非人工显式触发重筛）。
   - **持久化跳过与重筛判定**：Worker 拿到 MR 详情的 `head_sha` 后与库内既有记录比对：若 `screened_head_sha == mr.head_sha` 且 `rule_version == current_rule_version` 且 `fetch_status == "ok"`，则直接跳过 Commits/Changes 拉取与重算；若 MR 追加了新 commit 或规则版本升级，则自动重筛并幂等更新。
5. **预留 Phase 3 显式声明软卡点扩展位**：
   - 后续若团队明确推行 MR Label/模板声明且需防遗漏，可在 `MergeGateEngine` 中新增可选的 `DevModeDeclarationInterceptor`：
     - **仅检查显式声明**（是否存在约定 Label 或 Description 声明），绝不跑启发式/Diff 规则；
     - 支持 `observe`（仅记日志告警）与 `enforce`（未声明时拦截并提示补标）双模式，按被管组/仓库灰度开启；
     - 独立短超时（`<= 1.5s`），远端超时、限流、403 或解析异常一律 **Fail-Open 放行**，确保不影响正常研发交付。

---

### D2：分类口径与可解释结论模型

放弃失真的“纯 AI / 纯手工”二元标签，采用 **「初筛结论 `verdict` + 管理归类 `development_mode` + 完整证据链」** 的多维建模：

| 维度 | 枚举值 | 含义说明 |
| :--- | :--- | :--- |
| **初筛结论 (`verdict`)** | `confirmed_ai` | 命中至少一条 **Tier 1 强信号**（如 Commit Trailer、MR 显式声明 AI 开发），可信度高 |
| | `suspected_ai` | 未命中强信号，但 **Tier 2/3 行为与结构启发式** 综合得分达到阈值（如 `>= 50`） |
| | `likely_manual` | 正常完成采集与分析，未命中强信号且启发式得分低于阈值（如 `< 50`） |
| | `unknown` | **Fail-Closed**：远端拉取失败（401/403/429/超时）、空提交、或过滤噪音后无有效代码变更 |
| **管理归类 (`development_mode`)** | `ai_led` | AI 主导开发（如命中明确 AI Agent Trailer / `dev:ai-led` / `ai-led` 标记） |
| | `ai_assisted` | AI 辅助开发（如命中 `ai-assisted` 标记，或部分 `suspected_ai` 样本） |
| | `manual` | 手工开发（显式声明 `dev:manual` 或归为 `likely_manual` 且人工确认为手工） |
| | `unknown` | 无法归类（未标注且采集异常/无有效信号） |
| **判定来源 (`verdict_source`)** | `manual_override` > `explicit_mr` > `commit_trailer` > `heuristic` > `none` | 明确记录最终生效结论来自哪一层证据，便于评估自动打标覆盖率 |
| **置信度 (`confidence`)** | `high` / `medium` / `low` | `confirmed_ai` 及人工覆写为 `high`；`suspected_ai` / `likely_manual` 视得分距阈值边界远近为 `medium` 或 `low` |

同时遵循两条不可变性原则：

- **可解释证据保留**：每次自动初筛产出 `evidence` JSON 数组，每项结构为 `{"rule_id":"...","tier":1,"weight":90,"detail":"...","sample":"..."}`（`sample` 仅存短摘要/路径/Trailer 片段，**不存储源代码正文**）。
- **人工覆写不覆盖算法原始结论**：复核结果写入独立的 `override_verdict`、`override_dev_mode`、`override_reason`、`override_by`、`override_at` 字段，展示/统计层按 `COALESCE(override_verdict, verdict)` 取生效值，以便持续计算各规则的准确率与误报率。

---

### D3：分层信号体系、规则打分卡与噪音白名单

#### 3.1 分层信号规则表（默认权重可通过配置调整）

| 层级 | 规则 ID | 检测内容与判定示例 | 默认权重 | 所需接口 |
| :--- | :--- | :--- | :---: | :--- |
| **Tier 1 强信号** | `mr_explicit_label` | MR Labels 命中约定标签（如 `dev:ai-led`、`dev:ai-assisted`、`dev:manual`、`ai-generated`） | 直接定性（AI +95 / Manual 覆盖为 `likely_manual`） | `GetMergeRequest` |
| **Tier 1 强信号** | `mr_explicit_text` | MR 标题/描述命中显式声明（如 `[AI]`、`[AI-Assisted]`、模板单选勾选 `[x] AI 主导` / `[x] AI 辅助` / `[x] 手工开发`） | 直接定性（AI +90 / Manual 覆盖为 `likely_manual`） | `GetMergeRequest` |
| **Tier 1 强信号** | `commit_trailer_tool` | Commit Message 含 AI 工具签名或标准 Trailer：<br>`Co-authored-by:` 匹配 `Claude` / `Copilot` / `Cursor` / `Windsurf` / `Codeium` / `Antigravity` / `Gemini` / `Codex` / `Aider` / `[bot]`；<br>或 `Generated-by:` / `AI-Tool:` / `AI-Mode:` / `AI-Assisted: true` | `+90`（`confirmed_ai`，记录 `detected_tools`） | `ListMergeRequestCommits` |
| **Tier 2 中信号** | `large_single_commit` | 排除白名单文件后，单次非 merge commit 净增代码行数异常偏高（如 `>= 300` 行记 `+25`，`>= 600` 行且涉及 `>= 4` 文件记 `+35`） | `+25 ~ +35` | `ListMergeRequestCommits`（含 stats；缺失时按需 `GetMergeRequestChanges`） |
| **Tier 2 中信号** | `burst_large_commits` | 极短时间窗口（如 `10m`）内出现 `>= 2` 次净增均 `>= 150` 行的非 merge commit | `+25` | `ListMergeRequestCommits` |
| **Tier 2 中信号** | `structured_commit_desc` | Commit Message 或 MR 描述（剥离默认模板后）呈现高度结构化特征（Markdown 多级标题 + 列表 + `Summary / Changes / Verification / Test Plan` 等固定段式且长度 `>= 300` 字符） | `+20` | `GetMergeRequest` / `ListMergeRequestCommits` |
| **Tier 2 中信号** | `ai_config_file_touched` | 变更路径包含 `.cursorrules`、`CLAUDE.md`、`AGENTS.md`、`.github/copilot-instructions.md`、`.windsurfrules` 等 | `+15` | `GetMergeRequestChanges` |
| **Tier 3 弱信号** *(默认关闭)* | `high_comment_density` | 过滤注释文件头后，新增代码中教学式/解释性注释占比异常偏高（如 `>= 28%`） | `+15` | `GetMergeRequestChanges` |
| **Tier 3 弱信号** *(默认关闭)* | `code_and_test_burst` | 同一批 commit 同时大幅新增业务代码（`>= 150` 行）与规整单测文件（`>= 120` 行且 `*_test.*` / `*.spec.*`） | `+15` | `GetMergeRequestChanges` |

#### 3.2 合成打分与封顶规则

1. **强信号优先**：
   - 若命中 `mr_explicit_label` / `mr_explicit_text` 的 **人工显式声明**，优先采纳 `verdict_source = "explicit_mr"`（例如开发者明确勾选 `[x] 手工开发`，即使写了长 Markdown 描述也不会被启发式误判为 `suspected_ai`；但若 Commit 中存在明确 AI Trailer，则在 `evidence` 中额外标注冲突提示 `declaration_conflict` 供抽检关注）。
   - 未命中 MR 显式声明时，若命中 `commit_trailer_tool`，直接判定 `verdict = "confirmed_ai"`、`score = max(90, total)`、`verdict_source = "commit_trailer"`。
2. **纯启发式封顶（核心防误判设计）**：
   - 当未命中任何 Tier 1 强信号时，**Tier 2 + Tier 3 累计分值封顶为 `85`**，**绝不升格为 `confirmed_ai`**。
   - 默认阈值：`score >= 50` 判为 `suspected_ai`；`0 <= score < 50` 判为 `likely_manual`；`verdict_source = "heuristic"`。
3. **无有效信号兜底**：
   - 若有效代码文件数为 0（如仅改文档、锁文件、生成代码或纯删除）且无 Tier 1 声明，判为 `verdict = "unknown"`、`fetch_status = "no_effective_code"`。

#### 3.3 噪音白名单过滤（防止机器生成代码污染统计）

在计算任何体量、文件数与注释率指标前，必须执行以下过滤：

- **自动生成代码与产物**：`*.pb.go`、`*.pb.gw.go`、`*_gen.go`、`*_generated.*`、`*.g.dart`、`*.d.ts`、`zz_generated.*`、`mock_*`、`*/mocks/*`、`vendor/`、`node_modules/`、`dist/`、`build/`、`coverage/`
- **锁文件与大体积数据/快照**：`go.sum`、`package-lock.json`、`yarn.lock`、`pnpm-lock.yaml`、`Cargo.lock`、`poetry.lock`、`*.lock`、`*.snap`、`*.svg`、`*.min.js`、`*.min.css`、`*.sql`、`*.csv`、`*.json`（体积超过阈值时忽略）
- **低信号提交类型**：Merge Commit（`parent_ids` 数量 `>= 2` 或标题以 `Merge ` 开头）、Revert Commit、纯重命名/纯移动、纯删除提交（`additions == 0`）、纯格式化（可通过 config 配置忽略关键字如 `gofmt` / `prettier` / `chore(format)`）
- **自动化 Bot 账号白名单**：排除 `dependabot`、`renovate`、`ci-bot`、`sync-bot` 等配置化的非研发个人提交账号（默认标记为忽略或 `unknown`，不混入人工/AI 分布）
- **标准 MR 模板剥离**：对 MR Description 做正则剥离常见固定模板占位符与 HTML 注释，避免全团队共用详尽 MR 模板时把所有 MR 误加分。

---

### D4：CodeHub 数据采集、权限兜底与限流预算

#### 4.1 拟新增的 CodeHub 只读客户端接口

拟在 [services/clients/codehub/](../../services/clients/codehub/) 下新增 `mr.go`，统一收口以下 3 个只读方法（具体 URL 路径与响应字段待 Phase 0 对照现网 CodeHub APIG/API 文档核实）：

| 方法名 | 对应远端端点（示例） | 核心提取字段 | 护栏约束 |
| :--- | :--- | :--- | :--- |
| `GetMergeRequest(ctx, projectID, mrIID)` | `GET /projects/{id}/merge_requests/{mr_iid}` | `iid`、`title`、`description`、`labels`、`state`、`author`、`source_branch`、`target_branch`、`head_sha`、`web_url`、`created_at`、`merged_at` | 必填基础信息 |
| `ListMergeRequestCommits(ctx, projectID, mrIID, maxCount)` | `GET /projects/{id}/merge_requests/{mr_iid}/commits` | `id`、`title`、`message`、`author_name`、`author_email`、`authored_date`、`parent_ids`、`stats`（若返回） | 分页上限默认 `50` commits，超限标记 `truncated=true` |
| `GetMergeRequestChanges(ctx, projectID, mrIID)` | `GET /projects/{id}/merge_requests/{mr_iid}/changes` | `changes[]`（`old_path`、`new_path`、`renamed_file`、`deleted_file`、`diff`） | **按需调用**；响应体上限 `512KB`，超限截断并记 `truncated=true` |

#### 4.2 短路省配额策略

为了最大化节省 CodeHub API 配额与内存开销：
1. 先调用 `GetMergeRequest`：校验 `head_sha` & `rule_version` 是否已筛过（命中则立即结束）。
2. 若已命中 `mr_explicit_label` / `mr_explicit_text` 且配置无需交叉校验 commit，可直接结束；否则调用 `ListMergeRequestCommits`。
3. **仅当以下条件同时满足时**才调用最重的 `GetMergeRequestChanges`：
   - 配置开启了 `enable_diff_heuristics`（Tier 3）或需要文件路径/stats 补全；
   - 且前两步尚未命中 Tier 1 强信号（命中强信号直接短路）。

#### 4.3 权限兜底与限流退避

- **鉴权优先级**：
  1. 优先使用平台服务 Token（`codehub.Client` 基础实例）；
  2. 若返回 `codehub.IsAuthDeniedErr(err)`（HTTP 401/403 或 `CH.00401008`），复用 `services/clients/codehub/identity.go` 中的 `DelegatedOAuthResolver.ResolveDelegatedTokensForRepo(ctx, repoPath, 0)` + `DeriveUserClient` 顺延尝试已授权的只读候选凭证；
  3. 全部不可用时，**Fail-Closed** 落库 `fetch_status = "auth_denied"`、`verdict = "unknown"`，不重试刷爆远端日志。
- **限流与执行预算**：
  - 全程复用容器级 `codehubLimiter`（走后台低优先级通道，不抢占交互请求），Worker 默认并发数 **`2`**。
  - 每个 MR 初筛任务绑定 `codehub.WithExecBudget(ctx, 10*time.Second)`（纯远端 HTTP 执行时间预算，不含排队等待）。
  - 遇到 `codehub.IsTooManyRequestsErr(err)`（HTTP 429）时按指数退避（`5s` -> `20s` -> `60s`）最多重试 3 次，仍失败则记 `fetch_status = "rate_limited"`、`verdict = "unknown"`。
- **离线联调配套**：若实施时推进端到端联调，需在 `gitlab-proxy/proxy.go` 中补充 `/projects/{id}/merge_requests/{iid}` 与 `/projects/{id}/merge_requests/{iid}/commits` 的同构转发路由（目前该代理仅实现 MR 列表与 `/changes`）。

---

### D5：数据模型与持久化设计（严格遵循 ADR-01）

按照 [ADR-01](./01-legacy-table-preservation-and-prefix-policy.md) 规范：**存量表 `merge_gate_logs` 保持零改动**；新增模型 `models.MrAIScreening` 必须显式实现 `TableName() string` 且以 `pipeline_` 为前缀，并登记到 [database/db.go](../../database/db.go) 的 `OwnModels()`。

**表名**：`pipeline_mr_ai_screenings`

| 字段名 | Go 类型 | DB 约束 / 索引 | 说明 |
| :--- | :--- | :--- | :--- |
| `id` | `uint` | `primaryKey` | 主键 |
| `project_id` | `int` | `uniqueIndex:idx_mr_ai_proj_iid,not null` | CodeHub 项目 ID |
| `mr_iid` | `int` | `uniqueIndex:idx_mr_ai_proj_iid,not null` | MR 序号 |
| `managed_repo_id` | `*uint` | `index` | 关联的 `managed_repositories.id`（按 `project_id` 查表填充，便于按部门/被管组聚合） |
| `repo_name` | `string` | `size:255` | 仓库名称快照 |
| `mr_title` | `string` | `size:512` | MR 标题快照 |
| `mr_url` | `string` | `size:1024` | 跳转 CodeHub 的 MR 页面链接 |
| `mr_author` | `string` | `size:100;index` | **真实 MR 作者账号（非门禁合入人）** |
| `mr_author_user_id` | `*uint` | `index` | 映射后的平台 `users.id`（便于按部门级联筛选） |
| `merged_by` | `string` | `size:100` | 最近一次通过 Merge Gate 的合入操作人（`params.Username`） |
| `source_branch` | `string` | `size:255` | 源分支 |
| `target_branch` | `string` | `size:255` | 目标分支 |
| `screened_head_sha` | `string` | `size:64;index` | 本次初筛对应的 MR Head Commit SHA |
| `commit_count` | `int` | `default:0` | 采集到的 commit 总数 |
| `effective_commit_count` | `int` | `default:0` | 过滤 merge/revert/bot 后的有效 commit 数 |
| `effective_additions` | `int` | `default:0` | 过滤噪音文件后的有效新增行数 |
| `truncated` | `bool` | `default:false` | Commits 或 Changes 是否触发上限截断 |
| `verdict` | `string` | `size:32;index;not null` | 算法初筛结论：`confirmed_ai` / `suspected_ai` / `likely_manual` / `unknown` |
| `development_mode` | `string` | `size:32;index;not null` | 管理归类：`ai_led` / `ai_assisted` / `manual` / `unknown` |
| `verdict_source` | `string` | `size:32;not null` | 结论来源：`explicit_mr` / `commit_trailer` / `heuristic` / `none` |
| `score` | `int` | `not null;default:0` | 综合得分（`0~100`，纯启发式封顶 `85`） |
| `confidence` | `string` | `size:16;not null;default:'low'` | 置信度：`high` / `medium` / `low` |
| `detected_tools` | `datatypes.JSON` | `type:text` | 识别到的 AI 工具列表（JSON 数组，如 `["claude","cursor"]`） |
| `evidence` | `datatypes.JSON` | `type:text` | 命中规则证据链（JSON 数组，含 `rule_id`、`tier`、`weight`、`detail`） |
| `rule_version` | `string` | `size:32;not null` | 本次打分规则版本（如 `v1`） |
| `fetch_status` | `string` | `size:32;not null;index` | 采集状态：`ok` / `auth_denied` / `rate_limited` / `timeout` / `upstream_error` / `no_effective_code` |
| `fetch_error` | `string` | `size:500` | 采集失败脱敏摘要（不含 Token/源码） |
| `override_verdict` | `string` | `size:32` | 人工复核覆写结论（空表示未覆写） |
| `override_dev_mode` | `string` | `size:32` | 人工复核覆写开发方式 |
| `override_reason` | `string` | `size:500` | 人工复核原因 |
| `override_by` | `*uint` | `index` | 复核操作人 `users.id` |
| `override_at` | `*time.Time` | | 复核时间 |
| `screened_at` | `time.Time` | `index;not null` | 最近一次初筛完成时间 |
| `created_at` | `time.Time` | | 创建时间 |
| `updated_at` | `time.Time` | | 更新时间 |

**数据保留策略**：默认保留 **`180` 天**（`retention_days: 180`），沿用 [services/container.go](../../services/container.go) 中 `newAdvisoryCycleLocker` 咨询锁模式定期清理过期记录（分配独立锁 ID，避免与现有 `74202612` 合规巡检 / `74202613` MR 事件清理冲突）。

---

### D6：包归属、配置项与 API / 看板集成（严格遵循 ADR-05）

#### 6.1 模块落点（零跨业务域循环依赖）

所有新增后端代码严格沿用 `repositories -> services/clients -> services/repo -> handlers/repo` 三层架构，无需新增顶层业务域：

| 层级 | 文件路径（拟新增/调整） | 职责 |
| :--- | :--- | :--- |
| Model | `models/mr_ai_screening.go` | `MrAIScreening` 实体、`TableName()` 与常量枚举 |
| Model / Config | `models/config.go`、`config.yaml.example` | 新增 `MergeGate.AIScreening` 配置结构体与默认值注释 |
| Database | `database/db.go` | 将 `&models.MrAIScreening{}` 加入 `OwnModels()` |
| Client | `services/clients/codehub/mr.go` | 新增 `GetMergeRequest`、`ListMergeRequestCommits`、`GetMergeRequestChanges` 及 DTO |
| Repository | `repositories/mr_ai_screening_repo.go` | `Upsert`、`FindByProjectAndMRIid`、`List`、`AggregateSummary`、`UpdateOverride`、`DeleteBefore` |
| Service | `services/repo/mr_ai_rules.go` | 纯函数规则引擎（噪音过滤 + Tier 1/2/3 打分 + 证据构造，零 DB/HTTP 依赖，便于高覆盖表驱动单测） |
| Service | `services/repo/mr_ai_screener.go` | 异步有界队列、去重冷却、Delegated OAuth 兜底、重试退避、`Start`/`Stop`/`Wait`、清理任务 |
| Service | `services/repo/merge_gate.go` | 通过可选回调/接口 `AIScreeningEnqueuer` 在 `Check` 通过后非阻塞投递 `(ProjectID, MRIid, Username)` |
| Container / Main | `services/container.go`、`main.go` | 装配 `MRAIScreener`、注入 `DelegatedOAuthResolver`（避免 typed-nil 陷阱）、接入 `Start`/`Stop`/`Wait` |
| Handler | `handlers/repo/mr_ai_screening.go` | 列表、趋势汇总、人工复核覆写（接入字段级审计）与手动重筛端点 |

#### 6.2 配置结构示例（默认关闭，灰度开启）

```yaml
merge_gate:
  ai_screening:
    enabled: false                    # 总开关，默认关闭；灰度验证后再开启
    screen_on_rejected: false         # 是否对门禁拦截的 MR 也执行初筛（默认仅 Passed=true）
    rule_version: "v1"
    worker_count: 2                   # 后台 Worker 并发数
    queue_size: 512                   # 有界队列容量，满则丢弃并打告警
    cooldown_minutes: 10              # 同 (project_id, mr_iid) 内存冷却时间
    exec_budget_seconds: 10           # 单个 MR 远端 HTTP 执行预算（不含限流等待）
    max_commits: 50                   # 单 MR 最多拉取 commit 数
    max_changes_bytes: 524288         # 单 MR changes 响应上限 (512KB)
    enable_diff_heuristics: false     # 是否启用 Tier 3 Diff 轻启发式（默认关闭，省配额）
    retention_days: 180               # 结果保留天数
    thresholds:
      suspected_ai_score: 50          # >= 50 判为 suspected_ai
      heuristic_cap_score: 85         # 纯启发式总分封顶，绝不升格 confirmed_ai
      large_commit_additions: 300     # 单次 commit 有效净增阈值
      burst_window_minutes: 10        # 连续大提交时间窗口
      burst_min_additions: 150        # 连续大提交单次有效净增下限
    ignore_globs:
      - "*.pb.go"
      - "*_gen.go"
      - "*.generated.*"
      - "go.sum"
      - "package-lock.json"
      - "yarn.lock"
      - "pnpm-lock.yaml"
      - "vendor/**"
      - "dist/**"
      - "**/mock_*"
    bot_accounts:
      - "dependabot"
      - "renovate"
    trailer_patterns:                 # 支持随内部新 AI 工具持续扩展
      - "(?i)co-authored-by:.*(claude|copilot|cursor|windsurf|codeium|antigravity|gemini|codex|aider|\\[bot\\])"
      - "(?i)^(generated-by|ai-tool|ai-mode|ai-assisted)\\s*:"
```

#### 6.3 规划中的 HTTP API（不侵入既有 `/api/merge-gate/*`）

挂载在 `handlers/repo/` 现有鉴权分组（`authed` / `admin`）下：

| Method | Path | 权限层级 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/managed-repos/mr-ai-screenings` | `authed` | 分页查询初筛明细（支持 `managed_group_id`、`dept_id`、`repo_name`、`author`、`verdict`、`development_mode`、`fetch_status`、`start_date`/`end_date` 筛选） |
| `GET` | `/api/managed-repos/mr-ai-screenings/summary` | `authed` | 按时间周期 / 部门 / 被管组 / 仓库汇总各 `verdict`、`development_mode`、工具分布与 `unknown` 占比（供治理看板消费） |
| `PATCH` | `/api/managed-repos/mr-ai-screenings/:id/override` | `authed`（仓库 Owner / 审核人 / `pipeline_admin`） | 人工复核覆写结论与原因，保留算法原始字段并写入全局字段级审计 |
| `POST` | `/api/managed-repos/mr-ai-screenings/rescreen` | `admin` | 按 `(project_id, mr_iid)` 手动绕过冷却触发重筛（支持阈值/规则升级后回溯） |

---

### D7：可观测性、抽样校准与数据使用红线

1. **核心运行指标（结构化日志 / 监控埋点）**：
   - 入队成功数、冷却跳过数、队列满丢弃数（`dropped_total`）；
   - 按 `fetch_status` 分布（监控 `auth_denied` 与 `rate_limited` 是否异常飙升）；
   - 按 `verdict` 与 `verdict_source` 分布（重点监控 `unknown` 率与强信号覆盖率）；
   - 单 MR 初筛耗时 P50/P95 与 `changes` 短路跳过率。
2. **双周抽样复核校准机制**：
   - 试运行期每两周随机抽取 `confirmed_ai` / `suspected_ai` / `likely_manual` 各 10~20 条（结合 `evidence` 人工判断）录入 `override_*` 字段；
   - 计算疑似样本精确率与误报来源，据此动态调整 `thresholds`、`ignore_globs` 与 `trailer_patterns` 并递增 `rule_version`（如 `v1` -> `v2`）。
3. **数据使用与沟通红线**：
   - 看板与导出报表中**必须显式展示免责说明**：“初筛结果基于显式声明与启发式特征自动生成，存在一定误判/漏判，**仅用于研发效能趋势观察与 Code Review 风险分级参考，不可直接作为个人绩效考核或惩罚依据**”。
   - 默认主视图优先展示**团队 / 部门 / 仓库 / 时间趋势**聚合口径，谨慎暴露按个人排名的“AI 使用率榜单”。

---

### D8：分阶段演进路线 (Phase 0 ~ Phase 3)

| 阶段 | 核心交付内容 | 预计周期 | 退出/升级条件 |
| :--- | :--- | :---: | :--- |
| **Phase 0：前置摸底与口径对齐** | 与主管确认 4 档口径及非惩罚原则；现网核实 CodeHub MR / Commits / Changes API 契约与权限；确定试点仓库清单 | 0.5~1 周 | 接口契约与样本 JSON 归档，ADR-06 评审转为 `已采纳` |
| **Phase 1：旁路初筛 MVP（Tier 1 + Tier 2）** | 建表 `pipeline_mr_ai_screenings`、实现 `codehub/mr.go`、`mr_ai_rules.go`（纯函数 + 单测）、`mr_ai_screener.go` 与 `merge_gate.go` 旁路挂钩；先在试点仓灰度开启 `enabled: true`（`enable_diff_heuristics: false`） | 1~2 周 | 合入延迟零回归、队列零阻塞、`unknown` 率可控（如 `< 15%`）、抽样人工复核完成首轮调参 |
| **Phase 2：工具约定 + 趋势看板 + 人工复核** | 在团队主力 AI 工具全局规则中推行 Commit Trailer / MR 模板声明；上线管理 API、治理看板趋势页与人工复核覆写入口；开启 `retention_days` 定期清理 | 2~3 周 | Tier 1 强信号覆盖率显著提升，主管可稳定按月/按部门查看趋势报表 |
| **Phase 3：按需强化与长期演进** | 视误差与管理需求选择性开启：`enable_diff_heuristics`（Tier 3）、`DevModeDeclarationInterceptor` 声明软卡点（`observe` -> `enforce`）、或对接企业内网 AI 网关 / Git Notes 测算“AI 代码行占比” | 按需评估 | 满足精细化度量 ROI，且不牺牲研发交付效率 |

---

## 4. 备选方案与权衡

| 方案 | 优点 | 缺点与风险 | 结论 |
| :--- | :--- | :--- | :--- |
| **A. Merge Gate 同步阻塞判定** | 判定即时，似乎可直接反馈给合入人 | 同步调远端易因超时/429 阻断全员合入；仅凭 3 个参数无法免 API 判定；纯启发式误杀成本极高 | 放弃 |
| **B. 仅靠 MR Webhook 采集判定** | 与合入门禁解耦，覆盖打开/更新等全生命周期 | 现网部分老仓可能未正确配置/漏发 Webhook；未合入的废弃 MR 会额外消耗大量 API 配额 | 暂不作为主入口（后续可作补充） |
| **C. 引入 LLM 对 Diff 逐行鉴伪** | 看似智能化程度高 | 业界公认事后鉴伪误报率高；源码外发或内网算力成本大；无法满足轻量初筛定位 | 放弃 |
| **D. Merge Gate 异步旁路多信号初筛（本方案）** | 零阻塞合入、聚焦真正合入 MR、契约零破坏、可解释、可配合 Trailer 约定快速提升准度 | 队列满或极端宕机时允许少量丢弃（非强一致账本）；纯启发式仍存在误判上限 | **推荐采纳** |

---

## 5. 风险清单与缓解措施

| 风险 | 影响 | 缓解措施 |
| :--- | :--- | :--- |
| **有界内存队列溢出或进程重启丢任务** | 个别合入 MR 缺失初筛记录 | 初筛定位为非强一致统计；记录丢弃指标并支持管理员通过 `/rescreen` 或后续批处理脚本补筛 |
| **CodeHub 429 限流抢占交互配额** | 影响主站页面与合规操作 | 严格限制后台 Worker 并发（默认 `2`）、启用 `changes` 短路、共享 `codehubLimiter` 低优先级限流并指数退避 |
| **私有仓服务 Token 403 (`CH.00401008`)** | 大量 MR 落入 `unknown` | 复用 `DelegatedOAuthResolver` 委托兜底；在看板单列 `auth_denied` 计数，推动仓库补齐服务账号只读权限 |
| **超大重构/生成文件 Diff 导致 OOM** | 后端服务内存抖动 | 限制 `max_commits=50`、`max_changes_bytes=512KB`、默认关闭 Diff 启发式、前置过滤白名单路径 |
| **多副本部署下同一 MR 并发重复拉取** | 浪费 CodeHub 配额 | 进程内冷却去重 + 数据库 `UNIQUE(project_id, mr_iid)` 幂等 `upsert`；必要时在清理/补偿任务中加咨询锁 |
| **Author 与 Committer 混淆** | 部门与个人归因完全错误 | 严禁使用 `CheckMergeGate` 路径中的 `username` 作为作者；仅将 CodeHub 返回的 `mr.author` 写入 `mr_author` |
| **机器生成代码/标准模板造成大量误报** | 疑似 AI 比例虚高，主管失信 | 完善 `ignore_globs`、merge/revert/bot 过滤与模板文本剥离；纯启发式封顶 `85` 分 |
| **指标异化引发团队抵触或虚标** | 数据质量崩塌 | 显式声明非惩罚用途，默认按部门/仓库趋势聚合，避免公布个人排名榜单 |

---

## 6. 待确认事项 (Open Questions) 与现网摸底清单

实施 Phase 1 前需逐项确认以下 6 项问题：

1. **CodeHub 现网 MR / Commits / Changes API 契约核实**：确认 `GET /projects/{id}/merge_requests/{mr_iid}`、`.../commits`、`.../changes` 在当前 CodeHub APIG/API 版本下的确切路径、鉴权方式、分页参数，以及 `/commits` 是否直接携带 `stats`（增删行数）与 `parent_ids`。
2. **门禁失败（`Passed == false`）的 MR 是否需要初筛**：一期建议默认 `false`（仅筛选真正获准合入的 MR，减少无效调用）；需确认是否符合主管关注口径。
3. **团队实际使用的 AI 编程工具清单**：梳理团队当前主流工具（如 Cursor、Claude Code、Copilot、Windsurf、内部 Agent 等），以便补齐 `trailer_patterns` 并在 Phase 2 统一植入规则。
4. **`mr_author` 与平台 `users` 表的映射规则**：确认 CodeHub 返回的 `author.username` 是否与 `users.username` 或 `managed_committers.account`（工号格式）一致，以便准确关联 `mr_author_user_id` 实现部门子树级联聚合。
5. **是否同步推行轻量级规范约定**：若主管愿意同步在团队 AI 工具配置/MR 模板中加上一条可选标记（如 `AI-Mode` 或 `dev:ai-led` / `dev:ai-assisted` / `dev:manual`），Strong Signal 覆盖率会显著提升。
6. **明细查询与个人维度的权限边界**：确认 `GET /api/managed-repos/mr-ai-screenings` 明细列表（含 `mr_author`）是否对全员 `authed` 开放，还是仅对 `pipeline_admin` / 部门负责人开放而普通用户仅见聚合趋势或本人 MR。

---

## 7. 约束与后续影响

- **架构规范遵循**：
  - 严格遵守 [ADR-01](./01-legacy-table-preservation-and-prefix-policy.md)：新增表必须命名为 `pipeline_mr_ai_screenings` 并注册至 `database.OwnModels()`；不修改存量 `merge_gate_logs`。
  - 严格遵守 [ADR-02](./02-backend-three-layer-di-refactoring.md) 与 [ADR-05](./05-backend-domain-package-reorganization.md)：遵循三层 DI 装配，新增逻辑收敛于 `repo` 域及 `services/clients/codehub`，不引入跨业务域循环依赖。
- **测试红线**：
  - `handlers/contract_baseline_test.go` 中的 `TestContractBaseline_MergeGate` 必须原样 100% 通过。
  - `services/repo/mr_ai_rules.go` 须配备覆盖 Tier 1/2/3、启发式封顶 `85`、模板剥离、噪音过滤与冲突标记的表驱动单元测试。
  - 涉及 `repositories/mr_ai_screening_repo.go` 唯一键 `upsert`、聚合与清理的测试必须在隔离 PostgreSQL 测试库（`TEST_DB_DSN`）下运行并通过。
  - 人工复核覆写接口必须接入 `code-common/backend/audit` 记录字段级 Diff 审计。
- **SDD 后续衔接**：
  - 本 ADR 经评审转为 `已采纳 (Accepted)` 后，按团队 SDD 流程依次补齐 `docs/02-design/` 技术设计文档、`docs/03-api/` 接口契约与 `docs/04-tasks/` TDD 实施任务卡，再进入编码阶段。
