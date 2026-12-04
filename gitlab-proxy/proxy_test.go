package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func newTestProxy(t *testing.T, upstreamHandler http.HandlerFunc, tweakCfg func(*Config)) (*Proxy, *httptest.Server) {
	t.Helper()
	upstream := httptest.NewServer(upstreamHandler)
	t.Cleanup(upstream.Close)

	cfg := defaultConfig()
	cfg.UpstreamBaseURL = upstream.URL + "/api/v4"
	cfg.GitLabToken = "unit-test-token"
	if tweakCfg != nil {
		tweakCfg(&cfg)
	}

	proxy, err := NewProxy(&cfg, upstream.Client())
	if err != nil {
		t.Fatalf("NewProxy 失败: %v", err)
	}
	return proxy, upstream
}

func doProxyRequest(t *testing.T, proxy http.Handler, method, target string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			reader = strings.NewReader(v)
		default:
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("序列化请求体失败: %v", err)
			}
			reader = bytes.NewReader(b)
		}
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set("Authorization", "Bearer leaked-secret")
	req.Header.Set("Cookie", "session=abc")
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)
	return rec
}

func TestHealthAndAuthInjection(t *testing.T) {
	var seenToken, seenAuth, seenCookie, seenPath string
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		seenToken = r.Header.Get("PRIVATE-TOKEN")
		seenAuth = r.Header.Get("Authorization")
		seenCookie = r.Header.Get("Cookie")
		seenPath = r.URL.EscapedPath()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}, nil)

	rec := doProxyRequest(t, proxy, http.MethodGet, "/api/health", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("health 状态码异常: %d", rec.Code)
	}
	var health map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil || health["status"] != "ok" {
		t.Fatalf("health 响应异常: %s", rec.Body.String())
	}

	// 验证 /api/v1 与 /api/v4 双前缀均可剥离，并注入 PRIVATE-TOKEN 且清理入站 Authorization/Cookie
	recV4 := doProxyRequest(t, proxy, http.MethodGet, "/api/v4/projects/99/merge_requests", nil)
	if recV4.Code != http.StatusOK {
		t.Fatalf("v4 转发失败: %d", recV4.Code)
	}
	if seenToken != "unit-test-token" || seenAuth != "" || seenCookie != "" {
		t.Fatalf("鉴权头处理异常: token=%q auth=%q cookie=%q", seenToken, seenAuth, seenCookie)
	}
	if seenPath != "/api/v4/projects/99/merge_requests" {
		t.Fatalf("上游路径异常: %s", seenPath)
	}
}

func TestGroupsQueryStripsAllAvailable(t *testing.T) {
	var gotQuery string
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`[{"id":101,"full_path":"code-bench"}]`))
	}, nil)

	rec := doProxyRequest(t, proxy, http.MethodGet, "/api/v1/groups?search=code-bench&all_available=true", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，得到 %d", rec.Code)
	}
	if strings.Contains(gotQuery, "all_available") {
		t.Fatalf("未剥离 all_available: %s", gotQuery)
	}
	if !strings.Contains(gotQuery, "min_access_level=10") || !strings.Contains(gotQuery, "per_page=100") {
		t.Fatalf("缺少期望 query 参数: %s", gotQuery)
	}

	recSub := doProxyRequest(t, proxy, http.MethodGet, "/api/v1/groups/101/subgroups?all_available=true", nil)
	if recSub.Code != http.StatusOK || strings.Contains(gotQuery, "all_available") || !strings.Contains(gotQuery, "min_access_level=10") {
		t.Fatalf("子组查询转换异常: code=%d query=%s", recSub.Code, gotQuery)
	}
}

