package repo

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

func setupManagedRepoSyncTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	allModels := append(testutil.PipelineModels(), &models.Subsystem{})
	db := testdb.SetupIsolatedDB(t, "pipeline_managed_sync", allModels...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}
	return db
}

func buildManagedSyncRouter(db *gorm.DB, cfg *models.Config) *gin.Engine {
	gin.SetMode(gin.TestMode)
	svc := services.NewContainer(db, cfg, nil)
	h := NewHandler(svc.ManagedRepos, svc.ManagedGroups, svc.Approvals, svc.ApprovalReviewers, svc.Committers, svc.MergeGate)
	r := gin.New()
	api := r.Group("/api")
	api.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
		JWTSecretGetter: func() string { return cfg.Auth.JWTSecret },
		DB:              db,
		MergeDBRoles:    true,
	}))
	{
		api.GET("/managed-repos/linkage-summary", h.GetManagedReposLinkageSummary)
		api.POST("/managed-approvals/:id/approve", h.ApproveManagedApproval)

		admin := api.Group("")
		admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))
		{
			admin.PATCH("/managed-repos/:id", h.UpdateManagedRepo)
			admin.PATCH("/managed-repos/batch", h.BatchUpdateManagedRepos)
			admin.POST("/managed-repos/offboard-bench", h.OffboardManagedReposFromBench)
			admin.POST("/managed-repos/:id/retry-sync", h.RetrySyncManagedRepoToBench)
		}
	}
	return r
}

func signPipelineTestToken(t *testing.T, secret string, user models.User, roles []string) string {
	t.Helper()
	tok, err := commonAuth.GenerateToken(user.ID, user.Username, user.Email, user.Name, false, roles, secret, time.Hour)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return tok
}

