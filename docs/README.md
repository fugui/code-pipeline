# 持续构建与代码仓治理 (`code-pipeline`) 文档知识库 (Docs Hub)

本项目严格采用 **SDD (Spec-Driven Development，规范驱动开发) + TDD (Test-Driven Development，测试驱动开发)** 模式。所有重构提示词资产、功能边界矩阵、系统与前后端架构设计、API 与数据库契约、Milestone 作战卡、架构决策记录 (ADR) 与运维验证指南均在此目录中统一版本化管理。

---

## 目录分层架构

```text
docs/
├── README.md                                                     # 文档总索引与 SDD/TDD 治理规范
├── 00-prompt/                                                    # 提示词库：重构与接力会话指令
│   └── 01-refactor-session-handoff-prompt.md                     # 新会话接力执行 M1~M6 的完整指令
├── 01-features/                                                  # 特性与需求边界
│   ├── 01-feature-matrix.md                                      # 现网 7 大功能矩阵、下线清单与重构 Non-Goals
│   ├── 02-repo-compliance-and-auto-remediation.md                # 代码仓合规检查与一键合格需求规格及 29 条规则矩阵
│   └── 03-repo-governance-program.md                             # 代码仓治理专项需求规格 (R0-R7 调整版)
├── 02-design/                                                    # 系统技术架构 (SDD)
│   ├── 01-system-architecture.md                                 # 双模拓扑、生命周期、并发/队列治理与质量门禁
│   ├── 02-backend-di-and-clients.md                              # 后端全面三层 DI 架构、外部客户端拆解与审计/错误收敛
│   ├── 03-frontend-architecture-and-css.md                       # 前端路由/API层/巨石拆解与 100% Vanilla CSS 治理规范
│   ├── 04-database-schema.md                                     # 共享只读表边界、16 张存量业务表契约与新表前缀约定
│   ├── 05-pipeline-group-design.md                               # 【历史设计归档】流水线组与负载调度架构设计
│   ├── 06-pipeline-group-review.md                               # 【历史评审归档】流水线组设计检视记录
│   ├── 07-repo-creation-approval-and-arch-binding.md             # 代码仓独立审核人机制与架构元素强制绑定设计
│   ├── 08-repo-compliance-and-auto-remediation.md                # 代码仓合规检查与一键合格系统技术设计
│   └── 09-repo-governance-architecture.md                        # 代码仓治理专项系统架构设计与表结构契约
├── 03-api/                                                       # 接口与数据契约（现网零破坏基线）
│   ├── 01-http-api-contract.md                                   # 全量生效 HTTP API 契约、权限守卫、审计要求与废弃路由清单
│   ├── 02-third-party-execution-log-api.md                       # 【契约归档】第三方构建与代码检查日志上报接口规范
│   ├── 03-template-placeholders.md                               # 【契约归档】三方请求模板占位符规范
│   ├── 04-repo-approval-and-reviewer-api.md                      # 代码仓审批流、审核人配置与架构绑定接口契约
│   ├── 05-repo-compliance-and-remediation-api.md                 # 合规检查与一键合格 API 契约及现网 CodeHub 摸底清单
│   ├── 06-codehub-apig-migration.md                              # CodeHub API 全量切换：网页 BFF → APIG 网关
│   ├── 07-pipeline-apig-migration.md                             # Pipeline / CodeCheck API 全量切换 APIG 规划与待查勘清单
│   └── 08-repo-governance-api.md                                 # 代码仓治理专项 HTTP API 契约
├── 04-tasks/                                                     # TDD 实施规划与验收作战卡 (M1 ~ M6)
│   ├── 01-roadmap.md                                             # 重构总路线图、DAG 依赖、量化债清零记分卡与阶段门禁
│   ├── 02-m1-quality-gates-baseline-and-dead-code.md             # M1：门禁补齐、测试底座、模型锁定与死代码清理
│   ├── 03-m2-backend-clients-and-queue-di.md                     # M2：外部客户端拆解、队列优雅停机与并发限流
│   ├── 04-m3-backend-three-layer-di-and-audit.md                 # M3：Repository/Service/Handler 全面 DI、审计与错误清零
│   ├── 05-m4-frontend-foundation-router-and-api.md               # M4：样式基座修复、统一 API 层、Router 改造与弹层门禁
│   ├── 06-m5-frontend-monolith-decomposition.md                  # M5：6 大前端巨石组件拆解（UI 与交互零改版）
│   ├── 07-m6-frontend-css-debt-zero-and-e2e-gate.md              # M6：1,620 处内联 style / 317 色值 / 44 hover 清零与终验
│   ├── 08-repo-approval-and-arch-binding-tasks.md                # 代码仓独立审核人机制与架构元素强制绑定 TDD 任务卡
│   ├── 09-repo-compliance-and-remediation-tasks.md               # 代码仓合规检查与一键合格 TDD 实施任务卡
│   └── 10-repo-governance-tasks.md                               # 代码仓治理专项 R0-R7 TDD 实施任务卡
├── 05-adr/                                                       # 架构决策记录 (ADR)
│   ├── 01-legacy-table-preservation-and-prefix-policy.md         # ADR-01：存量业务表锁定表名与新表 pipeline_ 前缀策略
│   ├── 02-backend-three-layer-di-refactoring.md                  # ADR-02：后端三层 DI 重构与零接口破坏兼容边界
│   ├── 03-frontend-de-monolith-and-vanilla-css.md                # ADR-03：前端巨石拆解、React Router 化与 100% Vanilla CSS 治理
│   ├── 04-third-party-sync-reliability-and-apig-migration.md    # ADR-04：执行方案三方同步可靠性治理与 BFF 全量切换 APIG（提议）
│   ├── 05-backend-domain-package-reorganization.md               # ADR-05：后端 handlers 与 services 按粗粒度业务域子包化重组（提议）
│   └── 06-merge-gate-ai-development-screening.md                 # ADR-06：基于 Merge Gate 的 MR AI 开发方式异步初筛架构与规则体系（提议）
├── 06-ops/                                                       # 运维、验证与发布指南
│   ├── 01-verification-and-deployment-guide.md                   # TEST_DB_DSN 隔离验证、静态扫描门禁与现网灰度回滚指南
│   ├── 02-repo-compliance-operation-guide.md                     # 代码仓合规治理与一键合格全角色操作指南
│   ├── 03-repo-governance-service-account-and-permissions.md     # R7 建仓新规服务账号清单、权限矩阵与豁免/应急方案
│   └── sql/
│       ├── 01-repo-quadrant-export.sql                           # R1 四象限价值打标候选清单导出 SQL
│       └── 02-governance-weekly-report.sql                       # R6 部门维度治理周报 SQL
└── 07-references/                                                # 外部平台接口参考样本
    └── codehub/
        └── list_member.json                                      # CodeHub 成员列表接口参考响应
```