func TestCreateProjectTransform(t *testing.T) {
	var upstreamReq map[string]interface{}
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &upstreamReq)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":555,"name":"demo","ssh_url_to_repo":"git@gitlab.com:g/demo.git","http_url_to_repo":"https://gitlab.com/g/demo.git"}`))
	}, nil)

	rec := doProxyRequest(t, proxy, http.MethodPost, "/api/v1/projects", map[string]interface{}{
		"name":           "demo",
		"namespace_path": "code-bench",
		"namespace_id":   "149327161",
		"tag_list":       []string{"Go", "CodeShield"},
		"description":    "test repo",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("期望 201，得到 %d: %s", rec.Code, rec.Body.String())
	}

	if _, hasNSPath := upstreamReq["namespace_path"]; hasNSPath {
		t.Fatalf("未清理 namespace_path")
	}
	if nsID, ok := upstreamReq["namespace_id"].(float64); !ok || int64(nsID) != 149327161 {
		t.Fatalf("namespace_id 未转换为数值: %#v", upstreamReq["namespace_id"])
	}
	if initReadme, _ := upstreamReq["initialize_with_readme"].(bool); !initReadme {
		t.Fatalf("未自动开启 initialize_with_readme")
	}
	if _, hasTopics := upstreamReq["topics"]; !hasTopics {
		t.Fatalf("未映射 topics 字段")
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if resp["ssh_url"] != "git@gitlab.com:g/demo.git" || resp["http_url"] != "https://gitlab.com/g/demo.git" {
		t.Fatalf("未补齐 ssh_url/http_url: %#v", resp)
	}
}

func TestGetProjectEnrichmentAndBranchCount(t *testing.T) {
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/88":
			if r.URL.Query().Get("statistics") != "true" {
				t.Fatalf("缺少 statistics=true")
			}
			_, _ = w.Write([]byte(`{"id":88,"name":"repo88","visibility":"private","statistics":{"commit_count":12,"storage_size":104857600}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/88/repository/branches":
			w.Header().Set("X-Total", "7")
			_, _ = w.Write([]byte(`[{"name":"main"}]`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/88":
			_, _ = w.Write([]byte(`{"id":88,"visibility":"private","request_access_enabled":false}`))
		default:
			t.Fatalf("意外请求路径: %s %s", r.Method, r.URL.Path)
		}
	}, nil)

	rec := doProxyRequest(t, proxy, http.MethodGet, "/api/v1/projects/88", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，得到 %d", rec.Code)
	}
	var proj map[string]interface{}
	_ = json.Unmarshal(rec.Body.Bytes(), &proj)
	if int(proj["branch_count"].(float64)) != 7 {
		t.Fatalf("期望 branch_count=7，得到 %#v", proj["branch_count"])
	}
	if proj["network_type"] != "internal" || proj["security"] != "confidential" {
		t.Fatalf("未注入合规默认字段: %#v", proj)
	}
	langArr, ok := proj["main_repository_language"].([]interface{})
	if !ok || len(langArr) == 0 || langArr[0] != "Go" {
		t.Fatalf("期望 main_repository_language 为数组 [\"Go\", ...], 得到 %#v", proj["main_repository_language"])
	}
	stats, _ := proj["statistics"].(map[string]interface{})
	if stats["storage_size"].(float64) != 100 {
		t.Fatalf("期望 storage_size 换算为 100 MB, 得到 %#v", stats["storage_size"])
	}

	// 单传 visibility 应报 400 CH.00401999
	recBadPair := doProxyRequest(t, proxy, http.MethodPut, "/api/v4/projects/88", map[string]interface{}{
		"visibility": "private",
	})
	if recBadPair.Code != http.StatusBadRequest || !strings.Contains(recBadPair.Body.String(), "CH.00401999") {
		t.Fatalf("单传 visibility 应返回 400 CH.00401999，得到 %d %s", recBadPair.Code, recBadPair.Body.String())
	}

	// 合法成对更新与独立更新 request_access_enabled
	reqAccess := false
	recPut := doProxyRequest(t, proxy, http.MethodPut, "/api/v4/projects/88", map[string]interface{}{
		"visibility":             "internal",
		"security":               "open_source",
		"request_access_enabled": reqAccess,
	})
	if recPut.Code != http.StatusOK {
		t.Fatalf("成对更新失败: %d %s", recPut.Code, recPut.Body.String())
	}

	recAfter := doProxyRequest(t, proxy, http.MethodGet, "/api/v4/projects/88", nil)
	var projAfter map[string]interface{}
	_ = json.Unmarshal(recAfter.Body.Bytes(), &projAfter)
	if projAfter["visibility"] != "internal" || projAfter["security"] != "open_source" || projAfter["request_access_enabled"] != false {
		t.Fatalf("PUT 后的安全属性未持久反映到 GET: %#v", projAfter)
	}
}

func TestGetMRSettingsDefaultAndOverride(t *testing.T) {
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("不应向上游转发 MR setting 请求: %s %s", r.Method, r.URL.Path)
	}, func(c *Config) {
		c.MockMRSettingOverrides = map[string]map[string]interface{}{
			"202": {
				"merge_request_setting": map[string]interface{}{
					"disable_merge_by_self": false,
					"can_force_merge":       true,
				},
			},
		}
	})

	// 复数 settings 路径必须对齐 CodeHub 返回 400
	recPlural := doProxyRequest(t, proxy, http.MethodGet, "/api/v4/projects/101/merge_requests/settings", nil)
	if recPlural.Code != http.StatusBadRequest {
		t.Fatalf("复数 /merge_requests/settings 应返回 400，得到 %d", recPlural.Code)
	}

	// PATCH 方法必须返回 404
	recPatch := doProxyRequest(t, proxy, http.MethodPatch, "/api/v4/projects/101/merge_requests/setting", map[string]interface{}{
		"disable_merge_by_self": false,
	})
	if recPatch.Code != http.StatusNotFound {
		t.Fatalf("PATCH /merge_requests/setting 应返回 404，得到 %d", recPatch.Code)
	}

	// 单数 GET 返回默认与 override
	recDefault := doProxyRequest(t, proxy, http.MethodGet, "/api/v1/projects/101/merge_requests/setting", nil)
	if recDefault.Code != http.StatusOK {
		t.Fatalf("期望 200，得到 %d", recDefault.Code)
	}
	if !strings.Contains(recDefault.Body.String(), `"disable_merge_by_self":true`) {
		t.Fatalf("默认 MR 设置异常: %s", recDefault.Body.String())
	}

	recOverride := doProxyRequest(t, proxy, http.MethodGet, "/api/v1/projects/202/merge_requests/setting", nil)
	if !strings.Contains(recOverride.Body.String(), `"can_force_merge":true`) {
		t.Fatalf("项目覆盖 MR 设置未生效: %s", recOverride.Body.String())
	}

	// 单数 PUT 局部更新内层与外层字段，并持久化保留未传字段
	recUpdate := doProxyRequest(t, proxy, http.MethodPut, "/api/v4/projects/202/merge_requests/setting", map[string]interface{}{
		"disable_merge_by_self":                 true,
		"only_allow_merge_if_pipeline_succeeds": false,
	})
	if recUpdate.Code != http.StatusOK {
		t.Fatalf("PUT /merge_requests/setting 失败: %d %s", recUpdate.Code, recUpdate.Body.String())
	}

	recAfter := doProxyRequest(t, proxy, http.MethodGet, "/api/v4/projects/202/merge_requests/setting", nil)
	var afterMap map[string]interface{}
	_ = json.Unmarshal(recAfter.Body.Bytes(), &afterMap)
	inner, _ := afterMap["merge_request_setting"].(map[string]interface{})
	if inner["disable_merge_by_self"] != true || inner["can_force_merge"] != true {
		t.Fatalf("局部更新后内层字段异常: %#v", inner)
	}
	if afterMap["only_allow_merge_if_pipeline_succeeds"] != false {
		t.Fatalf("外层字段更新未持久化: %#v", afterMap)
	}
}

func TestBranchesCreateDeleteEscapedAndProtect(t *testing.T) {
	var lastMethod, lastEscapedPath string
	var lastBody map[string]interface{}
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastEscapedPath = r.URL.EscapedPath()
		b, _ := io.ReadAll(r.Body)
		if len(b) > 0 {
			_ = json.Unmarshal(b, &lastBody)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"name":"ok"}`))
	}, nil)

	// 1. 创建分支路径重写与 branch_name -> branch
	recCreate := doProxyRequest(t, proxy, http.MethodPost, "/api/v1/projects/12/branches", map[string]string{
		"branch_name": "feat/test",
		"ref":         "main",
	})
	if recCreate.Code != http.StatusOK || lastEscapedPath != "/api/v4/projects/12/repository/branches" {
		t.Fatalf("建分支异常: code=%d path=%s", recCreate.Code, lastEscapedPath)
	}
	if lastBody["branch"] != "feat/test" || lastBody["branch_name"] != nil {
		t.Fatalf("建分支 body 转换异常: %#v", lastBody)
	}

	// 2. 删除含 %2F 分支名必须保留编码
	recDel := doProxyRequest(t, proxy, http.MethodDelete, "/api/v1/projects/12/repository/branches/feature%2Fdemo", nil)
	if recDel.Code != http.StatusOK || lastMethod != http.MethodDelete || lastEscapedPath != "/api/v4/projects/12/repository/branches/feature%2Fdemo" {
		t.Fatalf("删分支 %%2F 编码未保留: code=%d path=%s", recDel.Code, lastEscapedPath)
	}

	// 3. 保护分支清洗不支持字段
	lastBody = nil
	recProt := doProxyRequest(t, proxy, http.MethodPost, "/api/v1/projects/12/protected_branches", map[string]interface{}{
		"name":                  "main",
		"push_access_level":     0,
		"merge_access_level":    30,
		"code_review_required":  true,
		"status_check_required": true,
	})
	if recProt.Code != http.StatusOK {
		t.Fatalf("保护分支失败: %d", recProt.Code)
	}
	if _, ok := lastBody["code_review_required"]; ok {
		t.Fatalf("未清洗 code_review_required")
	}
	if allowFP, ok := lastBody["allow_force_push"].(bool); !ok || allowFP {
		t.Fatalf("allow_force_push 默认值异常: %#v", lastBody["allow_force_push"])
	}
}

