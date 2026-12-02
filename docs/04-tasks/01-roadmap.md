# `code-pipeline` 全面清理与重构路线图 (`01-roadmap`)

本文档定义 **M0 ~ M6** 的阶段依赖 DAG、量化技术债清零记分卡与全阶段验收门禁规范。

---

## 1. Milestone 依赖关系与推进顺序

```mermaid
flowchart LR
    M0["M0: SDD+TDD 文档建制<br/>(契约冻结与作战卡落盘)"] --> M1["M1: 门禁基座与死代码清理<br/>(Makefile/ESLint/Models/契约测试)"]
    M1 --> M2["M2: 后端客户端与队列 DI<br/>(拆 pipeline/codehub client + 停机/限流)"]
    M2 --> M3["M3: 后端全面三层 DI 收口<br/>(Repo/Service/Handler + 审计/错误/分页)"]
    M3 --> M4["M4: 前端底座、Router 与 API 层<br/>(index.css/弹层门禁/统一api/Toast/any清零)"]
    M4 --> M5["M5: 前端 6 大巨石组件拆解<br/>(ManagedRepos/ExecutionScheme等拆细)"]
    M5 --> M6["M6: 100% Vanilla CSS 与终验<br/>(1,620内联/317色值/44 hover清零)"]
```

> **严格顺序约束**：每个 Milestone 必须达到**隔离 PostgreSQL 测试 0 SKIP 全绿 + `make lint` 零警告 + `make build` 成功**，并在对应任务卡勾选确认、独立 `git commit && git push` 后，方可进入下一 Milestone。

---

## 2. 量化技术债清零记分卡（实测基线 vs M6 终验目标）

| 指标维度 | M0 实测基线 | 责任阶段 | M6 终验硬指标 |
| :--- | :---: | :---: | :---: |
| **Go `gofmt` 不规范文件** | 2 个（`arch_options_test.go`, `star_client.go`） | M1 | **0 个** |
| **Go 测试 `SKIP` 数量** | 14/15（`handlers: 0%`、`database: 5%`） | M1 ~ M3 | **0 SKIP**（`TEST_DB_DSN` 下全绿） |
| **前端 ESLint 依赖缺失 & `Makefile` 伪门禁** | 未装 ESLint、`lint` 带 `\|\| true` | M1 | **真实 ESLint + `tsc` + `overlay-guard`** |
| **死代码文件与废弃路由** | 4 个前端废弃/壳文件 + 4 条废弃路由 | M1 | **0 遗留** |
| **后端 `_ =` 忽略错误** | **59 处** | M2 ~ M3 | **0 处** |
| **写接口缺失操作审计** | 29 个写接口缺失 `SetAuditContext` | M3 | **0 缺口（100% 审计）** |
| **业务层全局 `database.DB` 引用** | 遍布 `handlers/` 与 `services/` | M2 ~ M3 | **0 处**（仅 `main.go`/`database`） |
| **前端弹层违规 (`check-overlay-guard.mjs`)** | **6 处**（`ExecutionSchemeModal.tsx`） | M4 | **0 处** |
| **裸 `className="btn"`** | **1 处**（`ExecutionSchemeModal.tsx:1754`） | M4 | **0 处** |
| **前端 `any` 类型滥用** | **47 处** | M4 | **0 处** |
| **散落原生 `fetch()` 调用** | **89 处** | M4 | **0 处**（仅 `src/api/client.ts` 底层 1 处） |
| **原生 `alert()` / `confirm()` 弹窗** | **32 处** | M4 | **0 处**（全量 `useToast`/`useConfirm`） |
| **硬编码十六进制色值 (`#xxx`)** | **317 处** | M4 ~ M6 | **0 处**（全量 `theme.css` Token） |
| **JS 模拟 hover (`onMouseEnter/Leave`)** | **44 处** | M5 ~ M6 | **0 处**（全量 CSS `:hover`） |
| **非动态内联 `style={{}}`** | **1,620 处** | M5 ~ M6 | **0 处**（仅留纯动态计算白名单） |
| **超过 500 行的前端组件 / Go 文件** | 前端 9 个（最高 3,925L）/ Go 6 个（最高 1,805L） | M2 ~ M5 | **所有核心业务文件拆细可控** |

---

## 3. 各 Milestone 交付物摘要

| Milestone | 任务作战卡 | 核心产出 |
| :--- | :--- | :--- |
| **M1** | [02-m1-quality-gates-baseline-and-dead-code.md](./02-m1-quality-gates-baseline-and-dead-code.md) | 门禁修通、死代码下线、日志路径可配置、`models/` 按域拆分并锁定 16 张存量表名、接口契约基线测试 |
| **M2** | [03-m2-backend-clients-and-queue-di.md](./03-m2-backend-clients-and-queue-di.md) | `services/clients/pipeline` 与 `codehub` 子域拆分、Star/BenchSync/TokenManager 接口化、队列优雅停机、MR 并发限流 |
| **M3** | [04-m3-backend-three-layer-di-and-audit.md](./04-m3-backend-three-layer-di-and-audit.md) | `repositories/` 全建、胖 Handler 全量下沉至 `services/`、`main.go` 集中 DI 装配、审计/错误/分页统一收口 |
| **M4** | [05-m4-frontend-foundation-router-and-api.md](./05-m4-frontend-foundation-router-and-api.md) | `App.tsx` 首行 CSS 与 `index.css` 修复、React Router 化、`src/api/` 统一层、`alert/confirm`/`any`/弹层门禁清零 |
| **M5** | [06-m5-frontend-monolith-decomposition.md](./06-m5-frontend-monolith-decomposition.md) | `ManagedRepos`、`ExecutionSchemeModal`、`PipelineConfig`、`ManagedCommitters`、`Repos`、`SyncDiffModal` 拆细与行为零回归 |
| **M6** | [07-m6-frontend-css-debt-zero-and-e2e-gate.md](./07-m6-frontend-css-debt-zero-and-e2e-gate.md) | 1,620 处内联样式、317 处色值、44 处 JS hover 逐文件清零、双模构建验证与全指标终验归零 |
