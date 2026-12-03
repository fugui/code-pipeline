package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"code-pipeline/utils"
)

const maxProxyBodyBytes = 16 << 20 // 16 MiB 单次请求/响应上限

// Proxy 实现 CodeHub 到 GitLab v4 OpenAPI 的轻量协议转换代理。
type Proxy struct {
	cfg          *Config
	upstreamURL  *url.URL
	httpClient   *http.Client
	committerSet map[string]bool

	hooksMu    sync.RWMutex
	localHooks map[string][]map[string]interface{}
	nextHookID int64
}

// NewProxy 校验配置并创建 Proxy 实例；若 httpClient 为 nil 则按配置超时构造默认客户端。
func NewProxy(cfg *Config, httpClient *http.Client) (*Proxy, error) {
	if cfg == nil {
		return nil, fmt.Errorf("配置不能为空")
	}
	copied := *cfg
	if err := copied.normalizeAndValidate(); err != nil {
		return nil, err
	}

	parsedUpstream, err := url.Parse(copied.UpstreamBaseURL)
	if err != nil || parsedUpstream.Scheme == "" || parsedUpstream.Host == "" {
		return nil, fmt.Errorf("upstream_base_url 格式非法: %q", copied.UpstreamBaseURL)
	}

	if httpClient == nil {
		httpClient = utils.NewInsecureHTTPClient(copied.Timeout)
	}

	committerSet := make(map[string]bool, len(copied.MockCommitters))
	for _, u := range copied.MockCommitters {
		trimmed := strings.ToLower(strings.TrimSpace(u))
		if trimmed != "" {
			committerSet[trimmed] = true
		}
	}

	return &Proxy{
		cfg:          &copied,
		upstreamURL:  parsedUpstream,
		httpClient:   httpClient,
		committerSet: committerSet,
		localHooks:   make(map[string][]map[string]interface{}),
		nextHookID:   900001,
	}, nil
}

// ServeHTTP 实现 http.Handler，完成路由匹配、协议转换与鉴权转发。
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	escapedPath := r.URL.EscapedPath()
	if escapedPath == "" {
		escapedPath = "/"
	}

	if r.Method == http.MethodGet && (r.URL.Path == "/api/health" || r.URL.Path == "/health") {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"status":   "ok",
			"upstream": p.cfg.UpstreamBaseURL,
		})
		return
	}

	if r.Method == http.MethodPost && r.URL.Path == "/_debug/trigger-mr-webhook" {
		p.handleTriggerMRWebhook(w, r)
		return
	}

	relPath := stripAPIPrefix(escapedPath)
	segs := splitNonEmpty(relPath)

	switch {
	case r.Method == http.MethodGet && len(segs) == 1 && segs[0] == "groups":
		p.handleListGroups(w, r, relPath)
	case r.Method == http.MethodGet && len(segs) == 3 && segs[0] == "groups" && (segs[2] == "subgroups" || segs[2] == "projects"):
		p.handleGroupChildren(w, r, relPath)
	case r.Method == http.MethodPost && len(segs) == 1 && segs[0] == "projects":
		p.handleCreateProject(w, r)
	case r.Method == http.MethodGet && len(segs) == 2 && segs[0] == "projects":
		p.handleGetProject(w, r, segs[1], relPath)
	case r.Method == http.MethodGet && len(segs) == 4 && segs[0] == "projects" && segs[2] == "merge_requests" && segs[3] == "settings":
		p.handleGetMRSettings(w, segs[1])
	case r.Method == http.MethodPost && len(segs) == 3 && segs[0] == "projects" && segs[2] == "branches":
		p.handleCreateBranch(w, r, segs[1])
	case r.Method == http.MethodPost && len(segs) == 3 && segs[0] == "projects" && segs[2] == "protected_branches":
		p.handleProtectBranch(w, r, relPath)
	case r.Method == http.MethodGet && len(segs) == 3 && segs[0] == "projects" && segs[2] == "members":
		p.handleListMembers(w, r, segs[1])
	case r.Method == http.MethodPost && len(segs) == 3 && (segs[0] == "projects" || segs[0] == "groups") && segs[2] == "members":
		p.handleConfigureACL(w, r, relPath)
	case r.Method == http.MethodGet && len(segs) == 3 && segs[0] == "projects" && segs[2] == "merge_requests":
		p.handleListMRs(w, r, relPath)
	case r.Method == http.MethodGet && len(segs) == 3 && segs[0] == "projects" && segs[2] == "hooks":
		p.handleListHooks(w, r, segs[1], relPath)
	case r.Method == http.MethodPost && len(segs) == 3 && segs[0] == "projects" && segs[2] == "hooks":
		p.handleCreateHook(w, r, segs[1], relPath)
	case r.Method == http.MethodPut && len(segs) == 3 && segs[0] == "projects" && segs[2] == "settings":
		p.handleUpdateRepoSettings(w, r, segs[1])
	default:
		p.forwardPassthrough(w, r, relPath)
	}
}

