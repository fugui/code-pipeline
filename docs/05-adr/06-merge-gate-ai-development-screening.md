# ADR-06：基于代码库证据的 MR AI 开发方式异步初筛架构与算法

- **状态**：提议 (Proposed)，修订版 r3；关键事实已确认（见 §1.3），待管理口径对齐与接口样本归档
- **日期**：2026-12-25（r1 初稿）· 2026-12-25（r2 修订：重构度量定义、判定算法与校准体系）· 2026-12-25（r3：落实已确认事实）
- **关联文档**：[ADR-01](./01-legacy-table-preservation-and-prefix-policy.md) · [ADR-02](./02-backend-three-layer-di-refactoring.md) · [ADR-05](./05-backend-domain-package-reorganization.md) · [01-system-architecture.md](../02-design/01-system-architecture.md) · [04-database-schema.md](../02-design/04-database-schema.md) · [01-http-api-contract.md](../03-api/01-http-api-contract.md) · [06-codehub-apig-migration.md](../03-api/06-codehub-apig-migration.md)

> **r2 修订要点**
> 1. 新增「度量定义」：明确要估计的是**群体渗透率**（带下界与校正区间），而不是给单个 MR 下判决。
> 2. 废弃 `likely_manual`：「未检出」≠「手工」，改为 `no_signal`；新增 `declared_manual` / `conflict`。
> 3. 在 AI 网关 / IDE 插件**无法强制使用**的前提下，信号**只来自代码库**：显式标记指纹 + 提交行为 + Diff 风格计量 + **作者历史基线漂移**。
> 4. 利用「AI 工具普及前的历史 MR」作为**干净负样本**，用 Neyman-Pearson 方式标定阈值，**误报率可度量、可控**。
> 5. 特征提取与判定解耦：落库特征向量（不含源码），规则升级时离线重放，不再重复拉取远端。
> 6. 采集入口多路化（Merge Gate + Webhook merge 事件 + 每日补偿扫描），增加合入状态对账。
>
> **r3 修订要点**：根据已确认事实（§1.3）把 `ai_era_start` 定为 `2026-10-01`，增加 30 天隔离带；作者基线最少样本数从 8 提高到 20；commits 接口自带 stats，删除逐 commit 补拉，默认 commit 级归因；Merge Gate 仅在点击合并时调用，对账简化为一次主检查，`merge_gate_logs` 作为合入尝试的权威历史清单。

---

## 1. 背景、诉求与现状诊断

### 1.1 业务诉求

团队主管希望了解合入的 Merge Request（MR）中 **AI 开发** 与 **手工开发** 的大致比例与趋势，期望借助现有 **Merge Gate 合入门禁** 低成本切入，做一轮**不要求单条准确、但群体统计要可信**的初筛，用于：

- 观察 AI 开发渗透率的**月度 / 部门 / 仓库趋势**；
- 辅助识别高风险大变更 MR，分配评审投入；
- 为后续工具规范与治理积累数据基线。

### 1.2 关键约束

1. **AI 网关与 IDE 插件不可依赖**：团队无法强制使用统一 AI 网关或 IDE 插件，端侧遥测路线基本不可行。**所有判定信号必须从代码库本身（MR 元数据、Commits、Diff、历史记录）获取。**
2. **Merge Gate 回调参数极简且响应契约锁定**
   - [handlers/repo/merge_gate.go](../../handlers/repo/merge_gate.go)：`GET /api/merge-gate/projects/:project_id/merge_requests/:mr_iid/username/:username`，仅携带 `project_id`、`mr_iid`、`username`。
   - 响应永远 HTTP 200 + `{"Status":"success|failed","Message":"..."}`，由 `handlers/contract_baseline_test.go` 的 `TestContractBaseline_MergeGate` 守卫。
3. **同步链路不得新增远端 I/O**
   - [services/repo/merge_gate.go](../../services/repo/merge_gate.go) 的 `MergeGateService.Check` 处于点击合并的同步路径：拦截判定为内存 `O(1)`（`CommitterCache`），通过后另有 `FindActiveByAccount` 与 `CreateMergeGateLog` 两次本地 DB 操作。初筛**只允许在其后做一次非阻塞入队**，不得新增任何同步 I/O。
4. **`username` 是合入操作人（Committer），不是作者**：归因必须以 CodeHub 返回的 MR `author` 与 Commit 作者为准。
5. **Merge Gate 通过 ≈ 即将合入，但不等于已合入**：已确认 Merge Gate **仅在点击合并时调用**（§1.3），所以每条 `merge_gate_logs` 记录对应一次合入尝试，同一 MR 的多条记录就是重试。门禁通过后，合入仍可能因冲突、外部门禁等少数原因失败，squash/rebase 合入还会改变最终 SHA。统计口径仍以**对账后确认已合入**为准。
6. **`merge_gate_logs` 是事件流而非 MR 维度表**：同一 MR 会多次记录，不能直接聚合；但它与 `mr_events`（[services/pipeline/mr_service.go](../../services/pipeline/mr_service.go) 已落库的 MR Webhook 事件，含 `action=merge`）可以作为**MR 清单的历史来源**，用于补偿扫描和基线回填。
7. **私有仓鉴权与共享限流**：服务 Token 可能遭遇 `403 CH.00401008`，需复用 [identity.go](../../services/clients/codehub/identity.go) 的 `DelegatedOAuthResolver` 兜底；全系统共享 `codehubLimiter` 双层令牌桶，初筛与基线回填不得挤占交互配额。
8. **算法天然有误差上限**：人工微调后的 AI 代码与手工代码在文本上高度趋同，行内补全几乎不留痕迹。单条判定只能是概率性的；**设计目标是让误差可度量、群体估计可校正**，而不是追求单条“定性”。
9. **治理边界**：一旦与个人绩效挂钩，开发者就会规避标注或对抗规则，数据随即失效。

### 1.3 已确认事实（r3）

