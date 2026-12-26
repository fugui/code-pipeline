# ADR-06：基于代码库证据的 MR AI 开发方式异步初筛架构与算法

- **状态**：提议 (Proposed)，修订版 r4；关键事实已确认（见 §1.3），并完成现网 120 个 MR 实操校准与方法论复核（见 §1.4）；待 Phase 0 只读探测、同仓前后对照实验与管理口径对齐
- **日期**：2026-12-25（r1 初稿）· 2026-12-25（r2 修订：重构度量定义、判定算法与校准体系）· 2026-12-25（r3：落实已确认事实）· 2026-12-26（r4：现网实操校准、方法论修正与战略重心微调）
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
>
> **r4 修订要点（现网实操校准与方法论复核）**：基于现网库（`merge_gate_logs` 34 天 4,535 MR、`mr_events` 13 天 924 merge）与对 6 个仓 120 个最近合入 MR（详情 + commits + diff）的人工研判，结合统计方法论与代码库约束复核：
> 1. **纠错**：`ListMergeRequestCommits` 实测**不返回** `stats`（r3 的"已确认"有误），取消 commit 级增删行直接归因并**停用 `commit_size_pct`**（不退化为 MR 体量）；
> 2. **标记与口径治理**：收录 `【AI协助】`（MEPaaS 前后端）与 `[AI-Using]`（MBenchRPC）现网标记，部门 / 仓作为一级维度；引入 `change_category` 将发车 / 集成 MR（33%）与配置型 MR 移出代码初筛分母；模板剥离先于一切文本规则，禁止将合规确认勾选框当作声明；
> 3. **信号重审与实验门禁**：实测英文先验 L3（`comment_ratio` 中位数 0、`ai_lexicon` lift 0.38 反向）与模板化 commit message 信号大幅衰减；同时指出 120 MR 跑批存在跨仓 / MR 类型混杂及未标记对照组污染，且无 `stats` 下 `velocity_lpm` 存在首次 commit 起点未知的分母失真，要求在 Phase 0 用**同仓 AI 时代前历史 MR**做干净对照实验，并在 Phase 1 → Phase 2 之间设立硬 Go/No-Go 门禁；
> 4. **入口、权限与存量表边界**：一期聚焦 325 门禁仓（Merge Gate 为实时主入口 + 每日补偿扫描兜底，Phase 0 **不**批量改写 325 仓 Webhook）；严守 `mr_events` 零改表（内存解析 `payload.project.id` 透传），并警惕 Webhook `payload.user` 为合入人而非真实作者；因 `pipeline_user_oauth_tokens` 现网为空，Phase 0 将 325 仓服务 Token 403 普测与集中只读授权列为 P0；
> 5. **战略重心微调**：Phase 1 升格为「轻量显式声明（模板改造 + 标题标记）+ 分仓看板」主线交付，Phase 2 启发式漂移判定视同仓对照实验结果决定是否启动。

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

### 1.3 已确认事实（r3 / r4）

| 事项 | 结论 | 对设计的影响 |
| :--- | :--- | :--- |
| AI 工具引入时间 | 团队约 **2026-10** 开始使用 AI | `ai_era_start = 2026-10-01`。负样本取 `merged_at < 2026-09-01`（30 天隔离带，剔除个别提前尝鲜的样本）。截至 2026-12，AI 时代只有约 3 个月；若 Phase 0 同仓前后对照实验达标，**v1 漂移判定将作为较长期的主力**，v2 模型需等正样本积累够。AI 时代前后时间相邻，**时间混杂风险较小** |
| 历史样本量 | 每个活跃作者在 AI 时代前的已合入 MR **远大于 8 个** | `min_author_samples` 提高到 `20`，MAD 估计更稳；绝大多数作者可以只用个人基线，仓库基线只用于新人 |
| commits 接口 stats | **r4 纠错：实测（2026-12-26，6 仓 120 MR）`ListMergeRequestCommits` 不返回 `stats` 字段**，r3 的"已确认返回"有误 | 删除"commit 增删行数直接取 commits 接口"的设计；单 commit 占 ~50% 且有效 L1 多在 MR 标题，**MR 级归因（`granularity = mr`）成为常态**；Phase 3 视需要评估 Git 镜像补齐 commit 级 diff / stats |
| Merge Gate 调用时机 | **只在点击合并时调用** | 每次门禁调用 = 一次合入尝试；通过后基本会合入，对账简化为 T+10m 一次主检查加 T+24h 兜底；`merge_gate_logs(passed)` 可直接作为补偿扫描与回填的 MR 清单 |
| Merge Gate 现网覆盖（r4） | 门禁 **2026-11-22~23 对 325 仓统一灰度上线**，34 天 4,535 MR；12 月日均合入约 116 MR | AI 时代 `2026-10-01 ~ 11-21` 约 7.5 周无本地 MR 清单，必须用 `ListMergedMergeRequests` 回填；日增量 3~4 次调用/MR ≈ 350~470 次/日，远低于 `rate_limit_per_hour=4800`，配额假设成立 |
| Webhook 与权限现网状态（r4） | `webhook_registered` 仅 55/2,715 仓（2%）；merge 事件仅 63 仓、13 天，与 325 门禁仓交集仅 3.5%（两批仓集合基本不相交，而非门禁漏采）；服务 Token 实测 6/7 仓可读（SnG_offline 403），且 `pipeline_user_oauth_tokens` 现网为空 | 一期聚焦 325 门禁仓，**Merge Gate 已经是实时主入口**、每日补偿扫描兜底；Phase 0 **不**批量改写 325 仓 Webhook，而是将 325 仓服务 Token 403 普测与集中只读授权列为 P0（OAuth 委托兜底短期不可用） |

