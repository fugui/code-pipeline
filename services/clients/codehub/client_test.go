package codehub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/utils"
)

func TestGetMrListFromGitRemote(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		mockStatus     int
		mockBody       string
		configHeaders  map[string]string
		contextHeaders map[string]string
		expectedCount  int
		expectError    bool
		skipURLConfig  bool
		checkFields    func(t *testing.T, list []GitMr)
	}{
		{
			name:       "Standard Snake Case Array response",
			mockStatus: http.StatusOK,
			mockBody: `[
				{
					"id": 1001,
					"iid": 1,
					"title": "feat: init commit",
					"state": "opened",
					"description": "first mr",
					"target_branch": "master",
					"source_branch": "feat/init",
					"web_url": "http://codehub/mr/1",
					"author": {"name": "User A", "username": "usera"},
					"created_at": "2026-07-14T05:00:00Z",
					"updated_at": "2026-07-14T06:00:00Z"
				}
			]`,
			expectedCount: 1,
			checkFields: func(t *testing.T, list []GitMr) {
				mr := list[0]
				if mr.Title != "feat: init commit" || mr.TargetBranch != "master" || mr.SourceBranch != "feat/init" || mr.WebURL != "http://codehub/mr/1" {
					t.Errorf("unexpected MR fields: %+v", mr)
				}
			},
		},
		{
			name:       "Camel Case Response parsing test",
			mockStatus: http.StatusOK,
			mockBody: `[
				{
					"id": "abc-123",
					"iid": 5,
					"title": "fix: UI layout",
					"state": "merged",
					"description": "fix it",
					"targetBranch": "release/v1.0",
					"sourceBranch": "bugfix/ui",
					"webUrl": "http://codehub/mr/5",
					"author": {"name": "User B", "username": "userb"},
					"created_at": "2026-07-14T07:00:00Z",
					"updated_at": "2026-07-14T08:00:00Z"
				}
			]`,
			expectedCount: 1,
			checkFields: func(t *testing.T, list []GitMr) {
				mr := list[0]
				if mr.TargetBranch != "release/v1.0" || mr.SourceBranch != "bugfix/ui" || mr.WebURL != "http://codehub/mr/5" {
					t.Errorf("unexpected camelCase MR fields: %+v", mr)
				}
			},
		},
		{
			name:          "Wrapped result format response",
			mockStatus:    http.StatusOK,
			mockBody:      `{"status":"success","result":[{"id":99,"iid":2,"title":"docs: update readme","state":"closed","target_branch":"main","source_branch":"docs-patch"}]}`,
			expectedCount: 1,
			checkFields: func(t *testing.T, list []GitMr) {
				if list[0].Title != "docs: update readme" {
					t.Errorf("Expected title 'docs: update readme', got '%s'", list[0].Title)
				}
			},
		},
		{
			name:           "Header Merge Test",
			mockStatus:     http.StatusOK,
			mockBody:       `[]`,
			configHeaders:  map[string]string{"X-Config-Header": "config-val", "X-Override-Header": "config-override"},
			contextHeaders: map[string]string{"X-Context-Header": "context-val", "X-Override-Header": "context-override"},
			expectedCount:  0,
		},
		{
			name:        "API Error 401 Response",
			mockStatus:  http.StatusUnauthorized,
			mockBody:    `{"error":"unauthorized"}`,
			expectError: true,
		},
		{
			name:        "API Error 500 Response",
			mockStatus:  http.StatusInternalServerError,
			mockBody:    `{"error":"internal server error"}`,
			expectError: true,
		},
		{
			name:          "No Configured URL Response",
			mockStatus:    http.StatusOK,
			mockBody:      `[]`,
			expectError:   true,
			skipURLConfig: true,
		},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.name == "Header Merge Test" {
					if val := r.Header.Get("X-Config-Header"); val != "config-val" {
						t.Errorf("Expected X-Config-Header='config-val', got '%s'", val)
					}
					if val := r.Header.Get("X-Context-Header"); val != "context-val" {
						t.Errorf("Expected X-Context-Header='context-val', got '%s'", val)
					}
					if val := r.Header.Get("X-Override-Header"); val != "context-override" {
						t.Errorf("Expected overridden header 'context-override', got '%s'", val)
					}
				}
				w.WriteHeader(tc.mockStatus)
				_, _ = w.Write([]byte(tc.mockBody))
			}))
			defer server.Close()

			cfg := models.CodeHubConfig{
				Headers: tc.configHeaders,
			}
			if !tc.skipURLConfig {
				cfg.GetMRsURL = server.URL + "/projects/{REPO_ID}/merge_requests"
			}
			client := NewHTTPClient(cfg, server.Client())

			list, err := client.GetMrListFromGitRemote(context.Background(), "test-project-123", "test_sync_repo", tc.contextHeaders)
			if (err != nil) != tc.expectError {
				t.Fatalf("Expected expectError=%v, got err=%v", tc.expectError, err)
			}
			if !tc.expectError {
				if len(list) != tc.expectedCount {
					t.Errorf("Expected %d items, got %d", tc.expectedCount, len(list))
				}
				if tc.checkFields != nil {
					tc.checkFields(t, list)
				}
			}
		})
	}
}

