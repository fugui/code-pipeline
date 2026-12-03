package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/clients/pipeline"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type mockCompliancePipelineClient struct {
	pipeline.Client
}

func (m *mockCompliancePipelineClient) CheckWebhookRegistered(_ context.Context, _ string, _ map[string]string) (bool, error) {
	return true, nil
}

type complianceTestEnv struct {
	r          *gin.Engine
	db         *gorm.DB
	h          *Handlers
	adminToken string
	ownerToken string
	otherToken string
	ownerUser  models.User
}

func setupComplianceTestEnv(t *testing.T) *complianceTestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	oldCfg := models.AppConfig
	t.Cleanup(func() { models.AppConfig = oldCfg })
	if err := models.LoadConfig("../config.yaml"); err != nil {
		if fallbackErr := models.LoadConfig("../config.yaml.example"); fallbackErr != nil {
			t.Fatalf("failed loading config: %v / %v", err, fallbackErr)
		}
	}

	mockCodeHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/101":
			_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"confidential","request_access_enabled":false,"main_repository_language":["Go","#00ADD8"],"statistics":{"storage_size":10}}`))
		case "/projects/101/merge_requests/setting":
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":false,"can_force_merge":false,"evaluation_merge_gate":true}}`))
		case "/projects/101/protected_branches":
			_, _ = w.Write([]byte(`{"total":1,"protected_branches":[{"name":"master","no_one_can_push":true,"no_one_can_merge":false,"committer_can_merge":true}]}`))
		case "/projects/101/mr_verify_services":
			_, _ = w.Write([]byte(`[{"id":1,"active":true,"verify_url":"http://192.168.56.18:8082/api/merge-gate"}]`))
		case "/projects/101/members/all":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(mockCodeHub.Close)

	cfg := models.AppConfig
	cfg.Auth.JWTSecret = "compliance-handler-test-secret-123456"
	cfg.Server.ExecutionLogDir = t.TempDir()
	cfg.CodeHub.BaseURL = mockCodeHub.URL
	cfg.PipelineSystem.GetWebhooksURL = mockCodeHub.URL + "/hooks"
	cfg.PipelineSystem.WebhookCallbackURL = "http://192.168.56.18:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://192.168.56.18:8082/api/merge-gate"

	db := testdb.SetupIsolatedDB(t, "pipeline_comp_handler", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	adminUser := models.User{
		Username: "comp_admin",
		Email:    "comp_admin@example.com",
		Name:     "CompAdmin",
		IsAdmin:  true,
		IsActive: true,
		Roles:    datatypes.JSON([]byte(`["pipeline_admin"]`)),
	}
	ownerUser := models.User{
		Username: "comp_owner",
		Email:    "comp_owner@example.com",
		Name:     "CompOwner",
		IsActive: true,
		Roles:    datatypes.JSON([]byte(`["user"]`)),
	}
	otherUser := models.User{
		Username: "comp_other",
		Email:    "comp_other@example.com",
		Name:     "CompOther",
		IsActive: true,
		Roles:    datatypes.JSON([]byte(`["user"]`)),
	}
	db.Create(&adminUser)
	db.Create(&ownerUser)
	db.Create(&otherUser)

	makeToken := func(u models.User, roles []string, isAdmin bool) string {
		tok, err := commonAuth.GenerateToken(u.ID, u.Username, u.Email, u.Name, isAdmin, roles, cfg.Auth.JWTSecret, time.Hour)
		if err != nil {
			t.Fatalf("failed generating token: %v", err)
		}
		return tok
	}

	chClient := codehub.NewHTTPClient(cfg.CodeHub, mockCodeHub.Client())
	svc := services.NewContainer(db, &cfg, &services.ContainerOptions{
		CodeHubClient:  chClient,
		PipelineClient: &mockCompliancePipelineClient{},
	})
	h := New(svc, &cfg, db)
	r := gin.New()
	RegisterRoutes(r, h)

	return &complianceTestEnv{
		r:          r,
		db:         db,
		h:          h,
		adminToken: makeToken(adminUser, []string{"pipeline_admin"}, true),
		ownerToken: makeToken(ownerUser, []string{"user"}, false),
		otherToken: makeToken(otherUser, []string{"user"}, false),
		ownerUser:  ownerUser,
	}
}