func TestMembersAndACLResolution(t *testing.T) {
	var aclBody map[string]interface{}
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/77/members/all":
			_, _ = w.Write([]byte(`[
				{"id":1,"name":"Alice","username":"alice","access_level":40,"expires_at":null},
				{"id":2,"name":"Bob","username":"bob","access_level":30,"expires_at":null}
			]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/users":
			if r.URL.Query().Get("username") == "alice" {
				_, _ = w.Write([]byte(`[{"id":7788,"username":"alice"}]`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/77/members":
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &aclBody)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":7788}`))
		default:
			t.Fatalf("意外请求: %s %s", r.Method, r.URL.Path)
		}
	}, func(c *Config) {
		c.MockCommitters = []string{"Alice"}
	})

	recMembers := doProxyRequest(t, proxy, http.MethodGet, "/api/v1/projects/77/members", nil)
	if recMembers.Code != http.StatusOK {
		t.Fatalf("查成员失败: %d", recMembers.Code)
	}
	var members []map[string]interface{}
	_ = json.Unmarshal(recMembers.Body.Bytes(), &members)
	if len(members) != 2 || members[0]["committer_system_from"] != true || members[1]["committer_system_from"] != false {
		t.Fatalf("成员 committer 注入异常: %#v", members)
	}

	// ACL 用户名自动解析 user_id
	recACL := doProxyRequest(t, proxy, http.MethodPost, "/api/v1/projects/77/members", map[string]interface{}{
		"principal_type": "user",
		"principal_id":   "alice",
		"access_level":   40,
	})
	if recACL.Code != http.StatusCreated {
		t.Fatalf("配置 ACL 失败: %d %s", recACL.Code, recACL.Body.String())
	}
	if int(aclBody["user_id"].(float64)) != 7788 {
		t.Fatalf("用户名未正确解析为 user_id: %#v", aclBody)
	}

	// 不存在的用户返回 404
	recMissing := doProxyRequest(t, proxy, http.MethodPost, "/api/v1/projects/77/members", map[string]interface{}{
		"principal_type": "user",
		"principal_id":   "nobody",
		"access_level":   30,
	})
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("查无此人应返回 404，得到 %d", recMissing.Code)
	}
}

