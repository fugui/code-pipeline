package handlers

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
	"code-pipeline/database"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

func setupManagedRepoSyncTestDB(t *testing.T) {
	t.Helper()
	oldDB := database.DB
	t.Cleanup(func() { database.DB = oldDB })

	allModels := append(testutil.PipelineModels(), &models.Subsystem{})
	db := testdb.SetupIsolatedDB(t, "pipeline_managed_sync", allModels...)
	if db == nil {
		return
	}
	database.DB = db
}

func savePipelineTestConfig(t *testing.T) {
	t.Helper()
	oldBench := models.AppConfig.BenchSync
	oldSecret := models.AppConfig.Auth.JWTSecret
	oldGit := services.GitPlatformBaseURL
	oldCreateBody := models.AppConfig.CodeHub.CreateRepoBody
	t.Cleanup(func() {
		models.AppConfig.BenchSync = oldBench
		models.AppConfig.Auth.JWTSecret = oldSecret
		services.GitPlatformBaseURL = oldGit
		models.AppConfig.CodeHub.CreateRepoBody = oldCreateBody
	})
}

func buildManagedSyncRouter(secret string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
		JWTSecretGetter: func() string { return secret },
		DB:              database.DB,
		MergeDBRoles:    true,
	}))
	{
		api.GET("/managed-repos/linkage-summary", GetManagedReposLinkageSummary)

		admin := api.Group("")
		admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))
		{
			admin.PATCH("/managed-repos/:id", UpdateManagedRepo)
			admin.PATCH("/managed-repos/batch", BatchUpdateManagedRepos)
			admin.POST("/managed-repos/onboard-bench", OnboardManagedReposToBench)
			admin.POST("/managed-repos/offboard-bench", OffboardManagedReposFromBench)
			admin.POST("/managed-repos/:id/retry-sync", RetrySyncManagedRepoToBench)
			admin.POST("/managed-approvals/:id/approve", ApproveManagedApproval)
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
	setupManagedRepoSyncTestDB(t)
	if database.DB == nil {
		return
	}
	savePipelineTestConfig(t)

	secret := "pipeline-sync-handler-secret"
	models.AppConfig.Auth.JWTSecret = secret

	dept := models.Department{Name: "基础平台部"}
	database.DB.Create(&dept)
	prod := models.Subsystem{Identifier: "PROD_A", NameCn: "产品A", NameEn: "ProdA", Type: "product"}
	database.DB.Create(&prod)
	sub := models.Subsystem{Identifier: "INFRA", NameCn: "基础设施", NameEn: "Infra", Type: "subsystem", ParentID: &prod.ID}
	database.DB.Create(&sub)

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
	database.DB.Create(&admin)
	database.DB.Create(&owner)

	grp := models.ManagedGroup{ID: 10, Name: "infra", Path: "infra", FullPath: "tech/infra"}
	database.DB.Create(&grp)

	repo := models.ManagedRepository{
		ID:             1001,
		ManagedGroupID: grp.ID,
		Name:           "core-svc",
		SSHURL:         "git@example.com:tech/infra/core-svc.git",
		HTTPURL:        "https://example.com/tech/infra/core-svc.git",
		OwnerID:        admin.ID,
		DefaultBranch:  "master",
		SyncToBench:    true,
		IsActive:       true,
	}
	database.DB.Create(&repo)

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

	models.AppConfig.BenchSync.BaseURL = benchSrv.URL
	models.AppConfig.BenchSync.RetryCount = 0

	r := buildManagedSyncRouter(secret)
	tok := signPipelineTestToken(t, secret, admin, []string{commonAuth.RolePipelineAdmin})

	// 1. 非法分支名拦截 400
	wBad := httptest.NewRecorder()
	reqBad, _ := http.NewRequest("PATCH", "/api/managed-repos/1001", bytes.NewBufferString(`{"default_branch":"非法 分支"}`))
	reqBad.Header.Set("Content-Type", "application/json")
	reqBad.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid branch, got %d", wBad.Code)
	}

	// 2. Bench 不可用时，本地修订仍然落库成功并标记 failed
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
	database.DB.First(&reloaded, 1001)
	if reloaded.OwnerID != owner.ID || reloaded.DefaultBranch != "main" || reloaded.Language != "Go" || reloaded.BenchSyncStatus != "failed" {
		t.Fatalf("unexpected reloaded repo after failed bench sync: %+v", reloaded)
	}

	// 3. 恢复 Bench 后调用 retry-sync 恢复 synced
	atomic.StoreInt32(&benchShouldFail, 0)
	wRetry := httptest.NewRecorder()
	reqRetry, _ := http.NewRequest("POST", "/api/managed-repos/1001/retry-sync", nil)
	reqRetry.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(wRetry, reqRetry)
	if wRetry.Code != http.StatusOK {
		t.Fatalf("expected 200 on retry-sync, got %d: %s", wRetry.Code, wRetry.Body.String())
	}
	database.DB.First(&reloaded, 1001)
	if reloaded.BenchSyncStatus != "synced" || reloaded.BenchSyncError != "" || reloaded.BenchSyncedAt == nil {
		t.Fatalf("expected synced after retry-sync, got %+v", reloaded)
	}

	// 4. 将 sync_to_bench 从 true 改为 false 时自动触发 deactivate-from-managed
	wOff := httptest.NewRecorder()
	reqOff, _ := http.NewRequest("PATCH", "/api/managed-repos/1001", bytes.NewBufferString(`{"sync_to_bench":false}`))
	reqOff.Header.Set("Content-Type", "application/json")
	reqOff.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(wOff, reqOff)
	if wOff.Code != http.StatusOK {
		t.Fatalf("expected 200 when toggling sync_to_bench=false, got %d: %s", wOff.Code, wOff.Body.String())
	}
	if atomic.LoadInt32(&deactivateCalls) != 1 {
		t.Fatalf("expected 1 deactivate call, got %d", atomic.LoadInt32(&deactivateCalls))
	}
	database.DB.First(&reloaded, 1001)
	if reloaded.SyncToBench || reloaded.BenchSyncStatus != "" {
		t.Fatalf("expected SyncToBench=false and status cleared, got %+v", reloaded)
	}
}