### 1.4 现网实操校准与方法论复核（r4，2026-12-26）

对可访问的 6 个仓（mepaas_frontend / mepaas_backend / swp / MBenchRPC / ilcpd / INF）各取最近 20 个合入 MR（共 120 个，含详情、commits、diff），人工研判 + 原型特征跑批，并经统计方法论与代码库约束复核，结论如下：

| # | 实操发现 | 证据 | 修正动作（含方法论复核） |
| :--- | :--- | :--- | :--- |
| F1 | 标记率按仓剧烈分层：mepaas 前后端各 15/20（75%）、MBenchRPC 2/20（`[AI-Using]`）、swp / ilcpd / INF 均为 0；webhook 口径可见的嵌入式仓（SnG_offline 等）标记率仅 0.4% | 120 MR 样本 + `mr_events` 924 merge 扫描 | 全局 `marked_rate` 无意义，看板必须以**部门 / 仓**为一级维度（§3）；`marker_patterns` 收录 `【AI协助】`、`[AI-Using]` 等现网变体（§3.1） |
| F2 | 抽读带标记 MR 的 diff（如 mepaas_frontend!1399），代码形态与标记相符，标记 precision 可信 | 人工研判 | `marked_ai` precision 可信，可作为正样本源与对照基准 |
| F3 | **L3 英文社区先验在本团队失效**：marked 与 unmarked 的 `comment_ratio` 中位数均为 0；`ai_lexicon` lift **0.38（反向）**；注释几乎全中文 | 原型特征跑批 lift 自检 | **复核修正**：120 MR 对照组混合了不同仓/语言且含未标记 AI MR。改为按**语言族**在**同仓 AI 时代前历史 MR（`< 2026-09-01`）**留出集上验证方向与 lift 门禁，**不**按单仓小样本动态学习（避免 0% 标记仓冷启动死锁与过拟合）（§3.3、D7） |
| F4 | **velocity 原型跑批 13×**：marked 中位 4,374 行/h vs unmarked 337；但单 commit MR 极端值达 12 万行/h | 会话切分实测 | **复核修正**：存在双重隐患：① marked 样本 94%（30/32）来自 `mepaas` `【feat】`，可能混杂跨仓与 MR 类型差异；② 无 `stats` 时首次 commit 前工作时长未知，短间隔补修 commit 会严重压缩分母。单 commit **严禁**计 velocity；且须在 Phase 0 用同仓 AI 前后数据按 `mr_type` / 体量分层复核，未通过前不作主力强特征（§3.2、D7） |
| F5 | commit message 被**仓级模板同质化**：swp 全部为 `Description:/TicketNo:` 模板 + 中文短句，`msg_structure` / `msg_lang_shift` 仓内方差趋近 0；全团队无 AI trailer / footer / agent 邮箱 | 120 MR commits 扫描 | L2 message 特征按作者历史方差（MAD > 0）门控降权（§3.2）；无 `stats` 时直接**停用 `commit_size_pct`**（不退化为 MR 体量，杜绝体量影子复发）；L1 不依赖 trailer 的假设进一步强化 |
| F6 | marked AI MR 集中于 `【feat】`；`【fix】` / `【release】` / `【schema】` / 回退 / cherry-pick 几乎无标记 | 120 MR 样本 | 落库 `mr_type` 作为分层协变量（不直接参与打分）；发车 / release / 回退归入 `change_category = integration` 出代码分母（`【schema】` 按实际业务属性界定，避免误排普通 DDL）（§3.6、D5） |
| F7 | 同一 AR 需求在前后端仓各建一个 MR（标题仅差"前端/后端"） | mepaas 样本多对 | **复核修正**：同一需求的前后端常由不同作者完成（一端 AI、一端手工），**保持各 MR 归因独立**，禁止跨 MR 传导归因；仅解析 `requirement_id` 供看板提供可选的「按需求聚合视图」（D1、D5） |
| F8 | 「ai 分析」是业务功能名（swp 产品），朴素 AI 词匹配会误报；模板勾选框文本含「AI辅助」字样，117/924 误命中，62 次勾选与标记零相关 | `mr_events` 扫描实操 | AI 词表匹配加业务上下文白名单；模板剥离先于**一切**文本类判定（含 L1 `mr_template`），且按仓变体剥离；**禁止**将合规确认勾选框作为 L1 声明信号（§3.1、§3.6） |
| F9 | 发车 / Ultra 集成 MR 占合入 MR **33%**（924 中 301），仅 88 个不同标题反复新建，作者为少数发车人，diff 体量巨大 | `mr_events` 实测 | 标记 `change_category = integration` 出代码分母；收紧标题正则（避免裸 `"发车"` 误伤业务标题）并用 924 样本回测误杀率（§3.6、§6.2） |
| F10 | INF 仓以 YAML/JSON 配置 MR 为主（单 MR 4,657 行配置）；ilcpd/swp 约 50% 为单 commit MR | 120 MR 样本 | 配置型 MR 标记 `change_category = config_only` **移出代码初筛分母**（看板单独通道展示，不破坏代码 `β` 与 `detected_rate`）；单 commit 高占比意味着 **MR 级归因是常态而非例外**，v1 阈值须在 MR 粒度单独标定 |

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
| **统计口径 (population)** | 对账确认 `mr_state = merged`、作者非 Bot、`change_category = 'code'`、`effective_additions > 0` 的 MR | 未合入、纯噪音（文档/锁文件/生成代码）、发车/集成 MR（`integration`）与配置型 MR（`config_only`）均**不进入代码初筛分母**；后两者在看板独立通道统计占比 |
| **可判定集 (decidable)** | 口径内 `fetch_status = ok` 的 MR | `unknown`（采集失败）**不进分母**，单独展示 |
| `marked_rate`（**下界**） | `marked_ai` 数 / 可判定数 | 仅依赖强标记信号，精确率高，召回率低 |
| `detected_rate` | (`marked_ai` + `suspected_ai`) / 可判定数 | 包含启发式检出 |
| `est_rate`（**校正估计**） | Rogan-Gladen 校正：`(detected_rate − α) / (β − α)`，`α` = 历史负样本上的 FPR，`β` = 检出召回率；Bootstrap 给出 95% 区间 | 仅在 `β` 估计样本量达标时展示（见 D7） |
| `ai_line_share` | AI 归因的有效新增行 / 全部有效新增行 | 按代码量加权，避免被大量小 MR 稀释 |
| `unknown_rate` | 采集失败 MR / 口径内 MR | 超过 `15%` 时当期数据在看板标灰 |
| **分层展示** | 上述指标均支持按 MR 体量分桶（S/M/L/XL）与 `mr_type`（`feat`/`fix`/`chore`/`other`）展示 | 自检「检出率是否只是体量或 MR 类型的影子」 |