func TestHooksLocalMockAndSettingsRewrite(t *testing.T) {
	var upstreamHookCalls int
	var putPath string
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/55/hooks":
			upstreamHookCalls++
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1,"url":"https://ci.example.com/hook"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/55/hooks":
			_, _ = w.Write([]byte(`[{"id":1,"url":"https://ci.example.com/hook"}]`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/55":
			putPath = r.URL.Path
			_, _ = w.Write([]byte(`{"id":55,"merge_requests_enabled":true}`))
		default:
			t.Fatalf("意外请求: %s %s", r.Method, r.URL.Path)
		}
	}, nil)

	// 内网地址走本地 mock，不请求上游
	recLocalHook := doProxyRequest(t, proxy, http.MethodPost, "/api/v1/projects/55/hooks", map[string]interface{}{
		"webhookUrl": "http://192.168.56.8:8082/api/webhook",
		"events":     []string{"merge_request"},
	})
	if recLocalHook.Code != http.StatusCreated || upstreamHookCalls != 0 {
		t.Fatalf("内网 webhook 应走本地模拟: code=%d upstreamCalls=%d", recLocalHook.Code, upstreamHookCalls)
	}

	// 公网地址透传上游
	recPublicHook := doProxyRequest(t, proxy, http.MethodPost, "/api/v1/projects/55/hooks", map[string]interface{}{
		"webhookUrl": "https://ci.example.com/hook",
		"events":     []string{"merge_request"},
	})
	if recPublicHook.Code != http.StatusCreated || upstreamHookCalls != 1 {
		t.Fatalf("公网 webhook 应转发上游: code=%d upstreamCalls=%d", recPublicHook.Code, upstreamHookCalls)
	}

	// 查询合并列表包含两条记录
	recList := doProxyRequest(t, proxy, http.MethodGet, "/api/v1/projects/55/hooks", nil)
	var hooks []map[string]interface{}
	_ = json.Unmarshal(recList.Body.Bytes(), &hooks)
	if len(hooks) != 2 {
		t.Fatalf("合并后期望 2 条 hooks，得到 %d: %s", len(hooks), recList.Body.String())
	}

	// PUT /projects/55/settings 重写为 PUT /projects/55
	recPut := doProxyRequest(t, proxy, http.MethodPut, "/api/v1/projects/55/settings", map[string]bool{
		"merge_requests_enabled": true,
	})
	if recPut.Code != http.StatusOK || putPath != "/api/v4/projects/55" {
		t.Fatalf("更新仓库设置重写失败: code=%d path=%s", recPut.Code, putPath)
	}
}

