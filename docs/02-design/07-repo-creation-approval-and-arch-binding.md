# 代码仓创建独立审核人机制与架构元素强制绑定设计 (`07-repo-creation-approval-and-arch-binding`)

- **状态**：已定稿 (Accepted)
- **日期**：2026-12-02
- **关联文档**：
  - [ADR-01：存量业务表名锁定与新增表 `pipeline_` 前缀策略](../05-adr/01-legacy-table-preservation-and-prefix-policy.md)
  - [HTTP API 契约](../03-api/04-repo-approval-and-reviewer-api.md)
  - [TDD 实施任务卡](../04-tasks/08-repo-approval-and-arch-binding-tasks.md)

---

## 1. 业务目标与核心规则

1. **审核权限与管理员角色彻底解耦**：
   - `super_admin` 与 `pipeline_admin` 拥有**审核人员名单配置权**（增/删/启停）。
   - **审批权仅按独立审核人名单判定**：`pipeline_admin` 若不在审核人名单内，不可核准或驳回任何申请单；仅 `super_admin` 保留应急兜底审核能力。
   - **严格禁止自审**：任何账号（含 `super_admin`）均不可审批本人发起的申请单（`applicant_id == current_user_id` 一律返回 `403`）。
   - 独立审核人名单同时接管 `repo_create`（新建代码仓）与 `protected_branch`（保护分支）两类审批单。
   - 支持**全局（`global`）**以及按**产品（`product`）/ 子系统（`subsystem`）/ 被管代码组（`managed_group`）**维度的作用域分流配置。
2. **代码仓创建强制绑定架构元素**：
   - 统一收口建仓入口：**下线 `POST /api/managed-repos` 管理员直建接口**，所有新代码仓一律通过审批制创建。
   - 强制纳管 CodeBench：`repo_create` 申请单强制 `sync_to_bench = true`，前端改为不可取消的锁定说明，后端拦截 `sync_to_bench = false`。
   - **先建架构、后申建仓（仅支持 `existing` 模式）**：
     - 不允许在建仓申请时同步新建架构元素，必须先在「架构元素管理（`/admin/teams/architecture`）」创建节点后再申请建仓；前端提供「刷新列表」与新标签页跳转链接以保留当前表单输入。
     - 绑定规则：采用**树状选择父级架构元素（子系统 / 功能组）+ 直接下级单表勾选与行内编辑代码路径（Path）**；表格仅展示所选节点的直接下一级（仅一级），选择 1~20 个未绑仓且无在途审批占用的 `group`（功能组）或 `module`（功能模块）节点（支持 Monorepo 单仓多模块），必须归属同一个子系统并自动反推锁定 `subsystem_id`。
     - **父子互斥校验**：同一代码仓不允许同时勾选某功能组及其下属功能模块/子组，前后端及 `code-bench` 同步端均强校验拦截。
     - 候选列表返回已绑仓节点关联的 `repo_name`，便于取消「仅看可绑定」时快速识别占用归属。
3. **跨服务权限穿透与可靠性保障**：
   - 非 admin 审核人核准申请单后，`code-pipeline` 调用 `code-bench` 的 `POST /api/repos/sync-from-managed` 时**严禁透传审核人 Token**，必须使用内部服务 JWT（含 `pipeline_admin` 角色），从根源避免 `403`。
   - `code-bench` 在单个数据库事务内原子执行 `repositories` Upsert + `architecture_elements` 绑定/新建，禁止 `code-pipeline` 越权直写共享表 `architecture_elements` / `repositories`。

---

## 2. 数据模型设计

### 2.1 新增业务表：`pipeline_approval_reviewers`（遵循 ADR-01 前缀）

```sql
CREATE TABLE pipeline_approval_reviewers (
    id            BIGSERIAL PRIMARY KEY,
    user_id       BIGINT NOT NULL,
    approval_type VARCHAR(30) NOT NULL DEFAULT 'all',    -- 'all' | 'repo_create' | 'protected_branch'
    scope_type    VARCHAR(30) NOT NULL DEFAULT 'global', -- 'global' | 'product' | 'subsystem' | 'managed_group'
    scope_id      BIGINT NOT NULL DEFAULT 0,             -- global 时固定为 0
    is_active     BOOLEAN NOT NULL DEFAULT TRUE,
    remark        VARCHAR(255) NOT NULL DEFAULT '',
    created_by    BIGINT NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX idx_reviewer_scope ON pipeline_approval_reviewers (user_id, approval_type, scope_type, scope_id);
```