func (p *Proxy) handleListGroups(w http.ResponseWriter, r *http.Request, relPath string) {
	q := r.URL.Query()
	q.Del("all_available")
	q.Set("min_access_level", "10")
	if q.Get("per_page") == "" {
		q.Set("per_page", "100")
	}
	p.forwardWithTransform(w, r, http.MethodGet, relPath, q, nil, nil)
}

func (p *Proxy) handleGroupChildren(w http.ResponseWriter, r *http.Request, relPath string) {
	q := r.URL.Query()
	q.Del("all_available")
	q.Set("min_access_level", "10")
	p.forwardWithTransform(w, r, http.MethodGet, relPath, q, nil, nil)
}

func (p *Proxy) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	bodyMap, rawBody, err := readJSONMap(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}

	if bodyMap != nil {
		if nsID, ok := bodyMap["namespace_id"]; ok {
			if parsed, convErr := toInt64(nsID); convErr == nil && parsed > 0 {
				bodyMap["namespace_id"] = parsed
			}
		}
		delete(bodyMap, "namespace_path")

		if tags, ok := bodyMap["tag_list"]; ok {
			if _, hasTopics := bodyMap["topics"]; !hasTopics {
				bodyMap["topics"] = tags
			}
		}
		if vis, ok := bodyMap["visibility"].(string); !ok || strings.TrimSpace(vis) == "" {
			bodyMap["visibility"] = "private"
		}
		if p.cfg.InitRepoWithReadme {
			if _, exists := bodyMap["initialize_with_readme"]; !exists {
				bodyMap["initialize_with_readme"] = true
			}
		}

		encoded, marshalErr := json.Marshal(bodyMap)
		if marshalErr != nil {
			writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("序列化建仓请求失败: %v", marshalErr))
			return
		}
		rawBody = encoded
	}

	p.forwardWithTransform(w, r, http.MethodPost, "/projects", r.URL.Query(), rawBody, func(status int, respBody []byte) ([]byte, error) {
		if status < 200 || status >= 300 {
			return respBody, nil
		}
		var proj map[string]interface{}
		if err := json.Unmarshal(respBody, &proj); err != nil {
			return respBody, nil
		}
		if v, ok := proj["ssh_url_to_repo"].(string); ok && v != "" {
			if cur, _ := proj["ssh_url"].(string); cur == "" {
				proj["ssh_url"] = v
			}
		}
		if v, ok := proj["http_url_to_repo"].(string); ok && v != "" {
			if cur, _ := proj["http_url"].(string); cur == "" {
				proj["http_url"] = v
			}
		}
		return json.Marshal(proj)
	})
}