func TestTriggerSingleRepoComplianceAudit_OwnerAndRBAC(t *testing.T) {
	env := setupComplianceTestEnv(t)

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	env.db.Create(&mg)
	depID := uint(11)
	subID := uint(22)
	env.db.Create(&models.ManagedRepository{
		ID:             101,
		ManagedGroupID: 1,
		Name:           "owned-repo",
		SSHURL:         "git@example.com:grp/owned-repo.git",
		OwnerID:        env.ownerUser.ID,
		DepartmentID:   &depID,
		SubsystemID:    &subID,
		DefaultBranch:  "master",
		IsActive:       true,
	})

	// 1. 非 Owner 普通用户 -> 403
	wOther := performBaselineRequest(env.r, http.MethodPost, "/api/managed-repos/101/compliance/audit", env.otherToken, nil)
	if wOther.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner user, got %d (%s)", wOther.Code, wOther.Body.String())
	}

	// 2. 仓库 Owner -> 200
	wOwner := performBaselineRequest(env.r, http.MethodPost, "/api/managed-repos/101/compliance/audit", env.ownerToken, nil)
	if wOwner.Code != http.StatusOK {
		t.Fatalf("expected 200 for repo owner, got %d (%s)", wOwner.Code, wOwner.Body.String())
	}
	var report models.RepoComplianceReport
	if err := json.Unmarshal(wOwner.Body.Bytes(), &report); err != nil {
		t.Fatalf("invalid report JSON: %v", err)
	}
	if report.ManagedRepositoryID != 101 || !report.IsLatest {
		t.Fatalf("unexpected report response: %+v", report)
	}

	// 3. Admin -> 200
	wAdmin := performBaselineRequest(env.r, http.MethodPost, "/api/managed-repos/101/compliance/audit", env.adminToken, nil)
	if wAdmin.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin, got %d (%s)", wAdmin.Code, wAdmin.Body.String())
	}

	// 4. 不存在的仓库 -> 404
	wNotFound := performBaselineRequest(env.r, http.MethodPost, "/api/managed-repos/9999/compliance/audit", env.ownerToken, nil)
	if wNotFound.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing repo, got %d (%s)", wNotFound.Code, wNotFound.Body.String())
	}
}