### 2.2 存量表增量扩展：`managed_repo_approvals`（表名锁定不变）

新增以下可空/带默认值列，保证现网零停机平滑 `AutoMigrate`：

| 字段 | 类型 | 说明 |
| :--- | :--- | :--- |
| `arch_bind_mode` | `varchar(20)` | 固定 `"existing"`（历史老数据为空；已下线 `"create"`） |
| `arch_bindings` | `jsonb` | `existing` 模式明细：`[{element_id, subdirectory, path_snapshot, identifier, name_cn, type, fd_code}]` |
| `arch_create_spec` | `jsonb` | 历史兼容列（保留列定义，不再写入或消费） |
| `bench_repo_id` | `bigint` (nullable) | `code-bench` `repositories.id` 落地回写值 |
| `bound_arch_element_ids` | `jsonb` | 实际绑定/创建的 `architecture_elements.id` 数组 |
| `provision_status` | `varchar(20)` | `""` \| `"running"` \| `"completed"` \| `"partial_failed"` |
| `provision_error` | `text` | 同步/绑定失败错误详情（用于展示与重试） |

---

## 3. 状态机与跨服务协同流转

### 3.1 审批单状态流转

```mermaid
stateDiagram-v2
    [*] --> pending: 提交申请 (前置校验 + 占位)
    pending --> withdrawn: 申请人撤回 (释放占位)
    pending --> rejected: 审核人驳回 (必须填理由)
    pending --> approving: 审核人点击通过 (乐观锁防并发)
    approving --> pending: 落地前复检失败 / 远程建仓失败 (回滚可重审)
    approving --> approved: 远程建仓与本地落库完成
```

### 3.2 `repo_create` 跨服务核准时序

```mermaid
sequenceDiagram
    participant R as 独立审核人
    participant P as code-pipeline
    participant G as CodeHub
    participant B as code-bench (单事务)

    R->>P: POST /api/managed-approvals/:id/approve
    P->>P: 1. 校验审核人权限 (含作用域与禁止自审)
    P->>P: 2. 乐观锁 pending -> approving (并发冲突返 409)
    P->>P: 3. 复检组/重名/架构节点未抢占
    P->>G: 4. CreateRemoteRepo + Webhook + Settings
    P->>P: 5. 落库 managed_repositories (sync_to_bench=true) & 写回 approval.repo_id
    P->>B: 6. 内部服务 JWT 调用 POST /api/repos/sync-from-managed (带 arch_binding)
    B->>B: 事务内 Upsert repositories + 绑定/新建 architecture_elements
    B-->>P: 返回 bench_repo_id & bound_arch_element_ids
    alt Step 6 成功
        P->>P: status=approved, provision_status=completed
    else Step 6 失败
        P->>P: status=approved, provision_status=partial_failed + 记录错误
        Note over R,P: 前端展示“重试同步与架构绑定”，调用 retry-provision 跳过 Step 4 幂等重跑 Step 6
    end
```

---

## 4. 校验与防并发占位策略

1. **提单前置校验（`repo_create`）**：
   - 代码组存在且未隐藏；仓库名符合 `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`；组内无同名仓库且无在途（`pending`/`approving` 或 `partial_failed`）同名申请。
   - `department_id` 必填且有效；`owner_id` 默认申请人并校验存在；`sync_to_bench` 禁止为 `false`。
   - `existing` 模式（唯一支持）：选 1~20 个节点，均为 `group`/`module`，`repo_id` 必须为空，未被其他在途审批单占用，全部属于同一个 `subsystem` 且不存在父子包含关系；自动填充 `approval.subsystem_id`。若请求传入 `arch_bind_mode = "create"`，后端直接返回 `400` 拒绝。
2. **撤回与占位释放**：
   - 仅申请人本人可对 `pending` 单据执行 `withdraw`，乐观锁转为 `withdrawn` 后立即释放仓库名与架构节点占位。
3. **审批权限判定优先级**：
   - `status != "pending"` -> 不可审。
   - `applicant_id == current_user_id` -> 不可审（禁止自审）。
   - `user.IsSuperAdmin()` -> 允许（应急兜底）。
   - 匹配 `pipeline_approval_reviewers`（`is_active = true` 且 `approval_type IN ('all', approval.Type)` 且作用域覆盖该单据）-> 允许；否则拒绝（`403`）。