func TestDebugTriggerMRWebhook(t *testing.T) {
	var receivedEvent string
	var receivedBody map[string]interface{}
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedEvent = r.Header.Get("X-Event")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &receivedBody)
		_, _ = w.Write([]byte(`{"status":"success","id":10}`))
	}))
	defer downstream.Close()

	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/projects/90":
			_, _ = w.Write([]byte(`{"id":90,"name":"demo-repo","http_url_to_repo":"https://gitlab.com/g/demo-repo.git","web_url":"https://gitlab.com/g/demo-repo"}`))
		case "/api/v4/projects/90/merge_requests":
			_, _ = w.Write([]byte(`[{"iid":3}]`))
		case "/api/v4/projects/90/merge_requests/3/changes":
			_, _ = w.Write([]byte(`{
				"id": 9003,
				"iid": 3,
				"title": "feat: add api proto",
				"source_branch": "feat/proto",
				"target_branch": "main",
				"state": "opened",
				"web_url": "https://gitlab.com/g/demo-repo/-/merge_requests/3",
				"author": {"name":"Gui","username":"szfugui"},
				"changes": [{"old_path":"api/a.proto","new_path":"api/a.proto"}]
			}`))
		default:
			t.Fatalf("意外请求: %s", r.URL.Path)
		}
	}, func(c *Config) {
		c.WebhookTargetURL = downstream.URL + "/api/webhook"
	})

	rec := doProxyRequest(t, proxy, http.MethodPost, "/_debug/trigger-mr-webhook", map[string]interface{}{
		"project_id": "90",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("触发调试 webhook 失败: %d %s", rec.Code, rec.Body.String())
	}
	if receivedEvent != "Merge Request Hook" || receivedBody["object_kind"] != "merge_request" {
		t.Fatalf("下发 webhook 格式异常: event=%q body=%#v", receivedEvent, receivedBody)
	}
}