| 事项 | 结论 | 对设计的影响 |
| :--- | :--- | :--- |
| AI 工具引入时间 | 团队约 **2026-10** 开始使用 AI | `ai_era_start = 2026-10-01`。负样本取 `merged_at < 2026-09-01`（30 天隔离带，剔除个别提前尝鲜的样本）。截至 2026-12，AI 时代只有约 3 个月，**v1 漂移判定会是较长期的主力**，v2 模型需要等正样本积累够。AI 时代前后时间相邻，**时间混杂风险较小** |
| 历史样本量 | 每个活跃作者在 AI 时代前的已合入 MR **远大于 8 个** | `min_author_samples` 提高到 `20`，MAD 估计更稳；绝大多数作者可以只用个人基线，仓库基线只用于新人 |
| commits 接口 stats | MR commits 接口**返回每个 commit 的增删行数** | 删除逐 commit 补拉；每个 MR 固定约 3 次调用；**默认 commit 级归因**（`granularity = commit`），只有 squash 等单 commit MR 降级为 MR 级 |
| Merge Gate 调用时机 | **只在点击合并时调用** | 每次门禁调用 = 一次合入尝试；通过后基本会合入，对账简化为 T+10m 一次主检查加 T+24h 兜底；`merge_gate_logs(passed)` 可直接作为补偿扫描与回填的 MR 清单 |

---

## 2. 目标与非目标

### 2.1 目标

1. **合入链路零阻塞、契约零破坏**：同步判定耗时与 `/api/merge-gate/*` 契约保持不变，不修改 `merge_gate_logs`。
2. **群体估计可信**：输出「已标记下界 / 检出率 / 校正估计（含 95% 区间）」三层口径，误报率（FPR）有历史负样本支撑、可度量。
3. **单条结果可解释**：每条 MR 保留判定来源、命中证据、特征偏离明细、规则与特征版本。
4. **只依赖代码库**：不依赖 AI 网关、IDE 插件或端侧采集。
5. **可回测、可演进**：特征与判定解耦，规则升级前可在历史特征上离线重放。

### 2.2 非目标

1. 不基于启发式结果做同步合入阻断。
2. 不调用外部 LLM 对源码鉴伪，不外发源码；**数据库不存储源码正文**，只存数值特征与短摘要。
3. 不做 IDE / 按键 / 剪贴板 / AI 网关采集。
4. 不作为个人绩效考核或惩罚依据，不默认展示个人排名。
5. 不追求单条 MR 的「确诊」准确率。

---

## 3. 度量定义（先定义要估计什么）

| 指标 | 定义 | 用途与说明 |
| :--- | :--- | :--- |
| **统计口径 (population)** | 对账确认 `mr_state = merged`、作者非 Bot、`effective_additions > 0` 的 MR | 未合入、纯噪音（文档/锁文件/生成代码）MR 不进入分母 |
| **可判定集 (decidable)** | 口径内 `fetch_status = ok` 的 MR | `unknown`（采集失败）**不进分母**，单独展示 |
| `marked_rate`（**下界**） | `marked_ai` 数 / 可判定数 | 仅依赖强标记信号，精确率高，召回率低 |
| `detected_rate` | (`marked_ai` + `suspected_ai`) / 可判定数 | 包含启发式检出 |
| `est_rate`（**校正估计**） | Rogan-Gladen 校正：`(detected_rate − α) / (β − α)`，`α` = 历史负样本上的 FPR，`β` = 检出召回率；Bootstrap 给出 95% 区间 | 仅在 `β` 估计样本量达标时展示（见 D7） |
| `ai_line_share` | AI 归因的有效新增行 / 全部有效新增行 | 按代码量加权，避免被大量小 MR 稀释 |
| `unknown_rate` | 采集失败 MR / 口径内 MR | 超过 `15%` 时当期数据在看板标灰 |
| **分层展示** | 上述指标均支持按 MR 体量分桶（S/M/L/XL）展示 | 自检「检出率是否只是体量的影子」 |

> 主视图展示 **`marked_rate`（下界）+ `est_rate`（区间）**，且只展示团队 / 部门 / 仓库 / 时间维度。

---

## 4. 架构决策 (D1 ~ D9)

### D1：执行模式——多入口异步旁路 + 合入对账

```mermaid
flowchart LR
    Gate["Merge Gate 回调 (Passed)"] -->|"非阻塞入队"| Q["有界去重队列 (project_id, mr_iid)"]
    Hook["MR Webhook merge 事件 (mr_events)"] -->|"非阻塞入队"| Q
    Sweep["每日补偿扫描 (当日已合入但无记录)"] --> Q
    Q -->|"满则丢弃 + 计数告警"| Drop["dropped_total 指标"]
    Q --> W["初筛 Worker 池 (并发 2)"]
    W -->|"codehubLimiter + ExecBudget"| API["CodeHub 只读 API"]
    W -->|"403 委托兜底"| OAuth["DelegatedOAuthResolver"]
    W --> FX["特征提取 (标记 / 行为 / Diff 风格)"]
    FX --> FS[("features JSON (无源码)")]
    FS --> J["判定引擎 (标记判定表 + 基线漂移 + 模型分)"]
    BL[("作者 / 仓库历史基线")] --> J
    J --> DB[("pipeline_mr_ai_screenings")]
    Recon["合入对账 (T+10m 主检查 / T+24h 兜底)"] --> DB
    Backfill["历史基线回填 (夜间低优先级)"] --> FS
    FS --> BLJob["基线计算 (每周)"] --> BL
```

1. **入口**
   - **Merge Gate**：在 `Check` 完成门禁判定与日志落库**之后**，若 `Passed == true`，通过可选接口 `AIScreeningEnqueuer` 非阻塞投递；`select { case ch <- task: default: drop++ }`，永不反压。
   - **Webhook merge 事件**：在 `MRService.HandleWebhook` 入库 `action=merge` 事件后同样非阻塞投递。Webhook 载荷中已有的 title、source_branch 等字段可直接复用，减少一次 `GetMergeRequest`。
   - **每日补偿扫描**：每天在咨询锁保护下扫描当天 `merge_gate_logs(passed)` ∪ `mr_events(merge)` 中还没有初筛记录的 `(project_id, mr_iid)` 并补投，覆盖队列丢弃和进程重启的情况。