func TestGetRemoteSubgroupsPagination(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageStr := r.URL.Query().Get("page")
		if pageStr == "1" {
			var list []string
			for i := 0; i < 100; i++ {
				list = append(list, `{"id":100,"name":"sub","path":"sub","full_path":"path"}`)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("[" + strings.Join(list, ",") + "]"))
			return
		}
		if pageStr == "2" {
			var list []string
			for i := 0; i < 5; i++ {
				list = append(list, `{"id":200,"name":"sub","path":"sub","full_path":"path"}`)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("[" + strings.Join(list, ",") + "]"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("[]"))
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
	subgroups, err := client.GetRemoteSubgroups(context.Background(), 999)
	if err != nil {
		t.Fatalf("GetRemoteSubgroups failed: %v", err)
	}
	if len(subgroups) != 105 {
		t.Errorf("Expected 105 subgroups, got %d", len(subgroups))
	}
}

func TestGetRemoteProjectsPagination(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageStr := r.URL.Query().Get("page")
		if pageStr == "1" {
			var list []string
			for i := 0; i < 100; i++ {
				list = append(list, `{"id":100,"name":"repo","ssh_url_to_repo":"git@git.local:repo.git"}`)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":[` + strings.Join(list, ",") + `]}`))
			return
		}
		if pageStr == "2" {
			var list []string
			for i := 0; i < 5; i++ {
				list = append(list, `{"id":200,"name":"repo","ssh_url_to_repo":"git@git.local:repo.git"}`)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":[` + strings.Join(list, ",") + `]}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success","result":[]}`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
	projects, err := client.GetRemoteProjects(context.Background(), 999)
	if err != nil {
		t.Fatalf("GetRemoteProjects failed: %v", err)
	}
	if len(projects) != 105 {
		t.Errorf("Expected 105 projects, got %d", len(projects))
	}
}

func TestManagedGitPlatformAPI(t *testing.T) {
	t.Parallel()

	var receivedPostRepo, receivedPostBranch, receivedPostProtect, receivedPutProtect, receivedPostACL string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		path := r.URL.Path

		if r.Method == "POST" && path == "/api/v1/projects" {
			receivedPostRepo = string(body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":456,"ssh_url":"git@git.local:group/repo.git","http_url":"http://git.local/group/repo"}`))
			return
		}
		if r.Method == "POST" && path == "/api/v1/projects/456/branches" {
			receivedPostBranch = string(body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		if r.Method == "POST" && path == "/api/v1/projects/456/protected_branches" {
			receivedPostProtect = string(body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		if r.Method == "PUT" && path == "/api/v1/projects/456/repository/branches/protect" {
			receivedPutProtect = string(body)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"name":"feature-*"}`))
			return
		}
		if r.Method == "POST" && path == "/api/v1/projects/456/members" {
			receivedPostACL = string(body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		if r.Method == "GET" && path == "/api/v1/groups" && r.URL.Query().Get("search") == "tech/infra" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":[{"id":999,"full_path":"tech/infra"}]}`))
			return
		}
		if r.Method == "GET" && path == "/api/v1/groups/999/subgroups" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1001,"name":"sub1","path":"sub1","full_path":"tech/infra/sub1"}]`))
			return
		}
		if r.Method == "GET" && path == "/api/v1/groups/999/projects" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success","result":[{"id":888,"name":"repo1","ssh_url_to_repo":"git@git.local:tech/infra/repo1.git"}]}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	cfg := models.CodeHubConfig{
		BaseURL:                 server.URL + "/api/v1",
		CreateRepoBody:          `{"name":"{REPO_NAME}","namespace_path":"{GROUP_PATH}","namespace_id":"{GROUP_ID}","tag_list":[{TAG_LIST}],"description":"{DESCRIPTION}","visibility":"private"}`,
		CreateBranchBody:        `{"branch_name":"{BRANCH_NAME}","ref":"{SOURCE_REF}"}`,
		ConfigureProtectionBody: `{"name":"{BRANCH_PATTERN}"}`,
		ConfigureACLBody:        `{"principal_type":"{PRINCIPAL_TYPE}","principal_id":"{PRINCIPAL_ID}","access_level":{ACCESS_LEVEL}}`,
	}
	client := NewHTTPClient(cfg, server.Client())
	ctx := context.Background()

	repoID, sshURL, httpURL, err := client.CreateRemoteRepo(ctx, "test-repo", "tech/infra", 100, "tag1, tag2", "这是代码仓的详细描述信息")
	if err != nil {
		t.Fatalf("CreateRemoteRepo failed: %v", err)
	}
	if repoID != 456 || sshURL != "git@git.local:group/repo.git" || httpURL != "http://git.local/group/repo" {
		t.Errorf("unexpected CreateRemoteRepo: %d, %s, %s", repoID, sshURL, httpURL)
	}
	if !strings.Contains(receivedPostRepo, `"tag_list":["tag1","tag2","CodeShield"]`) {
		t.Errorf("unexpected CreateRemoteRepo body: %s", receivedPostRepo)
	}

	if err := client.CreateRemoteBranch(ctx, "456", "feature-auth", "master"); err != nil {
		t.Fatalf("CreateRemoteBranch failed: %v", err)
	}
	if !strings.Contains(receivedPostBranch, `"branch_name":"feature-auth"`) {
		t.Errorf("unexpected CreateRemoteBranch body: %s", receivedPostBranch)
	}

	if err := client.ConfigureBranchProtection(ctx, "456", "feature-*"); err != nil {
		t.Fatalf("ConfigureBranchProtection failed: %v", err)
	}
	if !strings.Contains(receivedPostProtect, `"name":"feature-*"`) {
		t.Errorf("unexpected ConfigureBranchProtection POST body: %s", receivedPostProtect)
	}
	var putProtectBody map[string]interface{}
	if err := json.Unmarshal([]byte(receivedPutProtect), &putProtectBody); err != nil {
		t.Fatalf("expected valid JSON in ConfigureBranchProtection PUT body %q: %v", receivedPutProtect, err)
	}
	putALS, ok := putProtectBody["access_level_string"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected two-step ConfigureBranchProtection to PUT access_level_string object, got: %s", receivedPutProtect)
	}
	if putALS["push_access_levels"] != "" || putALS["merge_access_levels"] != "35,40,50" {
		t.Fatalf("unexpected default access_level_string in ConfigureBranchProtection: %#v", putALS)
	}
	if v, exists := putProtectBody["push_user"]; !exists || v != "" {
		t.Fatalf("expected push_user=\"\" in ConfigureBranchProtection PUT body, got: %s", receivedPutProtect)
	}

	if err := client.ConfigureRemoteACL(ctx, "repository", "456", "user", "1001", 30); err != nil {
		t.Fatalf("ConfigureRemoteACL failed: %v", err)
	}
	if !strings.Contains(receivedPostACL, `"access_level":30`) {
		t.Errorf("unexpected ConfigureRemoteACL body: %s", receivedPostACL)
	}

	remoteGroupID, err := client.GetRemoteGroupDetails(ctx, "tech/infra")
	if err != nil || remoteGroupID != 999 {
		t.Fatalf("GetRemoteGroupDetails: id=%d err=%v", remoteGroupID, err)
	}

	subgroups, err := client.GetRemoteSubgroups(ctx, 999)
	if err != nil || len(subgroups) != 1 || subgroups[0].ID != 1001 {
		t.Fatalf("GetRemoteSubgroups: %+v err=%v", subgroups, err)
	}

	projects, err := client.GetRemoteProjects(ctx, 999)
	if err != nil || len(projects) != 1 || projects[0].ID != 888 {
		t.Fatalf("GetRemoteProjects: %+v err=%v", projects, err)
	}
}

func TestCodeHubClient_MissingBaseURL(t *testing.T) {
	t.Parallel()
	client := NewHTTPClient(models.CodeHubConfig{}, nil)
	if _, err := client.GetRemoteGroupDetails(context.Background(), "tech/infra"); err == nil {
		t.Fatal("expected error when BaseURL is empty")
	}
	if _, _, _, err := client.CreateRemoteRepo(context.Background(), "r", "g", 1, "", ""); err == nil {
		t.Fatal("expected error when BaseURL is empty")
	}
}

func TestCodeHubAPIError_UnauthorizedDetection(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error_code":"CH.00401008","error_msg":"No write permission for repository","title":"Forbidden"}`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
	_, err := client.GetRemoteRepoDetail(context.Background(), "101")
	if err == nil {
		t.Fatal("expected error on 403 response")
	}
	if !IsUnauthorizedCodeHubErr(err) {
		t.Fatalf("expected IsUnauthorizedCodeHubErr(err) == true, got false; err=%v", err)
	}
	var apiErr *CodeHubAPIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *CodeHubAPIError, got %T", err)
	}
	if apiErr.HTTPStatus != http.StatusForbidden || apiErr.Code != "CH.00401008" {
		t.Fatalf("unexpected CodeHubAPIError: %+v", apiErr)
	}

	if IsUnauthorizedCodeHubErr(errors.New("generic timeout")) {
		t.Fatal("expected IsUnauthorizedCodeHubErr to return false for generic error")
	}
}