func TestListComplianceReports_FilteringAndPagination(t *testing.T) {
	env := setupComplianceTestEnv(t)

	baseline := models.ComplianceBaseline{Name: "默认基线", IsDefault: true, Rules: datatypes.JSON(`[]`), GroupIDs: datatypes.JSON(`[]`)}
	env.db.Create(&baseline)
	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	env.db.Create(&mg)

	dep1, dep2 := uint(11), uint(12)
	sub1, sub2 := uint(22), uint(23)
	env.db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "r1", SSHURL: "s1", DepartmentID: &dep1, SubsystemID: &sub1, IsActive: true})
	env.db.Create(&models.ManagedRepository{ID: 102, ManagedGroupID: 1, Name: "r2", SSHURL: "s2", DepartmentID: &dep2, SubsystemID: &sub2, IsActive: true})

	failDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{CheckKey: "disable_merge_by_self", Status: models.ComplianceStatusFailed, Passed: false},
	})
	passDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{CheckKey: "disable_merge_by_self", Status: models.ComplianceStatusPassed, Passed: true},
	})
	now := time.Now().UTC()

	env.db.Create(&models.RepoComplianceReport{
		ManagedRepositoryID: 101, BaselineID: baseline.ID, Score: 75, Grade: "B",
		IsLatest: true, SnapshotDate: now.Format("2006-01-02"), Details: datatypes.JSON(failDetails), AuditedAt: now, CreatedAt: now,
	})
	env.db.Create(&models.RepoComplianceReport{
		ManagedRepositoryID: 102, BaselineID: baseline.ID, Score: 95, Grade: "A",
		IsLatest: true, SnapshotDate: now.Format("2006-01-02"), Details: datatypes.JSON(passDetails), AuditedAt: now, CreatedAt: now,
	})

	w := performBaselineRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/reports?grade=B&failed_key=disable_merge_by_self&department_id=11&subsystem_id=22&page=1&page_size=15", env.otherToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/managed-repos/compliance/reports status = %d (%s)", w.Code, w.Body.String())
	}

	var resp struct {
		Items    []models.RepoComplianceReport `json:"items"`
		Total    int64                         `json:"total"`
		Page     int                           `json:"page"`
		PageSize int                           `json:"page_size"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if resp.Total != 1 || len(resp.Items) != 1 || resp.Items[0].ManagedRepositoryID != 101 || resp.Page != 1 || resp.PageSize != 15 {
		t.Fatalf("unexpected compliance reports response: %+v", resp)
	}

	// 验证空列表返回 [] 而非 null
	wEmpty := performBaselineRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/reports?grade=D", env.otherToken, nil)
	if wEmpty.Code != http.StatusOK {
		t.Fatalf("GET empty reports status = %d", wEmpty.Code)
	}
	var rawEmpty map[string]interface{}
	_ = json.Unmarshal(wEmpty.Body.Bytes(), &rawEmpty)
	if itemsSlice, ok := rawEmpty["items"].([]interface{}); !ok || len(itemsSlice) != 0 {
		t.Fatalf("expected non-nil empty array for items, got %#v", rawEmpty["items"])
	}
}

func TestGetRepoComplianceHistory_DaysParam(t *testing.T) {
	env := setupComplianceTestEnv(t)

	baseline := models.ComplianceBaseline{Name: "默认基线", IsDefault: true, Rules: datatypes.JSON(`[]`), GroupIDs: datatypes.JSON(`[]`)}
	env.db.Create(&baseline)
	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	env.db.Create(&mg)
	env.db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "r1", SSHURL: "s1", IsActive: true})

	now := time.Now().UTC()
	dOld := now.AddDate(0, 0, -45)
	dRecent := now.AddDate(0, 0, -5)
	env.db.Create(&models.RepoComplianceReport{
		ManagedRepositoryID: 101, BaselineID: baseline.ID, Score: 60, Grade: "C",
		IsLatest: false, SnapshotDate: dOld.Format("2006-01-02"), Details: datatypes.JSON(`[]`), AuditedAt: dOld, CreatedAt: dOld,
	})
	env.db.Create(&models.RepoComplianceReport{
		ManagedRepositoryID: 101, BaselineID: baseline.ID, Score: 85, Grade: "B",
		IsLatest: true, SnapshotDate: dRecent.Format("2006-01-02"), Details: datatypes.JSON(`[]`), AuditedAt: dRecent, CreatedAt: dRecent,
	})

	w := performBaselineRequest(env.r, http.MethodGet, "/api/managed-repos/101/compliance/history?days=30", env.otherToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET history status = %d (%s)", w.Code, w.Body.String())
	}
	var history []models.RepoComplianceReport
	if err := json.Unmarshal(w.Body.Bytes(), &history); err != nil {
		t.Fatalf("invalid history json: %v", err)
	}
	if len(history) != 1 || history[0].Score != 85 {
		t.Fatalf("expected 1 snapshot within 30 days (score 85), got %+v", history)
	}

	wNotFound := performBaselineRequest(env.r, http.MethodGet, "/api/managed-repos/9999/compliance/history", env.otherToken, nil)
	if wNotFound.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing repo history, got %d", wNotFound.Code)
	}
}