2. **去重与幂等**：内存冷却（默认 `10m`）+ 数据库 `UNIQUE(project_id, mr_iid)` upsert。Worker 获取 MR 详情后，若 `screened_head_sha` 未变且 `feature_version` 未升级，则跳过远端拉取；若只是 `rule_version` 升级，则**只用已存特征离线重算**，不再调用远端。
3. **合入对账**：入队时状态为 `gate_passed`。因为门禁只在点击合并时调用，Worker 处理时（一般已过数秒到数分钟）拿到的 MR 详情通常已经是 `merged`，可以直接定稿；如果还没合入，在 T+10m 复查一次，仍未合入再在 T+24h 兜底复查。确认 `merged` 后写入 `merged_at`、`merge_commit_sha`，进入统计口径；`closed` 或 24h 后仍未合入则标记为 `not_merged` 并排除。同一 MR 的重复门禁调用（重试合入）被冷却去重吸收。
4. **生命周期**：实现 `Start(ctx)` / `Stop()` / `Wait()`，与 `main.go` 中的现有后台组件一起在 `OnShutdown` 阶段优雅退出。
5. **Phase 3 预留**：可选的 `DevModeDeclarationInterceptor` 只检查**显式声明**（Label / 模板勾选），支持 `observe` / `enforce` 两种模式，独立 `≤1.5s` 超时，任何异常都 Fail-Open。**永远不在同步链路运行启发式规则。**

---

### D2：结论模型

| 维度 | 枚举 | 含义 |
| :--- | :--- | :--- |
| **`verdict`** | `marked_ai` | 命中强标记（Trailer、工具页脚、Agent 分支、Agent 身份或显式 AI 声明） |
| | `suspected_ai` | 没有强标记，但行为 / 风格模型分超过 Neyman-Pearson 阈值 |
| | `declared_manual` | 作者显式声明手工开发，且没有冲突痕迹 |
| | `conflict` | 显式声明与客观痕迹矛盾（例如声明手工但 Commit 带 AI Trailer），**强制进入抽检** |
| | `no_signal` | 采集正常，未检出任何足以判定的信号（**不等于手工**） |
| | `unknown` | 采集失败（401/403/429/超时）或无有效代码变更 |
| **`development_mode`** | `ai_led` / `ai_assisted` / `manual` / `unknown` | 由 D3 §3.5 判定表**确定性**推出 |
| **`verdict_source`** | `manual_override` > `explicit_mr` > `commit_marker` > `branch_marker` > `model` > `none` | 最终结论来自哪一层证据 |
| **`confidence`** | `high` / `medium` / `low` | 标记类为 `high`；`suspected_ai` 按模型概率分段（见 D3 §3.5） |
| **`granularity`** | `commit` / `mr` | 归因粒度；squash 或单 commit MR 只能做 MR 级归因 |

不可变性原则：
- **证据可解释**：`evidence` 为 JSON 数组，每项形如 `{"rule_id","layer","value","baseline","z","contribution","sample"}`，`sample` 仅限路径、Trailer 片段或分支名，**不含源码**。
- **人工覆写与算法结论分开存储**：`override_*` 字段独立保存，统计时按 `COALESCE(override, verdict)` 取值，同时保留算法原始结论，用于计算规则准确率。

---

### D3：信号体系与判定算法（核心）

整体分四层：**L1 显式标记 → L2 提交行为 → L3 Diff 风格计量 → L4 历史基线漂移**。L1 是确定性判定；L2~L4 产出连续特征，经基线归一后进入模型打分。

#### 3.1 L1 显式标记指纹（确定性，高精度）

| 规则 ID | 检测内容 | 数据来源 | 归因 |
| :--- | :--- | :--- | :--- |
| `mr_label` | Labels 命中 `dev:ai-led` / `dev:ai-assisted` / `dev:manual` / `ai-generated` | MR 详情 | 显式声明 |
| `mr_template` | 描述模板勾选 `[x] AI 主导` / `[x] AI 辅助` / `[x] 手工开发`，或标题前缀 `[AI]` / `[AI-Assisted]` | MR 详情 | 显式声明 |
| `commit_trailer` | `Co-authored-by:` 匹配 `claude\|copilot\|cursor\|windsurf\|codeium\|gemini\|codex\|aider\|antigravity\|\[bot\]`；或 `Generated-by:` / `AI-Tool:` / `AI-Mode:` / `AI-Assisted:` | Commit message | commit 级 AI |
| `tool_footer` | 工具默认页脚，如 `🤖 Generated with [Claude Code]`、`Co-Authored-By: Claude <noreply@anthropic.com>`、其他工具的默认签名 | MR 描述 / Commit message | commit 级或 MR 级 AI |
| `agent_branch` | `source_branch` 匹配 `^(claude\|codex\|copilot\|cursor\|devin\|ai\|agent)[/-]` 等可配置前缀 | MR 详情 | MR 级 AI，倾向 `ai_led` |
| `agent_identity` | Commit `author_email` / `committer_email` 属于已知 Agent / noreply 账号，或作者为可配置的 Agent 账号 | Commits | commit 级 AI，倾向 `ai_led` |

所有模式均可配置（`marker_patterns`），可随团队实际使用的工具扩展。

#### 3.2 L2 提交行为特征（commit 元数据，低成本）

| 特征 ID | 计算方式 | 直觉 |
| :--- | :--- | :--- |
| `velocity_lpm` | 会话内（相邻 commit 间隔 `< 60m` 归为同一会话）的有效新增行数 / 会话时长（分钟），取 MR 内 P90 | 持续超过人工合理产出速率 |
| `commit_size_pct` | 单 commit 有效新增行数在**该作者历史**分布中的分位 | 相对自己而言异常大的提交 |
| `msg_lang_shift` | Commit message 的语言（中文占比）与作者历史分布的偏离 | 平时写中文短句，突然改为规整的英文 |
| `msg_structure` | message 中的多行要点列表、Conventional Commit 格式、段落化正文所占比例 | AI 生成的 message 结构高度规整 |
| `msg_len_pct` | message 长度在作者历史中的分位 | 突然变长 |
| `msg_uniformity` | MR 内多个 commit message 句式的一致度（前缀 / 长度方差） | Agent 连续提交风格一致 |

> 体量只作为**分层变量**，不再作为直接加分项（r1 的 `large_single_commit` / `burst_large_commits` 已合并入 `velocity_lpm` 与 `commit_size_pct`，并且只看相对于个人基线的偏离）。

#### 3.3 L3 Diff 风格计量特征（基于 `/changes`，只看有效文件的新增行）

对 unified diff 按语言做**轻量词法解析**（正则级别，v1 不引入 AST）。支持 Go / Java / TS·JS / Python / C·C++；其他语言只计算与语言无关的特征。