func TestBatchUpdateAndOnboardOffboard(t *testing.T) {
	setupManagedRepoSyncTestDB(t)
	if database.DB == nil {
		return
	}
	savePipelineTestConfig(t)

	secret := "pipeline-batch-secret"
	models.AppConfig.Auth.JWTSecret = secret

	admin := models.User{Username: "adm", Email: "adm@example.com", Name: "Admin", Roles: datatypes.JSON([]byte(`["pipeline_admin"]`)), IsActive: true}
	normal := models.User{Username: "usr", Email: "usr@example.com", Name: "Normal", Roles: datatypes.JSON([]byte(`[]`)), IsActive: true}
	database.DB.Create(&admin)
	database.DB.Create(&normal)

	prod := models.Subsystem{Identifier: "PROD", NameCn: "产品", NameEn: "Prod", Type: "product"}
	database.DB.Create(&prod)
	sub := models.Subsystem{Identifier: "SUB", NameCn: "子系统", NameEn: "Sub", Type: "subsystem", ParentID: &prod.ID}
	database.DB.Create(&sub)

	grp := models.ManagedGroup{ID: 20, Name: "g", Path: "g", FullPath: "g"}
	database.DB.Create(&grp)
	r1 := models.ManagedRepository{ID: 2001, ManagedGroupID: grp.ID, Name: "r1", SSHURL: "git@example.com:g/r1.git", OwnerID: admin.ID, SyncToBench: false, IsActive: true}
	r2 := models.ManagedRepository{ID: 2002, ManagedGroupID: grp.ID, Name: "r2", SSHURL: "git@example.com:g/r2.git", OwnerID: admin.ID, SyncToBench: true, IsActive: true}
	database.DB.Create(&r1)
	database.DB.Create(&r2)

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
	models.AppConfig.BenchSync.BaseURL = benchSrv.URL

	r := buildManagedSyncRouter(secret)
	admTok := signPipelineTestToken(t, secret, admin, []string{commonAuth.RolePipelineAdmin})
	usrTok := signPipelineTestToken(t, secret, normal, []string{})

	// 1. 普通用户越权拦截 403
	w403 := httptest.NewRecorder()
	req403, _ := http.NewRequest("POST", "/api/managed-repos/onboard-bench", bytes.NewBufferString(`{"repo_ids":[2001]}`))
	req403.Header.Set("Content-Type", "application/json")
	req403.Header.Set("Authorization", "Bearer "+usrTok)
	r.ServeHTTP(w403, req403)
	if w403.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for normal user, got %d", w403.Code)
	}

	// 2. 批量编辑仅推送 sync_to_bench=true 的 r2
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

	// 3. 纳管 2001 到 Bench
	syncedProjectIDs = nil
	wOn := httptest.NewRecorder()
	reqOn, _ := http.NewRequest("POST", "/api/managed-repos/onboard-bench", bytes.NewBufferString(`{"repo_ids":[2001]}`))
	reqOn.Header.Set("Content-Type", "application/json")
	reqOn.Header.Set("Authorization", "Bearer "+admTok)
	r.ServeHTTP(wOn, reqOn)
	if wOn.Code != http.StatusOK {
		t.Fatalf("onboard failed: %d %s", wOn.Code, wOn.Body.String())
	}
	database.DB.First(&r1, 2001)
	if !r1.SyncToBench || r1.BenchSyncStatus != "synced" {
		t.Fatalf("expected r1 onboarded and synced, got %+v", r1)
	}

	// 4. 取消纳管 2001
	wOff := httptest.NewRecorder()
	reqOff, _ := http.NewRequest("POST", "/api/managed-repos/offboard-bench", bytes.NewBufferString(`{"repo_ids":[2001]}`))
	reqOff.Header.Set("Content-Type", "application/json")
	reqOff.Header.Set("Authorization", "Bearer "+admTok)
	r.ServeHTTP(wOff, reqOff)
	if wOff.Code != http.StatusOK {
		t.Fatalf("offboard failed: %d %s", wOff.Code, wOff.Body.String())
	}
	if !strings.Contains(wOff.Body.String(), `"affected_arch_count":2`) {
		t.Fatalf("expected affected_arch_count in offboard response, got %s", wOff.Body.String())
	}
	database.DB.First(&r1, 2001)
	if r1.SyncToBench {
		t.Fatalf("expected r1 SyncToBench=false after offboard")
	}
}