func TestUpdateManagedRepo_AndFailureIsolation(t *testing.T) {
	db := setupManagedRepoSyncTestDB(t)

	dept := models.Department{Name: "基础平台部"}
	db.Create(&dept)
	prod := models.Subsystem{Identifier: "PROD_A", NameCn: "产品A", NameEn: "ProdA", Type: "product"}
	db.Create(&prod)
	sub := models.Subsystem{Identifier: "INFRA", NameCn: "基础设施", NameEn: "Infra", Type: "subsystem", ParentID: &prod.ID}
	db.Create(&sub)

	admin := models.User{
		Username: "padmin",
		Email:    "padmin@example.com",
		Name:     "PipelineAdmin",
		Roles:    datatypes.JSON([]byte(`["pipeline_admin"]`)),
		IsActive: true,
	}
	owner := models.User{
		Username: "dev1",
		Email:    "dev1@example.com",
		Name:     "DevOne",
		IsActive: true,
	}
	db.Create(&admin)
	db.Create(&owner)

	grp := models.ManagedGroup{ID: 10, Name: "infra", Path: "infra", FullPath: "tech/infra"}
	db.Create(&grp)

	// 预置对应活跃 CodeBench 台账（SSOT）
	db.Create(&models.Repository{
		Name:       "core-svc",
		ProjectID:  "1001",
		URL:        "git@example.com:tech/infra/core-svc.git",
		HTTPURL:    "https://example.com/tech/infra/core-svc.git",
		OwnerID:    admin.ID,
		IsActive:   true,
		SourceType: "managed",
	})

	repo := models.ManagedRepository{
		ID:             1001,
		ManagedGroupID: grp.ID,
		Name:           "core-svc",
		SSHURL:         "git@example.com:tech/infra/core-svc.git",
		HTTPURL:        "https://example.com/tech/infra/core-svc.git",
		OwnerID:        admin.ID,
		DefaultBranch:  "master",
		IsActive:       true,
	}
	db.Create(&repo)

	var benchShouldFail int32 = 1
	var syncCalls int32
	var deactivateCalls int32
	benchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/repos/sync-from-managed" {
			atomic.AddInt32(&syncCalls, 1)
			if atomic.LoadInt32(&benchShouldFail) == 1 {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"error":"bench unavailable"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"project_id":"1001","bench_repo_id":42,"action":"updated"}]}`))
			return
		}
		if r.URL.Path == "/api/repos/deactivate-from-managed" {
			atomic.AddInt32(&deactivateCalls, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"project_id":"1001","bench_repo_id":42,"affected_arch_count":1,"action":"deactivated"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer benchSrv.Close()

	cfg := &models.Config{}
	cfg.Auth.JWTSecret = "pipeline-sync-handler-secret"
	cfg.BenchSync.BaseURL = benchSrv.URL
	cfg.BenchSync.RetryCount = 0

	r := buildManagedSyncRouter(db, cfg)
	tok := signPipelineTestToken(t, cfg.Auth.JWTSecret, admin, []string{commonAuth.RolePipelineAdmin})

	wBad := httptest.NewRecorder()
	reqBad, _ := http.NewRequest("PATCH", "/api/managed-repos/1001", bytes.NewBufferString(`{"default_branch":"非法 分支"}`))
	reqBad.Header.Set("Content-Type", "application/json")
	reqBad.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid branch, got %d", wBad.Code)
	}

	patchBody, _ := json.Marshal(map[string]interface{}{
		"owner_id":        owner.ID,
		"department_id":   dept.ID,
		"subsystem_id":    sub.ID,
		"default_branch":  "main",
		"language":        "Go",
		"machine_type":    "SCH,DHH",
		"tags":            "core,api",
		"related_members": []string{"dev1", "dev2"},
		"description":     "核心服务",
	})
	w1 := httptest.NewRecorder()
	req1, _ := http.NewRequest("PATCH", "/api/managed-repos/1001", bytes.NewReader(patchBody))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200 even when bench fails, got %d: %s", w1.Code, w1.Body.String())
	}

	var resp1 map[string]interface{}
	_ = json.Unmarshal(w1.Body.Bytes(), &resp1)
	if resp1["sync_warning"] == nil || resp1["sync_warning"] == "" {
		t.Fatalf("expected sync_warning in response, got %+v", resp1)
	}

	var reloaded models.ManagedRepository
	db.First(&reloaded, 1001)
	if reloaded.OwnerID != owner.ID || reloaded.DefaultBranch != "main" || reloaded.Language != "Go" || reloaded.BenchSyncStatus != "failed" {
		t.Fatalf("unexpected reloaded repo after failed bench sync: %+v", reloaded)
	}

	atomic.StoreInt32(&benchShouldFail, 0)
	wRetry := httptest.NewRecorder()
	reqRetry, _ := http.NewRequest("POST", "/api/managed-repos/1001/retry-sync", nil)
	reqRetry.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(wRetry, reqRetry)
	if wRetry.Code != http.StatusOK {
		t.Fatalf("expected 200 on retry-sync, got %d: %s", wRetry.Code, wRetry.Body.String())
	}
	db.First(&reloaded, 1001)
	if reloaded.BenchSyncStatus != "synced" || reloaded.BenchSyncError != "" || reloaded.BenchSyncedAt == nil {
		t.Fatalf("expected synced after retry-sync, got %+v", reloaded)
	}

	// sync_to_bench 开关已移除，通过 PATCH 传入将被拒绝（400），取消纳管统一走 offboard-bench
	wOffDeny := httptest.NewRecorder()
	reqOffDeny, _ := http.NewRequest("PATCH", "/api/managed-repos/1001", bytes.NewBufferString(`{"sync_to_bench":false}`))
	reqOffDeny.Header.Set("Content-Type", "application/json")
	reqOffDeny.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(wOffDeny, reqOffDeny)
	if wOffDeny.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when passing removed sync_to_bench field, got %d: %s", wOffDeny.Code, wOffDeny.Body.String())
	}

	wOff := httptest.NewRecorder()
	reqOff, _ := http.NewRequest("POST", "/api/managed-repos/offboard-bench", bytes.NewBufferString(`{"repo_ids":[1001]}`))
	reqOff.Header.Set("Content-Type", "application/json")
	reqOff.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(wOff, reqOff)
	if wOff.Code != http.StatusOK {
		t.Fatalf("expected 200 on offboard-bench, got %d: %s", wOff.Code, wOff.Body.String())
	}
	if atomic.LoadInt32(&deactivateCalls) != 1 {
		t.Fatalf("expected 1 deactivate call, got %d", atomic.LoadInt32(&deactivateCalls))
	}
	db.First(&reloaded, 1001)
	if reloaded.BenchSyncStatus != "" {
		t.Fatalf("expected sync status cleared after offboard, got %+v", reloaded)
	}
}

func TestBatchUpdateAndOnboardOffboard(t *testing.T) {
	db := setupManagedRepoSyncTestDB(t)

	admin := models.User{Username: "adm", Email: "adm@example.com", Name: "Admin", Roles: datatypes.JSON([]byte(`["pipeline_admin"]`)), IsActive: true}
	normal := models.User{Username: "usr", Email: "usr@example.com", Name: "Normal", Roles: datatypes.JSON([]byte(`[]`)), IsActive: true}
	db.Create(&admin)
	db.Create(&normal)

	prod := models.Subsystem{Identifier: "PROD", NameCn: "产品", NameEn: "Prod", Type: "product"}
	db.Create(&prod)
	sub := models.Subsystem{Identifier: "SUB", NameCn: "子系统", NameEn: "Sub", Type: "subsystem", ParentID: &prod.ID}
	db.Create(&sub)

	grp := models.ManagedGroup{ID: 20, Name: "g", Path: "g", FullPath: "g"}
	db.Create(&grp)
	r1 := models.ManagedRepository{ID: 2001, ManagedGroupID: grp.ID, Name: "r1", SSHURL: "git@example.com:g/r1.git", OwnerID: admin.ID, IsActive: true}
	r2 := models.ManagedRepository{ID: 2002, ManagedGroupID: grp.ID, Name: "r2", SSHURL: "git@example.com:g/r2.git", OwnerID: admin.ID, IsActive: true}
	db.Create(&r1)
	db.Create(&r2)
	// 仅 r2 在 CodeBench 中存在活跃台账
	db.Create(&models.Repository{Name: "r2", ProjectID: "2002", URL: "git@example.com:g/r2.git", OwnerID: admin.ID, IsActive: true, SourceType: "managed"})

	var syncedProjectIDs []string
	benchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/repos/sync-from-managed" {
			var req struct {
				Items []struct {
					ProjectID string `json:"project_id"`
				} `json:"items"`
			}
			_ = json.Unmarshal(b, &req)
			var res []map[string]interface{}
			for _, it := range req.Items {
				syncedProjectIDs = append(syncedProjectIDs, it.ProjectID)
				res = append(res, map[string]interface{}{"project_id": it.ProjectID, "bench_repo_id": 100, "action": "updated"})
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": res})
			return
		}
		if r.URL.Path == "/api/repos/deactivate-from-managed" {
			_, _ = w.Write([]byte(`{"results":[{"project_id":"2001","bench_repo_id":100,"affected_arch_count":2,"action":"deactivated"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer benchSrv.Close()

	cfg := &models.Config{}
	cfg.Auth.JWTSecret = "pipeline-batch-secret"
	cfg.BenchSync.BaseURL = benchSrv.URL

	r := buildManagedSyncRouter(db, cfg)
	admTok := signPipelineTestToken(t, cfg.Auth.JWTSecret, admin, []string{commonAuth.RolePipelineAdmin})

	// 1. 原手工纳管路由已彻底下线，返回 404
	w404 := httptest.NewRecorder()
	req404, _ := http.NewRequest("POST", "/api/managed-repos/onboard-bench", bytes.NewBufferString(`{"repo_ids":[2001]}`))
	req404.Header.Set("Content-Type", "application/json")
	req404.Header.Set("Authorization", "Bearer "+admTok)
	r.ServeHTTP(w404, req404)
	if w404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for removed onboard-bench route, got %d", w404.Code)
	}

	// 2. 通过 PATCH /api/managed-repos/:id 尝试将未纳管仓开启 sync_to_bench=true 被拒绝（400）
	wDeny := httptest.NewRecorder()
	reqDeny, _ := http.NewRequest("PATCH", "/api/managed-repos/2001", bytes.NewBufferString(`{"sync_to_bench":true}`))
	reqDeny.Header.Set("Content-Type", "application/json")
	reqDeny.Header.Set("Authorization", "Bearer "+admTok)
	r.ServeHTTP(wDeny, reqDeny)
	if wDeny.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when trying to enable sync_to_bench via UpdateRepo, got %d: %s", wDeny.Code, wDeny.Body.String())
	}

	batchBody, _ := json.Marshal(map[string]interface{}{
		"repo_ids":     []uint{2001, 2002},
		"subsystem_id": sub.ID,
	})
	wBatch := httptest.NewRecorder()
	reqBatch, _ := http.NewRequest("PATCH", "/api/managed-repos/batch", bytes.NewReader(batchBody))
	reqBatch.Header.Set("Content-Type", "application/json")
	reqBatch.Header.Set("Authorization", "Bearer "+admTok)
	r.ServeHTTP(wBatch, reqBatch)
	if wBatch.Code != http.StatusOK {
		t.Fatalf("batch update failed: %d %s", wBatch.Code, wBatch.Body.String())
	}
	if len(syncedProjectIDs) != 1 || syncedProjectIDs[0] != "2002" {
		t.Fatalf("expected only 2002 pushed during batch update, got %+v", syncedProjectIDs)
	}

	wOff := httptest.NewRecorder()
	reqOff, _ := http.NewRequest("POST", "/api/managed-repos/offboard-bench", bytes.NewBufferString(`{"repo_ids":[2002]}`))
	reqOff.Header.Set("Content-Type", "application/json")
	reqOff.Header.Set("Authorization", "Bearer "+admTok)
	r.ServeHTTP(wOff, reqOff)
	if wOff.Code != http.StatusOK {
		t.Fatalf("offboard failed: %d %s", wOff.Code, wOff.Body.String())
	}
	if !strings.Contains(wOff.Body.String(), `"affected_arch_count":2`) {
		t.Fatalf("expected affected_arch_count in offboard response, got %s", wOff.Body.String())
	}
	db.First(&r2, 2002)
	if r2.BenchSyncStatus != "" {
		t.Fatalf("expected r2 BenchSyncStatus cleared after offboard, got %q", r2.BenchSyncStatus)
	}
}