> **r4 补充（§1.4 F1/F7）**：实测 `marked_rate` 按仓从 0%（swp/ilcpd/INF）到 75%（mepaas）分层，**部门 / 仓库是一级维度，全局汇总数仅作参考**；新增「**模板声明遵循率 / 各仓标记率随时间变化**」看板视图，同时支持可选的**按 `requirement_id` 需求维度汇总视图**（MR 级归因彼此独立，不跨 MR 共享结论）。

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
   - **Webhook merge 事件**：在 `MRService.HandleWebhook` 入库 `action=merge` 事件后同样非阻塞投递。**r4 作者归因提醒**：现有 `services/pipeline/mr_service.go` 落库的 `mr_events.author` 取的是 `payload.user`，在 `action=merge` 事件中通常是点击合并的 Committer 而非真实 MR 作者；除非 Phase 0 样本确认 Webhook 载荷已完整包含真实 MR `author`、`description` 与 `labels`，否则 Webhook 入口仍需调用 `GetMergeRequest`（日均仅 ~116 MR，配额充裕）。
   - **每日补偿扫描**：每天在咨询锁保护下扫描当天 `merge_gate_logs(passed)` ∪ `mr_events(merge)` 中还没有初筛记录的 `(project_id, mr_iid)` 并补投，覆盖队列丢弃和进程重启的情况。
   - **r4 入口策略（§1.3）**：实测 `webhook_registered` 仅 55/2,715 仓（2%），与 325 门禁仓交集 3.5%——两批仓集合基本不相交，而非门禁漏采。**对于 325 个门禁仓，Merge Gate 已经是实时主入口**，每日补偿扫描兜底队列丢弃与进程重启；Webhook 作为补充入口。**Phase 0 不对 325 仓批量补注册 Webhook**（避免 `mr_events` 全量写放大 ~6 倍及冲击现网实时 MR 页）。
2. **去重与幂等**：内存冷却（默认 `10m`）+ 数据库 `UNIQUE(project_id, mr_iid)` upsert。Worker 获取 MR 详情后，若 `screened_head_sha` 未变且 `feature_version` 未升级，则跳过远端拉取；若只是 `rule_version` 升级，则**只用已存特征离线重算**，不再调用远端。
   - **r4 存量表零改动与载荷解析**：严格遵守 ADR-01 / D5，`mr_events` **不加列**；实时 Webhook 路径在 `services/pipeline/mr_service.go` 的内存结构体 `WebhookPayload.Project` 中补解析 `id` 并直接透传给 `AIScreeningEnqueuer`；每日补偿扫描读取 `mr_events`（日均百余条）时通过 PostgreSQL JSON 表达式或 Go 解析 `payload` 提取 `project_id`。若 merge webhook 载荷已含 `state=merged / merged_at / merge_commit_sha`，该入口可省去 T+10m 对账复查（仍按上条核实是否需 `GetMergeRequest` 补齐作者/描述/标签）。
   - **r4 联动需求元数据（§1.4 F7）**：从标题解析可选 `requirement_id`（AR/SDTS 需求号）供看板提供「按需求聚合视图」；**禁止跨 MR 共享归因证据或强行同步结论**（前后端常由不同作者独立完成）。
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
| **`granularity`** | `commit` / `mr` | 归因粒度；commits 无 `stats`（r4）且单 commit 占比高，默认/常态为 `mr` 级 |
| **`change_category`** | `code` / `config_only` / `integration` | 变更通道分类（r4）；仅 `code` 进入代码初筛分母。`integration`（发车/集成）直接跳过特征提取与判定；`config_only`（纯配置）不进代码风格特征，若显式带 L1 标记则在配置通道单独计数 |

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

**r4 现网校准**：`marker_patterns` 必须收录实测存在的团队约定，否则 L1 在现网命中率近乎为 0：