| 特征 ID | 计算方式 | 直觉 |
| :--- | :--- | :--- |
| `comment_ratio` | 新增注释行 / 新增代码行 | AI 倾向于写解释性注释 |
| `comment_lang_ratio` | 注释中 CJK 字符占比 | 团队习惯中文注释，AI 默认写英文（或反之） |
| `doc_coverage` | 新增函数 / 方法中带文档注释的比例（含非导出函数） | AI 几乎给每个函数都写 docstring |
| `restating_comment` | 命中「复述代码」式注释模板的比例，如 `// Helper function to`、`// Check if`、`// Step 1:`、`# Initialize the` | 典型 AI 注释句式 |
| `ai_lexicon_rate` | 注释 / 字符串 / message 中 AI 高频词（`comprehensive`、`robust`、`ensure`、`seamless`、`leverage`、`enhanced` 等）的每千词频率 | 词汇指纹 |
| `emoji_symbol` | 日志 / 字符串中出现 `✅ ❌ 🚀 ⚠️` 等符号 | AI 生成日志的常见风格 |
| `ident_len` | 新增标识符的平均长度 | AI 偏好长描述性命名 |
| `line_len_cv` | 新增行长度的变异系数 | AI 代码格式更均匀 |
| `err_wrap_uniformity` | 错误处理模板（如 `fmt.Errorf("failed to ...: %w")`）的一致率 | 高度模板化的错误处理 |
| `new_file_ratio` | 新文件新增行 / 全部有效新增行 | 整文件生成 |
| `hunk_contiguity` | 每个 hunk 平均新增行数、大块替换（同一区域先删后增）占比 | Agent 倾向整块重写；人工修改更零散 |
| `test_co_add` | 同一 MR 内业务代码与同名测试文件同时大幅新增，且测试为表驱动 / 多用例 | 代码 + 测试一并生成 |

#### 3.4 L4 历史基线与漂移分（「以前的记录」）

**核心假设**：每个人的编码与提交风格相对稳定；AI 生成的内容会把风格拉向一个「通用 AI 风格」。因此**和作者自己的历史比较**，比和全局阈值比较更可靠。

1. **基线来源**
   - **AI 时代前的历史 MR**：合入时间早于 `ai_era_start − guard_band`（`2026-10-01` 前推 30 天，即 `2026-09-01` 之前）的 MR，视为**几乎确定的手工样本**；隔离带（`2026-09`）内的 MR 既不进入基线，也不作为负样本；AI 时代的统计口径从 `2026-10-01` 开始。
   - **近期 `declared_manual` / 人工复核为手工的 MR**：用于更新基线，缓解个人风格的长期漂移。
2. **基线结构**：按 `(author, language_family)` 计算每个 L2/L3 特征的 **median 与 MAD**。默认取负样本截止日前 6 个月（`2026-03-01 ~ 2026-08-31`）的 MR，**最少 `20` 个**；不足 20 个时把窗口扩展到 12 个月；仍不足时按 `(repo, language_family)` 的仓库基线做收缩估计：`b = (n·b_author + k·b_repo) / (n + k)`，`k = 10`。优先用较近的窗口，是为了让基线贴近作者当前的风格。
3. **漂移分**：每个特征计算稳健 z 分数 `z_i = (x_i − median_i) / (1.4826 · MAD_i)`，裁剪到 `[-4, 4]`；**只计入朝「AI 方向」的偏离**（方向由 v1 先验定义，v2 由模型系数的符号确定）。`drift = mean(top-3 方向性 z)`。
4. **新人 / 无历史作者**：只使用仓库基线，`confidence` 最高为 `low`，看板单独统计。

#### 3.5 判定流程

**Stage 1：L1 确定性判定表**（按顺序匹配，取第一条命中的规则）

| # | 条件 | `verdict` | `development_mode` | `confidence` |
| :-: | :--- | :--- | :--- | :--- |
| 1 | 采集失败，或过滤噪音后 `effective_additions = 0` | `unknown` | `unknown` | — |
| 2 | 显式声明与 L1 客观痕迹矛盾 | `conflict` | 按客观痕迹推断 | `low` |
| 3 | `agent_branch` / `agent_identity` 命中，或 `marked_line_share ≥ 0.6`，或声明 `ai-led` | `marked_ai` | `ai_led` | `high` |
| 4 | `0 < marked_line_share < 0.6`，或声明 `ai-assisted` | `marked_ai` | `ai_assisted` | `high` |
| 5 | 声明 `manual`，且无冲突痕迹 | `declared_manual` | `manual` | `medium`（自报） |
| 6 | 以上都不满足 | 进入 Stage 2 | | |

其中 `marked_line_share = Σ effective_additions(L1 命中的 commit) / Σ effective_additions(全部有效 commit)`。commit 级增删行数直接取自 commits 接口的 `stats`（已确认返回），并按 `/changes` 中被过滤的噪音文件比例做修正；只有 squash 等单 commit MR 才按 MR 级处理并标注 `granularity = mr`。

**Stage 2：模型打分**（L2~L4）

- **v1（冷启动，没有足够正样本时）**：`score = drift`（序数分，只用于排序）。阈值 `τ` 取**历史负样本（AI 时代前 MR）上 drift 的 P95**，即目标 FPR ≈ 5%。
- **v2（正样本 ≥ 200 后）**：按语言族训练 **L1 正则 logistic 回归**。
  - 正样本：AI 时代内的 `marked_ai` MR（其 L2~L4 特征，**不含 L1 特征本身**，避免信息泄漏）；
  - 负样本：AI 时代前的历史 MR + `declared_manual` / 复核为手工的 MR；
  - 输入：基线归一后的 z 分数 + 少量原始比值特征；
  - 输出：概率 `p`，经 isotonic 校准；阈值 `τ` 按**留出负样本 FPR ≤ 5%** 选取（Neyman-Pearson 准则）。
  - 系数即每个特征的权重，写入 `evidence.contribution`，保持可解释。
- **判定**：`score ≥ τ` → `suspected_ai`（`development_mode = ai_assisted`，**不推断 `ai_led`**）；否则 → `no_signal`（`development_mode = unknown`，**不默认为 manual**）。
- **置信度**：`p ≥ 0.85` 或 drift 在负样本 P99 以上为 `medium`，其余为 `low`。启发式结论的置信度**永远不会是 `high`**。

#### 3.6 噪音过滤（计算任何特征前执行）