func TestApproveManagedApproval_AutoSyncToBench(t *testing.T) {
	db := setupManagedRepoSyncTestDB(t)

	applicant := models.User{Username: "req_user", Email: "req@example.com", Name: "Requester", IsActive: true}
	reviewer := models.User{Username: "approver", Email: "approver@example.com", Name: "Approver", Roles: datatypes.JSON([]byte(`[]`)), IsActive: true}
	db.Create(&applicant)
	db.Create(&reviewer)
	db.Create(&models.ApprovalReviewer{
		UserID:       reviewer.ID,
		ApprovalType: "all",
		ScopeType:    "global",
		ScopeID:      0,
		IsActive:     true,
	})

	prod := models.Subsystem{Identifier: "PROD_SYNC", NameCn: "同步产品", NameEn: "SyncProd", Type: "product"}
	db.Create(&prod)
	sub := models.Subsystem{Identifier: "SUB_SYNC", NameCn: "同步子系统", NameEn: "SyncSub", Type: "subsystem", ParentID: &prod.ID}
	db.Create(&sub)
	mod := models.Subsystem{Identifier: "MOD_SYNC", NameCn: "同步模块", NameEn: "SyncMod", Type: "module", ParentID: &sub.ID}
	db.Create(&mod)

	grp := models.ManagedGroup{ID: 30, Name: "app", Path: "app", FullPath: "org/app"}
	db.Create(&grp)

	bindingsJSON, _ := json.Marshal([]models.ApprovalArchBindingItem{{ElementID: mod.ID}})
	approval := models.ManagedRepoApproval{
		Type:           "repo_create",
		ApplicantID:    applicant.ID,
		ManagedGroupID: grp.ID,
		RepoName:       "approved-repo",
		SubsystemID:    &sub.ID,
		DefaultBranch:  "main",
		SyncToBench:    true,
		ArchBindMode:   "existing",
		ArchBindings:   datatypes.JSON(bindingsJSON),
		Status:         "pending",
	}
	db.Create(&approval)

	gitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects" {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":3001,"ssh_url":"git@example.com:org/app/approved-repo.git","http_url":"https://example.com/org/app/approved-repo.git"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer gitSrv.Close()

	var benchSynced int32
	benchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/repos/sync-from-managed" {
			atomic.AddInt32(&benchSynced, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"project_id":"3001","bench_repo_id":301,"action":"created","bound_arch_element_ids":[` + strconv.Itoa(int(mod.ID)) + `]}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer benchSrv.Close()

	cfg := &models.Config{}
	cfg.Auth.JWTSecret = "pipeline-approval-secret"
	cfg.CodeHub.BaseURL = gitSrv.URL + "/api/v1"
	cfg.CodeHub.CreateRepoBody = `{"name":"{REPO_NAME}"}`
	cfg.BenchSync.BaseURL = benchSrv.URL

	r := buildManagedSyncRouter(db, cfg)
	tok := signPipelineTestToken(t, cfg.Auth.JWTSecret, reviewer, []string{})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/managed-approvals/"+strconv.Itoa(int(approval.ID))+"/approve", bytes.NewBufferString(`{"comment":"ok"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("approve failed: %d %s", w.Code, w.Body.String())
	}
	if atomic.LoadInt32(&benchSynced) != 1 {
		t.Fatalf("expected auto sync to bench on repo_create approval, calls=%d", atomic.LoadInt32(&benchSynced))
	}

	var approvedOut models.ManagedRepoApproval
	_ = json.Unmarshal(w.Body.Bytes(), &approvedOut)
	if approvedOut.ProvisionStatus != "completed" || approvedOut.BenchRepoID == nil || *approvedOut.BenchRepoID != 301 {
		t.Fatalf("expected completed provision with bench_repo_id=301, got %+v", approvedOut)
	}
	var boundIDs []uint
	_ = json.Unmarshal(approvedOut.BoundArchElementIDs, &boundIDs)
	if len(boundIDs) != 1 || boundIDs[0] != mod.ID {
		t.Fatalf("expected bound_arch_element_ids=[%d], got %+v", mod.ID, boundIDs)
	}

	var created models.ManagedRepository
	if err := db.First(&created, 3001).Error; err != nil {
		t.Fatalf("load created managed repo: %v", err)
	}
	if created.BenchSyncStatus != "synced" {
		t.Fatalf("expected synced, got %+v", created)
	}
}