func (p *Proxy) handleGetProject(w http.ResponseWriter, r *http.Request, projectID, relPath string) {
	q := r.URL.Query()
	if q.Get("statistics") == "" {
		q.Set("statistics", "true")
	}

	p.forwardWithTransform(w, r, http.MethodGet, relPath, q, nil, func(status int, respBody []byte) ([]byte, error) {
		if status != http.StatusOK {
			return respBody, nil
		}
		var proj map[string]interface{}
		if err := json.Unmarshal(respBody, &proj); err != nil {
			return respBody, nil
		}

		if _, ok := proj["is_kia"]; !ok {
			proj["is_kia"] = p.cfg.MockRepoDefaults.IsKIA
		}
		if cur, _ := proj["security"].(string); cur == "" {
			sec := p.cfg.MockRepoDefaults.Security
			if vis, ok := proj["visibility"].(string); ok && vis != "" {
				sec = vis
			}
			proj["security"] = sec
		}
		if cur, _ := proj["network_type"].(string); cur == "" {
			proj["network_type"] = p.cfg.MockRepoDefaults.NetworkType
		}
		if _, ok := proj["main_repository_language"]; !ok && p.cfg.MockRepoDefaults.MainRepositoryLanguage != "" {
			proj["main_repository_language"] = p.cfg.MockRepoDefaults.MainRepositoryLanguage
		}

		if curCount, _ := toInt64(proj["branch_count"]); curCount <= 0 {
			if count, err := p.fetchBranchCount(r.Context(), projectID); err != nil {
				log.Printf("[gitlab-proxy] 查询项目 %s 分支总数失败（已容错跳过）: %v", projectID, err)
			} else if count > 0 {
				proj["branch_count"] = count
			}
		}

		return json.Marshal(proj)
	})
}

func (p *Proxy) fetchBranchCount(ctx context.Context, projectID string) (int, error) {
	q := url.Values{}
	q.Set("per_page", "1")
	status, headers, _, err := p.doUpstream(ctx, http.MethodGet, "/projects/"+projectID+"/repository/branches", q, nil)
	if err != nil {
		return 0, err
	}
	if status != http.StatusOK {
		return 0, fmt.Errorf("上游返回状态码 %d", status)
	}
	totalStr := strings.TrimSpace(headers.Get("X-Total"))
	if totalStr == "" {
		return 0, nil
	}
	total, err := strconv.Atoi(totalStr)
	if err != nil {
		return 0, fmt.Errorf("解析 X-Total=%q 失败: %w", totalStr, err)
	}
	return total, nil
}

func (p *Proxy) handleGetMRSettings(w http.ResponseWriter, projectID string) {
	rawID, err := url.PathUnescape(projectID)
	if err != nil {
		rawID = projectID
	}

	setting := cloneMap(p.cfg.MockMRSetting)
	if override, ok := p.cfg.MockMRSettingOverrides[rawID]; ok && len(override) > 0 {
		setting = cloneMap(override)
	} else if override, ok := p.cfg.MockMRSettingOverrides[projectID]; ok && len(override) > 0 {
		setting = cloneMap(override)
	}

	if inner, ok := setting["merge_request_setting"].(map[string]interface{}); ok {
		if pid, convErr := strconv.Atoi(rawID); convErr == nil {
			inner["project_id"] = pid
		}
	}

	writeJSON(w, http.StatusOK, setting)
}

func (p *Proxy) handleCreateBranch(w http.ResponseWriter, r *http.Request, projectID string) {
	bodyMap, rawBody, err := readJSONMap(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if bodyMap != nil {
		if _, hasBranch := bodyMap["branch"]; !hasBranch {
			if bn, ok := bodyMap["branch_name"]; ok {
				bodyMap["branch"] = bn
			}
		}
		delete(bodyMap, "branch_name")
		encoded, marshalErr := json.Marshal(bodyMap)
		if marshalErr != nil {
			writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("序列化建分支请求失败: %v", marshalErr))
			return
		}
		rawBody = encoded
	}

	targetPath := fmt.Sprintf("/projects/%s/repository/branches", projectID)
	p.forwardWithTransform(w, r, http.MethodPost, targetPath, r.URL.Query(), rawBody, nil)
}

