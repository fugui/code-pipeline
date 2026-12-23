# CodePipeline 系统模板占位符 (Template Placeholders) 配置指南 📖

在 `code-pipeline` 系统中，涉及与远程 Git 托管平台（如 CodeHub/GitLab）及底层流水线引擎交互的许多 HTTP 接口，其请求体（Request Body）与请求 URL 均支持基于模板占位符的动态替换。

本文档汇总并详细说明系统当前支持的所有模板占位符及其使用规范。

---

## 目录
1. [远程 Git 平台 (CodeHub) 占位符](#1-远程-git-平台-codehub-占位符)
   - [创建代码仓 (Create Repo)](#11-创建代码仓-create_repo_body)
   - [创建分支 (Create Branch)](#12-创建分支-create_branch_body)
   - [分支保护配置 (Configure Protection)](#13-分支保护配置-configure_protection_body)
   - [成员权限控制 (Configure ACL)](#14-成员权限控制-configure_acl_body)
   - [URL 动态拼接参数](#15-url-动态拼接参数)
2. [流水线系统 (Pipeline System) 占位符](#2-流水线系统-pipeline-system-占位符)
   - [创建执行方案 (Create Execution Scheme)](#21-创建执行方案-create_execution_scheme_body)
   - [合并请求绑定 (Create MR Binding)](#22-合并请求绑定-create_mr_binding_body)
   - [创建代码检查任务 (Create Checker Task)](#23-创建代码检查任务-create_checker_task_body)
   - [创建每日/定时构建 (Create Execution Plan)](#24-创建每日定时构建-create_execution_plan_body)
   - [Webhook 注册 (Create Webhook)](#25-webhook-注册-create_webhook_body)
   - [代码仓设置更新 (Update Repo Settings)](#26-代码仓设置更新-update_repo_settings_body)
3. [模板使用最佳实践与底层机制](#3-模板使用最佳实践与底层机制)

---

## 1. 远程 Git 平台 (CodeHub) 占位符

### 1.1 创建代码仓 (`create_repo_body`)
对应配置项：`codehub.create_repo_body`

| 占位符 | 数据类型 | 说明 / 填充格式 | 示例值 |
| :--- | :--- | :--- | :--- |
| `{REPO_NAME}` | String | 用户申领或创建的代码仓名称 | `"my-backend-service"` |
| `{GROUP_PATH}` | String | 代码仓所属托管组的完整路径（兼容保留，建仓请求体仅需传 `namespace_id`） | `"tech/infra"` |
| `{GROUP_ID}` | Number | 代码仓所属托管组在平台的唯一数字 ID（模板中请勿加双引号） | `100` |
| `{NAMESPACE_ID}` | Number | `{GROUP_ID}` 别名，代码仓所属命名空间唯一数字 ID | `100` |
| `{TAG_LIST}` | String Array | 格式化后的标签切片项。系统会自动去重并追加系统标识 `"CodeShield"`。在 JSON 中直接写在 `[{TAG_LIST}]` 内 | `"tag1","tag2","CodeShield"` |
| `{DESCRIPTION}` | String | 申请单或创建请求填写的仓库详细描述说明（系统自动执行 JSON 字符串转义） | `"核心鉴权与流水线服务"` |

**示例模板：**
```yaml
codehub:
  create_repo_body: |
    {
      "name": "{REPO_NAME}",
      "namespace_id": {GROUP_ID},
      "tag_list": [{TAG_LIST}],
      "description": "{DESCRIPTION}",
      "visibility": "private"
    }
```
*替换后的实际 HTTP Request Body 例示：*
```json
{
  "name": "my-backend-service",
  "namespace_id": 100,
  "tag_list": ["microservice", "go", "CodeShield"],
  "description": "核心鉴权与流水线服务",
  "visibility": "private"
}
```
> 注：客户端在发送 `POST /projects` 前会自动将 `namespace_id` 归一化为整数并移除多余的 `namespace_path` 字段，以兼容历史配置模板。

---

### 1.2 创建分支 (`create_branch_body`)
对应配置项：`codehub.create_branch_body`

| 占位符 | 数据类型 | 说明 | 示例值 |
| :--- | :--- | :--- | :--- |
| `{BRANCH_NAME}` | String | 准备新创建的目标分支名称 | `"feature/v1.0-auth"` |
| `{SOURCE_REF}` | String | 衍生出新分支的基线分支名或 Commit Hash | `"master"` |

**示例模板：**
```json
{
  "branch_name": "{BRANCH_NAME}",
  "ref": "{SOURCE_REF}"
}
```

---

### 1.3 分支保护配置 (`configure_protection_body`)
对应配置项：`codehub.configure_protection_body`

| 占位符 | 数据类型 | 说明 | 示例值 |
| :--- | :--- | :--- | :--- |
| `{BRANCH_PATTERN}` | String | 受保护分支的匹配规则/分支名称 | `"master"` 或 `"feature-*"` |

**示例模板：**
```json
{
  "name": "{BRANCH_PATTERN}"
}
```
> 注：CodeHub `POST /protected_branches` 仅建空规则（角色字段会被静默忽略），角色等级由客户端第二步自动调用 `PUT /repository/branches/protect`（读取 `codehub.protect_push_levels` / `codehub.protect_merge_levels` 并以 `access_level_string` 对象格式写入）。

---

### 1.4 成员权限控制 (`configure_acl_body`)
对应配置项：`codehub.configure_acl_body`

| 占位符 | 数据类型 | 说明 | 示例值 |
| :--- | :--- | :--- | :--- |
| `{PRINCIPAL_TYPE}` | String | 权限主体类型 | `"user"` / `"group"` |
| `{PRINCIPAL_ID}` | String/Number | 成员或用户组的唯一标识 ID | `"1001"` |
| `{ACCESS_LEVEL}` | Number | 平台的权限级别数字 | `30` (Developer), `40` (Maintainer) |

**示例模板：**
```json
{
  "principal_type": "{PRINCIPAL_TYPE}",
  "principal_id": "{PRINCIPAL_ID}",
  "access_level": {ACCESS_LEVEL}
}
```

---

### 1.5 URL 动态拼接参数
针对以 `_url` 结尾的可选覆写配置（如 `codehub.get_mrs_url`、`codehub.get_webhooks_url` 等，留空均默认从 `codehub.base_url` 自动派生）：

| 占位符 | 说明 | 适用配置项举例 |
| :--- | :--- | :--- |
| `{REPO_ID}` | 代码仓远程项目 ID | `http://.../projects/{REPO_ID}/merge_requests` |
| `{PROJECT_ID}` | 兼容使用的仓库项目 ID 别名 | `http://.../projects/{PROJECT_ID}/hooks` |

---

## 2. 流水线系统 (Pipeline System) 占位符

### 2.1 创建执行方案 (`create_execution_scheme_body`)
对应配置项：`pipeline_system.create_execution_scheme_body`

| 占位符 | 说明 |
| :--- | :--- |
| `{SCHEME_NAME}` / `{NAME}` | 执行方案命名 |
| `{PIPELINE_ID}` | 绑定的底层流水线模板 ID |
| `{USER_EMAIL}` / `{CREATOR}` | 操作人邮箱或工号标识 |
| `{CUSTOM_ATTRIBUTES}` | 转义后的自定义参数结构体 JSON |

---

### 2.2 合并请求绑定 (`create_mr_binding_body`)
对应配置项：`pipeline_system.create_mr_binding_body`

| 占位符 | 说明 |
| :--- | :--- |
| `{NAME}` | 合并请求绑定名称/执行方案名称 |
| `{PIPELINE_ID}` | 底层流水线 ID |
| `{SCHEME_ID}` | 执行方案 ID |
| `{REPO_URL}` | 关联的代码仓克隆 URL |
| `{BRANCHES}` | 触发 MR 检查的目标分支集合 |
| `{BRANCH_FUZZY}` | 是否包含通配符模糊匹配（包含 `*` 或 `?` 时为 `true`，否则为 `false`） |
| `{CREDENTIAL_ID}` | 代码仓访问凭据 ID |
| `{CUSTOM_ATTRIBUTES}` | 扩展控制属性 |

---

### 2.3 创建代码检查任务 (`create_checker_task_body`)
对应配置项：`pipeline_system.create_checker_task_body`

| 占位符 | 说明 |
| :--- | :--- |
| `{REPO_URL}` | 代码仓克隆 URL |
| `{REPO_BRANCH}` | 触发检测的目标分支 |
| `{TASK_NAME}` / `{NAME}` | 代码检查任务名称 |
| `{RULE_SETS}` | 规则集映射 JSON |

---

### 2.4 创建每日/定时构建 (`create_execution_plan_body`)
对应配置项：`pipeline_system.create_execution_plan_body`

| 占位符 | 说明 |
| :--- | :--- |
| `{NAME}` / `{PIPELINE_NAME}` | 定时构建计划名称 / 所属流水线名称 |
| `{PIPELINE_ID}` | 流水线 ID |
| `{SCHEME_ID}` | 执行方案 ID |
| `{DAILY_BUILD_TIME}` / `{TIME}` | 定时构建的触发时间表达式（如 `"02:00"`） |
| `{STOP_TIME}` | 定时构建的结束/停止时间表达式（基于触发时间增加 2 小时，如 `"04:00"`） |
| `{EMPLOYEE_ID}` | 操作员工工号/用户 ID（默认为 `"system"`） |
| `{SERVICE_ID}` | 所属服务 ID |
| `{WORKSPACE_ID}` | 所属工作区 ID |

---

### 2.5 Webhook 注册 (`create_webhook_body`)
对应配置项：`pipeline_system.create_webhook_body`

| 占位符 | 说明 |
| :--- | :--- |
| `{WEBHOOK_URL}` | 本系统接收 Webhook 事件的回调地址 |
| `{REPO_ID}` / `{PROJECT_ID}` | 代码仓远程项目 ID |

---

### 2.6 代码仓设置更新 (`update_repo_settings_body`)
对应配置项：`pipeline_system.update_repo_settings_body`

| 占位符 | 说明 |
| :--- | :--- |
| `{REPO_ID}` / `{PROJECT_ID}` | 代码仓远程项目 ID |

---

## 3. 模板使用最佳实践与底层机制

1. **类型匹配与语法校验**：
   - 系统底层引入 `utils.RenderJSONTemplate` 统一管理模板渲染。所有替换后的模板会自动反序列化解析并进行 JSON 语法合法性校验。
   - 字符串类型占位符（如 `{REPO_NAME}`, `{GROUP_PATH}`, `{DESCRIPTION}`），在 JSON 模板中必须加双引号：`"{REPO_NAME}"`。
   - 数字与对象/数组类型占位符（如 `{GROUP_ID}`, `{ACCESS_LEVEL}`, `{TAG_LIST}`）：
     - 数字类型直接保留裸值：`"group_id": {GROUP_ID}` 或 `"{GROUP_ID}"`。
     - 数组类型用方括号包裹：`"tag_list": [{TAG_LIST}]`。若 `tags` 为空，系统替换为 `""` 后将自动规整为合法的 JSON 空数组 `[]`；若带有标签，则替换为 `["tag1", "tag2", "CodeShield"]`。

2. **全局通用系统占位符**：
   - `{CURRENT_TIME}`：系统所有配置模板均由 `utils.ReplacePlaceholders` 自动支持 `{CURRENT_TIME}` 占位符，统一替换为当前系统时间格式字符串（格式例如 `"2026-08-08 07:10:00"`）。

3. **热更新与动态调整**：
   - 修改 `config.yaml` 中的模板后，无需重启 Go 核心服务，可通过系统配置重载或新触发请求即刻生效。
