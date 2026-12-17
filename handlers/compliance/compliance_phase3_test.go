package compliance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"
	"code-pipeline/services/clients/codehub"

	compliancesvc "code-pipeline/services/compliance"
	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

func TestCompliancePhase3_BaselinesExemptionsAndBatchRemediationHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := testutil.LoadTestConfig(t)

	mockCodeHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/projects/101") && r.Method == http.MethodGet && !strings.Contains(r.URL.Path, "merge_request") && !strings.Contains(r.URL.Path, "protected") && !strings.Contains(r.URL.Path, "mr_verify") && !strings.Contains(r.URL.Path, "members"):
			_, _ = w.Write([]byte(`{"id":101,"name":"repo-101","default_branch":"main","visibility":"private","security":"open_source","request_access_enabled":true}`))
		case strings.Contains(r.URL.Path, "/projects/102") && r.Method == http.MethodGet && !strings.Contains(r.URL.Path, "merge_request") && !strings.Contains(r.URL.Path, "protected") && !strings.Contains(r.URL.Path, "mr_verify") && !strings.Contains(r.URL.Path, "members"):
			_, _ = w.Write([]byte(`{"id":102,"name":"repo-102","default_branch":"main","visibility":"private","security":"open_source","request_access_enabled":true}`))
		case strings.Contains(r.URL.Path, "merge_request_setting") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":false}}`))
		case strings.Contains(r.URL.Path, "protected_branches") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"total":1,"protected_branches":[{"name":"main","no_one_can_push":true,"committer_can_merge":true}]}`))
		case strings.Contains(r.URL.Path, "mr_verify_services") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`[]`))
		case strings.Contains(r.URL.Path, "members") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	t.Cleanup(mockCodeHub.Close)

	cfg.Auth.JWTSecret = "phase3-handler-test-secret-123456"
	cfg.Server.ExecutionLogDir = t.TempDir()
	cfg.CodeHub.BaseURL = mockCodeHub.URL

	db := testutil.SetupIsolatedTestDB(t, "pipeline_comp_phase3_http")
	_ = commonAudit.Close(context.Background())
	commonAudit.Init(db)
	t.Cleanup(func() {
		_ = commonAudit.Close(context.Background())
	})

	normalUser := models.User{Username: "p3_user", Email: "p3_user@example.com", Name: "P3User", IsActive: true, Roles: datatypes.JSON([]byte(`["user"]`))}
	adminUser := models.User{Username: "p3_admin", Email: "p3_admin@example.com", Name: "P3Admin", IsAdmin: true, IsActive: true, Roles: datatypes.JSON([]byte(`["pipeline_admin"]`))}
	db.Create(&normalUser)
	db.Create(&adminUser)

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "repo-101", DefaultBranch: "main", IsActive: true})
	db.Create(&models.ManagedRepository{ID: 102, ManagedGroupID: 1, Name: "repo-102", DefaultBranch: "main", IsActive: true})

	makeToken := func(u models.User, roles []string, isAdmin bool) string {
		tok, err := commonAuth.GenerateToken(u.ID, u.Username, u.Email, u.Name, isAdmin, roles, cfg.Auth.JWTSecret, time.Hour)
		if err != nil {
			t.Fatalf("GenerateToken failed: %v", err)
		}
		return tok
	}
	userToken := makeToken(normalUser, []string{"user"}, false)
	adminToken := makeToken(adminUser, []string{"pipeline_admin"}, true)

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), mockCodeHub.Client())
	svc := services.NewContainer(db, cfg, &services.ContainerOptions{
		CodeHubClient: chClient,
	})
	h := NewHandler(svc.Compliance, svc.ComplianceScheduler, svc.ComplianceRemediation)
	r := gin.New()
	r.Use(commonAudit.Middleware("pipeline"))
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

	// 1. 多基线管理：创建自定义基线后，GET /baselines 返回多条，GET /baselines/:id 精确返回对应基线
	wCreateBase := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/compliance/baselines", adminToken, []byte(`{"name":"team-custom","description":"自定义组基线","group_ids":[1]}`))
	if wCreateBase.Code != http.StatusCreated {
		t.Fatalf("expected 201 create baseline, got %d body=%s", wCreateBase.Code, wCreateBase.Body.String())
	}
	var createdBase models.ComplianceBaseline
	if err := json.Unmarshal(wCreateBase.Body.Bytes(), &createdBase); err != nil {
		t.Fatalf("unmarshal created baseline failed: %v", err)
	}
	wListBases := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/compliance/baselines", userToken, nil)
	if wListBases.Code != http.StatusOK {
		t.Fatalf("expected 200 list baselines, got %d", wListBases.Code)
	}
	var bases []models.ComplianceBaseline
	_ = json.Unmarshal(wListBases.Body.Bytes(), &bases)
	if len(bases) < 2 {
		t.Fatalf("expected at least 2 baselines, got %d", len(bases))
	}
	wGetBase := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/compliance/baselines/"+strconv.Itoa(int(createdBase.ID)), userToken, nil)
	if wGetBase.Code != http.StatusOK {
		t.Fatalf("expected 200 get baseline by ID, got %d body=%s", wGetBase.Code, wGetBase.Body.String())
	}
	var gotBase models.ComplianceBaseline
	_ = json.Unmarshal(wGetBase.Body.Bytes(), &gotBase)
	if gotBase.ID != createdBase.ID || gotBase.Name != "team-custom" {
		t.Fatalf("unexpected baseline returned: %+v", gotBase)
	}

	// 2. 单仓豁免生命周期 + RBAC + P1/P0 审计
	expiresAt := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	createExBody := []byte(`{"check_key":"disable_merge_by_self","reason":"临时过渡","expires_at":"` + expiresAt + `"}`)
	if w := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/101/compliance/exemptions", userToken, createExBody); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 non-admin create exemption, got %d", w.Code)
	}
	if w := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/101/compliance/exemptions", adminToken, []byte(`{"check_key":"unknown_key","reason":"x","expires_at":"`+expiresAt+`"}`)); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid check_key, got %d", w.Code)
	}

	wCreateEx := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/101/compliance/exemptions", adminToken, createExBody)
	if wCreateEx.Code != http.StatusCreated {
		t.Fatalf("expected 201 create exemption, got %d body=%s", wCreateEx.Code, wCreateEx.Body.String())
	}
	var createdEx models.ComplianceExemption
	_ = json.Unmarshal(wCreateEx.Body.Bytes(), &createdEx)
	if createdEx.ID == 0 || createdEx.Status != models.ExemptionStatusApproved {
		t.Fatalf("unexpected exemption: %+v", createdEx)
	}

	wListEx := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/101/compliance/exemptions", userToken, nil)
	if wListEx.Code != http.StatusOK {
		t.Fatalf("expected 200 list exemptions, got %d", wListEx.Code)
	}
	var listedEx []models.ComplianceExemption
	_ = json.Unmarshal(wListEx.Body.Bytes(), &listedEx)
	if len(listedEx) != 1 || listedEx[0].ID != createdEx.ID {
		t.Fatalf("expected 1 exemption in list, got %+v", listedEx)
	}

	delPath := "/api/managed-repos/101/compliance/exemptions/" + strconv.Itoa(int(createdEx.ID))
	if w := testutil.PerformJSONRequest(r, http.MethodDelete, delPath, userToken, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 non-admin delete exemption, got %d", w.Code)
	}
	wDelEx := testutil.PerformJSONRequest(r, http.MethodDelete, delPath, adminToken, nil)
	if wDelEx.Code != http.StatusOK {
		t.Fatalf("expected 200 admin delete exemption, got %d body=%s", wDelEx.Code, wDelEx.Body.String())
	}

	// 3. 批量一键合格 Plan / Apply + RBAC + P1 审计
	batchReq := []byte(`{"repo_ids":[101,102]}`)
	if w := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/compliance/batch-remediate/plan", userToken, batchReq); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 non-admin batch plan, got %d", w.Code)
	}
	if w := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/compliance/batch-remediate/apply", userToken, batchReq); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 non-admin batch apply, got %d", w.Code)
	}

	wBatchPlan := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/compliance/batch-remediate/plan", adminToken, batchReq)
	if wBatchPlan.Code != http.StatusOK {
		t.Fatalf("expected 200 batch plan, got %d body=%s", wBatchPlan.Code, wBatchPlan.Body.String())
	}
	var batchPlanResp compliancesvc.BatchRemediationPlanResponse
	_ = json.Unmarshal(wBatchPlan.Body.Bytes(), &batchPlanResp)
	if batchPlanResp.TotalRepos != 2 || batchPlanResp.ReadyRepos != 2 {
		t.Fatalf("unexpected batch plan response: %+v", batchPlanResp)
	}

	wBatchApply := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/compliance/batch-remediate/apply", adminToken, batchReq)
	if wBatchApply.Code != http.StatusOK {
		t.Fatalf("expected 200 batch apply, got %d body=%s", wBatchApply.Code, wBatchApply.Body.String())
	}

	// 补充验证：豁免续期接口（正常续期 + 越权 403 + 非法时间 400），置于 flush 审计队列前确保审计落库
	activeEx := models.ComplianceExemption{
		ManagedRepositoryID: 101,
		CheckKey:            "has_description",
		Reason:              "初始豁免",
		ApplicantID:         adminUser.ID,
		Status:              models.ExemptionStatusApproved,
		ExpiresAt:           time.Now().UTC().Add(5 * 24 * time.Hour),
	}
	if err := db.Create(&activeEx).Error; err != nil {
		t.Fatalf("seed exemption failed: %v", err)
	}
	renewURL := "/api/managed-repos/101/compliance/exemptions/" + strconv.Itoa(int(activeEx.ID)) + "/renew"
	futureDate := time.Now().UTC().AddDate(0, 1, 0).Format("2006-01-02")
	renewBody, _ := json.Marshal(map[string]string{
		"expires_at": futureDate,
		"reason":     "延期至下月整改",
	})
	if wForbidden := testutil.PerformJSONRequest(r, http.MethodPost, renewURL, userToken, renewBody); wForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on non-admin renew, got %d", wForbidden.Code)
	}
	pastDate := time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
	earlierBody, _ := json.Marshal(map[string]string{"expires_at": pastDate})
	if wBad := testutil.PerformJSONRequest(r, http.MethodPost, renewURL, adminToken, earlierBody); wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when renew date earlier than existing expires_at, got %d %s", wBad.Code, wBad.Body.String())
	}
	wRenew := testutil.PerformJSONRequest(r, http.MethodPost, renewURL, adminToken, renewBody)
	if wRenew.Code != http.StatusOK {
		t.Fatalf("expected 200 on renew, got %d %s", wRenew.Code, wRenew.Body.String())
	}

	// 校验关键审计日志 (P1 create_exemption, P0 revoke_exemption, P1 batch_remediate_apply, P1 renew_exemption)
	if err := commonAudit.Close(context.Background()); err != nil {
		t.Fatalf("flush audit queue failed: %v", err)
	}
	var auditLogs []models.SysAuditLog
	if err := db.Where("module = ?", "compliance").Find(&auditLogs).Error; err != nil {
		t.Fatalf("query sys_audit_logs failed: %v", err)
	}
	seenActions := map[string]string{}
	for _, a := range auditLogs {
		seenActions[a.Action] = string(a.Level)
	}
	if seenActions["create_exemption"] != string(models.AuditLevelP1) {
		t.Errorf("expected create_exemption P1 audit log, got %+v", seenActions)
	}
	if seenActions["revoke_exemption"] != string(models.AuditLevelP0) {
		t.Errorf("expected revoke_exemption P0 audit log, got %+v", seenActions)
	}
	if seenActions["batch_remediate_apply"] != string(models.AuditLevelP1) {
		t.Errorf("expected batch_remediate_apply P1 audit log, got %+v", seenActions)
	}
	if seenActions["renew_exemption"] != string(models.AuditLevelP1) {
		t.Errorf("expected renew_exemption P1 audit log, got %+v", seenActions)
	}
}