func TestGetRemoteMrSetting_SingularPathAndFields(t *testing.T) {
	t.Parallel()

	var requestedPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPath = r.URL.Path
		if r.URL.Path == "/api/v4/projects/101/merge_requests/settings" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"merge_request_iid is invalid"}`))
			return
		}
		if r.URL.Path == "/api/v4/projects/101/merge_requests/setting" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"merge_request_setting": {
					"id": 501,
					"project_id": 101,
					"disable_merge_by_self": true,
					"can_force_merge": false,
					"evaluation_merge_gate": true
				},
				"only_allow_merge_if_all_discussions_are_resolved": true,
				"only_allow_merge_if_pipeline_succeeds": true
			}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL + "/api/v4"}, server.Client())
	setting, err := client.GetRemoteMrSetting(context.Background(), "101")
	if err != nil {
		t.Fatalf("GetRemoteMrSetting failed: %v", err)
	}
	if requestedPath != "/api/v4/projects/101/merge_requests/setting" {
		t.Fatalf("expected singular path /merge_requests/setting, got %q", requestedPath)
	}
	if !setting.MergeRequestSetting.DisableMergeBySelf || !setting.MergeRequestSetting.EvaluationMergeGate {
		t.Fatalf("unexpected MR setting parsed: %+v", setting.MergeRequestSetting)
	}
	if !setting.OnlyAllowMergeIfPipelineSucceeds || !setting.OnlyAllowMergeIfAllDiscussionsAreResolved {
		t.Fatalf("unexpected outer MR setting fields: %+v", setting)
	}
}

func TestGetRemoteRepoDetail_FlexibleLanguageAndStatistics(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		langJSON string
		wantLang string
	}{
		{name: "Array format", langJSON: `["Go", "#00ADD8"]`, wantLang: "Go"},
		{name: "String format", langJSON: `"Python"`, wantLang: "Python"},
		{name: "Empty string", langJSON: `""`, wantLang: ""},
		{name: "Null value", langJSON: `null`, wantLang: ""},
		{name: "Empty array", langJSON: `[]`, wantLang: ""},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotStatsQuery string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotStatsQuery = r.URL.Query().Get("statistics")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{
					"id": 101,
					"name": "repo",
					"visibility": "private",
					"security": "confidential",
					"main_repository_language": ` + tc.langJSON + `,
					"statistics": {"storage_size": 12.5}
				}`))
			}))
			defer server.Close()

			client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
			detail, err := client.GetRemoteRepoDetail(context.Background(), "101")
			if err != nil {
				t.Fatalf("GetRemoteRepoDetail failed: %v", err)
			}
			if gotStatsQuery != "true" {
				t.Errorf("expected statistics=true query param, got %q", gotStatsQuery)
			}
			if detail.MainRepositoryLanguage.String() != tc.wantLang {
				t.Errorf("expected language %q, got %q", tc.wantLang, detail.MainRepositoryLanguage.String())
			}
			if detail.Statistics.StorageSize != 12.5 {
				t.Errorf("expected storage_size 12.5, got %v", detail.Statistics.StorageSize)
			}
		})
	}

	var emptyLang FlexibleLanguage
	if err := json.Unmarshal([]byte(`["TypeScript", "#3178C6"]`), &emptyLang); err != nil {
		t.Fatalf("FlexibleLanguage unmarshal failed: %v", err)
	}
	if emptyLang.String() != "TypeScript" {
		t.Fatalf("expected TypeScript, got %q", emptyLang.String())
	}
}

func TestGetRemoteProtectedBranches_WrapperAndPermissions(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/projects/101/protected_branches" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"total": 2,
			"protected_branches": [
				{
					"name": "master",
					"developers_can_push": false,
					"developers_can_merge": false,
					"committer_can_push": false,
					"committer_can_merge": true,
					"master_can_push": false,
					"master_can_merge": true,
					"maintainer_can_push": false,
					"maintainer_can_merge": true,
					"owner_can_push": false,
					"owner_can_merge": true,
					"no_one_can_push": true,
					"no_one_can_merge": false,
					"push_users": [],
					"merge_users": []
				},
				{
					"name": "empty-rule",
					"no_one_can_push": true,
					"no_one_can_merge": true,
					"push_users": [],
					"merge_users": []
				}
			]
		}`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
	branches, err := client.GetRemoteProtectedBranches(context.Background(), "101")
	if err != nil {
		t.Fatalf("GetRemoteProtectedBranches failed: %v", err)
	}
	if len(branches) != 2 {
		t.Fatalf("expected 2 protected branches, got %d", len(branches))
	}
	if branches[0].Name != "master" || branches[0].HasPushPermission() || !branches[0].HasMergePermission() || branches[0].IsEmptyRule() {
		t.Fatalf("unexpected master protected branch flags: %+v", branches[0])
	}
	if branches[1].Name != "empty-rule" || !branches[1].IsEmptyRule() {
		t.Fatalf("expected empty-rule to be detected as empty rule: %+v", branches[1])
	}
}

func TestGetRemoteVerifyServices_ParsesWithoutPrivateKey(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/projects/101/mr_verify_services" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[
			{
				"id": 77,
				"name": "default",
				"active": true,
				"verify_url": "http://pipeline.local:8082/api/merge-gate",
				"applied_branches": "master,main",
				"private_key": "super-secret-private-key",
				"auth_user": "bot"
			}
		]`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
	services, err := client.GetRemoteVerifyServices(context.Background(), "101")
	if err != nil {
		t.Fatalf("GetRemoteVerifyServices failed: %v", err)
	}
	if len(services) != 1 || services[0].ID != 77 || !services[0].Active || services[0].VerifyURL != "http://pipeline.local:8082/api/merge-gate" {
		t.Fatalf("unexpected verify services: %+v", services)
	}
}

func TestGetRemoteRepoMembers_MembersAllPagination(t *testing.T) {
	t.Parallel()

	var requestedPages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/projects/101/members/all" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("expected per_page=100, got %q", r.URL.Query().Get("per_page"))
		}
		page := r.URL.Query().Get("page")
		requestedPages = append(requestedPages, page)
		if page == "1" {
			w.Header().Set("x-next-page", "2")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1,"username":"u1","domain_group":"GRP-1"}]`))
			return
		}
		if page == "2" {
			w.Header().Set("x-next-page", "")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":2,"username":"u2","domain_group":"GRP-2"}]`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
	members, err := client.GetRemoteRepoMembers(context.Background(), "101")
	if err != nil {
		t.Fatalf("GetRemoteRepoMembers failed: %v", err)
	}
	if len(members) != 2 || members[0].Username != "u1" || members[1].Username != "u2" {
		t.Fatalf("unexpected paginated members: %+v", members)
	}
	if strings.Join(requestedPages, ",") != "1,2" {
		t.Fatalf("expected serial pages 1,2, got %v", requestedPages)
	}
}