- **生成代码 / 产物**：`*.pb.go`、`*.pb.gw.go`、`*_gen.go`、`*_generated.*`、`zz_generated.*`、`*.g.dart`、`*.d.ts`、`mock_*`、`**/mocks/**`、`vendor/**`、`node_modules/**`、`dist/**`、`build/**`、`coverage/**`
- **锁文件 / 数据 / 快照**：`go.sum`、`*lock*`（`package-lock.json`、`yarn.lock`、`pnpm-lock.yaml`、`Cargo.lock`、`poetry.lock`）、`*.snap`、`*.svg`、`*.min.*`、`*.csv`；超过体积阈值的 `*.json` / `*.sql`
- **低信号 commit**：Merge commit（`parent_ids ≥ 2`）、Revert、纯重命名 / 移动、纯删除、命中格式化关键字（`gofmt`、`prettier`、`chore(format)`）的提交
- **Bot 账号**：`dependabot`、`renovate`、`ci-bot`、`sync-bot` 等可配置账号，**整条 MR 排除出统计口径**
- **MR 模板剥离**：计算描述类特征前，先剥离团队公共模板占位符与 HTML 注释

#### 3.7 已知局限（必须在看板与评审中明示）

- **行内补全 / 小片段复制几乎不可检测**：会体现为 `no_signal`，是 `marked_rate` 只能作为下界、`est_rate` 依赖召回率估计的根本原因。
- **正样本偏向 Agent 主导风格**：用 `marked_ai` 训练的模型对 `ai_led` 敏感、对 `ai_assisted` 不敏感，召回率 `β` 估计会偏高，进而导致 `est_rate` 偏低。缓解：分 `development_mode` 估计召回率，并在 Phase 3 用自报样本修正。
- **时间混杂**：AI 时代前后语言版本、仓库成熟度、团队构成都会变化，模型可能学到的是「时间」而不是「AI」。缓解：特征按个人基线归一；监控 **AI 时代前最后一个季度（`2026-06 ~ 2026-08`）留出集上的 FPR**，如明显高于更早期的 FPR，说明存在时间混杂，需要剔除对应特征。

---

### D4：数据采集、配额模型与权限兜底

#### 4.1 CodeHub 只读客户端（`services/clients/codehub/mr.go`）

| 方法 | 端点（待 Phase 0 核实） | 关键字段 | 护栏 |
| :--- | :--- | :--- | :--- |
| `GetMergeRequest` | `GET /projects/{id}/merge_requests/{iid}` | `title`、`description`、`labels`、`state`、`author`、`source_branch`、`target_branch`、`sha`、`merge_commit_sha`、`merged_at`、`web_url` | 必调（有 Webhook 载荷时可省） |
| `ListMergeRequestCommits` | `GET /projects/{id}/merge_requests/{iid}/commits` | `id`、`message`、`author_name/email`、`committer_email`、`authored_date`、`parent_ids`、`stats.additions/deletions`（**已确认返回**） | 最多 `max_commits=50`，超出标 `truncated` |
| `GetMergeRequestChanges` | `GET /projects/{id}/merge_requests/{iid}/changes` | `changes[].new_path/old_path/new_file/deleted_file/renamed_file/diff` | 响应上限 `512KB`，超出截断并标 `truncated`；L3 必需 |
| `ListMergedMergeRequests` | `GET /projects/{id}/merge_requests?state=merged&updated_after=...` | 分页清单 | 仅用于基线回填与补偿扫描 |

#### 4.2 配额模型

- **增量**：每个 MR 固定 `1 (MR) + 1 (commits) + 1 (changes)` = **3 次**调用（由 Webhook 入口触发且载荷字段足够时为 2 次），外加对账时可能的 1 次 MR 详情复查。日调用量 `≈ 3~4 · N_day`。Phase 0 用 `merge_gate_logs(passed)` 去重后的日合入量核算其相对 `rate_limit_per_hour` 的占比，**目标 ≤ 10%**。
- **基线回填**：回填窗口为 `2025-09-01 ~ 2026-08-31`（负样本截止日前 12 个月），每个 MR 需要 2 次调用（commits + changes；MR 详情可用列表接口的返回替代）。MR 清单优先取自 `merge_gate_logs(passed)` 去重（覆盖门禁启用以后的时段），更早的部分用 `ListMergedMergeRequests` 补齐。在夜间窗口按 `backfill_daily_call_budget`（默认 `3000`）**限额慢速回填**，可中断续跑（记录游标）。由于每个作者样本充足，可以按作者**截取最近 `max_backfill_per_author = 60` 个 MR**，进一步控制回填量。
- **可选的 Git 镜像数据面（Phase 3）**：commits 已带 stats，镜像不再是配额的必需方案；只有在需要 commit 级 diff 风格特征（`/changes` 只能给出 MR 整体 diff）时才评估，代价是磁盘占用与凭证管理。

#### 4.3 权限兜底与退避

- 优先使用服务 Token；遇到 `codehub.IsAuthDeniedErr(err)` 时，经 `DelegatedOAuthResolver.ResolveDelegatedTokensForRepo` + `DeriveUserClient` 顺延尝试；全部失败则 `fetch_status = auth_denied`、`verdict = unknown`，不重试。
- 共享 `codehubLimiter`（低优先级）；每个 MR 绑定 `codehub.WithExecBudget(ctx, 10s)`；429 按 `5s → 20s → 60s` 最多重试 3 次，仍失败记 `rate_limited`。
- 离线联调：在 `gitlab-proxy/proxy.go` 中补齐 MR 详情与 commits 的同构路由。

---

### D5：数据模型（遵循 ADR-01）

新增两张表，均以 `pipeline_` 为前缀，显式实现 `TableName()` 并登记到 [database/db.go](../../database/db.go) 的 `OwnModels()`；`merge_gate_logs` 与 `mr_events` 零改动。

#### 5.1 `pipeline_mr_ai_screenings`（每个 MR 一行，同时容纳历史回填样本）