| 约定 | 出处 | 规则与判定归属 |
| :--- | :--- | :--- |
| `【AI协助】` 标题标记 | MEPaaS 前后端（现网 75% MR 带此标记） | `title 含 【AI协助】` → **MR 级显式声明 `ai_assisted`**（`verdict_source = explicit_mr`，`granularity = mr`） |
| `[AI-Using]` / `[AI-using]` 标题标记 | MBenchRPC | `title ~* \[ai[-_ ]?using\]` → **MR 级显式声明 `ai_assisted`**（`verdict_source = explicit_mr`，`granularity = mr`） |
| 团队模板勾选框 | 多仓 MR 模板「AI辅助生成的代码MR标题中是否添加了【AI协助】」 | **禁止**作为声明信号：实测语义是合规确认（通过/不涉及）而非 AI 声明，62 个勾选样本与标记零相关（§1.4 F8、§3.6） |
| commit trailer / footer / agent 邮箱 | 现网 120 MR **零命中** | 保留规则但预期贡献≈0；L1 有效性依赖标题标记 + 模板显式声明改造 |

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
>
> **r4 现网校准与方法论修正**（见 §1.3 / §1.4 F4、F5）：
> 1. `velocity_lpm` 仅在 **commit 数 ≥ 2 且会话时长 ≥ 10 分钟**的会话上计算；单 commit MR 直接 `granularity = mr` 且**严禁**计 velocity（实测单 commit 占 ~50%，瞬时值可达 12 万行/h）。同时，**在 commits 无 `stats` 条件下，首次 commit 之前的编码耗时未知**，短间隔补修 commit 会严重压缩分母导致手工 MR 误报——须先通过 Phase 0 同仓 AI 前后对照实验验证，通过前**不**作为主力强特征启用。
> 2. `commit_size_pct` 在 commits 无 `stats` 期间**直接停用**（不退化为「MR 有效新增行 / 作者历史 P50」，避免把 MR 体量重新引入打分特征）。
> 3. `msg_structure` / `msg_lang_shift` / `msg_uniformity` 默认**降权**：仓级模板（如 swp 的 `Description:/TicketNo:`）与全中文短句使这些特征在仓内方差趋近 0；仅当作者历史方差充足（MAD > 0）时启用，否则贡献置零并记录 `evidence.disabled_reason`。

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

> **r4 现网校准与方法论修正（见 §1.4 F3、F8）**：本表特征的方向先验来自英文开源社区风格；实测 120 个现网 MR 后发现 **AI 输出已被团队风格同化**——`comment_ratio` 在 marked 与 unmarked 上的中位数均为 0，注释几乎全中文，`ai_lexicon` lift 仅 0.38（反向）。因此：
> 1. **方向与启停按「语言族」在干净对照上统一标定**：基于 Phase 0 **同仓 AI 时代前历史 MR（`< 2026-09-01`）vs `marked_ai`** 留出集（控制仓与 `mr_type`），确定各语言族的特征方向与可用特征清单；**不**按单仓小样本动态学习，避免 0% 标记仓冷启动死锁与过拟合；
> 2. **首批默认关闭清单**：现网实测 `comment_ratio`、`doc_coverage`、`ai_lexicon_rate`、`emoji_symbol`、`comment_lang_ratio` 首批默认关闭，待同仓对照实验复核后决定是否启用；`restating_comment`、`err_wrap_uniformity`、`hunk_contiguity` 待中文注释/代码样本验证；
> 3. **业务词上下文白名单**：`ai_lexicon_rate` 匹配必须带上下文白名单（如 SWP 产品模块名 `ai分析`），防止朴素匹配误报。

#### 3.4 L4 历史基线与漂移分（「以前的记录」）

**核心假设**：每个人的编码与提交风格相对稳定；AI 生成的内容会把风格拉向一个「通用 AI 风格」。因此**和作者自己的历史比较**，比和全局阈值比较更可靠。

1. **基线来源**
   - **AI 时代前的历史 MR**：合入时间早于 `ai_era_start − guard_band`（`2026-10-01` 前推 30 天，即 `2026-09-01` 之前）的 MR，视为**几乎确定的手工样本**；隔离带（`2026-09`）内的 MR 既不进入基线，也不作为负样本；AI 时代的统计口径从 `2026-10-01` 开始。
   - **近期 `declared_manual` / 人工复核为手工的 MR**：用于更新基线，缓解个人风格的长期漂移。
2. **基线结构**：按 `(author, language_family)` 计算每个 L2/L3 特征的 **median 与 MAD**。默认取负样本截止日前 6 个月（`2026-03-01 ~ 2026-08-31`）的 MR，**最少 `20` 个**；不足 20 个时把窗口扩展到 12 个月；仍不足时按 `(repo, language_family)` 的仓库基线做收缩估计：`b = (n·b_author + k·b_repo) / (n + k)`，`k = 10`。优先用较近的窗口，是为了让基线贴近作者当前的风格。
3. **漂移分**：每个特征计算稳健 z 分数 `z_i = (x_i − median_i) / (1.4826 · MAD_i)`，裁剪到 `[-4, 4]`；**只计入朝「AI 方向」的偏离**（r4：v1 特征方向与可用特征清单由 **Phase 0 同仓 AI 前后对照实验**按语言族统一确定，方向不明或未过 lift ≥ 1.5 门禁的特征仅记录不计入 drift；v2 由模型系数的符号确定）。`drift = mean(top-3 方向性 z)`。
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

其中 `marked_line_share = Σ effective_additions(L1 命中的 commit) / Σ effective_additions(全部有效 commit)`。

