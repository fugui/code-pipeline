# R7 建仓新规配套：服务账号清单、权限矩阵与豁免/应急方案

> 关联需求：[03-repo-governance-program.md](../01-features/03-repo-governance-program.md)

---

## 1. 背景与实施前提

建仓新规生效后，CodeHub 侧将对普通研发账号回收“直接创建代码仓”权限，所有新建仓库统一经 `code-pipeline` 审批后由系统服务账号自动创建与初始化。本方案覆盖**全平台闭环**所需权限（不仅是建仓，还包含 R0 巡检、R2 可选远端归档、R3 批量分支清理与合规一键合格）。

---

## 2. 平台服务账号全量清单与所需权限矩阵

> 配置来源：`config.yaml` 中 `codehub.headers`（服务 Token）及 `codehub.service_account_name`。

| 业务场景 | 调用的 CodeHub API | 所需最低权限 | 失败影响 / 说明 |
| :--- | :--- | :--- | :--- |
| **建仓与初始化（R7/R2）** | `POST /projects`、`POST /projects/{id}/hooks`、`PUT /projects/{id}/merge_requests/setting` | 目标根组 `Maintainer / Owner`（允许在托管根组下建仓） | 无法自动建仓；建仓后若缺写权会导致 Webhook/基线初始化告警 |
| **分支与合规巡检（R0）** | `GET /groups/*`、`GET /projects/{id}`、`GET /repository/branches`、`GET /protected_branches`、`GET /merge_requests/setting`、`GET /mr_verify_services`、`GET /members/all`、`GET /hooks` | 全部被管代码仓 `Reporter / Developer` 以上读权限（部分配置接口需 `Maintainer`） | 返回 `401/403` 时触发 Fail-Closed 标记 `unknown`，并在 `ComplianceScheduler` 记入负缓存 |
| **一键合格自动修复** | `PUT /projects/{id}`、`PUT /projects/{id}/merge_requests/setting`、`POST /projects/{id}/protected_branches`、`PUT /repository/branches/protect`、`POST/PUT /mr_verify_services` | 目标仓库 `Maintainer` 及以上写权限（或开启 `codehub_oauth` 走操作者个人 OAuth 授权） | 返回 `403 CH.00401008`，平台将提示管理员为 `service_account_name` 补齐权限 |
| **跨仓批量分支清理（R3）** | `DELETE /projects/{id}/repository/branches/{branch}`、`POST /projects/{id}/branches`（恢复用） | 目标仓库 `Maintainer`（可删除非保护分支、按 commit 创建恢复分支） | 必须作为 R3 上线前置条件，由 CodeHub 管理员统一授予服务账号顶层根组继承的 `Maintainer` 权限 |
| **可选远端仓归档（R2）** | `POST /projects/{id}/archive`、`POST /projects/{id}/unarchive` | 目标仓库 `Owner / Maintainer`（视 CodeHub 归档权限策略） | 受 `governance.remote_archive_enabled` 灰度开关控制（默认 `false`）；开启后失败将置 `partial_failed` 支持重试 |

### 上线前必查核对项
1. 在 CodeHub 确认 `codehub.service_account_name` 对应的系统服务账号已在所有被管顶层根组拥有**可继承的 `Maintainer`（建议 `Owner`）角色**；
2. 核对 `codehub.rate_limit_per_minute: 300` 与 `rate_limit_per_hour: 4800` 是否匹配服务账号在 CodeHub 网关的配额（按单周期约 1.85 万次 API 调用，推荐每日定时窗口设为 `00:30` 或 `01:00`，避开早高峰）；
3. 若存量个别历史仓关闭了组继承权限，需由 R0 首轮巡检识别 `401/403` 仓库清单，由 CodeHub 管理员批量补齐服务账号成员关系。

---

## 3. 普通用户 CodeHub 权限回收矩阵

| 用户角色 | CodeHub 组/仓建仓权限 | 代码读 / Clone / Push / 创建 MR | 分支保护修改 / 删仓 |
| :--- | :---: | :---: | :---: |
| 普通研发 (`Developer`) | **回收（禁止）** | 保留 | 禁止 |
| 模块/仓负责人 (`Maintainer`) | **回收（禁止在托管组下直接建仓）** | 保留（受保护分支禁止直推） | 受合规基线管控，建议经平台审批 |
| CodeHub 托管平台管理员 | 保留（仅应急通道使用） | 保留 | 保留（仅限应急维护） |
| `code-pipeline` 服务账号 | **保留（唯一常规自动建仓入口）** | 仅系统 API 所需 | 仅平台受控写操作 |

---

## 4. 工具 / 验证仓建仓豁免通道

为避免禁止平台外建仓后堵死非业务交付类仓库（如构建脚本、工具集、PoC 验证、沙箱演示），平台在 `POST /api/managed-approvals` (`type="repo_create"`) 提供原生豁免通道：

1. 申请人在建仓弹窗选择 **「工具 / 验证仓豁免绑定 (`arch_bind_mode="exempt"`)」**；
2. 必须选择至少一个标准豁免标签（与 R1 四象限打标共用 `governance.exempt_repo_tags`：`tool`, `verify`, `validation`, `demo`, `sandbox`, `工具仓`, `验证仓`）；
3. 必须填写 `exempt_reason`（豁免说明）；
4. 审核人审批通过后，平台正常在 CodeHub 建仓、注册 Webhook 并初始化基础安全基线，**跳过架构元素绑定与 CodeBench 纳管同步**，并在 R1 四象限清单中自动归入「豁免打标」。

---

## 5. 系统故障期间应急建仓与补录 SOP

当 `code-pipeline` 或审批服务不可用、业务需紧急建仓时，禁止新建第二套补录审批流，统一按以下步骤处理：

1. **应急代建**：由 CodeHub 托管平台管理员核实需求后，在对应被管组下代建仓库（建议在仓库描述中注明 `[应急代建]` 与实际申请人）。
2. **故障恢复后同步拉取**：平台管理员在「代码仓大盘」对所属被管根组触发一次 **「同步 (`POST /managed-groups/:id/sync`)」**，将应急建出的仓库拉入 `managed_repositories`；并在大盘修正真实 `owner_id` 与 `department_id`。
3. **7 日内补绑闭环**：
   - 若为正式产线仓：由仓 Owner 在 7 日内发起存量仓 **`arch_bind` 审批单**，完成架构元素绑定与 CodeBench 纳管；
   - 若为工具/验证仓：由仓 Owner 或管理员为其补充标准豁免标签（如 `tool` / `verify`），并执行单仓合规「一键合格」补齐安全基线。
4. **逾期核查**：每周 R1 四象限清单会自动将未绑定且未打豁免标签的活跃仓标为 **「补绑架构 (`bind_required`)」**，作为 7 日补录兜底审计依据。