func (p *Proxy) handleProtectBranch(w http.ResponseWriter, r *http.Request, relPath string) {
	bodyMap, rawBody, err := readJSONMap(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if bodyMap != nil {
		delete(bodyMap, "code_review_required")
		delete(bodyMap, "status_check_required")
		if _, exists := bodyMap["allow_force_push"]; !exists {
			bodyMap["allow_force_push"] = false
		}
		encoded, marshalErr := json.Marshal(bodyMap)
		if marshalErr != nil {
			writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("序列化保护分支请求失败: %v", marshalErr))
			return
		}
		rawBody = encoded
	}

	p.forwardWithTransform(w, r, http.MethodPost, relPath, r.URL.Query(), rawBody, nil)
}

func (p *Proxy) handleListMembers(w http.ResponseWriter, r *http.Request, projectID string) {
	targetPath := fmt.Sprintf("/projects/%s/members/all", projectID)
	p.forwardWithTransform(w, r, http.MethodGet, targetPath, r.URL.Query(), nil, func(status int, respBody []byte) ([]byte, error) {
		if status != http.StatusOK {
			return respBody, nil
		}
		var members []map[string]interface{}
		if err := json.Unmarshal(respBody, &members); err != nil {
			return respBody, nil
		}

		for _, m := range members {
			name, _ := m["name"].(string)
			if curCN, _ := m["name_cn"].(string); curCN == "" && name != "" {
				m["name_cn"] = name
			}

			accessLevel := 30
			if al, convErr := toInt64(m["access_level"]); convErr == nil && al > 0 {
				accessLevel = int(al)
			}

			username, _ := m["username"].(string)
			isCommitter := p.committerSet[strings.ToLower(strings.TrimSpace(username))]
			if existing, ok := m["committer_system_from"].(bool); ok && existing {
				isCommitter = true
			}
			m["committer_system_from"] = isCommitter

			roleName := gitlabRoleName(accessLevel)
			if isCommitter {
				roleName = "Committer"
			}
			if _, hasRoles := m["new_member_roles"]; !hasRoles || isCommitter {
				m["new_member_roles"] = []map[string]interface{}{
					{
						"access_level": accessLevel,
						"expires_at":   m["expires_at"],
						"role_name":    roleName,
						"role_type":    "built-in",
						"type":         "ProjectMember",
					},
				}
			}
		}
		return json.Marshal(members)
	})
}

func (p *Proxy) handleConfigureACL(w http.ResponseWriter, r *http.Request, relPath string) {
	bodyMap, rawBody, err := readJSONMap(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}
	if bodyMap != nil {
		if _, hasUserID := bodyMap["user_id"]; !hasUserID {
			if pidRaw, ok := bodyMap["principal_id"]; ok {
				pidStr := strings.TrimSpace(fmt.Sprint(pidRaw))
				if parsed, parseErr := strconv.ParseInt(pidStr, 10, 64); parseErr == nil && parsed > 0 {
					bodyMap["user_id"] = parsed
				} else if pidStr != "" {
					resolvedID, lookupErr := p.lookupUserIDByUsername(r.Context(), pidStr)
					if lookupErr != nil {
						writeErrorJSON(w, http.StatusNotFound, lookupErr.Error())
						return
					}
					bodyMap["user_id"] = resolvedID
				}
			}
		}
		delete(bodyMap, "principal_type")
		delete(bodyMap, "principal_id")

		encoded, marshalErr := json.Marshal(bodyMap)
		if marshalErr != nil {
			writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("序列化 ACL 请求失败: %v", marshalErr))
			return
		}
		rawBody = encoded
	}

	p.forwardWithTransform(w, r, http.MethodPost, relPath, r.URL.Query(), rawBody, nil)
}

func (p *Proxy) lookupUserIDByUsername(ctx context.Context, username string) (int64, error) {
	q := url.Values{}
	q.Set("username", username)
	status, _, body, err := p.doUpstream(ctx, http.MethodGet, "/users", q, nil)
	if err != nil {
		return 0, fmt.Errorf("查询 GitLab 用户 %q 失败: %w", username, err)
	}
	if status != http.StatusOK {
		return 0, fmt.Errorf("查询 GitLab 用户 %q 返回状态码 %d", username, status)
	}
	var users []struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(body, &users); err != nil {
		return 0, fmt.Errorf("解析 GitLab 用户响应失败: %w", err)
	}
	for _, u := range users {
		if strings.EqualFold(u.Username, username) && u.ID > 0 {
			return u.ID, nil
		}
	}
	if len(users) > 0 && users[0].ID > 0 {
		return users[0].ID, nil
	}
	return 0, fmt.Errorf("未在 GitLab 中找到用户 %q", username)
}