func TestApproveManagedApproval_AutoSyncToBench(t *testing.T) {
	setupManagedRepoSyncTestDB(t)
	if database.DB == nil {
		return
	}
	savePipelineTestConfig(t)

	secret := "pipeline-approval-secret"
	models.AppConfig.Auth.JWTSecret = secret
	models.AppConfig.CodeHub.CreateRepoBody = `{"name":"{REPO_NAME}"}`

	admin := models.User{Username: "approver", Email: "approver@example.com", Name: "Approver", Roles: datatypes.JSON([]byte(`["pipeline_admin"]`)), IsActive: true}
	database.DB.Create(&admin)
	grp := models.ManagedGroup{ID: 30, Name: "app", Path: "app", FullPath: "org/app"}
	database.DB.Create(&grp)

	approval := models.ManagedRepoApproval{
		Type:           "repo_create",
		ApplicantID:    admin.ID,
		ManagedGroupID: grp.ID,
		RepoName:       "approved-repo",
		DefaultBranch:  "main",
		SyncToBench:    true,
		Status:         "pending",
	}
	database.DB.Create(&approval)

	gitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects" {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":3001,"ssh_url":"git@example.com:org/app/approved-repo.git","http_url":"https://example.com/org/app/approved-repo.git"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer gitSrv.Close()
	services.GitPlatformBaseURL = gitSrv.URL + "/api/v1"

	var benchSynced int32
	benchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/repos/sync-from-managed" {
			atomic.AddInt32(&benchSynced, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"project_id":"3001","bench_repo_id":301,"action":"created"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer benchSrv.Close()
	models.AppConfig.BenchSync.BaseURL = benchSrv.URL

	r := buildManagedSyncRouter(secret)
	tok := signPipelineTestToken(t, secret, admin, []string{commonAuth.RolePipelineAdmin})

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

	var created models.ManagedRepository
	if err := database.DB.First(&created, 3001).Error; err != nil {
		t.Fatalf("load created managed repo: %v", err)
	}
	if !created.SyncToBench || created.BenchSyncStatus != "synced" {
		t.Fatalf("expected SyncToBench=true and synced, got %+v", created)
	}
}

func TestGetManagedReposLinkageSummary(t *testing.T) {
	setupManagedRepoSyncTestDB(t)
	if database.DB == nil {
		return
	}

	secret := "pipeline-linkage-secret"
	user := models.User{Username: "reader", Email: "reader@example.com", Name: "Reader", IsActive: true}
	database.DB.Create(&user)

	prod := models.Subsystem{Identifier: "PROD", NameCn: "产品A", NameEn: "ProdA", Type: "product"}
	database.DB.Create(&prod)
	sub1 := models.Subsystem{Identifier: "SUB1", NameCn: "子系统1", NameEn: "Sub1", Type: "subsystem", ParentID: &prod.ID}
	sub2 := models.Subsystem{Identifier: "SUB2", NameCn: "子系统2", NameEn: "Sub2", Type: "subsystem", ParentID: &prod.ID}
	database.DB.Create(&sub1)
	database.DB.Create(&sub2)

	grp := models.ManagedGroup{ID: 40, Name: "g", Path: "g", FullPath: "org/g"}
	database.DB.Create(&grp)

	// 1. 按 project_id 精确对齐且有字段漂移 + 绑定 2 个架构模块
	m1 := models.ManagedRepository{ID: 4001, ManagedGroupID: grp.ID, Name: "m1", SSHURL: "git@example.com:org/g/m1.git", OwnerID: user.ID, SubsystemID: &sub1.ID, SyncToBench: true, BenchSyncStatus: "synced", IsActive: true}
	// 2. 仅通过标准化 URL 路径命中 + 已归档但 Bench 仍活跃
	m2 := models.ManagedRepository{ID: 4002, ManagedGroupID: grp.ID, Name: "m2", SSHURL: "git@example.com:org/g/m2.git", OwnerID: user.ID, IsArchived: true, IsActive: false}
	// 3. 完全未纳管 + 同步失败记录
	m3 := models.ManagedRepository{ID: 4003, ManagedGroupID: grp.ID, Name: "m3", SSHURL: "git@example.com:org/g/m3.git", OwnerID: user.ID, SyncToBench: true, BenchSyncStatus: "failed", BenchSyncError: "timeout", IsActive: true}
	database.DB.Create(&m1)
	database.DB.Create(&m2)
	database.DB.Create(&m3)

	b1 := models.Repository{Name: "m1", ProjectID: "4001", URL: "git@example.com:org/g/m1.git", OwnerID: user.ID, SubsystemID: &sub2.ID, IsActive: true, SourceType: "managed"}
	b2 := models.Repository{Name: "m2-legacy", ProjectID: "", URL: "https://example.com/org/g/m2", OwnerID: user.ID, IsActive: true, SourceType: "manual"}
	database.DB.Create(&b1)
	database.DB.Create(&b2)

	mod1 := models.Subsystem{Identifier: "MOD1", NameCn: "模块1", NameEn: "Mod1", Type: "module", ParentID: &sub1.ID, RepoID: &b1.ID, Subdirectory: "cmd/a"}
	mod2 := models.Subsystem{Identifier: "MOD2", NameCn: "模块2", NameEn: "Mod2", Type: "module", ParentID: &sub1.ID, RepoID: &b1.ID, Subdirectory: "cmd/b"}
	database.DB.Create(&mod1)
	database.DB.Create(&mod2)

	r := buildManagedSyncRouter(secret)
	tok := signPipelineTestToken(t, secret, user, []string{})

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

	if out.Stats.Total != 3 || out.Stats.LinkedBench != 2 || out.Stats.UnlinkedBench != 1 ||
		out.Stats.LinkedArch != 1 || out.Stats.UnlinkedArch != 2 ||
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

	item4003 := out.Items["4003"]
	if item4003.BenchRepo != nil || item4003.MatchType != "none" {
		t.Fatalf("unexpected item 4003: %+v", item4003)
	}
}