func TestUpdateRemoteRepoSecurity(t *testing.T) {
	t.Parallel()

	t.Run("成对更新 visibility 和 security 并支持独立更新 request_access_enabled", func(t *testing.T) {
		var receivedBodies []map[string]interface{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPut || r.URL.Path != "/projects/101" {
				t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			raw, _ := io.ReadAll(r.Body)
			var body map[string]interface{}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatalf("invalid json body: %v", err)
			}
			receivedBodies = append(receivedBodies, body)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":101}`))
		}))
		defer server.Close()

		client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
		if err := client.UpdateRemoteRepoSecurity(context.Background(), "101", RepoSecurityUpdatePayload{
			Visibility: "private",
			Security:   "confidential",
		}); err != nil {
			t.Fatalf("UpdateRemoteRepoSecurity paired failed: %v", err)
		}

		reqAccess := false
		if err := client.UpdateRemoteRepoSecurity(context.Background(), "101", RepoSecurityUpdatePayload{
			RequestAccessEnabled: &reqAccess,
		}); err != nil {
			t.Fatalf("UpdateRemoteRepoSecurity request_access_enabled failed: %v", err)
		}

		if len(receivedBodies) != 2 {
			t.Fatalf("expected 2 requests, got %d", len(receivedBodies))
		}
		if receivedBodies[0]["visibility"] != "private" || receivedBodies[0]["security"] != "confidential" {
			t.Fatalf("unexpected paired body: %#v", receivedBodies[0])
		}
		if v, ok := receivedBodies[1]["request_access_enabled"].(bool); !ok || v {
			t.Fatalf("expected request_access_enabled=false, got %#v", receivedBodies[1])
		}
	})

	t.Run("参数校验拒绝单传或非法枚举并识别 CH.00401008", func(t *testing.T) {
		var calls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":"CH.00401008","message":"no permission"}`))
		}))
		defer server.Close()

		client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())

		if err := client.UpdateRemoteRepoSecurity(context.Background(), "101", RepoSecurityUpdatePayload{}); err == nil {
			t.Fatalf("expected error on empty payload")
		}
		if err := client.UpdateRemoteRepoSecurity(context.Background(), "101", RepoSecurityUpdatePayload{Visibility: "private"}); err == nil {
			t.Fatalf("expected error when security missing")
		}
		if err := client.UpdateRemoteRepoSecurity(context.Background(), "101", RepoSecurityUpdatePayload{Security: "confidential"}); err == nil {
			t.Fatalf("expected error when visibility missing")
		}
		if err := client.UpdateRemoteRepoSecurity(context.Background(), "101", RepoSecurityUpdatePayload{Visibility: "public", Security: "confidential"}); err == nil {
			t.Fatalf("expected error for invalid visibility public")
		}
		if err := client.UpdateRemoteRepoSecurity(context.Background(), "101", RepoSecurityUpdatePayload{Visibility: "internal", Security: "inner_source"}); err == nil {
			t.Fatalf("expected error for invalid security inner_source")
		}
		if calls != 0 {
			t.Fatalf("expected 0 HTTP calls on validation error, got %d", calls)
		}

		err := client.UpdateRemoteRepoSecurity(context.Background(), "101", RepoSecurityUpdatePayload{
			Visibility: "private",
			Security:   "open_source",
		})
		if !IsUnauthorizedCodeHubErr(err) {
			t.Fatalf("expected CH.00401008 error, got %v", err)
		}
	})
}

func TestUpdateRemoteMrSetting(t *testing.T) {
	t.Parallel()

	var calls int
	var gotBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPut || r.URL.Path != "/projects/101/merge_requests/setting" {
			t.Fatalf("expected PUT /projects/101/merge_requests/setting, got %s %s", r.Method, r.URL.Path)
		}
		if calls == 2 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":"CH.00401008","message":"no permission"}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":true}}`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())

	if err := client.UpdateRemoteMrSetting(context.Background(), "101", nil); err == nil {
		t.Fatalf("expected error on empty patch")
	}
	if calls != 0 {
		t.Fatalf("expected 0 HTTP calls on empty patch, got %d", calls)
	}

	err := client.UpdateRemoteMrSetting(context.Background(), "101", map[string]interface{}{
		"disable_merge_by_self":                 true,
		"only_allow_merge_if_pipeline_succeeds": true,
	})
	if err != nil {
		t.Fatalf("UpdateRemoteMrSetting failed: %v", err)
	}
	if gotBody["disable_merge_by_self"] != true || gotBody["only_allow_merge_if_pipeline_succeeds"] != true {
		t.Fatalf("unexpected patch payload: %#v", gotBody)
	}

	err403 := client.UpdateRemoteMrSetting(context.Background(), "101", map[string]interface{}{"can_force_merge": false})
	if !IsUnauthorizedCodeHubErr(err403) {
		t.Fatalf("expected IsUnauthorizedCodeHubErr true, got %v", err403)
	}
}

func TestProtectedBranchWriteMethods(t *testing.T) {
	t.Parallel()

	var createCalls, protectCalls int
	var lastProtectBody map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/projects/101/protected_branches":
			createCalls++
			if createCalls == 2 {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"code":"CH.00404001","message":"protected branch already exists"}`))
				return
			}
			raw, _ := io.ReadAll(r.Body)
			var body map[string]interface{}
			_ = json.Unmarshal(raw, &body)
			if len(body) != 1 || body["name"] != "main" {
				t.Fatalf("unexpected CreateEmptyProtectedBranch payload: %#v", body)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"main"}`))
		case r.Method == http.MethodPut && r.URL.Path == "/projects/101/repository/branches/protect":
			protectCalls++
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &lastProtectBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"name":"main"}`))
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())

	if err := client.CreateEmptyProtectedBranch(context.Background(), "101", " "); err == nil {
		t.Fatalf("expected error on blank branchName")
	}
	if err := client.CreateEmptyProtectedBranch(context.Background(), "101", "main"); err != nil {
		t.Fatalf("CreateEmptyProtectedBranch failed: %v", err)
	}
	errConflict := client.CreateEmptyProtectedBranch(context.Background(), "101", "main")
	if !IsProtectedBranchExistsErr(errConflict) {
		t.Fatalf("expected CH.00404001 conflict error, got %v", errConflict)
	}

	if err := client.UpdateProtectedBranch(context.Background(), "101", UpdateProtectedBranchInput{Name: "main"}); err == nil {
		t.Fatalf("expected error when no update fields provided")
	}

	pushLevels := ""
	mergeLevels := "35,40,50"
	pushUser := ""
	if err := client.UpdateProtectedBranch(context.Background(), "101", UpdateProtectedBranchInput{
		Name:              "main",
		PushAccessLevels:  &pushLevels,
		MergeAccessLevels: &mergeLevels,
		PushUser:          &pushUser,
	}); err != nil {
		t.Fatalf("UpdateProtectedBranch failed: %v", err)
	}
	if protectCalls != 1 {
		t.Fatalf("expected 1 protect PUT call, got %d", protectCalls)
	}
	als, ok := lastProtectBody["access_level_string"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected access_level_string object in body, got %#v", lastProtectBody)
	}
	if v, ok := als["push_access_levels"]; !ok || v != "" {
		t.Fatalf("expected access_level_string.push_access_levels=\"\", got %#v", als)
	}
	if als["merge_access_levels"] != "35,40,50" {
		t.Fatalf("expected access_level_string.merge_access_levels=35,40,50, got %#v", als["merge_access_levels"])
	}
	if _, bad := lastProtectBody["push_access_levels"]; bad {
		t.Fatalf("top-level push_access_levels must not be sent (server misinterprets it), got %#v", lastProtectBody)
	}
	if _, bad := lastProtectBody["merge_access_levels"]; bad {
		t.Fatalf("top-level merge_access_levels must not be sent (server misinterprets it), got %#v", lastProtectBody)
	}
	if v, ok := lastProtectBody["push_user"]; !ok || v != "" {
		t.Fatalf("expected push_user=\"\", got %#v", lastProtectBody)
	}

	// 验证 ConfigureBranchProtection 容忍 409 CH.00404001 并读取自定义 ProtectPushLevels/ProtectMergeLevels
	customClient := NewHTTPClient(models.CodeHubConfig{
		BaseURL:                 server.URL,
		ConfigureProtectionBody: `{"name":"{BRANCH_PATTERN}"}`,
		ProtectPushLevels:       "40",
		ProtectMergeLevels:      "40,50",
	}, server.Client())
	if err := customClient.ConfigureBranchProtection(context.Background(), "101", "main"); err != nil {
		t.Fatalf("ConfigureBranchProtection should tolerate 409 CH.00404001 and proceed to PUT, got: %v", err)
	}
	if protectCalls != 2 {
		t.Fatalf("expected 2nd protect PUT call after 409, got %d", protectCalls)
	}
	als2, ok := lastProtectBody["access_level_string"].(map[string]interface{})
	if !ok || als2["push_access_levels"] != "40" || als2["merge_access_levels"] != "40,50" {
		t.Fatalf("expected custom protect levels in access_level_string, got %#v", lastProtectBody)
	}
}