func TestGetManagedReposLinkageSummary(t *testing.T) {
	db := setupManagedRepoSyncTestDB(t)

	user := models.User{Username: "reader", Email: "reader@example.com", Name: "Reader", IsActive: true}
	db.Create(&user)

	prod := models.Subsystem{Identifier: "PROD", NameCn: "产品A", NameEn: "ProdA", Type: "product"}
	db.Create(&prod)
	sub1 := models.Subsystem{Identifier: "SUB1", NameCn: "子系统1", NameEn: "Sub1", Type: "subsystem", ParentID: &prod.ID}
	sub2 := models.Subsystem{Identifier: "SUB2", NameCn: "子系统2", NameEn: "Sub2", Type: "subsystem", ParentID: &prod.ID}
	db.Create(&sub1)
	db.Create(&sub2)

	grp := models.ManagedGroup{ID: 40, Name: "g", Path: "g", FullPath: "org/g"}
	db.Create(&grp)

	m1 := models.ManagedRepository{ID: 4001, ManagedGroupID: grp.ID, Name: "m1", SSHURL: "git@example.com:org/g/m1.git", OwnerID: user.ID, SubsystemID: &sub1.ID, BenchSyncStatus: "synced", IsActive: true}
	m2 := models.ManagedRepository{ID: 4002, ManagedGroupID: grp.ID, Name: "m2", SSHURL: "git@example.com:org/g/m2.git", OwnerID: user.ID, IsArchived: true, IsActive: false}
	m3 := models.ManagedRepository{ID: 4003, ManagedGroupID: grp.ID, Name: "m3", SSHURL: "git@example.com:org/g/m3.git", OwnerID: user.ID, BenchSyncStatus: "failed", BenchSyncError: "timeout", IsActive: true}
	m4 := models.ManagedRepository{ID: 4004, ManagedGroupID: grp.ID, Name: "m4", SSHURL: "git@example.com:org/g/m4.git", OwnerID: user.ID, SubsystemID: &sub1.ID, IsActive: true}
	db.Create(&m1)
	db.Create(&m2)
	db.Create(&m3)
	db.Create(&m4)

	b1 := models.Repository{Name: "m1", ProjectID: "4001", URL: "git@example.com:org/g/m1.git", OwnerID: user.ID, SubsystemID: &sub2.ID, IsActive: true, SourceType: "managed"}
	b2 := models.Repository{Name: "m2-legacy", ProjectID: "", URL: "https://example.com/org/g/m2", OwnerID: user.ID, IsActive: true, SourceType: "manual"}
	// m4 对应已取消纳管软停用台账（!is_active && !is_archived）
	b4 := models.Repository{Name: "m4-deactivated", ProjectID: "4004", URL: "git@example.com:org/g/m4.git", OwnerID: user.ID, SubsystemID: &sub2.ID, IsActive: false, IsArchived: false, SourceType: "managed"}
	db.Create(&b1)
	db.Create(&b2)
	db.Create(&b4)
	if err := db.Model(&b4).Update("is_active", false).Error; err != nil {
		t.Fatalf("force b4 is_active=false: %v", err)
	}

	mod1 := models.Subsystem{Identifier: "MOD1", NameCn: "模块1", NameEn: "Mod1", Type: "module", ParentID: &sub1.ID, RepoID: &b1.ID, Subdirectory: "cmd/a"}
	mod2 := models.Subsystem{Identifier: "MOD2", NameCn: "模块2", NameEn: "Mod2", Type: "module", ParentID: &sub1.ID, RepoID: &b1.ID, Subdirectory: "cmd/b"}
	db.Create(&mod1)
	db.Create(&mod2)

	benchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/repos/sync-from-managed" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"project_id":"4002","bench_repo_id":` + strconv.Itoa(int(b2.ID)) + `,"action":"updated"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer benchSrv.Close()

	adminUser := models.User{Username: "linkage_admin", Email: "ladmin@example.com", Name: "LAdmin", Roles: datatypes.JSON([]byte(`["pipeline_admin"]`)), IsActive: true}
	db.Create(&adminUser)

	cfg := &models.Config{}
	cfg.Auth.JWTSecret = "pipeline-linkage-secret"
	cfg.BenchSync.BaseURL = benchSrv.URL
	r := buildManagedSyncRouter(db, cfg)
	tok := signPipelineTestToken(t, cfg.Auth.JWTSecret, user, []string{})
	admTok := signPipelineTestToken(t, cfg.Auth.JWTSecret, adminUser, []string{commonAuth.RolePipelineAdmin})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/managed-repos/linkage-summary", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("linkage-summary failed: %d %s", w.Code, w.Body.String())
	}

	var out struct {
		Items map[string]struct {
			BenchRepo *struct {
				ID          uint  `json:"id"`
				SubsystemID *uint `json:"subsystem_id"`
				IsActive    bool  `json:"is_active"`
			} `json:"bench_repo"`
			MatchType     string `json:"match_type"`
			MetadataDrift bool   `json:"metadata_drift"`
			ArchModules   []struct {
				ID       uint   `json:"id"`
				FullPath string `json:"full_path"`
			} `json:"arch_modules"`
		} `json:"items"`
		Stats struct {
			Total               int `json:"total"`
			LinkedBench         int `json:"linked_bench"`
			UnlinkedBench       int `json:"unlinked_bench"`
			LinkedArch          int `json:"linked_arch"`
			UnlinkedArch        int `json:"unlinked_arch"`
			SyncFailed          int `json:"sync_failed"`
			ArchivedStillActive int `json:"archived_still_active"`
		} `json:"stats"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if out.Stats.Total != 4 || out.Stats.LinkedBench != 2 || out.Stats.UnlinkedBench != 2 ||
		out.Stats.LinkedArch != 1 || out.Stats.UnlinkedArch != 3 ||
		out.Stats.SyncFailed != 1 || out.Stats.ArchivedStillActive != 1 {
		t.Fatalf("unexpected stats: %+v", out.Stats)
	}

	item4001 := out.Items["4001"]
	if item4001.BenchRepo == nil || item4001.BenchRepo.ID != b1.ID || item4001.MatchType != "project_id" || !item4001.MetadataDrift || len(item4001.ArchModules) != 2 {
		t.Fatalf("unexpected item 4001: %+v", item4001)
	}
	if item4001.ArchModules[0].FullPath != "产品A / 子系统1 / 模块1" {
		t.Fatalf("unexpected full_path: %q", item4001.ArchModules[0].FullPath)
	}

	item4002 := out.Items["4002"]
	if item4002.BenchRepo == nil || item4002.BenchRepo.ID != b2.ID || item4002.MatchType != "url_path" {
		t.Fatalf("unexpected item 4002: %+v", item4002)
	}

	item4004 := out.Items["4004"]
	if item4004.BenchRepo == nil || item4004.BenchRepo.IsActive || item4004.MetadataDrift {
		t.Fatalf("expected deactivated item 4004 to have no drift, got %+v", item4004)
	}

	// 存量 url_path 匹配的活跃仓 m2(4002) 可直接 retry-sync 成功（不再返 400）
	wRetryLegacy := httptest.NewRecorder()
	reqRetryLegacy, _ := http.NewRequest("POST", "/api/managed-repos/4002/retry-sync", nil)
	reqRetryLegacy.Header.Set("Authorization", "Bearer "+admTok)
	r.ServeHTTP(wRetryLegacy, reqRetryLegacy)
	if wRetryLegacy.Code != http.StatusOK {
		t.Fatalf("expected 200 retrying legacy url_path active repo 4002, got %d: %s", wRetryLegacy.Code, wRetryLegacy.Body.String())
	}

	// 已取消纳管软停用台账 m4(4004) 不允许直接 retry-sync（返 400）
	wRetryDeact := httptest.NewRecorder()
	reqRetryDeact, _ := http.NewRequest("POST", "/api/managed-repos/4004/retry-sync", nil)
	reqRetryDeact.Header.Set("Authorization", "Bearer "+admTok)
	r.ServeHTTP(wRetryDeact, reqRetryDeact)
	if wRetryDeact.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 retrying deactivated repo 4004, got %d: %s", wRetryDeact.Code, wRetryDeact.Body.String())
	}

	item4003 := out.Items["4003"]
	if item4003.BenchRepo != nil || item4003.MatchType != "none" {
		t.Fatalf("unexpected item 4003: %+v", item4003)
	}
}