func (p *Proxy) handleListMRs(w http.ResponseWriter, r *http.Request, relPath string) {
	q := r.URL.Query()
	if q.Get("state") == "" {
		q.Set("state", "opened")
	}
	p.forwardWithTransform(w, r, http.MethodGet, relPath, q, nil, nil)
}

func (p *Proxy) handleCreateHook(w http.ResponseWriter, r *http.Request, projectID, relPath string) {
	bodyMap, rawBody, err := readJSONMap(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, err.Error())
		return
	}

	hookURL := ""
	if bodyMap != nil {
		if u, ok := bodyMap["url"].(string); ok && strings.TrimSpace(u) != "" {
			hookURL = strings.TrimSpace(u)
		} else if wu, ok := bodyMap["webhookUrl"].(string); ok && strings.TrimSpace(wu) != "" {
			hookURL = strings.TrimSpace(wu)
			bodyMap["url"] = hookURL
		}
		delete(bodyMap, "webhookUrl")

		if eventsRaw, hasEvents := bodyMap["events"]; hasEvents {
			if events, ok := eventsRaw.([]interface{}); ok {
				for _, ev := range events {
					evStr := strings.ToLower(strings.TrimSpace(fmt.Sprint(ev)))
					if strings.Contains(evStr, "merge_request") {
						bodyMap["merge_requests_events"] = true
					}
					if strings.Contains(evStr, "push") {
						bodyMap["push_events"] = true
					}
				}
			}
			delete(bodyMap, "events")
		}
		if _, exists := bodyMap["merge_requests_events"]; !exists {
			bodyMap["merge_requests_events"] = true
		}
		if _, exists := bodyMap["push_events"]; !exists {
			bodyMap["push_events"] = false
		}
		if _, exists := bodyMap["enable_ssl_verification"]; !exists {
			bodyMap["enable_ssl_verification"] = false
		}

		encoded, marshalErr := json.Marshal(bodyMap)
		if marshalErr != nil {
			writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("序列化 Webhook 请求失败: %v", marshalErr))
			return
		}
		rawBody = encoded
	}

	if p.cfg.MockLocalWebhooks && hookURL != "" && isLocalOrPrivateHost(hookURL) {
		saved := p.saveLocalHook(projectID, hookURL, bodyMap)
		writeJSON(w, http.StatusCreated, saved)
		return
	}

	p.forwardWithTransform(w, r, http.MethodPost, relPath, r.URL.Query(), rawBody, nil)
}

func (p *Proxy) handleListHooks(w http.ResponseWriter, r *http.Request, projectID, relPath string) {
	status, _, upstreamBody, err := p.doUpstream(r.Context(), http.MethodGet, relPath, r.URL.Query(), nil)
	if err != nil {
		writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("请求上游 Webhook 列表失败: %v", err))
		return
	}
	if status != http.StatusOK {
		writeRawJSON(w, status, upstreamBody)
		return
	}

	var hooks []map[string]interface{}
	if len(bytes.TrimSpace(upstreamBody)) > 0 {
		if err := json.Unmarshal(upstreamBody, &hooks); err != nil {
			writeRawJSON(w, status, upstreamBody)
			return
		}
	}

	seen := make(map[string]bool, len(hooks))
	for _, h := range hooks {
		if u, ok := h["url"].(string); ok && u != "" {
			seen[u] = true
		}
	}

	p.hooksMu.RLock()
	localList := p.localHooks[projectID]
	for _, lh := range localList {
		u, _ := lh["url"].(string)
		if u != "" && !seen[u] {
			seen[u] = true
			hooks = append(hooks, cloneMap(lh))
		}
	}
	p.hooksMu.RUnlock()

	if hooks == nil {
		hooks = []map[string]interface{}{}
	}
	writeJSON(w, http.StatusOK, hooks)
}