**r4 判定归属与无 `stats` 修正（§1.3 / §1.4 F1、F10）**：
1. **标题标记归属明确**：现网有效的 `【AI协助】` / `[AI-Using]` 等标题标记属于 **MR 级显式声明 `ai_assisted`**，命中上表**第 4 行**（`verdict = marked_ai`、`development_mode = ai_assisted`、`verdict_source = explicit_mr`、`confidence = high`、`granularity = mr`），**不得**因 `marked_line_share = 1.0` 误落入第 3 行 `ai_led`。
2. **commit 级 L1 无 `stats` 退化**：若未来出现 commit 级 L1（trailer / agent 邮箱）而 `ListMergeRequestCommits` 无 `stats`，`marked_line_share` 退化为按「L1 命中 commit 数 / 有效 commit 数」均匀分摊近似（`evidence` 标注 `approx=commit_uniform`）；单 commit 或无法分摊时取 0/1 二值、`granularity = mr`。Phase 3 若引入 Git 镜像数据面，再恢复精确 commit 级行数归因。
3. **MR 粒度为常态**：现网实测约 50% MR 为单 commit，v1 阈值（drift P95）必须在 `granularity = mr` 样本上单独标定，不能沿用 commit 粒度假设。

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
- **发车 / 集成 MR（r4，现网占合入 33%）**：标题命中收紧后的集成规则（如 `^【Ultra`、`发车合并|自动发车|【.*发车.*】`、`(?i)^【release】`、`^代码回退|(?i)^revert`、`(?i)cherry[- ]?pick`），或 `source_branch` 为集成分支清单（`1b_master`、`me_develop` 等）的 MR，标记 **`change_category = integration`** 并排除出代码初筛分母（直接跳过特征提取与判定）：其 diff 是多次发车的聚合、作者为发车人而非开发者，会同时污染 `ai_line_share`、体量分桶与个人基线。裸 `"发车"` 与 `"【schema】"` 须先经 924 样本回测确认误杀率后再决定是否纳入（§1.4 F6、F9）。
- **MR 模板剥离（r4 扩大范围）**：模板剥离先于**一切**文本类判定（包括 L1 `mr_template` 与 `ai_lexicon_rate`），且**按仓变体剥离**——现网模板至少存在「500 行以内」「200 行以内」两种变体；实测不做剥离时 924 个 merge 事件中有 117 个被模板文本「AI辅助」字样误命中（§1.4 F8）。
- **配置型 MR（r4）**：有效变更 ≥ `90%` 为 YAML / JSON / 环境清单（如 INF 仓 n9e 配置）的 MR，标记 **`change_category = config_only`** 并**移出代码初筛分母**（看板单独通道展示，不破坏代码 `detected_rate` 与 `β`）；此类 MR 不进代码风格特征，仅在带显式 L1 标记时于配置通道计数（§1.4 F10）。

#### 3.7 已知局限（必须在看板与评审中明示）

- **行内补全 / 小片段复制几乎不可检测**：会体现为 `no_signal`，是 `marked_rate` 只能作为下界、`est_rate` 依赖召回率估计的根本原因。
- **正样本偏向 Agent 主导风格**：用 `marked_ai` 训练的模型对 `ai_led` 敏感、对 `ai_assisted` 不敏感，召回率 `β` 估计会偏高，进而导致 `est_rate` 偏低。缓解：分 `development_mode` 估计召回率，并在 Phase 3 用自报样本修正。
- **时间混杂**：AI 时代前后语言版本、仓库成熟度、团队构成都会变化，模型可能学到的是「时间」而不是「AI」。缓解：特征按个人基线归一；监控 **AI 时代前最后一个季度（`2026-06 ~ 2026-08`）留出集上的 FPR**，如明显高于更早期的 FPR，说明存在时间混杂，需要剔除对应特征。
- **无 commit `stats` 与风格同化致纯代码特征信噪比受限（r4）**：commits 接口不返回 `stats` 且约 50% 为单 commit，同时团队内 AI 输出高度中文/模板同化，纯代码启发式（Stage 2）在 0% 标记仓的召回率可能很低。这也是本方案把 **L1 显式声明作为 Phase 1 主线**、并对 **Phase 2 设立 Go/No-Go 门禁**（D7 / D9）的根本原因。

---

### D4：数据采集、配额模型与权限兜底

#### 4.1 CodeHub 只读客户端（`services/clients/codehub/mr.go`）

| 方法 | 端点（待 Phase 0 核实） | 关键字段 | 护栏 |
| :--- | :--- | :--- | :--- |
| `GetMergeRequest` | `GET /projects/{id}/merge_requests/{iid}` | `title`、`description`、`labels`、`state`、`author`、`source_branch`、`target_branch`、`sha`、`merge_commit_sha`、`merged_at`、`web_url` | 必调（仅当 Phase 0 确认 merge webhook 已含真实 MR `author`、`description` 与 `labels` 时才可省略） |
| `ListMergeRequestCommits` | `GET /projects/{id}/merge_requests/{iid}/commits` | `id`、`message`、`author_name/email`、`committer_email`、`authored_date`、`parent_ids`（**r4 实测：不返回 `stats`**） | 最多 `max_commits=50`，超出标 `truncated` |
| `GetMergeRequestChanges` | `GET /projects/{id}/merge_requests/{iid}/changes` | `changes[].new_path/old_path/new_file/deleted_file/renamed_file/diff` | 响应上限 `512KB`，超出截断并标 `truncated`；L3 必需 |
| `ListMergedMergeRequests` | `GET /projects/{id}/merge_requests?state=merged&updated_after=...` | 分页清单 | 仅用于基线回填与补偿扫描 |

#### 4.2 配额模型