| 字段 | 类型 | 约束 | 说明 |
| :--- | :--- | :--- | :--- |
| `id` | `uint` | PK | |
| `project_id` / `mr_iid` | `int` | `uniqueIndex:idx_mr_ai_proj_iid` | |
| `managed_repo_id` | `*uint` | index | 关联被管仓，用于按部门 / 被管组聚合 |
| `repo_name` / `mr_title` / `mr_url` | `string` | | 快照 |
| `mr_author` | `string` | index | **真实 MR 作者** |
| `mr_author_user_id` | `*uint` | index | 映射后的 `users.id` |
| `merged_by` | `string` | | 最近一次通过门禁的合入人 |
| `source_branch` / `target_branch` | `string` | | |
| `ingest_source` | `string` | `size:16` | `merge_gate` / `webhook` / `sweep` / `backfill` / `manual` |
| `mr_state` | `string` | `size:16;index` | `gate_passed` / `merged` / `not_merged` |
| `merged_at` | `*time.Time` | index | 统计时间轴以此为准 |
| `merge_commit_sha` / `screened_head_sha` | `string` | `size:64` | |
| `in_ai_era` | `bool` | index | `merged_at >= ai_era_start`；`false` 的样本作为负样本 / 基线 |
| `language_family` | `string` | `size:16` | 有效新增行数最多的语言族 |
| `commit_count` / `effective_commit_count` | `int` | | |
| `effective_additions` | `int` | | |
| `size_bucket` | `string` | `size:4` | `S` / `M` / `L` / `XL` |
| `granularity` | `string` | `size:8` | `commit` / `mr` |
| `truncated` | `bool` | | |
| `features` | `datatypes.JSON` | | L2/L3 原始特征值（**无源码**） |
| `feature_version` | `string` | `size:16` | 特征提取器版本 |
| `marked_line_share` | `float64` | | L1 归因行数占比 |
| `drift_score` / `model_score` | `float64` | | L4 漂移分 / v2 模型概率 |
| `verdict` / `development_mode` / `verdict_source` / `confidence` | `string` | index（前两者） | 见 D2 |
| `detected_tools` | `datatypes.JSON` | | 例如 `["claude","cursor"]` |
| `evidence` | `datatypes.JSON` | | 证据链 |
| `rule_version` | `string` | `size:16` | 判定规则 / 模型版本 |
| `fetch_status` / `fetch_error` | `string` | index / `size:500` | `ok` / `auth_denied` / `rate_limited` / `timeout` / `upstream_error` / `no_effective_code` |
| `self_report` / `self_report_at` | `string` / `*time.Time` | | 可选的作者自报（Phase 3） |
| `override_verdict` / `override_dev_mode` / `override_reason` / `override_by` / `override_at` | | | 人工复核覆写 |
| `screened_at` / `created_at` / `updated_at` | `time.Time` | | |

#### 5.2 `pipeline_mr_ai_baselines`（作者 / 仓库风格基线）

| 字段 | 说明 |
| :--- | :--- |
| `scope_type` / `scope_key` / `language_family` | `author` + 账号，或 `repo` + `managed_repo_id`；联合唯一 |
| `sample_count` | 参与计算的 MR 数 |
| `stats` | JSON：每个特征的 `median`、`mad`、`p95`、`p99` |
| `window_start` / `window_end` | 样本时间窗 |
| `feature_version` / `computed_at` | |

**保留策略**：AI 时代内的初筛记录默认保留 `retention_days: 365`（趋势需要同比）；`in_ai_era = false` 的基线样本**不按时间清理**，只在 `feature_version` 升级时重建。清理任务复用 `newAdvisoryCycleLocker`，分配独立锁 ID（避开 `74202612` / `74202613`）。

---

### D6：包归属、配置与 API（遵循 ADR-02 / ADR-05）

#### 6.1 模块落点

| 层级 | 文件（拟新增 / 调整） | 职责 |
| :--- | :--- | :--- |
| Model | `models/mr_ai_screening.go`、`models/mr_ai_baseline.go` | 实体、`TableName()`、枚举常量 |
| Config | `models/config.go`、`config.yaml.example` | `MergeGate.AIScreening` 配置 |
| Client | `services/clients/codehub/mr.go` | D4 中的只读方法与 DTO |
| Repository | `repositories/mr_ai_screening_repo.go` | upsert、列表、聚合、覆写、清理、按特征版本批量读取 |
| Service（纯函数） | `services/repo/mraiscreen/markers.go` | L1 指纹与判定表 |
| | `services/repo/mraiscreen/features.go` | 噪音过滤、diff 词法解析、L2/L3 特征提取 |
| | `services/repo/mraiscreen/baseline.go` | median/MAD、收缩估计、漂移分 |
| | `services/repo/mraiscreen/model.go` | v2 logistic 推理（系数从配置或 DB 加载）、阈值、置信度 |
| | `services/repo/mraiscreen/estimate.go` | Rogan-Gladen 校正、Bootstrap 区间、Wilson 区间 |
| Service（编排） | `services/repo/mr_ai_screener.go` | 队列、去重、采集、对账、补偿扫描、回填、基线任务 |
| Hook | `services/repo/merge_gate.go`、`services/pipeline/mr_service.go` | 通过可选 `AIScreeningEnqueuer` 接口非阻塞投递（`pipeline` 域只依赖接口，不反向依赖 `repo` 域实现） |
| Container | `services/container.go`、`main.go` | 装配、注入 `DelegatedOAuthResolver`（避免 typed-nil）、生命周期 |
| Handler | `handlers/repo/mr_ai_screening.go` | 明细、汇总、覆写、重筛、回测报告 |
| Tool | `cmd/mr-ai-train`（可选，离线） | 从库中导出特征、训练 v2 系数、输出回测报告 |

> `mraiscreen` 子包零 DB / HTTP 依赖，全部用表驱动单测覆盖；v2 模型的**训练**放在离线工具中，线上服务只做推理（加载系数）。

#### 6.2 配置示例（默认关闭）