func (p *Proxy) saveLocalHook(projectID, hookURL string, payload map[string]interface{}) map[string]interface{} {
	p.hooksMu.Lock()
	defer p.hooksMu.Unlock()

	existing := p.localHooks[projectID]
	for _, h := range existing {
		if cur, _ := h["url"].(string); cur == hookURL {
			return cloneMap(h)
		}
	}

	entry := cloneMap(payload)
	entry["id"] = p.nextHookID
	entry["url"] = hookURL
	entry["project_id"] = projectID
	entry["local_mock"] = true
	p.nextHookID++

	p.localHooks[projectID] = append(p.localHooks[projectID], entry)
	return cloneMap(entry)
}

func (p *Proxy) handleUpdateRepoSettings(w http.ResponseWriter, r *http.Request, projectID string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxProxyBodyBytes))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("读取请求体失败: %v", err))
		return
	}
	targetPath := fmt.Sprintf("/projects/%s", projectID)
	p.forwardWithTransform(w, r, http.MethodPut, targetPath, r.URL.Query(), body, nil)
}

func (p *Proxy) handleTriggerMRWebhook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID json.RawMessage `json:"project_id"`
		MRIID     int64           `json:"mr_iid"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxProxyBodyBytes))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("读取请求体失败: %v", err))
		return
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("JSON 格式非法: %v", err))
		return
	}

	projectID := strings.Trim(strings.TrimSpace(string(req.ProjectID)), `"`)
	if projectID == "" || projectID == "null" {
		writeErrorJSON(w, http.StatusBadRequest, "project_id 不能为空")
		return
	}

	escapedPID := url.PathEscape(projectID)
	projStatus, _, projBody, err := p.doUpstream(r.Context(), http.MethodGet, "/projects/"+escapedPID, nil, nil)
	if err != nil || projStatus != http.StatusOK {
		writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("获取项目 %s 详情失败 (status=%d, err=%v)", projectID, projStatus, err))
		return
	}
	var projData struct {
		Name          string `json:"name"`
		HTTPURLToRepo string `json:"http_url_to_repo"`
		WebURL        string `json:"web_url"`
	}
	if err := json.Unmarshal(projBody, &projData); err != nil {
		writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("解析项目详情失败: %v", err))
		return
	}

	mrIID := req.MRIID
	if mrIID <= 0 {
		q := url.Values{}
		q.Set("state", "opened")
		q.Set("per_page", "1")
		listStatus, _, listBody, listErr := p.doUpstream(r.Context(), http.MethodGet, "/projects/"+escapedPID+"/merge_requests", q, nil)
		if listErr != nil || listStatus != http.StatusOK {
			writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("查询项目 %s MR 列表失败 (status=%d, err=%v)", projectID, listStatus, listErr))
			return
		}
		var mrs []struct {
			IID int64 `json:"iid"`
		}
		if err := json.Unmarshal(listBody, &mrs); err != nil || len(mrs) == 0 {
			writeErrorJSON(w, http.StatusNotFound, fmt.Sprintf("项目 %s 下没有处于 opened 状态的 MR", projectID))
			return
		}
		mrIID = mrs[0].IID
	}

	changesPath := fmt.Sprintf("/projects/%s/merge_requests/%d/changes", escapedPID, mrIID)
	mrStatus, _, mrBody, err := p.doUpstream(r.Context(), http.MethodGet, changesPath, nil, nil)
	if err != nil || mrStatus != http.StatusOK {
		writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("获取 MR #%d 详情失败 (status=%d, err=%v)", mrIID, mrStatus, err))
		return
	}

	var mrData struct {
		ID           int64  `json:"id"`
		IID          int64  `json:"iid"`
		Title        string `json:"title"`
		SourceBranch string `json:"source_branch"`
		TargetBranch string `json:"target_branch"`
		State        string `json:"state"`
		WebURL       string `json:"web_url"`
		Author       struct {
			Name     string `json:"name"`
			Username string `json:"username"`
		} `json:"author"`
		Changes []struct {
			OldPath string `json:"old_path"`
			NewPath string `json:"new_path"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(mrBody, &mrData); err != nil {
		writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("解析 MR 变更详情失败: %v", err))
		return
	}

	codeChanges := make([]map[string]string, 0, len(mrData.Changes))
	for _, ch := range mrData.Changes {
		codeChanges = append(codeChanges, map[string]string{
			"old_path": ch.OldPath,
			"new_path": ch.NewPath,
		})
	}

	webhookPayload := map[string]interface{}{
		"object_kind": "merge_request",
		"project": map[string]interface{}{
			"name":         projData.Name,
			"git_http_url": projData.HTTPURLToRepo,
			"http_url":     projData.HTTPURLToRepo,
		},
		"repository": map[string]interface{}{
			"name":     projData.Name,
			"homepage": projData.WebURL,
		},
		"user": map[string]interface{}{
			"name":     mrData.Author.Name,
			"username": mrData.Author.Username,
		},
		"object_attributes": map[string]interface{}{
			"id":            mrData.ID,
			"iid":           mrData.IID,
			"title":         mrData.Title,
			"source_branch": mrData.SourceBranch,
			"target_branch": mrData.TargetBranch,
			"action":        "open",
			"url":           mrData.WebURL,
			"code_changes":  codeChanges,
		},
		"code_changes": codeChanges,
	}

	payloadBytes, err := json.Marshal(webhookPayload)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, fmt.Sprintf("构造 Webhook 载荷失败: %v", err))
		return
	}

	downstreamReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, p.cfg.WebhookTargetURL, bytes.NewReader(payloadBytes))
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, fmt.Sprintf("构造下游请求失败: %v", err))
		return
	}
	downstreamReq.Header.Set("Content-Type", "application/json")
	downstreamReq.Header.Set("X-Event", "Merge Request Hook")

	downstreamResp, err := p.httpClient.Do(downstreamReq)
	if err != nil {
		writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("推送本地 Webhook 失败: %v", err))
		return
	}
	defer func() {
		if closeErr := downstreamResp.Body.Close(); closeErr != nil {
			log.Printf("[gitlab-proxy] 关闭下游 Webhook 响应体失败: %v", closeErr)
		}
	}()

	respBytes, err := io.ReadAll(io.LimitReader(downstreamResp.Body, maxProxyBodyBytes))
	if err != nil {
		writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("读取下游 Webhook 响应失败: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":            "triggered",
		"project_id":        projectID,
		"mr_iid":            mrData.IID,
		"target_url":        p.cfg.WebhookTargetURL,
		"downstream_status": downstreamResp.StatusCode,
		"downstream_body":   string(respBytes),
	})
}

func (p *Proxy) forwardPassthrough(w http.ResponseWriter, r *http.Request, relPath string) {
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, maxProxyBodyBytes))
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, fmt.Sprintf("读取请求体失败: %v", err))
			return
		}
	}
	p.forwardWithTransform(w, r, r.Method, relPath, r.URL.Query(), body, nil)
}

func (p *Proxy) forwardWithTransform(
	w http.ResponseWriter,
	r *http.Request,
	method string,
	relPath string,
	query url.Values,
	reqBody []byte,
	transform func(status int, respBody []byte) ([]byte, error),
) {
	status, respHeaders, respBody, err := p.doUpstream(r.Context(), method, relPath, query, reqBody)
	if err != nil {
		writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("请求上游 GitLab 失败: %v", err))
		return
	}

	if transform != nil {
		transformed, tErr := transform(status, respBody)
		if tErr != nil {
			writeErrorJSON(w, http.StatusBadGateway, fmt.Sprintf("转换上游响应失败: %v", tErr))
			return
		}
		respBody = transformed
	}

	copyResponseHeaders(w.Header(), respHeaders)
	if w.Header().Get("Content-Type") == "" && len(respBody) > 0 {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.WriteHeader(status)
	if len(respBody) > 0 {
		if _, writeErr := w.Write(respBody); writeErr != nil {
			log.Printf("[gitlab-proxy] 写入响应失败: %v", writeErr)
		}
	}
}

func (p *Proxy) doUpstream(ctx context.Context, method, relPath string, query url.Values, body []byte) (int, http.Header, []byte, error) {
	targetURL := p.buildUpstreamURL(relPath, query)
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("PRIVATE-TOKEN", p.cfg.GitLabToken)
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Printf("[gitlab-proxy] 关闭上游响应体失败: %v", closeErr)
		}
	}()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxProxyBodyBytes))
	if err != nil {
		return 0, nil, nil, err
	}
	return resp.StatusCode, resp.Header, respBytes, nil
}

func (p *Proxy) buildUpstreamURL(relPath string, query url.Values) string {
	base := strings.TrimRight(p.cfg.UpstreamBaseURL, "/")
	if !strings.HasPrefix(relPath, "/") {
		relPath = "/" + relPath
	}
	full := base + relPath
	if len(query) > 0 {
		full += "?" + query.Encode()
	}
	return full
}

func stripAPIPrefix(escapedPath string) string {
	for _, prefix := range []string{"/api/v1", "/api/v4"} {
		if escapedPath == prefix {
			return "/"
		}
		if strings.HasPrefix(escapedPath, prefix+"/") {
			return strings.TrimPrefix(escapedPath, prefix)
		}
	}
	return escapedPath
}

func splitNonEmpty(p string) []string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func readJSONMap(r *http.Request) (map[string]interface{}, []byte, error) {
	if r.Body == nil {
		return nil, nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxProxyBodyBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("读取请求体失败: %w", err)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, raw, nil
	}
	var m map[string]interface{}
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return nil, raw, fmt.Errorf("解析请求体 JSON 失败: %w", err)
	}
	return m, raw, nil
}

func toInt64(v interface{}) (int64, error) {
	switch val := v.(type) {
	case float64:
		return int64(val), nil
	case int64:
		return val, nil
	case int:
		return int64(val), nil
	case json.Number:
		return val.Int64()
	case string:
		return strconv.ParseInt(strings.TrimSpace(val), 10, 64)
	default:
		return 0, fmt.Errorf("无法转换为整数: %T", v)
	}
}

func gitlabRoleName(accessLevel int) string {
	switch {
	case accessLevel >= 50:
		return "Owner"
	case accessLevel >= 40:
		return "Maintainer"
	case accessLevel >= 30:
		return "Developer"
	case accessLevel >= 20:
		return "Reporter"
	default:
		return "Guest"
	}
}

func isLocalOrPrivateHost(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()
}

func cloneMap(src map[string]interface{}) map[string]interface{} {
	if src == nil {
		return map[string]interface{}{}
	}
	dst := make(map[string]interface{}, len(src))
	for k, v := range src {
		if sub, ok := v.(map[string]interface{}); ok {
			dst[k] = cloneMap(sub)
		} else {
			dst[k] = v
		}
	}
	return dst
}

func copyResponseHeaders(dst, src http.Header) {
	for k, vals := range src {
		if strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Transfer-Encoding") || strings.EqualFold(k, "Connection") {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	b, err := json.Marshal(data)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, fmt.Sprintf("响应序列化失败: %v", err))
		return
	}
	writeRawJSON(w, status, b)
}

func writeErrorJSON(w http.ResponseWriter, status int, message string) {
	b, err := json.Marshal(map[string]string{"error": message})
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	writeRawJSON(w, status, b)
}

func writeRawJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if len(body) > 0 {
		if _, err := w.Write(body); err != nil {
			log.Printf("[gitlab-proxy] 写入 JSON 响应失败: %v", err)
		}
	}
}

// withLogging 为代理服务记录简洁请求日志（严禁输出 Token）。
func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		log.Printf("[gitlab-proxy] %s %s -> %d (%s)", r.Method, r.URL.EscapedPath(), rw.status, time.Since(start).Round(time.Millisecond))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}
