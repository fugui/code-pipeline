# CodeHub API 全量切换：网页 BFF → APIG 网关

- **日期**：2026-12-04
- **背景**：现网运行（仓库管控大盘合规诊断）暴露 `webhook_registered` 采集异常（`invalid character '<' looking for beginning of value`）与 `merge_gate_registered` 配置缺失。根因是部分调用仍走网页 BFF 通道，该通道只认网页 SSO 会话，服务账号 token 一律 `302 → uniportal` 登录页（HTML），导致 JSON 解析失败。经全量盘点，决定将所有 CodeHub API 统一收敛到服务账号可用的 APIG 网关（`repo-api /api/v4`）。
- **关联文档**：[05-repo-compliance-and-remediation-api.md](file:///home/fugui/codes/code-pipeline/docs/03-api/05-repo-compliance-and-remediation-api.md)、[03-template-placeholders.md](file:///home/fugui/codes/code-pipeline/docs/03-api/03-template-placeholders.md)

---

## 一、通道盘点结论

| 主机 | 性质 | 鉴权 | 结论 |
| :--- | :--- | :--- | :--- |
| `repo-api.example.com/api/v4` | APIG 正式网关 | `X-Apig-AppCode` + `private-token`（服务账号可用） | ✅ 目标通道 |
| `repo-bff.example.com/codehub/v1` | 网页 BFF | 网页 SSO 会话；服务账号一律 302 → uniportal（HTML） | ❌ 全部迁出 |
| `codearts.example.com` | Pipeline/CodeCheck 域 | 各自体系 | 不涉及 |

**已在 APIG 上、无需改动**（`services/clients/codehub/` 全部方法基于 `codehub.base_url`）：组/子群/项目列表（分页）、`/projects/{id}` 详情与 PUT 安全属性、`merge_requests/setting` GET/PUT、`protected_branches` GET/POST/DELETE、`repository/branches/protect` PUT、`repository/branches` 列表/建/删、`members(/all)`、`mr_verify_services` CRUD、`get_mrs_url`（`isource/merge_requests`）。

## 二、官方 Webhook API 文档对照（`GET /projects/:id/hooks`）

1. 响应为**裸数组**，元素含 `id`/`url`/`name`/`token_type`/`build_hook` 等 —— 与 `CheckWebhookRegistered` 的解析结构（只取 `id`+`url`）完全匹配，**解析代码无需改动**；
2. 分页参数 `page`/`per_page`（默认 20）—— 代码用 `q.Set` 自行覆盖（100/页），`api/v4` 实测返回 `x-next-page` 头（无下一页为空），与现有翻页逻辑兼容；URL 模板中原有的 `?page=1&per_page=50` 会被代码覆盖，已移除避免误导；
3. `create_webhook_body` 模板字段与官方响应字段族一致（`token` 响应为 `null`/明文字段，现有代码不解析不存储）。

## 三、修改内容

### 3.1 配置层（`config.yaml` / `config.yaml.example`）

| 配置项 | 修改 |
| :--- | :--- |
| `pipeline_system.get_webhooks_url` | 切换至 APIG 网关 `.../api/v4/projects/{REPO_ID}/hooks`（去掉会被覆盖的 query 串） |
| `pipeline_system.create_webhook_url` | 切换至 APIG 网关 `.../api/v4/projects/{REPO_ID}/hooks` |
| `pipeline_system.update_repo_settings_url` | 切换至 APIG 网关单数路径 `.../api/v4/projects/{REPO_ID}/merge_requests/setting` |
| `codehub.configure_protection_body` | 精简为两步建规第一步 `{"name":"{BRANCH_PATTERN}"}`（旧字段全部被 POST 静默忽略） |

> 说明：`config.yaml.example` 中默认保留本地 `gitlab-proxy` 地址，生产部署请在 `config.yaml`（不入库）中将上述三个 URL 指向生产 `repo-api` APIG 网关。

### 3.2 代码层

1. **pipeline 客户端注入并合并 CodeHub 鉴权头**（`services/clients/pipeline/`）：
   - 合规引擎与修复流程调 `CheckWebhookRegistered` / `RegisterWebhook` 时传入 `headers=nil`，而前端 UI 入口（`handlers/repo.go`、`handlers/managed_approval.go`）经 `prepareRequestHeaders(c)` 传入非 nil 的 `Cookie` / `x-requested-with` map；APIG 网关缺少 `X-Apig-AppCode` + `private-token` 会直接返回 `401 APIG.0303`。
   - 方案：`HTTPClient` 增加 `codehubHeaders` 字段与 `SetCodeHubHeaders` 注入口（镜像 `SetCodeHubRateLimiter` 模式），`container.go` 注入 `cfg.CodeHub.Headers`。`resolveCodeHubHeaders` 以 `codehubHeaders` 为基底，再合并调用方显式传入的非空白请求头（按小写键去重覆盖），保证无论是后台 `nil` 调用还是前端透传调用均携带 APIG 鉴权头。
2. **修复 `UpdateProtectedBranch` 顶层字段 bug**（`services/clients/codehub/branch.go`）：
   - 现网 A/B 对照实验证实，顶层 `push_access_levels` / `merge_access_levels` 会被服务端**部分误解**（push 角色不生效、merge 角色被清乱）；正确格式为 `access_level_string: {"push_access_levels": "...", "merge_access_levels": "..."}` 对象包裹。
   - 已移除未使用的字符串字段 `AccessLevelString`，改为统一输出 `access_level_string` 对象（调用方接口 `UpdateProtectedBranchInput` 不变）；并同步更新 `gitlab-proxy/proxy.go` 同构支持对象格式。
3. **`ConfigureBranchProtection` 改两步建规**：
   - `POST /protected_branches`（建空规则，409 `CH.00404001` 容忍）→ 复用 `UpdateProtectedBranch` 调用 `PUT /repository/branches/protect`（以 `access_level_string` 写角色，等级取 `protect_push_levels` / `protect_merge_levels`，默认 `""` / `"35,40,50"`，并清空 `push_user=""`）。旧模板建出的「所有人无权限」空规则问题就此修复。

### 3.3 不在本次范围

- `pipeline_system.merge_gate_callback_url` 缺配：需运维提供正式回调地址后补充（回调服务必须实现 `/verify` 探活端点，否则启用 Merge Gate 被 CodeHub `422 CH.00405174` 拒绝）；代码已正确降级为 `unknown`。

## 四、实测依据（现网测试仓实测，全部探测已还原基线）

| 实验 | 结果 |
| :--- | :--- |
| `GET /api/v4/projects/{id}/hooks`（服务账号） | ✅ 200，裸数组含 `id`/`url`，`x-next-page` 兼容翻页 |
| `GET /api/v4/.../hooks`（无鉴权头） | ❌ 401 `APIG.0303` |
| `PUT .../branches/protect` 顶层 `push_access_levels`/`merge_access_levels` | 🔴 push 角色不生效、merge 角色被清乱（坏写法） |
| `PUT .../branches/protect` `access_level_string` 对象包裹 | ✅ 角色实时生效，与实测结论一致 |
| `POST /api/v4/projects/{id}/hooks`（`create_webhook_body` 模板） | ✅ 201，DELETE 204 清理 |
| 基线还原 | ✅ 默认分支：push `""`、merge `50,40,35`；webhook 仅保留基线配置 |

## 五、切换后验证清单

1. 测试仓验证 3 个新 URL（GET 200 / POST 201 / PUT 200）；
2. 重启服务后观察合规大盘：`webhook_registered` 应恢复四态正常（`merge_gate_registered` 需待 `merge_gate_callback_url` 补配）；
3. 用一台无 webhook 的仓执行「一键合格」，验证 `RegisterWebhook` 全链路（含内部连带的 `UpdateRepoSettings`）；
4. 新建仓与建分支流程验证保护分支规则带正确角色（两步建规）。