func TestRemoteVerifyServiceCRUD(t *testing.T) {
	t.Parallel()

	var scenario string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/projects/101/mr_verify_services":
			switch scenario {
			case "invalid_url":
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"code":"CH.00408040","message":"verify_url unreachable"}`))
			case "probe_fail":
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"code":"CH.00405174","message":"verify probe failed"}`))
			default:
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":9,"name":"default","active":true,"verify_url":"http://pipeline.local:8082/api/merge-gate","applied_branches":"main"}`))
			}
		case r.Method == http.MethodPut && r.URL.Path == "/projects/101/mr_verify_services/9":
			if scenario == "missing_applied_branches" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":"CH.00401999","message":"applied_branches required"}`))
				return
			}
			raw, _ := io.ReadAll(r.Body)
			var body map[string]interface{}
			_ = json.Unmarshal(raw, &body)
			if body["applied_branches"] != "main,master" {
				t.Fatalf("expected full applied_branches in PUT, got %#v", body)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":9,"name":"default","active":true,"verify_url":"http://pipeline.local:8082/api/merge-gate","applied_branches":"main,master"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/projects/101/mr_verify_services/9":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())

	if _, err := client.CreateRemoteVerifyService(context.Background(), "101", VerifyServicePayload{Name: "default"}); err == nil {
		t.Fatalf("expected validation error when verify_url/applied_branches missing")
	}

	created, err := client.CreateRemoteVerifyService(context.Background(), "101", VerifyServicePayload{
		Name:            "default",
		Active:          true,
		VerifyURL:       "http://pipeline.local:8082/api/merge-gate",
		AppliedBranches: "main",
	})
	if err != nil || created.ID != 9 {
		t.Fatalf("CreateRemoteVerifyService failed: %v, resp=%+v", err, created)
	}

	scenario = "invalid_url"
	_, errInvalidURL := client.CreateRemoteVerifyService(context.Background(), "101", VerifyServicePayload{
		Name:            "default",
		Active:          true,
		VerifyURL:       "http://127.0.0.1:8082/api/merge-gate",
		AppliedBranches: "main",
	})
	if !IsVerifyServiceInvalidURLErr(errInvalidURL) {
		t.Fatalf("expected CH.00408040, got %v", errInvalidURL)
	}

	scenario = "probe_fail"
	_, errProbe := client.CreateRemoteVerifyService(context.Background(), "101", VerifyServicePayload{
		Name:            "default",
		Active:          true,
		VerifyURL:       "http://pipeline.local:8082/api/merge-gate",
		AppliedBranches: "main",
	})
	if !IsVerifyServiceProbeErr(errProbe) {
		t.Fatalf("expected CH.00405174, got %v", errProbe)
	}

	scenario = ""
	if _, err := client.UpdateRemoteVerifyService(context.Background(), "101", 9, VerifyServicePayload{
		Name:      "default",
		VerifyURL: "http://pipeline.local:8082/api/merge-gate",
	}); err == nil {
		t.Fatalf("expected validation error when applied_branches missing on update")
	}

	scenario = "missing_applied_branches"
	_, err400 := client.UpdateRemoteVerifyService(context.Background(), "101", 9, VerifyServicePayload{
		Name:            "default",
		Active:          true,
		VerifyURL:       "http://pipeline.local:8082/api/merge-gate",
		AppliedBranches: "main",
	})
	if !IsCodeHubErrorCode(err400, ErrCodeInvalidParam) {
		t.Fatalf("expected CH.00401999, got %v", err400)
	}

	scenario = ""
	updated, err := client.UpdateRemoteVerifyService(context.Background(), "101", 9, VerifyServicePayload{
		Name:            "default",
		Active:          true,
		VerifyURL:       "http://pipeline.local:8082/api/merge-gate",
		AppliedBranches: "main,master",
	})
	if err != nil || updated.AppliedBranches != "main,master" {
		t.Fatalf("UpdateRemoteVerifyService failed: %v, resp=%+v", err, updated)
	}

	if err := client.DeleteRemoteVerifyService(context.Background(), "101", 0); err == nil {
		t.Fatalf("expected error on serviceID=0")
	}
	if err := client.DeleteRemoteVerifyService(context.Background(), "101", 9); err != nil {
		t.Fatalf("DeleteRemoteVerifyService failed: %v", err)
	}
}

func TestHTTPClient_RateLimitPerMinute(t *testing.T) {
	t.Parallel()

	var hitCount int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hitCount, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"merge_request_setting":{"project_id":101}}`))
	}))
	defer server.Close()

	// 6000/min = 100 req/s => 10ms/次；burst=1 时 4 次并发请求至少 3 个间隔（>= 25ms）
	client := NewHTTPClient(models.CodeHubConfig{
		BaseURL:            server.URL + "/api/v4",
		RateLimitPerMinute: 6000,
	}, server.Client())
	if client.RateLimiter() == nil || client.RateLimiter().PerMinute() != 6000 {
		t.Fatalf("expected RateLimiter PerMinute=6000, got %+v", client.RateLimiter())
	}

	const calls = 4
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	start := time.Now()
	for i := 0; i < calls; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := client.GetRemoteMrSetting(context.Background(), "101"); err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)

	if len(errs) > 0 {
		t.Fatalf("unexpected GetRemoteMrSetting errors: %v", errs)
	}
	if got := atomic.LoadInt32(&hitCount); got != calls {
		t.Fatalf("expected %d remote requests, got %d", calls, got)
	}
	if elapsed < 25*time.Millisecond {
		t.Fatalf("expected 4 calls at 6000/min to take >= 25ms, took %s", elapsed)
	}
}

func TestHTTPClient_RateLimitContextCancel(t *testing.T) {
	t.Parallel()

	var hitCount int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hitCount, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"merge_request_setting":{"project_id":101}}`))
	}))
	defer server.Close()

	// 60/min = 1 req/s
	client := NewHTTPClient(models.CodeHubConfig{
		BaseURL:            server.URL + "/api/v4",
		RateLimitPerMinute: 60,
	}, server.Client())

	if _, err := client.GetRemoteMrSetting(context.Background(), "101"); err != nil {
		t.Fatalf("first GetRemoteMrSetting failed: %v", err)
	}

	ctxShort, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := client.GetRemoteMrSetting(ctxShort, "101")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if got := atomic.LoadInt32(&hitCount); got != 1 {
		t.Fatalf("expected only 1 remote request when second timed out waiting for limiter, got %d", got)
	}
}

