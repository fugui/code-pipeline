# gitlab-proxy（CodeHub → GitLab v4 本地转换代理）

轻量级本地协议转换代理，用于在开发环境将 `code-pipeline` 透明对接到 `gitlab.com`（或自建 GitLab CE）进行集成测试，无需修改 `code-pipeline` 生产代码。

## 架构说明

```text
code-pipeline (:8082)
      │  (沿用 CodeHub / Webhook 契约，零侵入)
      ▼
gitlab-proxy (:9080)
      │  1. 自动注入 PRIVATE-TOKEN，清理入站 Authorization/Cookie
      │  2. 群组查询剥离 all_available，强制 min_access_level=10（避免搜到公网陌生组）
      │  3. 建仓/分支/保护分支/ACL/仓库设置路径与字段转换
      │  4. 补充 GitLab 缺失的合规默认字段（branch_count、MR settings、Committer 角色）
      │  5. 内网 Webhook 地址本地内存模拟，避免 gitlab.com 拒收内网 IP
      ▼
https://gitlab.com/api/v4
```

## 快速开始

### 1. 准备配置文件

```bash
cd /home/fugui/codes/code-pipeline/gitlab-proxy
cp config.yaml.example config.yaml
# 编辑 config.yaml，填入你的 gitlab_token（config.yaml 已被 .gitignore 忽略）
```

也支持通过环境变量覆写配置：
- `GITLAB_PROXY_TOKEN`：覆盖 `gitlab_token`
- `GITLAB_PROXY_LISTEN`：覆盖 `listen_addr`
- `GITLAB_PROXY_UPSTREAM`：覆盖 `upstream_base_url`

### 2. 构建与启动

```bash
cd /home/fugui/codes/code-pipeline
make gitlab-proxy
./gitlab-proxy/gitlab-proxy -config ./gitlab-proxy/config.yaml
```

健康检查：

```bash
curl -sS http://127.0.0.1:9080/api/health
```

### 3. 对接 `code-pipeline/config.yaml`

将 `code-pipeline/config.yaml` 中的代码托管与仓库 Hook 地址指向 `http://127.0.0.1:9080/api/v1`：

```yaml
pipeline_system:
  get_webhooks_url: "http://127.0.0.1:9080/api/v1/projects/{REPO_ID}/hooks?page=1"
  create_webhook_url: "http://127.0.0.1:9080/api/v1/projects/{REPO_ID}/hooks"
  webhook_callback_url: "http://192.168.56.8:8082/api/webhook"
  update_repo_settings_url: "http://127.0.0.1:9080/api/v1/projects/{REPO_ID}/settings"

codehub:
  base_url: "http://127.0.0.1:9080/api/v1"
  get_mrs_url: "http://127.0.0.1:9080/api/v1/projects/{REPO_ID}/merge_requests"
  get_members_url: "http://127.0.0.1:9080/api/v1/projects/{REPO_ID}/members"
```

## 本地模拟触发 MR Webhook

当开发机处于内网、`gitlab.com` 无法主动回调 `:8082/api/webhook` 时，可调用代理内置调试接口从 GitLab 拉取真实 MR 变更并推送到本地 `code-pipeline`：

```bash
curl -sS -X POST http://127.0.0.1:9080/_debug/trigger-mr-webhook \
  -H "Content-Type: application/json" \
  -d '{"project_id": "<GITLAB_PROJECT_ID>", "mr_iid": 0}'
```

- `mr_iid` 为 `0` 或省略时，自动选取该项目下最新一条处于 `opened` 状态的 MR。

## 安全提示

- 测试用 GitLab Group 与仓库请设为 **Private**，严禁上传公司真实业务代码。
- **严禁** 将真实 `glpat-*` Token 写入 `config.yaml.example`、测试代码或提交到 Git 仓库。