func TestLoadConfigAndEnvOverride(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.yaml")
	content := "listen_addr: \":19080\"\ngitlab_token: \"file-token\"\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatalf("写入临时配置失败: %v", err)
	}

	t.Setenv("GITLAB_PROXY_TOKEN", "env-token")
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if cfg.ListenAddr != ":19080" || cfg.GitLabToken != "env-token" || !cfg.InitRepoWithReadme || !cfg.MockLocalWebhooks {
		t.Fatalf("配置加载结果异常: %+v", cfg)
	}

	// 缺失 token 应报错
	emptyCfgPath := filepath.Join(tmpDir, "empty.yaml")
	if err := os.WriteFile(emptyCfgPath, []byte("listen_addr: \":9080\"\n"), 0o600); err != nil {
		t.Fatalf("写入空配置失败: %v", err)
	}
	t.Setenv("GITLAB_PROXY_TOKEN", "")
	if _, err := LoadConfig(emptyCfgPath); err == nil {
		t.Fatalf("缺失 gitlab_token 应当报错")
	}
}

func TestNewProxy_DefaultClientSkipTLSVerify(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42,"name":"tls-group","full_path":"tls-group"}`))
	}))
	defer upstream.Close()

	cfg := defaultConfig()
	cfg.UpstreamBaseURL = upstream.URL + "/api/v4"
	cfg.GitLabToken = "unit-test-token"

	proxy, err := NewProxy(&cfg, nil)
	if err != nil {
		t.Fatalf("NewProxy 失败: %v", err)
	}

	rec := doProxyRequest(t, proxy, http.MethodGet, "/api/v1/groups?search=tls-group", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected proxy with default nil httpClient to skip TLS verification and return 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestProtectedBranchesIsomorphicTwoStepAndWrapper(t *testing.T) {
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/31/protected_branches":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"main"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/31/protected_branches":
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Fatalf("意外请求: %s %s", r.Method, r.URL.Path)
		}
	}, nil)

	// Step 1: POST 仅传 {"name":"main"} 创建空保护规则
	recCreate := doProxyRequest(t, proxy, http.MethodPost, "/api/v4/projects/31/protected_branches", map[string]string{
		"name": "main",
	})
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("POST /protected_branches 失败: %d %s", recCreate.Code, recCreate.Body.String())
	}

	// 重复 POST 应返回 409 CH.00404001
	recDup := doProxyRequest(t, proxy, http.MethodPost, "/api/v4/projects/31/protected_branches", map[string]string{
		"name": "main",
	})
	if recDup.Code != http.StatusConflict || !strings.Contains(recDup.Body.String(), "CH.00404001") {
		t.Fatalf("重复 POST 应返回 409 CH.00404001，得到 %d %s", recDup.Code, recDup.Body.String())
	}

	// 验证初始空规则：no_one_can_push=true, no_one_can_merge=true
	recListEmpty := doProxyRequest(t, proxy, http.MethodGet, "/api/v4/projects/31/protected_branches", nil)
	if recListEmpty.Code != http.StatusOK {
		t.Fatalf("GET /protected_branches 失败: %d", recListEmpty.Code)
	}
	var listEmpty struct {
		Total             int                      `json:"total"`
		ProtectedBranches []map[string]interface{} `json:"protected_branches"`
	}
	_ = json.Unmarshal(recListEmpty.Body.Bytes(), &listEmpty)
	if listEmpty.Total != 1 || len(listEmpty.ProtectedBranches) != 1 {
		t.Fatalf("期望 total=1 包装结构，得到 %+v", listEmpty)
	}
	if listEmpty.ProtectedBranches[0]["no_one_can_push"] != true || listEmpty.ProtectedBranches[0]["no_one_can_merge"] != true {
		t.Fatalf("初始空规则权限标记异常: %#v", listEmpty.ProtectedBranches[0])
	}

	// Step 2: PUT /repository/branches/protect 使用真实 access_level_string 对象写入 push="" / merge="35,40,50"
	recUpdate := doProxyRequest(t, proxy, http.MethodPut, "/api/v4/projects/31/repository/branches/protect", map[string]interface{}{
		"name": "main",
		"access_level_string": map[string]string{
			"push_access_levels":  "",
			"merge_access_levels": "35,40,50",
		},
		"push_user": "",
	})
	if recUpdate.Code != http.StatusOK {
		t.Fatalf("PUT /repository/branches/protect 失败: %d %s", recUpdate.Code, recUpdate.Body.String())
	}

	recListAfter := doProxyRequest(t, proxy, http.MethodGet, "/api/v4/projects/31/protected_branches", nil)
	var listAfter struct {
		Total             int                      `json:"total"`
		ProtectedBranches []map[string]interface{} `json:"protected_branches"`
	}
	_ = json.Unmarshal(recListAfter.Body.Bytes(), &listAfter)
	pb := listAfter.ProtectedBranches[0]
	if pb["no_one_can_push"] != true ||
		pb["no_one_can_merge"] != false ||
		pb["committer_can_merge"] != true ||
		pb["maintainer_can_merge"] != true ||
		pb["owner_can_merge"] != true {
		t.Fatalf("更新后保护分支权限未正确映射: %#v", pb)
	}

	// Step 3: 仅更新 access_level_string.push_access_levels 时，保留原有 merge 权限
	recPartial := doProxyRequest(t, proxy, http.MethodPut, "/api/v4/projects/31/repository/branches/protect", map[string]interface{}{
		"name": "main",
		"access_level_string": map[string]string{
			"push_access_levels": "40",
		},
	})
	if recPartial.Code != http.StatusOK {
		t.Fatalf("局部更新 access_level_string 失败: %d %s", recPartial.Code, recPartial.Body.String())
	}
	recListPartial := doProxyRequest(t, proxy, http.MethodGet, "/api/v4/projects/31/protected_branches", nil)
	var listPartial struct {
		Total             int                      `json:"total"`
		ProtectedBranches []map[string]interface{} `json:"protected_branches"`
	}
	_ = json.Unmarshal(recListPartial.Body.Bytes(), &listPartial)
	pbPartial := listPartial.ProtectedBranches[0]
	if pbPartial["no_one_can_push"] != false ||
		pbPartial["maintainer_can_push"] != true ||
		pbPartial["committer_can_merge"] != true ||
		pbPartial["no_one_can_merge"] != false {
		t.Fatalf("局部更新 push_access_levels 后状态异常或误清 merge 权限: %#v", pbPartial)
	}
}

func TestMembersAllPaginationHeaders(t *testing.T) {
	var seenPerPage string
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/77/members/all" {
			t.Fatalf("意外路径: %s", r.URL.Path)
		}
		seenPerPage = r.URL.Query().Get("per_page")
		w.Header().Set("X-Total", "120")
		w.Header().Set("X-Page", "1")
		w.Header().Set("X-Per-Page", seenPerPage)
		w.Header().Set("X-Next-Page", "2")
		_, _ = w.Write([]byte(`[{"id":1,"name":"Alice","username":"alice","access_level":40}]`))
	}, nil)

	rec := doProxyRequest(t, proxy, http.MethodGet, "/api/v4/projects/77/members/all?page=1&per_page=200", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，得到 %d", rec.Code)
	}
	if seenPerPage != "100" {
		t.Fatalf("期望 per_page 被钳制为 100，得到 %q", seenPerPage)
	}
	if rec.Header().Get("X-Total") != "120" || rec.Header().Get("X-Next-Page") != "2" || rec.Header().Get("X-Per-Page") != "100" {
		t.Fatalf("分页响应头丢失: %#v", rec.Header())
	}
}

func TestVerifyServicesCRUDAndErrorCodes(t *testing.T) {
	probeStatus := http.StatusInternalServerError
	verifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/merge-gate/verify" {
			w.WriteHeader(probeStatus)
			_, _ = w.Write([]byte(`{"Status":"success"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer verifySrv.Close()

	// 1) 默认不允许回环 verify_url -> 422 CH.00408040
	strictProxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {}, nil)
	recLoopback := doProxyRequest(t, strictProxy, http.MethodPost, "/api/v4/projects/66/mr_verify_services", map[string]interface{}{
		"name":             "default",
		"active":           true,
		"verify_url":       "http://127.0.0.1:8082/api/merge-gate",
		"applied_branches": "main",
	})
	if recLoopback.Code != http.StatusUnprocessableEntity || !strings.Contains(recLoopback.Body.String(), "CH.00408040") {
		t.Fatalf("默认配置下回环 verify_url 应返 422 CH.00408040，得到 %d %s", recLoopback.Code, recLoopback.Body.String())
	}

	// 2) 允许测试回环后：active=true 探活失败返 422 CH.00405174；探活 200 时支持完整 CRUD
	proxy, _ := newTestProxy(t, func(w http.ResponseWriter, r *http.Request) {}, func(c *Config) {
		c.AllowLoopbackVerifyURL = true
	})

	recProbeFail := doProxyRequest(t, proxy, http.MethodPost, "/api/v4/projects/66/mr_verify_services", map[string]interface{}{
		"name":             "default",
		"active":           true,
		"verify_url":       verifySrv.URL + "/api/merge-gate",
		"applied_branches": "main",
	})
	if recProbeFail.Code != http.StatusUnprocessableEntity || !strings.Contains(recProbeFail.Body.String(), "CH.00405174") {
		t.Fatalf("探活失败应返 422 CH.00405174，得到 %d %s", recProbeFail.Code, recProbeFail.Body.String())
	}

	probeStatus = http.StatusOK
	recCreate := doProxyRequest(t, proxy, http.MethodPost, "/api/v4/projects/66/mr_verify_services", map[string]interface{}{
		"name":             "default",
		"active":           true,
		"verify_url":       verifySrv.URL + "/api/merge-gate",
		"applied_branches": "main",
		"private_key":      "must-not-leak",
	})
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("创建 mr_verify_service 失败: %d %s", recCreate.Code, recCreate.Body.String())
	}
	if strings.Contains(recCreate.Body.String(), "must-not-leak") {
		t.Fatalf("响应中不得回显 private_key: %s", recCreate.Body.String())
	}
	var created map[string]interface{}
	_ = json.Unmarshal(recCreate.Body.Bytes(), &created)
	sid := int64(created["id"].(float64))

	// PUT 缺少 applied_branches -> 400 CH.00401999
	recMissingBranches := doProxyRequest(t, proxy, http.MethodPut, "/api/v4/projects/66/mr_verify_services/"+strconv.FormatInt(sid, 10), map[string]interface{}{
		"name":       "default",
		"active":     true,
		"verify_url": verifySrv.URL + "/api/merge-gate",
	})
	if recMissingBranches.Code != http.StatusBadRequest || !strings.Contains(recMissingBranches.Body.String(), "CH.00401999") {
		t.Fatalf("PUT 缺 applied_branches 应返 400 CH.00401999，得到 %d %s", recMissingBranches.Code, recMissingBranches.Body.String())
	}

	// PUT 全量更新
	recUpdate := doProxyRequest(t, proxy, http.MethodPut, "/api/v4/projects/66/mr_verify_services/"+strconv.FormatInt(sid, 10), map[string]interface{}{
		"name":             "default",
		"active":           true,
		"verify_url":       verifySrv.URL + "/api/merge-gate",
		"applied_branches": "main,master",
	})
	if recUpdate.Code != http.StatusOK {
		t.Fatalf("PUT 更新 mr_verify_service 失败: %d %s", recUpdate.Code, recUpdate.Body.String())
	}

	// GET 列表
	recList := doProxyRequest(t, proxy, http.MethodGet, "/api/v4/projects/66/mr_verify_services", nil)
	if recList.Code != http.StatusOK || !strings.Contains(recList.Body.String(), "main,master") || strings.Contains(recList.Body.String(), "must-not-leak") {
		t.Fatalf("GET mr_verify_services 响应异常: %d %s", recList.Code, recList.Body.String())
	}

	// DELETE
	recDel := doProxyRequest(t, proxy, http.MethodDelete, "/api/v4/projects/66/mr_verify_services/"+strconv.FormatInt(sid, 10), nil)
	if recDel.Code != http.StatusNoContent {
		t.Fatalf("DELETE mr_verify_service 失败: %d", recDel.Code)
	}
}