func TestHTTPClient_429TriggersLimiterCooldown(t *testing.T) {
	t.Parallel()

	var hitCount int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&hitCount, 1)
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"too many requests"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"merge_request_setting":{"project_id":101}}`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{
		BaseURL: server.URL + "/api/v4",
	}, server.Client())
	lim := utils.NewRateLimiter(utils.RateLimiterOptions{
		PerMinute:       6000,
		DefaultCooldown: 150 * time.Millisecond,
		MaxCooldown:     300 * time.Millisecond,
	})
	client.SetRateLimiter(lim)

	_, err := client.GetRemoteMrSetting(context.Background(), "101")
	if !IsTooManyRequestsErr(err) {
		t.Fatalf("expected 429 error on first request, got %v", err)
	}

	// 立即发起第二次请求，应被全局冷却阻塞并超时（不会打到远端）
	shortCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := client.GetRemoteMrSetting(shortCtx, "101"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected second request during cooldown to time out, got %v", err)
	}
	if got := atomic.LoadInt32(&hitCount); got != 1 {
		t.Fatalf("expected second request blocked by cooldown, got hits=%d", got)
	}

	// 冷却结束后再次请求应成功恢复
	if _, err := client.GetRemoteMrSetting(context.Background(), "101"); err != nil {
		t.Fatalf("expected request after cooldown to succeed, got %v", err)
	}
	if got := atomic.LoadInt32(&hitCount); got != 2 {
		t.Fatalf("expected 2 remote hits after recovery, got %d", got)
	}
}

func TestHTTPClient_WithRepoDetailCache(t *testing.T) {
	t.Parallel()

	var hitCount int32
	var returnErr atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hitCount, 1)
		if returnErr.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":101,"name":"demo","branch_count":3}`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{
		BaseURL: server.URL + "/api/v4",
	}, server.Client())

	// 错误响应不缓存
	returnErr.Store(true)
	cachedCtx := WithRepoDetailCache(context.Background())
	if _, err := client.GetRemoteRepoDetail(cachedCtx, "101"); err == nil {
		t.Fatalf("expected error when server returns 500")
	}

	// 成功响应后写入缓存，第二次调用复用缓存且不修改缓存副本
	returnErr.Store(false)
	d1, err := client.GetRemoteRepoDetail(cachedCtx, "101")
	if err != nil {
		t.Fatalf("GetRemoteRepoDetail failed: %v", err)
	}
	d1.Name = "mutated-local-copy"
	d2, err := client.GetRemoteRepoDetail(cachedCtx, "101")
	if err != nil {
		t.Fatalf("cached GetRemoteRepoDetail failed: %v", err)
	}
	if d2.Name != "demo" || d2.BranchCount != 3 {
		t.Fatalf("expected isolated cached detail, got %+v", d2)
	}
	if got := atomic.LoadInt32(&hitCount); got != 2 {
		t.Fatalf("expected 2 HTTP hits (1 failed + 1 cached miss), got %d", got)
	}

	// 未携带缓存的普通 ctx 仍正常请求远端
	if _, err := client.GetRemoteRepoDetail(context.Background(), "101"); err != nil {
		t.Fatalf("uncached GetRemoteRepoDetail failed: %v", err)
	}
	if got := atomic.LoadInt32(&hitCount); got != 3 {
		t.Fatalf("expected 3rd HTTP hit for uncached context, got %d", got)
	}
}

func TestRegisterWebhook(t *testing.T) {
	t.Parallel()

	var receivedPostMethod, receivedPostPath, receivedPostPayload string
	var receivedPutMethod, receivedPutPath, receivedPutPayload string
	var putCount int

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPost {
			receivedPostMethod = r.Method
			receivedPostPath = r.URL.Path
			receivedPostPayload = string(body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		if r.Method == http.MethodPut {
			putCount++
			receivedPutMethod = r.Method
			receivedPutPath = r.URL.Path
			receivedPutPayload = string(body)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"success"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	// 1. 基于 BaseURL 自动派生 /projects/{id}/hooks 与 /projects/{id}/merge_requests/setting
	cfgDerived := models.CodeHubConfig{
		BaseURL:                server.URL + "/api/v4",
		CreateWebhookBody:      `{"url":"{WEBHOOK_URL}","repo_id":"{REPO_ID}"}`,
		WebhookCallbackURL:     "http://callback.local",
		UpdateRepoSettingsBody: `{"project_id":"{PROJECT_ID}","enabled":true}`,
	}
	client := NewHTTPClient(cfgDerived, server.Client())
	if err := client.RegisterWebhook(context.Background(), "project-123", nil); err != nil {
		t.Fatalf("RegisterWebhook(derived) failed: %v", err)
	}
	if receivedPostMethod != http.MethodPost || receivedPostPath != "/api/v4/projects/project-123/hooks" {
		t.Errorf("unexpected POST: %s %s", receivedPostMethod, receivedPostPath)
	}
	if receivedPostPayload != `{"repo_id":"project-123","url":"http://callback.local"}` {
		t.Errorf("unexpected POST body: %q", receivedPostPayload)
	}
	if receivedPutMethod != http.MethodPut || receivedPutPath != "/api/v4/projects/project-123/merge_requests/setting" {
		t.Errorf("unexpected PUT: %s %s", receivedPutMethod, receivedPutPath)
	}
	if receivedPutPayload != `{"enabled":true,"project_id":"project-123"}` {
		t.Errorf("unexpected PUT body: %q", receivedPutPayload)
	}

	// 2. 留空 UpdateRepoSettingsBody 时仅注册 Webhook，不触发 PUT
	putCount = 0
	noSettingsClient := NewHTTPClient(models.CodeHubConfig{
		BaseURL:            server.URL + "/api/v4",
		CreateWebhookBody:  `{"url":"{WEBHOOK_URL}"}`,
		WebhookCallbackURL: "http://callback.local",
	}, server.Client())
	if err := noSettingsClient.RegisterWebhook(context.Background(), "project-123", nil); err != nil {
		t.Fatalf("RegisterWebhook(no settings body) failed: %v", err)
	}
	if putCount != 0 {
		t.Fatalf("expected 0 PUT calls when UpdateRepoSettingsBody is empty, got %d", putCount)
	}

	// 3. 显式 URL 覆写优先级高于 BaseURL 派生
	overrideClient := NewHTTPClient(models.CodeHubConfig{
		BaseURL:                server.URL + "/api/v4",
		CreateWebhookURL:       server.URL + "/custom/{REPO_ID}/hooks",
		CreateWebhookBody:      `{"url":"{WEBHOOK_URL}"}`,
		WebhookCallbackURL:     "http://callback.local",
		UpdateRepoSettingsURL:  server.URL + "/custom/{REPO_ID}/settings",
		UpdateRepoSettingsBody: `{"enabled":true}`,
	}, server.Client())
	if err := overrideClient.RegisterWebhook(context.Background(), "456", nil); err != nil {
		t.Fatalf("RegisterWebhook(override) failed: %v", err)
	}
	if receivedPostPath != "/custom/456/hooks" || receivedPutPath != "/custom/456/settings" {
		t.Fatalf("expected override URLs used, got post=%s put=%s", receivedPostPath, receivedPutPath)
	}
}

func TestCheckWebhookRegistered_PaginationAndNoTokenLeak(t *testing.T) {
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	defer log.SetOutput(os.Stderr)

	var requestedPaths []string
	var requestedPages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPaths = append(requestedPaths, r.URL.Path)
		page := r.URL.Query().Get("page")
		requestedPages = append(requestedPages, page)
		if page == "1" {
			w.Header().Set("x-next-page", "2")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1,"url":"https://other.local/hook","token":"super-secret-token-p1"}]`))
			return
		}
		if page == "2" {
			w.Header().Set("x-next-page", "")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":2,"url":"http://pipeline.local:8082/api/webhook","token":"super-secret-token-p2"}]`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()

	cfg := models.CodeHubConfig{
		BaseURL:            server.URL + "/api/v4",
		WebhookCallbackURL: "http://pipeline.local:8082/api/webhook",
	}
	client := NewHTTPClient(cfg, server.Client())

	registered, err := client.CheckWebhookRegistered(context.Background(), "101", nil)
	if err != nil {
		t.Fatalf("CheckWebhookRegistered failed: %v", err)
	}
	if !registered {
		t.Fatalf("expected webhook to be found on page 2")
	}
	if len(requestedPaths) != 2 || requestedPaths[0] != "/api/v4/projects/101/hooks" {
		t.Fatalf("expected BaseURL-derived /api/v4/projects/101/hooks, got %v", requestedPaths)
	}
	if strings.Join(requestedPages, ",") != "1,2" {
		t.Fatalf("expected serial page traversal 1,2, got %v", requestedPages)
	}
	if strings.Contains(logBuf.String(), "super-secret-token") {
		t.Fatalf("webhook secret token must not be leaked to logs")
	}

	// 验证未配置 WebhookCallbackURL 时返回错误，不误判 true
	emptyCfgClient := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
	if _, err := emptyCfgClient.CheckWebhookRegistered(context.Background(), "101", nil); err == nil {
		t.Fatal("expected error when webhook_callback_url is empty")
	}

	// 验证 500 报错时不泄漏响应中的明文 token
	errServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"token":"super-secret-token-err"}`))
	}))
	defer errServer.Close()
	errClient := NewHTTPClient(models.CodeHubConfig{
		BaseURL:            errServer.URL + "/api/v4",
		WebhookCallbackURL: "http://pipeline.local:8082/api/webhook",
	}, errServer.Client())
	if _, err := errClient.CheckWebhookRegistered(context.Background(), "101", nil); err == nil {
		t.Fatal("expected error on 500 response")
	}
	if strings.Contains(logBuf.String(), "super-secret-token-err") {
		t.Fatalf("webhook error response secret token must not be leaked to logs")
	}
}

func TestHTTPClient_WebhookRateLimitAnd429Cooldown(t *testing.T) {
	t.Parallel()

	var hitCount int32
	var return429 atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hitCount, 1)
		if return429.Swap(false) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limit"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[{"id":1,"url":"http://pipeline.local:8082/api/webhook"}]`))
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{
		BaseURL:            server.URL + "/api/v4",
		WebhookCallbackURL: "http://pipeline.local:8082/api/webhook",
	}, server.Client())
	client.SetRateLimiter(utils.NewRateLimiter(utils.RateLimiterOptions{
		PerMinute:       6000,
		DefaultCooldown: 50 * time.Millisecond,
		MaxCooldown:     120 * time.Millisecond,
	}))

	start := time.Now()
	for i := 0; i < 3; i++ {
		ok, err := client.CheckWebhookRegistered(context.Background(), "101", nil)
		if err != nil || !ok {
			t.Fatalf("CheckWebhookRegistered call %d failed: ok=%v err=%v", i, ok, err)
		}
	}
	if elapsed := time.Since(start); elapsed < 18*time.Millisecond {
		t.Fatalf("expected 3 calls at 6000/min to take >= 18ms, took %s", elapsed)
	}

	return429.Store(true)
	if _, err := client.CheckWebhookRegistered(context.Background(), "101", nil); !IsTooManyRequestsErr(err) {
		t.Fatalf("expected 429 CodeHubAPIError, got %v", err)
	}
	hitsAfter429 := atomic.LoadInt32(&hitCount)
	shortCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := client.CheckWebhookRegistered(shortCtx, "101", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected second webhook check during cooldown to time out, got %v", err)
	}
	if got := atomic.LoadInt32(&hitCount); got != hitsAfter429 {
		t.Fatalf("expected cooldown to prevent hit during cooldown, got %d vs %d", got, hitsAfter429)
	}
}

