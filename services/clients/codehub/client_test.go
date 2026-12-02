package codehub

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"code-pipeline/models"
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

	var receivedPostRepo, receivedPostBranch, receivedPostProtect, receivedPostACL string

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
		ConfigureProtectionBody: `{"name":"{BRANCH_PATTERN}","push_access_level":0}`,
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
		t.Errorf("unexpected ConfigureBranchProtection body: %s", receivedPostProtect)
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