```yaml
merge_gate:
  ai_screening:
    enabled: false
    screen_on_rejected: false
    ingest:
      merge_gate: true
      webhook_merge: true
      daily_sweep: true
    worker_count: 2
    queue_size: 512
    cooldown_minutes: 10
    exec_budget_seconds: 10
    max_commits: 50
    max_changes_bytes: 524288
    reconcile_delays: ["10m", "24h"]    # 门禁只在点击合并时调用，大多数在 Worker 处理时已 merged
    ai_era_start: "2026-10-01"          # 团队开始使用 AI 的时间（已确认）
    guard_band_days: 30                 # 负样本截止于 2026-09-01，隔离提前尝鲜者
    baseline:
      window_months: 6                   # 优先窗口：负样本截止日前 6 个月
      fallback_window_months: 12         # 样本不足时扩展窗口
      min_author_samples: 20
      max_backfill_per_author: 60
      shrinkage_k: 10
      backfill_daily_call_budget: 3000
      backfill_window: "01:00-06:00"
      recompute_cron: "0 3 * * 0"
    scoring:
      rule_version: "v1"
      feature_version: "f1"
      mode: "drift"                     # drift (v1) | model (v2)
      target_fpr: 0.05
      model_coefficients_path: ""       # v2 离线训练产物
    retention_days: 365
    ignore_globs: ["*.pb.go", "*_gen.go", "*_generated.*", "zz_generated.*", "go.sum", "*lock*", "vendor/**", "dist/**", "**/mocks/**", "**/mock_*"]
    bot_accounts: ["dependabot", "renovate"]
    marker_patterns:
      trailers:
        - "(?im)^co-authored-by:.*(claude|copilot|cursor|windsurf|codeium|gemini|codex|aider|antigravity|\\[bot\\])"
        - "(?im)^(generated-by|ai-tool|ai-mode|ai-assisted)\\s*:"
      footers:
        - "(?i)generated with \\[?claude code"
        - "(?i)noreply@anthropic\\.com"
      agent_branches:
        - "^(claude|codex|copilot|cursor|devin|ai|agent)[/-]"
      agent_emails: []
    lexicon:
      restating_comments: ["helper function to", "check if", "step \\d+:", "initialize the"]
      ai_words: ["comprehensive", "robust", "ensure", "seamless", "leverage", "enhanced", "streamline"]
```

#### 6.3 HTTP API（不侵入 `/api/merge-gate/*`）