func TestHTTPClient_WebhookHeadersMerge(t *testing.T) {
	t.Parallel()

	type capturedHeaders struct {
		method string
		path   string
		header http.Header
	}
	var calls []capturedHeaders

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, capturedHeaders{
			method: r.Method,
			path:   r.URL.Path,
			header: r.Header.Clone(),
		})
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/101/hooks":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1,"url":"http://callback.local/api/webhook"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v4/projects/101/hooks":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":2}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/v4/projects/101/merge_requests/setting":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	cfg := models.CodeHubConfig{
		BaseURL:                server.URL + "/api/v4",
		CreateWebhookBody:      `{"url":"{WEBHOOK_URL}"}`,
		WebhookCallbackURL:     "http://callback.local/api/webhook",
		UpdateRepoSettingsBody: `{"disable_merge_by_self":true}`,
		Headers: map[string]string{
			"X-Apig-AppCode": "appcode-secret",
			"private-token":  "svc-token-001",
		},
	}
	client := NewHTTPClient(cfg, server.Client())

	// 1) 调用方传 nil：CheckWebhookRegistered 与 RegisterWebhook（含 UpdateRepoSettings）均携带 APIG 鉴权头
	ok, err := client.CheckWebhookRegistered(context.Background(), "101", nil)
	if err != nil || !ok {
		t.Fatalf("CheckWebhookRegistered(nil) failed: ok=%v err=%v", ok, err)
	}
	if err := client.RegisterWebhook(context.Background(), "101", nil); err != nil {
		t.Fatalf("RegisterWebhook(nil) failed: %v", err)
	}

	// 2) 调用方传 prepareRequestHeaders 风格非空 map：必须保留 APIG 鉴权头并合并透传头
	uiHeaders := map[string]string{
		"Cookie":           "prod_session=abc",
		"x-requested-with": "XMLHttpRequest",
	}
	ok, err = client.CheckWebhookRegistered(context.Background(), "101", uiHeaders)
	if err != nil || !ok {
		t.Fatalf("CheckWebhookRegistered(uiHeaders) failed: ok=%v err=%v", ok, err)
	}
	if err := client.RegisterWebhook(context.Background(), "101", uiHeaders); err != nil {
		t.Fatalf("RegisterWebhook(uiHeaders) failed: %v", err)
	}

	// 3) 调用方显式传大小写不同同名键与空白值：仅非空白值按小写去重覆盖，不污染原配置与入参
	overrideHeaders := map[string]string{
		"Private-Token":  "caller-override-token",
		"X-Apig-AppCode": "   ",
	}
	if err := client.UpdateRepoSettings(context.Background(), "101", overrideHeaders); err != nil {
		t.Fatalf("UpdateRepoSettings(overrideHeaders) failed: %v", err)
	}

	if len(calls) != 7 {
		t.Fatalf("expected 7 HTTP calls, got %d", len(calls))
	}
	for i := 0; i < 6; i++ {
		if got := calls[i].header.Get("X-Apig-AppCode"); got != "appcode-secret" {
			t.Fatalf("call %d (%s %s) missing X-Apig-AppCode, got %q", i, calls[i].method, calls[i].path, got)
		}
		if got := calls[i].header.Get("private-token"); got != "svc-token-001" {
			t.Fatalf("call %d (%s %s) expected private-token=svc-token-001, got %q", i, calls[i].method, calls[i].path, got)
		}
	}
	for i := 3; i < 6; i++ {
		if got := calls[i].header.Get("Cookie"); got != "prod_session=abc" {
			t.Fatalf("call %d expected merged Cookie header, got %q", i, got)
		}
		if got := calls[i].header.Get("x-requested-with"); got != "XMLHttpRequest" {
			t.Fatalf("call %d expected merged x-requested-with header, got %q", i, got)
		}
	}
	if got := calls[6].header.Get("private-token"); got != "caller-override-token" {
		t.Fatalf("expected case-insensitive override private-token=caller-override-token, got %q", got)
	}
	if got := calls[6].header.Get("X-Apig-AppCode"); got != "appcode-secret" {
		t.Fatalf("blank caller override must not erase X-Apig-AppCode, got %q", got)
	}
	if _, leaked := uiHeaders["X-Apig-AppCode"]; leaked {
		t.Fatalf("buildHeaders must not mutate caller map: %#v", uiHeaders)
	}
}

