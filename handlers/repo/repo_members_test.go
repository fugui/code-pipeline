package repo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

func TestGetManagedRepoMembers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	allModels := append(testutil.PipelineModels(), &models.Subsystem{})
	db := testdb.SetupIsolatedDB(t, "pipeline_repo_members", allModels...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}
	_ = commonAudit.Close(context.Background())
	commonAudit.Init(db)
	t.Cleanup(func() { _ = commonAudit.Close(context.Background()) })

	var failRemote int32
	gitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/9001/members/all" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if atomic.LoadInt32(&failRemote) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"codehub error"}`))
			return
		}
		page := r.URL.Query().Get("page")
		w.Header().Set("Content-Type", "application/json")
		if page == "" || page == "1" {
			w.Header().Set("x-next-page", "2")
			_, _ = w.Write([]byte(`[
				{"id":101,"name":"Zhang San","name_cn":"张三","username":"zhangsan","email":"zs@example.com","access_level":50,"is_current_source_member":true,"state":"active"},
				{"id":102,"name":"Li Si","name_cn":"李四","username":"lisi","email":"ls@example.com","access_level":30,"is_current_source_member":false,"inherit_from":"platform","inherit_from_path":"org/platform","expires_at":"2027-01-31","state":"active","new_member_roles":[{"role_name":"Developer"},{"role_name":"Committer"}]}
			]`))
			return
		}
		_, _ = w.Write([]byte(`{
			"status":"success",
			"result":[
				{"id":103,"name":"Wang Wu","username":"wangwu","access_level":20,"is_current_source_member":true,"committer_system_from":true,"state":"blocked"}
			]
		}`))
	}))
	t.Cleanup(gitSrv.Close)

	cfg := testutil.LoadTestConfig(t)
	cfg.Auth.JWTSecret = "repo-members-test-secret-123456"
	cfg.Server.ExecutionLogDir = t.TempDir()
	cfg.CodeHub.BaseURL = gitSrv.URL + "/api/v1"
	cfg.CodeHub.GetMembersURL = ""

	devU := models.User{Username: "member_dev", Email: "member_dev@example.com", Name: "MemberDev", IsActive: true, Roles: datatypes.JSON(`[]`)}
	db.Create(&devU)

	grp := models.ManagedGroup{ID: 90, Name: "platform", Path: "platform", FullPath: "org/platform"}
	db.Create(&grp)
	targetRepo := models.ManagedRepository{ID: 9001, ManagedGroupID: 90, Name: "demo-members", OwnerID: devU.ID, IsActive: true}
	db.Create(&targetRepo)

	svc := services.NewContainer(db, cfg, nil)
	h := NewHandler(svc.ManagedRepos, svc.ManagedGroups, svc.Approvals, svc.ApprovalReviewers, svc.Committers, svc.MergeGate)

	r := gin.New()
	pub := r.Group("/api")
	authed := r.Group("/api")
	authed.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
		JWTSecretGetter: func() string { return cfg.Auth.JWTSecret },
		DB:              db,
		MergeDBRoles:    true,
	}))
	admin := authed.Group("")
	admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))
	h.RegisterRoutes(pub, authed, admin)

	tok, err := commonAuth.GenerateToken(devU.ID, devU.Username, devU.Email, devU.Name, false, []string{"user"}, cfg.Auth.JWTSecret, time.Hour)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	// 未登录 -> 401
	if w := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/9001/members", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthorized, got %d", w.Code)
	}

	// 非法 ID -> 400
	if w := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/abc/members", tok, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 bad id, got %d", w.Code)
	}

	// 不存在仓库 -> 404
	if w := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/99999/members", tok, nil); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 not found, got %d", w.Code)
	}

	// 正常分页聚合查询 -> 200
	wOK := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/9001/members", tok, nil)
	if wOK.Code != http.StatusOK {
		t.Fatalf("expected 200 ok, got %d %s", wOK.Code, wOK.Body.String())
	}
	var resp struct {
		RepoID  uint `json:"repo_id"`
		Summary struct {
			Total     int `json:"total"`
			Direct    int `json:"direct"`
			Inherited int `json:"inherited"`
			Committer int `json:"committer"`
		} `json:"summary"`
		Items []struct {
			ID                    uint     `json:"id"`
			Username              string   `json:"username"`
			AccessLevel           int      `json:"access_level"`
			RoleNames             []string `json:"role_names"`
			IsCommitter           bool     `json:"is_committer"`
			IsCurrentSourceMember bool     `json:"is_current_source_member"`
			InheritFromPath       string   `json:"inherit_from_path"`
		} `json:"items"`
	}
	if err := json.Unmarshal(wOK.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}
	if resp.RepoID != 9001 || resp.Summary.Total != 3 || resp.Summary.Direct != 2 || resp.Summary.Inherited != 1 || resp.Summary.Committer != 2 {
		t.Fatalf("unexpected summary: %+v", resp.Summary)
	}
	if len(resp.Items) != 3 || resp.Items[0].Username != "zhangsan" || resp.Items[1].Username != "lisi" || resp.Items[2].Username != "wangwu" {
		t.Fatalf("unexpected order or items: %+v", resp.Items)
	}
	if resp.Items[1].IsCurrentSourceMember || resp.Items[1].InheritFromPath != "org/platform" || !resp.Items[1].IsCommitter {
		t.Fatalf("unexpected inherited committer fields: %+v", resp.Items[1])
	}
	if !resp.Items[2].IsCommitter || len(resp.Items[2].RoleNames) != 1 || resp.Items[2].RoleNames[0] != "Reporter" {
		t.Fatalf("unexpected fallback role for committer: %+v", resp.Items[2])
	}

	// 远端 500 -> 502
	atomic.StoreInt32(&failRemote, 1)
	if w := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/9001/members", tok, nil); w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on remote failure, got %d %s", w.Code, w.Body.String())
	}
}