---

## 快速导航（按角色与任务）

| 场景 | 推荐入口 |
| :--- | :--- |
| **新会话接力实施重构 (M1~M6)** | [01-refactor-session-handoff-prompt.md](./00-prompt/01-refactor-session-handoff-prompt.md) |
| **核对现网功能边界与重构红线** | [01-feature-matrix.md](./01-features/01-feature-matrix.md) |
| **查阅全局路线图与量化清零指标** | [01-roadmap.md](./04-tasks/01-roadmap.md) |
| **核对现网 HTTP 路由与兼容性契约** | [01-http-api-contract.md](./03-api/01-http-api-contract.md) |
| **查看后端三层 DI 与拆分目标** | [02-backend-di-and-clients.md](./02-design/02-backend-di-and-clients.md) |
| **评审后端业务域子包重组方案** | [05-backend-domain-package-reorganization.md](./05-adr/05-backend-domain-package-reorganization.md) |
| **评审 Merge Gate AI 开发方式异步初筛方案** | [06-merge-gate-ai-development-screening.md](./05-adr/06-merge-gate-ai-development-screening.md) |
| **查看前端组件拆解与 Vanilla CSS 规范** | [03-frontend-architecture-and-css.md](./02-design/03-frontend-architecture-and-css.md) |
| **查看代码仓审批流与架构强绑定设计** | [07-repo-creation-approval-and-arch-binding.md](./02-design/07-repo-creation-approval-and-arch-binding.md) |
| **查看代码仓合规检查与一键合格设计** | [08-repo-compliance-and-auto-remediation.md](./02-design/08-repo-compliance-and-auto-remediation.md) |
| **核对现网 CodeHub 信息采集清单** | [05-repo-compliance-and-remediation-api.md](./03-api/05-repo-compliance-and-remediation-api.md) |
| **查阅 CodeHub APIG 迁移记录** | [06-codehub-apig-migration.md](./03-api/06-codehub-apig-migration.md) |
| **查阅 Pipeline / CodeCheck APIG 迁移规划** | [07-pipeline-apig-migration.md](./03-api/07-pipeline-apig-migration.md) |
| **查看合规检查与一键合格 TDD 任务卡** | [09-repo-compliance-and-remediation-tasks.md](./04-tasks/09-repo-compliance-and-remediation-tasks.md) |
| **运行隔离库测试与全量静态检查** | [01-verification-and-deployment-guide.md](./06-ops/01-verification-and-deployment-guide.md) |
| **查阅代码仓合规治理与一键合格操作指南** | [02-repo-compliance-operation-guide.md](./06-ops/02-repo-compliance-operation-guide.md) |

---

## 文档与工程治理规则

1. **双位数字编号递进**：一级目录采用 `00-` ~ `07-` 双位编号，内部 Markdown 文件统一采用 `01-xxx.md` 双位编号（`docs/README.md` 除外），保证在树形结构与文档中心中时序清晰。
2. **现网零破坏基线**：任何代码重构必须以 [01-http-api-contract.md](./03-api/01-http-api-contract.md) 和 [04-database-schema.md](./02-design/04-database-schema.md) 为铁律，不得破坏现网生效路由、请求/响应字段及数据表结构。
3. **TDD 与门禁硬约束**：每个 Milestone 均按 `Red -> Green -> Refactor` 推进，必须满足 **隔离 PostgreSQL 库（`TEST_DB_DSN`）全部单测 0 SKIP 全绿 + `make lint` 零警告 + `make build` 成功**，方可在对应 `04-tasks/` 任务卡勾选并独立 `git commit` + `git push`。
