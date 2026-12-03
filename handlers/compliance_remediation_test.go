package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/clients/pipeline"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

type mockRemHandlerPipelineClient struct {
	pipeline.Client
	mu         sync.Mutex
	registered bool
}

func (m *mockRemHandlerPipelineClient) CheckWebhookRegistered(_ context.Context, _ string, _ map[string]string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.registered, nil
}

func (m *mockRemHandlerPipelineClient) RegisterWebhook(_ context.Context, _ string, _ map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.registered = true
	return nil
}

func TestComplianceRemediationHTTP_RBACPlanApplyRollbackAndAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oldCfg := models.AppConfig
	t.Cleanup(func() { models.AppConfig = oldCfg })
	if err := models.LoadConfig("../config.yaml"); err != nil {
		if fallbackErr := models.LoadConfig("../config.yaml.example"); fallbackErr != nil {
			t.Fatalf("failed loading config: %v / %v", err, fallbackErr)
		}
	}

	var mu sync.Mutex
	vis := "private"
	sec := "open_source"
	reqAccess := true
	disableSelf := false
	protectedBranches := []map[string]interface{}{}
	verifyServices := []map[string]interface{}{}
	evalGate := false

	mockCodeHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"id":                       101,
				"default_branch":           "main",
				"visibility":               vis,
				"security":                 sec,
				"request_access_enabled":   reqAccess,
				"main_repository_language": []string{"Go", "#00ADD8"},
				"statistics":               map[string]interface{}{"storage_size": 12},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/projects/101":
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if v, ok := body["visibility"].(string); ok && v != "" {
				vis = v
			}
			if s, ok := body["security"].(string); ok && s != "" {
				sec = s
			}
			if ra, ok := body["request_access_enabled"].(bool); ok {
				reqAccess = ra
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": 101})
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/merge_requests/setting":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"merge_request_setting": map[string]interface{}{
					"disable_merge_by_self": disableSelf,
					"can_force_merge":       false,
					"evaluation_merge_gate": evalGate,
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/projects/101/merge_requests/setting":
			var patch map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&patch)
			if v, ok := patch["disable_merge_by_self"].(bool); ok {
				disableSelf = v
			}
			if v, ok := patch["evaluation_merge_gate"].(bool); ok {
				evalGate = v
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "ok"})
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/protected_branches":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"total":              len(protectedBranches),
				"protected_branches": protectedBranches,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/projects/101/protected_branches":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			protectedBranches = append(protectedBranches, map[string]interface{}{
				"name":             body["name"],
				"no_one_can_push":  true,
				"no_one_can_merge": true,
			})
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"main"}`))
		case r.Method == http.MethodPut && r.URL.Path == "/projects/101/repository/branches/protect":
			if len(protectedBranches) > 0 {
				protectedBranches[0]["committer_can_merge"] = true
				protectedBranches[0]["no_one_can_merge"] = false
			}
			_, _ = w.Write([]byte(`{"name":"main"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/mr_verify_services":
			_ = json.NewEncoder(w).Encode(verifyServices)
		case r.Method == http.MethodPost && r.URL.Path == "/projects/101/mr_verify_services":
			var body map[string]interface{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			svc := map[string]interface{}{
				"id":               501,
				"name":             body["name"],
				"active":           true,
				"verify_url":       body["verify_url"],
				"applied_branches": body["applied_branches"],
			}
			verifyServices = []map[string]interface{}{svc}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(svc)
		case r.Method == http.MethodDelete && r.URL.Path == "/projects/101/mr_verify_services/501":
			verifyServices = nil
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/members/all":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(mockCodeHub.Close)

	cfg := models.AppConfig
	cfg.Auth.JWTSecret = "remediation-handler-test-secret-123456"
	cfg.Server.ExecutionLogDir = t.TempDir()
	cfg.CodeHub.BaseURL = mockCodeHub.URL
	cfg.CodeHub.ServiceAccountName = "svc-bot"
	cfg.PipelineSystem.GetWebhooksURL = mockCodeHub.URL + "/hooks"
	cfg.PipelineSystem.WebhookCallbackURL = "http://192.168.56.8:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://192.168.56.8:8082/api/merge-gate"

	db := testdb.SetupIsolatedDB(t, "pipeline_comp_rem_http", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}
	_ = commonAudit.Close(context.Background())
	commonAudit.Init(db)
	t.Cleanup(func() {
		_ = commonAudit.Close(context.Background())
	})

	ownerUser := models.User{Username: "rem_owner", Email: "rem_owner@example.com", Name: "RemOwner", IsActive: true, Roles: datatypes.JSON([]byte(`["user"]`))}
	otherUser := models.User{Username: "rem_other", Email: "rem_other@example.com", Name: "RemOther", IsActive: true, Roles: datatypes.JSON([]byte(`["user"]`))}
	adminUser := models.User{Username: "rem_admin", Email: "rem_admin@example.com", Name: "RemAdmin", IsAdmin: true, IsActive: true, Roles: datatypes.JSON([]byte(`["pipeline_admin"]`))}
	db.Create(&ownerUser)
	db.Create(&otherUser)
	db.Create(&adminUser)

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	db.Create(&models.ManagedRepository{
		ID:             101,
		ManagedGroupID: 1,
		Name:           "rem-repo",
		SSHURL:         "git@example.com:grp/rem-repo.git",
		OwnerID:        ownerUser.ID,
		DefaultBranch:  "main",
		IsActive:       true,
	})

	makeToken := func(u models.User, roles []string, isAdmin bool) string {
		tok, err := commonAuth.GenerateToken(u.ID, u.Username, u.Email, u.Name, isAdmin, roles, cfg.Auth.JWTSecret, time.Hour)
		if err != nil {
			t.Fatalf("GenerateToken failed: %v", err)
		}
		return tok
	}
	ownerToken := makeToken(ownerUser, []string{"user"}, false)
	otherToken := makeToken(otherUser, []string{"user"}, false)
	adminToken := makeToken(adminUser, []string{"pipeline_admin"}, true)

	chClient := codehub.NewHTTPClient(cfg.CodeHub, mockCodeHub.Client())
	svc := services.NewContainer(db, &cfg, &services.ContainerOptions{
		CodeHubClient:  chClient,
		PipelineClient: &mockRemHandlerPipelineClient{},
	})
	h := New(svc, &cfg, db)
	r := gin.New()
	r.Use(commonAudit.Middleware("pipeline"))
	RegisterRoutes(r, h)

	// 1. 非 Owner 普通用户 Plan/Apply -> 403
	wOtherPlan := performBaselineRequest(r, http.MethodPost, "/api/managed-repos/101/compliance/remediate/plan", otherToken, nil)
	if wOtherPlan.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner plan, got %d", wOtherPlan.Code)
	}
	wOtherApply := performBaselineRequest(r, http.MethodPost, "/api/managed-repos/101/compliance/remediate/apply", otherToken, []byte(`{"check_keys":["disable_merge_by_self"]}`))
	if wOtherApply.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner apply, got %d", wOtherApply.Code)
	}

	// 2. Owner Plan -> 200 返回 plan_hash
	wOwnerPlan := performBaselineRequest(r, http.MethodPost, "/api/managed-repos/101/compliance/remediate/plan", ownerToken, nil)
	if wOwnerPlan.Code != http.StatusOK {
		t.Fatalf("expected 200 for owner plan, got %d (%s)", wOwnerPlan.Code, wOwnerPlan.Body.String())
	}
	var planResp services.RemediationPlan
	_ = json.Unmarshal(wOwnerPlan.Body.Bytes(), &planResp)
	if planResp.PlanHash == "" {
		t.Fatalf("expected non-empty plan_hash")
	}

	// 3. Owner Apply -> 200 & P1 审计落库
	applyPayload, _ := json.Marshal(map[string]interface{}{
		"plan_hash":  planResp.PlanHash,
		"check_keys": []string{"non_open_source_required", "disable_merge_by_self", "default_branch_protected"},
	})
	wOwnerApply := performBaselineRequest(r, http.MethodPost, "/api/managed-repos/101/compliance/remediate/apply", ownerToken, applyPayload)
	if wOwnerApply.Code != http.StatusOK {
		t.Fatalf("expected 200 for owner apply, got %d (%s)", wOwnerApply.Code, wOwnerApply.Body.String())
	}
	var applyResp services.RemediationExecutionResponse
	_ = json.Unmarshal(wOwnerApply.Body.Bytes(), &applyResp)
	if applyResp.RemediationLog == nil || applyResp.RemediationLog.ID == 0 || applyResp.Report == nil {
		t.Fatalf("unexpected apply HTTP response: %+v", applyResp)
	}

	// 4. 全员只读 Logs -> 200
	wOtherLogs := performBaselineRequest(r, http.MethodGet, "/api/managed-repos/101/compliance/remediate/logs", otherToken, nil)
	if wOtherLogs.Code != http.StatusOK {
		t.Fatalf("expected 200 for authenticated user reading logs, got %d", wOtherLogs.Code)
	}

	// 5. 非 Owner Rollback -> 403；Admin Rollback -> 200
	rbPath := fmt.Sprintf("/api/managed-repos/101/compliance/remediate/%d/rollback", applyResp.RemediationLog.ID)
	wOtherRB := performBaselineRequest(r, http.MethodPost, rbPath, otherToken, nil)
	if wOtherRB.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner rollback, got %d", wOtherRB.Code)
	}
	wAdminRB := performBaselineRequest(r, http.MethodPost, rbPath, adminToken, nil)
	if wAdminRB.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin rollback, got %d (%s)", wAdminRB.Code, wAdminRB.Body.String())
	}

	// 6. 验证 Apply 与 Rollback 两条 P1 审计记录已落库
	if err := commonAudit.Close(context.Background()); err != nil {
		t.Fatalf("flush audit queue failed: %v", err)
	}
	var auditLogs []models.SysAuditLog
	db.Where("module = ?", "compliance").Order("id ASC").Find(&auditLogs)
	if len(auditLogs) != 2 {
		t.Fatalf("expected 2 compliance P1 audit logs (apply + rollback), got %d", len(auditLogs))
	}
	for _, al := range auditLogs {
		if al.Level != models.AuditLevelP1 {
			t.Fatalf("expected P1 audit level, got %s", al.Level)
		}
	}
}