// TestHTTPClient_WithExtraHeaders 验证身份客户端包装：Bearer 覆盖/空白值删除默认头/原实例不受影响/限流器共享。
func TestHTTPClient_WithExtraHeaders(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var seenAuth, seenPrivateToken, seenAppCode []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		seenPrivateToken = append(seenPrivateToken, r.Header.Get("private-token"))
		seenAppCode = append(seenAppCode, r.Header.Get("X-Apig-AppCode"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"open_source","request_access_enabled":true,"disable_self_approval":false}`))
	}))
	defer server.Close()

	cfg := models.CodeHubConfig{
		BaseURL:                server.URL + "/api/v4",
		UpdateRepoSettingsBody: `{"disable_merge_by_self":true}`,
		Headers: map[string]string{
			"X-Apig-AppCode": "appcode-secret",
			"private-token":  "svc-token-001",
		},
	}
	client := NewHTTPClient(cfg, server.Client())

	// 限流器共享：先注入再包装
	limiter := utils.NewRateLimiterPerMinute(60, 1)
	client.SetRateLimiter(limiter)

	// 模拟用户身份：Bearer 覆盖 + 移除服务 private-token（保留 X-Apig-AppCode）
	userClient := client.WithExtraHeaders(map[string]string{
		"Authorization": "Bearer user-token-999",
		"private-token": "",
	})

	if err := userClient.UpdateRepoSettings(context.Background(), "101", nil); err != nil {
		t.Fatalf("user client call: %v", err)
	}
	mu.Lock()
	if len(seenAuth) != 1 || seenAuth[0] != "Bearer user-token-999" {
		t.Fatalf("expected user Bearer header, got %v", seenAuth)
	}
	if len(seenPrivateToken) != 1 || seenPrivateToken[0] != "" {
		t.Fatalf("expected private-token removed, got %q", seenPrivateToken)
	}
	if len(seenAppCode) != 1 || seenAppCode[0] != "appcode-secret" {
		t.Fatalf("expected X-Apig-AppCode preserved, got %v", seenAppCode)
	}
	mu.Unlock()

	// 原实例（服务身份）不受影响
	if err := client.UpdateRepoSettings(context.Background(), "101", nil); err != nil {
		t.Fatalf("service client call: %v", err)
	}
	mu.Lock()
	last := len(seenAuth) - 1
	if seenAuth[last] != "" || seenPrivateToken[last] != "svc-token-001" {
		t.Fatalf("original client headers changed: auth=%q private-token=%q", seenAuth[last], seenPrivateToken[last])
	}
	mu.Unlock()

	// 限流器共享验证
	if got := userClient.(*HTTPClient).RateLimiter(); got != limiter {
		t.Fatal("expected wrapped client to share the rate limiter")
	}

	// 空 extra 返回原实例
	if got := client.WithExtraHeaders(nil); got != client {
		t.Fatal("expected same instance for empty extra headers")
	}

	// 大小写不敏感删除默认头 + WithBaseURL 独立覆盖
	altServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Private-Token") != "" {
			t.Errorf("expected Private-Token removed case-insensitively, got %q", r.Header.Get("Private-Token"))
		}
		if r.Header.Get("Authorization") != "Bearer user-alt" {
			t.Errorf("expected Bearer user-alt, got %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"open_source"}`))
	}))
	defer altServer.Close()

	altClient := client.WithExtraHeaders(map[string]string{
		"Authorization": "Bearer user-alt",
		"PRIVATE-TOKEN": "",
	}).(*HTTPClient).WithBaseURL(altServer.URL + "/api/v4")
	if _, err := altClient.GetRemoteRepoDetail(context.Background(), "101"); err != nil {
		t.Fatalf("altClient call failed: %v", err)
	}
	if got := client.WithBaseURL(""); got != client {
		t.Fatal("expected WithBaseURL empty to return same instance")
	}
	if got := client.WithBaseURL(cfg.BaseURL); got != client {
		t.Fatal("expected WithBaseURL same URL to return same instance")
	}
	if altClient.(*HTTPClient).RateLimiter() != limiter {
		t.Fatal("expected WithBaseURL client to share rate limiter")
	}
}

func TestHTTPClient_ExecBudgetExcludesRateLimitWait(t *testing.T) {
	t.Parallel()

	var slowResp atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slowResp.Load() {
			select {
			case <-r.Context().Done():
				w.WriteHeader(http.StatusRequestTimeout)
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"confidential"}`))
	}))
	defer server.Close()

	// 分钟速率 600/min（每 100ms 产生 1 个令牌），Burst=1：第 1 次消耗 Burst，第 2 次需排队 ~100ms
	limiter := utils.NewRateLimiter(utils.RateLimiterOptions{
		PerMinute:   600,
		MinuteBurst: 1,
	})
	client := NewHTTPClient(models.CodeHubConfig{
		BaseURL: server.URL,
	}, server.Client())
	client.SetRateLimiter(limiter)

	// 先消耗初始突发令牌，强制后续请求排队 ~100ms
	if _, err := client.GetRemoteRepoDetail(context.Background(), "101"); err != nil {
		t.Fatalf("warmup request failed: %v", err)
	}

	// 1. 排队时长(~100ms) > 纯执行预算(60ms)：应正常成功，不把排队计入超时
	budgetCtx := WithExecBudget(context.Background(), 60*time.Millisecond)
	if _, err := client.GetRemoteRepoDetail(budgetCtx, "101"); err != nil {
		t.Fatalf("expected request with queue wait > exec budget to succeed, got %v", err)
	}
	if ExecBudgetExhausted(budgetCtx) {
		t.Fatalf("expected exec budget still remaining after fast response")
	}

	// 2. 远端真实慢响应(300ms) > 纯执行预算(60ms)：应按执行预算及时超时并耗尽预算
	slowResp.Store(true)
	slowBudgetCtx := WithExecBudget(context.Background(), 60*time.Millisecond)
	_, err := client.GetRemoteRepoDetail(slowBudgetCtx, "101")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded on slow remote, got %v", err)
	}
	if !ExecBudgetExhausted(slowBudgetCtx) {
		t.Fatalf("expected exec budget exhausted after timeout")
	}
}

func TestBranchAuthorEmailAndRepoArchiveUnarchive(t *testing.T) {
	t.Parallel()

	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/repository/branches":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"name":"feat/mail","merged":false,"protected":false,"commit":{"id":"1234567","committed_date":"2026-12-01T10:00:00Z","author_name":"Alice","author_email":"alice@example.com"}}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/projects/101/archive":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"archived":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/projects/101/unarchive":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"archived":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := NewHTTPClient(models.CodeHubConfig{BaseURL: server.URL}, server.Client())
	branches, err := client.GetRemoteBranchesDetail(context.Background(), "101", 10)
	if err != nil {
		t.Fatalf("GetRemoteBranchesDetail failed: %v", err)
	}
	if len(branches) != 1 || branches[0].LastAuthorEmail != "alice@example.com" {
		t.Fatalf("expected LastAuthorEmail='alice@example.com', got %+v", branches)
	}
	if err := client.ArchiveRemoteRepo(context.Background(), "101"); err != nil {
		t.Fatalf("ArchiveRemoteRepo failed: %v", err)
	}
	if err := client.UnarchiveRemoteRepo(context.Background(), "101"); err != nil {
		t.Fatalf("UnarchiveRemoteRepo failed: %v", err)
	}
	if len(paths) != 3 {
		t.Fatalf("expected 3 HTTP calls, got %+v", paths)
	}
}