| Method | Path | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/managed-repos/mr-ai-screenings` | 见 Open Question 6 | 明细（筛选：被管组、部门、仓库、作者、verdict、mode、fetch_status、size_bucket、时间） |
| `GET` | `/api/managed-repos/mr-ai-screenings/summary` | `authed` | 按周期 / 部门 / 仓库汇总 `marked_rate`、`detected_rate`、`est_rate`（含区间）、`ai_line_share`、`unknown_rate`，支持按体量分桶 |
| `PATCH` | `/api/managed-repos/mr-ai-screenings/:id/override` | 仓库 Owner / 审核人 / `pipeline_admin` | 人工覆写，接入字段级审计 |
| `POST` | `/api/managed-repos/mr-ai-screenings/rescreen` | `admin` | 重筛；`mode=refetch` 重新拉取，`mode=rescore` 只用已存特征重算 |
| `GET` | `/api/managed-repos/mr-ai-screenings/backtest` | `admin` | 用候选 `rule_version` 在近 90 天特征上重放，返回新旧混淆矩阵与指标变化 |

---

### D7：校准、验证与发布

1. **真值来源（按可得性排序，全部来自代码库）**
   - **负样本**：AI 时代前的历史 MR（大批量、近乎干净）→ 用于估计 FPR `α` 并标定阈值。
   - **正样本**：L1 `marked_ai` MR → 用于估计召回率 `β`（偏向 `ai_led`，见 D3 §3.7）。
   - **补充（可选，Phase 3）**：对合入 MR 分层抽样 5%~10%，邀请作者一键自报（AI 主导 / AI 辅助 / 手工 / 不愿透露），匿名聚合、不用于考核；对 `no_signal` 档**过采样**，用于修正 `β`。
   - **不使用「复核人看着 evidence 判断」作为真值**（存在循环论证）；人工复核只用于排查误报原因。
2. **样本量门槛**：估计 `β` 至少需要 `100` 个正样本（95% 置信度下误差约 ±10%），否则看板只展示 `marked_rate` 与 `detected_rate`，不展示 `est_rate`。
3. **逐特征评估**：对每个特征 / 规则输出命中率、precision、lift，以及在负样本上的 FPR 贡献；lift `< 1.5` 的特征降权或下线。
4. **发布流程**：调整规则 / 特征后，先调用 `backtest` 在历史特征上重放，评审混淆矩阵与 `est_rate` 变化；通过后递增 `rule_version`，看板趋势在版本切换点画断点标注。
5. **漂移监控**：每月计算 AI 时代前最后一个季度（`2026-06 ~ 2026-08`）留出集上的 FPR，以及各特征的分布漂移（PSI），超过阈值时告警。

---

### D8：可观测性与数据使用红线

- **运行指标**：入队数（按来源）、冷却跳过、`dropped_total`、`fetch_status` 分布、对账结果分布、回填进度与配额消耗、单 MR 耗时 P50/P95。
- **算法指标**：`verdict` / `verdict_source` 分布、`conflict` 数、无历史作者占比、FPR 留出值、`β` 估计及其区间。
- **红线**：看板与导出必须展示免责说明：“结果基于代码库中的显式标记与统计特征自动生成，单条存在误判 / 漏判；`marked_rate` 为下界，`est_rate` 为统计校正估计。**仅用于趋势观察与评审风险分级，不可作为个人绩效或惩罚依据。**” 默认不提供个人排名；个人维度明细的可见范围见 Open Question 6。

---

### D9：分阶段路线

| 阶段 | 交付 | 周期 | 退出条件 |
| :--- | :--- | :---: | :--- |
| **Phase 0：摸底** | 归档 MR / commits / changes / 已合入 MR 列表的接口样本 JSON（调用时机、stats 与 `ai_era_start` 已确认）；用 `merge_gate_logs(passed)` 去重估算日合入量与配额占比；确定试点仓；与主管对齐度量口径与非惩罚原则 | 0.5 周 | 接口样本归档；配额占比 ≤ 10%；ADR 转为 `Accepted` |
| **Phase 1：采集 + L1 + 特征落库** | 建表；`mr.go`；多入口队列、对账、补偿扫描；L1 判定表；L2/L3 特征提取落库（**暂不出启发式结论**，未标记的 MR 一律 `no_signal`）；看板展示 `marked_rate` | 2 周 | 同步链路零回归；`unknown_rate < 15%`；特征提取单测覆盖率达标 |
| **Phase 2：历史基线 + 漂移判定** | 回填 `2025-09 ~ 2026-08` 的历史 MR 并计算基线；L4 漂移分 v1；以负样本 P95 为阈值输出 `suspected_ai`；`backtest` 接口；AI 时代数据（2026-10 起）一并回溯判定，形成首份趋势；看板展示 `detected_rate` 与体量分桶 | 2~3 周 | 负样本留出集（`2026-06 ~ 2026-08`）FPR ≤ 5%；时间混杂检查通过 |
| **Phase 3：模型与校正** | 正样本 ≥ 200 时上线 v2 logistic 模型与 `est_rate`；可选：作者自报、Git 镜像数据面、`DevModeDeclarationInterceptor`（observe → enforce） | 按需 | `β` 样本量达标；`est_rate` 区间宽度 ≤ ±10% |

---

## 5. 备选方案与权衡

| 方案 | 优点 | 缺点 | 结论 |
| :--- | :--- | :--- | :--- |
| A. Merge Gate 同步判定 | 即时 | 同步调远端会阻断合入；启发式误杀代价高 | 放弃 |
| B. 只用 Webhook | 语义准确（已合入） | 部分仓漏配；单入口有丢失风险 | **作为入口之一纳入 D1** |
| C. LLM 对 diff 鉴伪 | 看似智能 | 误报率高、源码外发、成本高、不可解释 | 放弃 |
| D. AI 网关 / IDE 插件遥测 | 理论上最准 | **无法强制使用**，覆盖率不可控，有选择偏差 | 放弃（若未来能强制，可作为 L0 信号接入） |
| E. 全局阈值加权打分（r1 方案） | 实现简单 | 与体量强相关、重复计分、阈值无依据、无法度量误差 | 被本方案取代 |
| **F. 代码库多层信号 + 历史基线 + NP 标定（本方案）** | 零阻塞；只依赖代码库；误报率可度量；群体估计可校正；可解释、可回测 | 需要历史回填；行内补全不可检测；正样本有偏 | **推荐采纳** |

---

## 6. 风险与缓解

| 风险 | 影响 | 缓解 |
| :--- | :--- | :--- |
| 检出率只是体量的影子 | 结论失真 | 体量不直接加分；按体量分桶展示；特征按个人基线归一 |
| 时间混杂（模型学到的是「时间」） | FPR 被低估 | 监控 `2026-06 ~ 2026-08` 留出集的 FPR 与 PSI；剔除随时间单调漂移的特征 |
| 正样本偏向 `ai_led` | `est_rate` 偏低 | 分 mode 估计 `β`；Phase 3 用自报修正；看板明示 |
| 新人无历史基线 | 误报上升 | 仓库基线收缩估计；置信度上限 `low`；单独统计 |
| AI 时代较短（2026-10 起），正样本少 | v2 模型与 `est_rate` 推迟上线 | v1 漂移判定不依赖正样本；推行自愿标记约定以加快积累；`β` 样本量不足时看板不展示 `est_rate` |
| 隔离带前已有个别人提前使用 AI | 负样本被污染，FPR 被高估 | 30 天隔离带；对负样本中漂移分极高的作者做抽查，必要时把该作者的基线窗口前移 |
| 历史回填占用配额 | 影响交互请求 | 夜间窗口 + 日配额上限 + 低优先级 + 可续跑 |
| Gate 通过但未合入 / squash 改 SHA | 分母污染 | 处理时即查状态 + T+10m / T+24h 复查；以 `merged_at` 为时间轴 |
| 队列溢出 / 重启丢失 | 记录缺失 | Webhook 双入口 + 每日补偿扫描 |
| 指标异化（刻意规避标记） | `marked_rate` 失真 | 非惩罚承诺；L2~L4 不依赖自愿标记；`conflict` 进入抽检 |
| 源码泄露 | 合规风险 | 只存数值特征与短摘要；diff 只在内存中处理，用完即弃 |

---

## 7. 待确认事项 (Open Questions)

已确认（r3，详见 §1.3）：~~Merge Gate 调用语义~~（仅点击合并时）· ~~commits 是否带 stats~~（带）· ~~`ai_era_start`~~（2026-10）· ~~历史样本量~~（每个作者远大于 8 个）。

仍待确认：

1. **Merge Gate 历史覆盖范围**：试点仓从何时开启 `evaluation_merge_gate`（决定 `merge_gate_logs` 能覆盖多少回填清单，其余部分需要列表接口补齐）。
2. **CodeHub 接口细节**：commits 是否返回 `committer_email`；changes、已合入 MR 列表的确切路径、分页方式与鉴权方式（Phase 0 归档样本 JSON）。
3. **提前尝鲜者**：2026-10 之前是否有已知的个人或小组已经在使用 AI 工具（若有，可针对性调整其基线窗口）。
4. **分支与模板约定**：团队使用的 AI 工具是否会自动创建特定前缀的分支或写入默认页脚（用于补全 `marker_patterns`）。
5. **`mr_author` 映射**：CodeHub `author.username` 与 `users.username` / `managed_committers.account` 的对应规则。
6. **明细可见范围**：明细列表（含 `mr_author`）对全员开放，还是仅对 `pipeline_admin` / 部门负责人开放、普通用户只看聚合趋势与本人 MR？
7. **是否推行轻量约定**：MR 模板勾选项、`AI-Mode` Trailer、Agent 分支命名规范（自愿、非强制，可提升 `marked_rate` 与正样本量）。
8. **作者自报**：是否允许在 Phase 3 以匿名、自愿的方式做抽样自报。

---

## 8. 约束与后续影响

- **规范遵循**：ADR-01（`pipeline_` 前缀表、存量表零改动）；ADR-02 / ADR-05（三层 DI，逻辑收敛于 `repo` 域与 `services/clients/codehub`，`pipeline` 域只通过接口投递，无循环依赖）。
- **测试红线**：
  - `TestContractBaseline_MergeGate` 原样通过；`Check` 的同步路径不新增 I/O（加基准测试守卫）。
  - `mraiscreen` 子包：L1 判定表每一行、噪音过滤、各语言 diff 词法解析、median/MAD 与收缩估计、漂移方向、阈值选取、Rogan-Gladen 与区间计算，全部用表驱动测试覆盖。
  - Repository 的 upsert、聚合、清理在隔离 PostgreSQL（`TEST_DB_DSN`）下测试。
  - 覆写接口接入 `code-common/backend/audit` 字段级审计。
- **SDD 衔接**：ADR 转为 `Accepted` 后，按流程补齐 `docs/02-design/`（特征字典与算法细节）、`docs/03-api/`、`docs/04-tasks/`，再进入编码阶段。
