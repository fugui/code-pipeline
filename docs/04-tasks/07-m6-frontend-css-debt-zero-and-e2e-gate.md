# M6 作战卡：前端 100% 样式债清零与全仓终验门禁

> 关联设计：[03-frontend-architecture-and-css.md](../02-design/03-frontend-architecture-and-css.md) · 路线图：[01-roadmap.md](./01-roadmap.md) · 验证手册：[01-verification-and-deployment-guide.md](../06-ops/01-verification-and-deployment-guide.md)

---

## 1. 目标与范围
1. 彻底清零剩余全部前端页面与组件（含 `App.tsx`、中型页面及 M5 遗留细节）的**静态内联 `style={{}}`、硬编码十六进制色值与 JS 模拟 hover**，达到 100% Vanilla CSS + `theme.css` 双模语义 Token 化。
2. 确认除纯运行时动态计算值（如百分比宽度、树节点层级缩进像素）外，不再存在任何静态内联 `style`。
3. 执行全仓静态量化终验扫描、双模全量构建与全量隔离库回归测试，保证 M0 路线图记分卡全部指标 100% 归零达标。

---

## 2. 逐文件前端样式债清零清单（对照 M0 实测基线）

> 注：标注 `M5` 的巨石模块主体已在 M5 随目录拆解同步迁移；本阶段核验并彻底扫尾以下全部前端文件，做到逐项清零：

| 原文件 / 模块 | 基线 `style={{` | 基线十六进制色值 | 基线 JS hover | M6 完成确认 |
| :--- | :---: | :---: | :---: | :---: |
| `App.tsx` | 33 | 3 | 0 | [x] |
| `components/ExecutionLogModal.tsx` | 18 | 3 | 0 | [x] |
| `components/PipelineModal.tsx` | 41 | 0 | 0 | [x] |
| `components/execution-scheme/*` *(原 `ExecutionSchemeModal.tsx`)* | 148 | 43 | 2 | [x] |
| `components/sync-diff/*` *(原 `SyncDiffModal.tsx`)* | 146 | 40 | 0 | [x] |
| `pages/Dashboard.tsx` | 91 | 27 | 0 | [x] |
| `pages/ManagedApprovals.tsx` | 129 | 31 | 0 | [x] |
| `pages/ManagedBranchHealth.tsx` | 41 | 5 | 0 | [x] |
| `pages/ManagedCompliance.tsx` | 34 | 6 | 0 | [x] |
| `pages/ManagedDashboard.tsx` | 45 | 18 | 2 | [x] |
| `pages/RealtimeMr.tsx` | 53 | 19 | 10 | [x] |
| `pages/RealtimeMrList.tsx` | 39 | 13 | 4 | [x] |
| `pages/managed-repos/*` *(原 `ManagedRepos.tsx`)* | 323 | 43 | 8 | [x] |
| `pages/pipeline-config/*` *(原 `PipelineConfig.tsx`)* | 193 | 30 | 2 | [x] |
| `pages/managed-committers/*` *(原 `ManagedCommitters.tsx`)* | 121 | 13 | 6 | [x] |
| `pages/repos/*` *(原 `Repos.tsx`)* | 83 | 15 | 10 | [x] |

### 样式迁移规范核对
- [x] 在 `frontend/src/index.css` 中补充跨页面复用的通用语义工具类（如卡片标题栏、统计数值格、空状态提示、状态微章变体），避免各页面 CSS 重复 Copy-Paste 相同样式块。
- [x] 全部页面亮/暗主题均使用 `var(--color-*)`、`var(--shadow-*)`、`var(--radius-*)`、`var(--z-index-*)` Token。
- [x] 逐一检查残留 `style={{`：仅允许保留动态计算样式（如 `width: \`${percent}%\``、`paddingLeft: \`${level * 16}px\``），禁止保留静态 `display`、`margin`、`padding`、`fontSize`、`color`、`background` 等内联对象。

---

## 3. 全仓终验检查清单（Exit Gate）

执行 [01-verification-and-deployment-guide.md](../06-ops/01-verification-and-deployment-guide.md) 中的全量验收与静态扫描命令，全部必须满足以下终验结果：

- [x] **后端隔离库测试**：`TEST_DB_DSN=... make test` 全部 PASS，**0 SKIP**，无 `handlers/logs/` 脏文件残留。
- [x] **前端门禁检查**：`make lint`（`tsc --noEmit` + `eslint --max-warnings 0` + `check-overlay-guard.mjs`）**0 错误、0 警告**。
- [x] **全量单二进制构建**：`make build` 成功生成 `frontend/dist`（含 `remoteEntry.js`）与 `code-pipeline` 二进制。
- [x] **静态债终验归零**：
  - [x] `gofmt -l .` 输出为空；
  - [x] 非测试 Go 文件 `_ =` 忽略错误 = `0`；
  - [x] `handlers/` / `services/` / `repositories/` 中 `database.DB` 引用 = `0`；
  - [x] 全部写接口均接入 `commonAudit.SetAuditContext`（或明确 `commonAudit.Skip`）；
  - [x] `frontend/src` 中 `any` = `0`；
  - [x] `frontend/src` 中原生 `alert(` / `confirm(` = `0`；
  - [x] `frontend/src` 中除 `src/api/client.ts` 外的 `fetch(` = `0`；
  - [x] `frontend/src` 中硬编码 `#xxx` 十六进制色值 = `0`；
  - [x] `frontend/src` 中 `onMouseEnter` / `onMouseLeave` 改写样式 = `0`；
  - [x] `frontend/src` 中非动态内联 `style={{` = `0`；
  - [x] 工作区与 `frontend/` 无 `package-lock.json`。
- [x] 更新 `README.md` 目录树描述（同步重构后的 `repositories/`、`services/clients/`、前端模块化结构），完成本任务卡勾选，执行最终 `git commit && git push`。