- **增量**：每个 MR 固定 `1 (MR) + 1 (commits) + 1 (changes)` = **3 次**调用（仅当 Webhook 载荷字段完备时可省 1 次），外加对账时可能的 1 次 MR 详情复查。r4 实测 12 月日均合入约 `116 MR/日`，对应约 `350~470 次/日`，远低于 `rate_limit_per_hour=4800`（配额占比远低于 10%）。
- **基线回填**：回填窗口为 `2025-09-01 ~ 2026-08-31`（负样本截止日前 12 个月），每个 MR 需要 2 次调用（commits + changes；MR 详情可用列表接口的返回替代）。MR 清单优先取自 `merge_gate_logs(passed)` 去重（2026-11-22 灰度上线后），更早部分（含 `2026-10-01 ~ 11-21`）用 `ListMergedMergeRequests` 补齐。在夜间窗口按 `backfill_daily_call_budget`（默认 `3000`）**限额慢速回填**，可中断续跑（记录游标）。由于每个作者样本充足，可以按作者**截取最近 `max_backfill_per_author = 60` 个 MR**，进一步控制回填量。
- **可选的 Git 镜像数据面（Phase 3）**：由于实测 commits 接口**不返回 `stats`**（§1.3 r4），若后续确认需要精确的 commit 级 `velocity_lpm`、精确 `marked_line_share` 或 commit 级 diff 风格特征，则需在 Phase 3 评估 Git 镜像数据面（代价是磁盘占用与凭证管理）。

#### 4.3 权限兜底与退避

- **r4 现网权限现状**：实测服务 Token 对可访问仓存在差异（6/7 仓可读、SnG_offline 返回 403），且 **`pipeline_user_oauth_tokens` 现网为空**，用户 OAuth 委托兜底短期内无可用凭证。因此 **Phase 0 必须对 325 个门禁仓做全量只读可读性普测**（约 325 次轻量调用，占单小时限流 `<7%`），**优先向管理员申请为服务账号集中补齐 403 仓 / 父组的只读成员权限**。
- 运行时优先使用服务 Token；遇到 `codehub.IsAuthDeniedErr(err)` 时，保留经 `DelegatedOAuthResolver.ResolveDelegatedTokensForRepo` + `DeriveUserClient` 顺延尝试的长期兜底路径；全部失败则 `fetch_status = auth_denied`、`verdict = unknown`，不重试。
- 共享 `codehubLimiter`（低优先级）；每个 MR 绑定 `codehub.WithExecBudget(ctx, 10s)`；429 按 `5s → 20s → 60s` 最多重试 3 次，仍失败记 `rate_limited`。
- 离线联调：在 `gitlab-proxy/proxy.go` 中补齐 MR 详情与 commits 的同构路由。

---

### D5：数据模型（遵循 ADR-01）

新增两张表，均以 `pipeline_` 为前缀，显式实现 `TableName()` 并登记到 [database/db.go](../../database/db.go) 的 `OwnModels()`；**`merge_gate_logs` 与 `mr_events` 零表结构改动**（r4 重申）。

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
| `change_category` | `string` | `size:16;index` | `code` / `config_only` / `integration`（r4；仅 `code` 进入代码初筛分母） |
| `mr_type` | `string` | `size:16;index` | `feat` / `fix` / `chore` / `other`（r4；分层协变量，不直接参与打分） |
| `requirement_id` | `string` | `size:64;index` | 可选，从标题提取的 AR/SDTS 需求号（r4；仅用于需求维度聚合，不跨 MR 传导归因） |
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
| `fetch_status` / `fetch_error` | `string` | index / `size:500` | `ok` / `auth_denied` / `rate_limited` / `timeout` / `upstream_error` / `no_effective_code` / `excluded_integration` / `config_only` |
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
    config_only_ratio: 0.90             # r4：有效变更 ≥90% 为 YAML/JSON/环境清单时归入 config_only 出代码分母
    integration_mr_patterns:            # r4：收紧后的发车/集成 MR 规则（须经 924 样本回测防误伤；裸 "发车" 与 "【schema】" 待复核）
      titles:
        - "(?i)^【Ultra"
        - "发车合并|自动发车|【.*发车.*】"
        - "(?i)^【release】"
        - "^代码回退|(?i)^revert"
        - "(?i)cherry[- ]?pick"
      source_branches: ["^1b_master$", "^me_develop$", "^\\d+b_.*_master$"]
    marker_patterns:
      title_markers:                    # r4：现网实测约定（命中后归属 MR 级 explicit_mr / ai_assisted）
        - "(?i)【AI协助】"
        - "(?i)\\[ai[-_ ]?using\\]"
        - "(?i)\\[ai-assisted\\]"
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
      restating_comments: []            # r4：英文词表默认关闭，待 Phase 0 按现网中文注释习惯校准
      ai_words: ["comprehensive", "robust", "ensure", "seamless", "leverage", "enhanced", "streamline"]
      ai_word_context_whitelist:        # r4：业务功能名白名单，防朴素匹配误报（§1.4 F8）
        - "ai分析"                       # SWP 产品模块名，非 AI 开发声明
