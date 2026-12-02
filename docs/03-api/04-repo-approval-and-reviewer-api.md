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
            "subdirectory": "services/auth",
            "build_dir": "build/auth"
          }
        ]
      }
    }
  ]
}
```

当 `arch_binding.mode == "create"` 时：

```json
"arch_binding": {
  "mode": "create",
  "create_spec": {
    "parent_id": 8,
    "type": "module",
    "identifier": "MOD_AUTH",
    "name_cn": "认证模块",
    "name_en": "Auth Module",
    "fd_code": "FD0102",
    "subdirectory": "src/auth",
    "build_dir": "build/auth",
    "artifacts": "auth.so:SCH",
    "description": "统一认证模块"
  }
}
```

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

事务语义：传入 `arch_binding` 时，台账 Upsert 与架构元素绑定/新建在单数据库事务中执行；任一步失败（节点已绑其他仓、标识重名、父级非法等）整体回滚 `repositories` 变更并返回 `action = "conflict"` 或 `"error"`。

---

## 2. `code-pipeline` 架构树与审批流接口

### 2.1 架构元素树（全员只读）

| 方法 | 路径 | 权限 | 说明 |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/managed-repos/arch-tree` | 登录全员 | 返回 `architecture_elements` 全量节点，附带 `full_path`、`product_id`、`subsystem_id`、`pending_approval_id`（在途审批占用标识） |

### 2.2 审批能力与单据操作

| 方法 | 路径 | 权限 | 审计 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/managed-approvals/capabilities` | 登录全员 | 只读 | 返回 `{is_reviewer, is_super_admin, can_manage_reviewers, pending_review_count, review_rules}` |
| `GET` | `/api/managed-approvals` | 登录全员 | 只读 | 支持 `?status=&type=&view=pending_my_review\|mine\|all`；每条单据附带 `can_review`、`can_withdraw`、`can_retry_provision` |
| `POST` | `/api/managed-approvals` | 登录全员 | P1 | 提交建仓或保护分支审批；`repo_create` 强制校验 `sync_to_bench!=false`、部门/责任人、架构绑定必填（`existing`/`create`）与占位冲突 |
| `POST` | `/api/managed-approvals/:id/withdraw` | 申请人本人 | P1 | 撤回 `pending` 申请单，状态转为 `withdrawn`，释放占位 |
| `POST` | `/api/managed-approvals/:id/approve` | 独立审核人或 `super_admin`（禁自审） | P1 | 乐观锁流转并自动建仓/Sync+绑定架构元素；`code-bench` 同步失败时进入 `approved + partial_failed` |
| `POST` | `/api/managed-approvals/:id/reject` | 独立审核人或 `super_admin`（禁自审） | P1 | 必须提供非空 `comment` 驳回理由 |
| `POST` | `/api/managed-approvals/:id/retry-provision` | 审核人 / `pipeline_admin` / `super_admin` | P1 | 对 `partial_failed` 建仓单跳过远程建仓，幂等重试 `code-bench` 同步与架构绑定 |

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
