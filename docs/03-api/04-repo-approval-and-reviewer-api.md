# 代码仓审批与审核人配置 HTTP API 契约 (`04-repo-approval-and-reviewer-api`)

本文档定义 `code-bench` 与 `code-pipeline` 在代码仓创建审批、独立审核人员配置及架构元素强制绑定场景下的完整 HTTP 接口契约。

---

## 1. `code-bench` 内部同步接口扩展

### `POST /api/repos/sync-from-managed`

鉴权：`RequireAdmin(RoleBenchAdmin, RolePipelineAdmin)`（由 `code-pipeline` 使用内部服务 JWT 发起调用）。

#### 请求体 `items[]` 增量字段（向后兼容）

```json
{
  "items": [
    {
      "project_id": "3001",
      "name": "auth-service",
      "url": "git@example.com:org/app/auth-service.git",
      "http_url": "https://example.com/org/app/auth-service.git",
      "branch": "main",
      "owner_id": 12,
      "department_id": 3,
      "subsystem_id": 8,
      "related_members": [],
      "managed_group_path": "org/app",
      "is_archived": false,
      "is_active": true,
      "arch_binding": {
        "mode": "existing",
        "bindings": [
          {
            "element_id": 105,
            "subdirectory": "services/auth"
          }
        ]
      }
    }
  ]
}
```

`arch_binding` 仅支持 `mode: "existing"`（传入 `"create"` 等其他值时返回 `action = "error"` 并整体回滚仓库变更）。

#### 响应体 `results[]` 增量字段

```json
{
  "results": [
    {
      "project_id": "3001",
      "bench_repo_id": 42,
      "action": "created",
      "bound_arch_element_ids": [105]
    }
  ],
  "summary": { "created": 1, "updated": 0, "conflict": 0, "error": 0 }
}
```

事务语义：传入 `arch_binding` 时，台账 Upsert 与架构元素绑定在单数据库事务中执行；任一步失败（节点已绑其他仓、存在父子包含冲突、节点不存在或绑定模式非 `existing` 等）整体回滚 `repositories` 变更并返回 `action = "conflict"` 或 `"error"`。

---

## 2. `code-pipeline` 架构树与审批流接口

### 2.1 架构元素树（全员只读）

| 方法 | 路径 | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/managed-repos/arch-tree` | 登录全员 | 返回 `architecture_elements` 全量节点，附带 `full_path`、`product_id`、`subsystem_id`、`repo_name`（已绑仓名称）、`pending_approval_id`（在途审批占用标识） |
| `GET` | `/api/managed-repos/check-name` | 登录全员 | 查询 `?group_id=&name=` 是否已存在同名代码仓（大小写不敏感）及同组在途建仓单；返回 `{exists_in_group, existing_repo?, other_group_matches?, pending_approval_id?}` |

### 2.2 审批能力与单据操作

| 方法 | 路径 | 权限 | 审计 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/managed-approvals/capabilities` | 登录全员 | 只读 | 返回 `{is_reviewer, is_super_admin, can_manage_reviewers, pending_review_count, review_rules}` |
| `GET` | `/api/managed-approvals` | 登录全员 | 只读 | 支持 `?status=&type=&view=pending_my_review\|mine\|all`；每条单据附带 `can_review`、`can_withdraw`、`can_retry_provision` |
| `POST` | `/api/managed-approvals` | 登录全员 | P1 | 提交建仓（`repo_create`）、存量仓架构绑定（`arch_bind`）或保护分支（`protected_branch`）审批；`repo_create` 与 `arch_bind` 均强制校验仅允许 `existing` 已有节点（拒收 `create`）、同子系统、父子互斥、累计 ≤ 20 与跨单据占位冲突 |
| `POST` | `/api/managed-approvals/:id/withdraw` | 申请人本人 | P1 | 撤回 `pending` 申请单，状态转为 `withdrawn`，释放占位 |
| `POST` | `/api/managed-approvals/:id/approve` | 独立审核人或 `super_admin`（允许具备权限者自审） | P1 | 乐观锁流转并自动建仓/Sync+绑定架构元素（`arch_bind` 自动置 `sync_to_bench=true`、回填 `subsystem_id`/缺失元数据并同步 CodeBench 绑定）；`code-bench` 同步失败时进入 `approved + partial_failed` |
| `POST` | `/api/managed-approvals/:id/reject` | 独立审核人或 `super_admin`（允许具备权限者自审） | P1 | 必须提供非空 `comment` 驳回理由 |
| `POST` | `/api/managed-approvals/:id/retry-provision` | 审核人 / `pipeline_admin` / `super_admin` | P1 | 对 `partial_failed` 的已核准 `repo_create` / `arch_bind` 单据跳过远程建仓，幂等重试 `code-bench` 同步与架构绑定 |

### 2.3 审核人员配置接口（管理员专属）

路由守卫：`commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin)`（放行 `pipeline_admin` 与 `super_admin`）。

| 方法 | 路径 | 审计 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/managed-approvals/reviewers` | 只读 | 查询审核人配置列表（支持 `?approval_type=&scope_type=&active_only=`），回填 `scope_name` |
| `POST` | `/api/managed-approvals/reviewers` | P1 | 新增审核人配置（唯一键冲突返 `409`） |
| `PUT` | `/api/managed-approvals/reviewers/:id` | P1 | 修改审核类型、作用域、启用状态或备注 |
| `DELETE` | `/api/managed-approvals/reviewers/:id` | P1 | 删除审核人配置记录 |

---

## 3. 下线路由清单

| 方法 | 路径 | 变更说明 |
| :--- | :--- | :--- |
| `POST` | `/api/managed-repos` | **已下线（返回 404）**。代码仓创建统一收口至 `POST /api/managed-approvals` 审批流 |
| `POST` | `/api/managed-repos/onboard-bench` | **已下线（返回 404）**。存量代码仓取消裸纳管入口，统一通过 `arch_bind` 审批流绑定架构模块后自动纳管 |

补充说明：`GET /api/managed-repos/linkage-summary` 每项返回新增可选字段 `pending_arch_bind_approval_id`，用于标识该仓当前在途 `arch_bind` 审批单 ID。