```

#### 6.3 HTTP API（不侵入 `/api/merge-gate/*`）

| Method | Path | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/managed-repos/mr-ai-screenings` | 见 Open Question 6 | 明细（筛选：被管组、部门、仓库、作者、verdict、mode、fetch_status、change_category、mr_type、size_bucket、requirement_id、时间） |
| `GET` | `/api/managed-repos/mr-ai-screenings/summary` | `authed` | 按周期 / 部门 / 仓库汇总 `marked_rate`、`detected_rate`、`est_rate`（含区间）、`ai_line_share`、`unknown_rate`，支持按体量 / `mr_type` 分桶、`requirement_id` 可选聚合，以及分列 `code` / `config_only` / `integration` 口径 |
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
3. **逐特征评估与 Phase 0 同仓前后对照实验（r4）**：对每个特征 / 规则输出命中率、precision、lift，以及在负样本上的 FPR 贡献；lift `< 1.5` 的特征降权或下线。
   - **r4 初步观察（120 MR 原型跑批，存在混杂）**：`comment_ratio` / `doc_coverage` / `ai_lexicon_rate` / `emoji_symbol` lift 不达标（`ai_lexicon_rate` 0.38 反向），首批默认关闭；`velocity_lpm` 中位比 13×、`n_commits≥3`（2.25）、`adds>300`（2.09），但 marked 样本集中于 `mepaas` `【feat】`，存在跨仓/MR 类型混杂及未标记对照组污染。
   - **Phase 0 干净对照实验规范**：以 `mepaas` 前后端**同仓 AI 时代前历史 MR（`< 2026-09-01`）**作为干净负样本、以同仓 `marked_ai`（`2026-10~12`）作为正样本，**按 `mr_type` 与 `size_bucket` 分层**重测 `velocity_lpm`（含无 `stats` 分母失真评估）与全部 L3 特征，输出按语言族汇总的 lift / FPR 报告。
4. **Phase 1 → Phase 2 硬 Go/No-Go 门禁（r4）**：仅当上述同仓前后对照实验证明在留出负样本 `FPR ≤ 5%` 下，Stage 2 对 `marked_ai` 能达到有实际价值的召回率（建议 **`β ≥ 25%~30%`**）且不退化为体量/MR 类型代理时，才启动 Phase 2 历史回填与漂移模型开发；否则果断止损，将重心转向 **L1 模板显式声明推广 + Phase 3 匿名抽样自报**。
5. **发布流程**：调整规则 / 特征后，先调用 `backtest` 在历史特征上重放，评审混淆矩阵与 `est_rate` 变化；通过后递增 `rule_version`，看板趋势在版本切换点画断点标注。
6. **漂移监控**：每月计算 AI 时代前最后一个季度（`2026-06 ~ 2026-08`）留出集上的 FPR，以及各特征的分布漂移（PSI），超过阈值时告警。

---

### D8：可观测性与数据使用红线

- **运行指标**：入队数（按来源）、冷却跳过、`dropped_total`、`fetch_status` 分布、对账结果分布、回填进度与配额消耗、单 MR 耗时 P50/P95。
- **算法指标**：`verdict` / `verdict_source` 分布、`conflict` 数、无历史作者占比、FPR 留出值、`β` 估计及其区间。
- **红线**：看板与导出必须展示免责说明：“结果基于代码库中的显式标记与统计特征自动生成，单条存在误判 / 漏判；`marked_rate` 为下界，`est_rate` 为统计校正估计。**仅用于趋势观察与评审风险分级，不可作为个人绩效或惩罚依据。**” 默认不提供个人排名；个人维度明细的可见范围见 Open Question 6。

---

### D9：分阶段路线（r4 调整战略重心）

| 阶段 | 交付 | 周期 | 退出条件 |
| :--- | :--- | :---: | :--- |
| **Phase 0：摸底、权限与对照实验** | 归档 MR / commits（无 `stats` 已确认）/ changes / merge webhook 样本（核实 webhook 是否含真实 `author` / `description` / `labels`，定稿 `yangwei 00016178` 映射规则）；**全量探测 325 个门禁仓服务 Token 可读性**（~325 次轻量调用），推动为 403 仓集中授予服务账号只读权限；**不做** 325 仓批量 Webhook 注册；用 `mepaas` 同仓 AI 前后数据跑完干净的对照实验并输出特征 lift / FPR 报告（判定 Phase 2 Go/No-Go）；与主管对齐度量口径、非惩罚原则及 **MR 模板显式声明改造** | 1 周 | 接口与 webhook 样本归档；403 仓权限补齐方案落定；对照实验报告完成；ADR 转为 `Accepted` |
| **Phase 1：L1 治理主线与分仓看板（核心价值交付）** | 建表；`mr.go`；Merge Gate 实时主入口 + 每日补偿扫描（+ 不改 `mr_events` 结构的 Webhook 补充入口）；发车 / 配置过滤（`change_category`）、按仓模板剥离；L1 判定表（含现网标题标记与新模板显式声明）；L2/L3 特征提取落库（暂不出启发式结论，未标记 MR 一律 `no_signal`）；看板展示**按部门 / 仓分层的 `marked_rate`**、模板遵循率趋势与发车 / 配置占比 | 2 周 | 同步链路零回归；`unknown_rate < 15%`；特征提取单测覆盖率达标 |
| **Phase 2：历史基线 + 漂移判定（条件触发）** | **受 Phase 0 Go/No-Go 门禁约束**：仅当同仓对照实验达标（`FPR ≤ 5%` 下 `β ≥ 25%~30%` 且非体量代理）时启动。回填 `2025-09 ~ 2026-08` 历史 MR 并计算基线；按语言族验证结果启停特征；MR 粒度 drift P95 标定；`backtest` 接口；回溯判定 2026-10 起数据并上线 `detected_rate` 与体量 / `mr_type` 分桶 | 2~3 周 | 负样本留出集（`2026-06 ~ 2026-08`）FPR ≤ 5%；时间混杂检查通过；特征 lift 报告评审通过 |
| **Phase 3：模型校正 / 自报 / 镜像** | 若 Phase 2 达标且正样本 ≥ 200：上线 v2 logistic 模型与 `est_rate`；若 Phase 2 未启动或召回有限：转向作者匿名分层自报 + 可选显式声明门禁 `DevModeDeclarationInterceptor`（observe → enforce）；若确需精确 commit 级 `velocity` / 行数归因 / diff 特征则评估 Git 镜像 | 按需 | `β` 样本量达标；`est_rate` 区间宽度 ≤ ±10% |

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
| AI 时代较短（2026-10 起），正样本少 | v2 模型与 `est_rate` 推迟上线 | Phase 0 同仓前后对照实验先验证特征有效性，未过门禁则不强上启发式；推行显式模板声明以加快正样本积累；`β` 样本量不足时看板不展示 `est_rate` |
| 服务 Token 403 且 OAuth 委托表为空（r4） | `unknown_rate` 飙升，数据不可用 | Phase 0 普测 325 仓可读性，优先为服务账号集中补齐只读权限；保留 `DelegatedOAuthResolver` 作为长期兜底 |
| 无 commit `stats` 致速度失真 + 50% 单 commit（r4） | `velocity_lpm` 分母被短间隔补修 commit 压缩，误报飙升 | 单 commit 禁计 `velocity_lpm`、停用 `commit_size_pct`；Phase 0 同仓分层复核前不作主力强特征；MR 粒度单独标定阈值 |
| 风格同化致 Stage 2 信号过弱（r4） | 0% 标记仓难以冷启动，启发式低召回 | 不按单仓小样本学习特征方向；Phase 1→2 设硬 Go/No-Go 门禁，必要时果断转向 L1 治理与匿名自报 |
| 发车 / 配置 MR 污染分母与规则误杀（r4） | `detected_rate`、`ai_line_share` 失真或误伤普通业务 MR | `change_category` 独立通道隔离；按仓剥离模板先于一切文本判定；集成正则须在 924 样本上回测误杀率 |
| 隔离带前已有个别人提前使用 AI | 负样本被污染，FPR 被高估 | 30 天隔离带；对负样本中漂移分极高的作者做抽查，必要时把该作者的基线窗口前移 |
| 历史回填占用配额 | 影响交互请求 | 夜间窗口 + 日配额上限 + 低优先级 + 可续跑 |
| Gate 通过但未合入 / squash 改 SHA | 分母污染 | 处理时即查状态 + T+10m / T+24h 复查；以 `merged_at` 为时间轴 |
| 队列溢出 / 重启丢失 | 记录缺失 | Webhook 双入口 + 每日补偿扫描 |
| 指标异化（刻意规避标记） | `marked_rate` 失真 | 非惩罚承诺；L2~L4 不依赖自愿标记；`conflict` 进入抽检 |
| 源码泄露 | 合规风险 | 只存数值特征与短摘要；diff 只在内存中处理，用完即弃 |

---

## 7. 待确认事项 (Open Questions)

已确认（r3 / r4，详见 §1.3 / §1.4）：~~Merge Gate 调用时机~~（仅点击合并时）· ~~Merge Gate 历史覆盖~~（2026-11-22 起 325 仓统一灰度）· ~~commits 是否带 stats~~（r4 实测**不带**）· ~~`ai_era_start`~~（2026-10）· ~~历史样本量~~（每个作者远大于 8 个）· ~~现网标记约定~~（标题 `【AI协助】` / `[AI-Using]`，trailer 与 agent 分支零命中）。

仍待确认：

1. **325 仓服务 Token 可读性与 403 授权方案**：Phase 0 全量只读探测（实测 6/7 仓可读、SnG_offline 403），且 `pipeline_user_oauth_tokens` 现网为空；需确认能否向管理员申请集中授予服务账号只读成员权限。
2. **CodeHub 接口与 merge webhook 载荷细节**：changes、已合入 MR 列表的确切路径、分页方式与鉴权方式；核实 merge webhook 载荷是否直接含真实 MR `author`（而非 `payload.user` 合入人）、`description` 与 `labels`（Phase 0 归档样本 JSON）。
3. **提前尝鲜者**：2026-10 之前是否有已知的个人或小组已经在使用 AI 工具（若有，可针对性调整其基线窗口）。
4. **`mr_author` 映射**：CodeHub `author.username` / webhook 作者串（r4 实测形如 `yangwei 00016178`，含姓名与工号）与 `users.username` / `managed_committers.account` 的拆分映射规则。
5. **`integration_mr_patterns` 边界确认**：`【schema】` 与裸 `"发车"` 等候选规则在现网 924 条 merge 样本上的误杀复核，定稿最终集成排除正则。
6. **明细可见范围**：明细列表（含 `mr_author`）对全员开放，还是仅对 `pipeline_admin` / 部门负责人开放、普通用户只看聚合趋势与本人 MR？
7. **MR 模板显式声明改造**：是否将现网模板的合规确认勾选框（语义歧义，实测 62 次勾选无声明价值）改为显式二选一/三选一声明（「本 MR 包含 AI 生成代码：是 / 否」或「AI 主导 / AI 辅助 / 手工」），并保留 `【AI协助】` 标题标记、以 mepaas（75% 自发遵守率）为样板推广？
8. **作者匿名抽样自报**：是否允许在 Phase 3 以匿名、自愿的方式做分层抽样自报。

---

## 8. 约束与后续影响

- **规范遵循**：ADR-01（`pipeline_` 前缀表、存量表零改动）；ADR-02 / ADR-05（三层 DI，逻辑收敛于 `repo` 域与 `services/clients/codehub`，`pipeline` 域只通过接口投递，无循环依赖）。
- **测试红线**：
  - `TestContractBaseline_MergeGate` 原样通过；`Check` 的同步路径不新增 I/O（加基准测试守卫）。
  - `mraiscreen` 子包：L1 判定表每一行、噪音过滤、各语言 diff 词法解析、median/MAD 与收缩估计、漂移方向、阈值选取、Rogan-Gladen 与区间计算，全部用表驱动测试覆盖。
  - Repository 的 upsert、聚合、清理在隔离 PostgreSQL（`TEST_DB_DSN`）下测试。
  - 覆写接口接入 `code-common/backend/audit` 字段级审计。
- **SDD 衔接**：ADR 转为 `Accepted` 后，按流程补齐 `docs/02-design/`（特征字典与算法细节）、`docs/03-api/`、`docs/04-tasks/`，再进入编码阶段。
