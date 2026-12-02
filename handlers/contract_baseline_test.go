package handlers

import (
	"bytes"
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

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type baselineEnv struct {
	r     *gin.Engine
	db    *gorm.DB
	cfg   *models.Config
	svc   *services.Container
	h     *Handlers
	token string
}

func setupContractBaselineRouter(t *testing.T) *baselineEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	oldCfg := models.AppConfig
	t.Cleanup(func() { models.AppConfig = oldCfg })
	if err := models.LoadConfig("../config.yaml"); err != nil {
		if fallbackErr := models.LoadConfig("../config.yaml.example"); fallbackErr != nil {
			t.Fatalf("failed to load test config: %v / %v", err, fallbackErr)
		}
	}
	cfg := models.AppConfig
	cfg.Auth.JWTSecret = "contract-baseline-test-secret-123456"
	cfg.Server.ExecutionLogDir = t.TempDir()

	db := testdb.SetupIsolatedDB(t, "pipeline_contract_baseline", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	adminUser := models.User{
		Username: "admin",
		Email:    "admin@example.com",
		Name:     "Admin",
		IsAdmin:  true,
		IsActive: true,
		Roles:    datatypes.JSON([]byte(`["super_admin","pipeline_admin"]`)),
	}
	if err := db.Create(&adminUser).Error; err != nil {
		t.Fatalf("failed to seed admin user: %v", err)
	}

	token, err := commonAuth.GenerateToken(
		adminUser.ID,
		"admin",
		"admin@example.com",
		"Admin",
		true,
		[]string{"super_admin", "pipeline_admin"},
		cfg.Auth.JWTSecret,
		time.Hour,
	)
	if err != nil {
		t.Fatalf("failed to generate test token: %v", err)
	}

	svc := services.NewContainer(db, &cfg, nil)
	h := New(svc, &cfg, db)
	r := gin.New()
	RegisterRoutes(r, h)
	return &baselineEnv{r: r, db: db, cfg: &cfg, svc: svc, h: h, token: token}
}

func performBaselineRequest(r *gin.Engine, method, path, token string, body []byte) *httptest.ResponseRecorder {
	var bodyReader *bytes.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	} else {
		bodyReader = bytes.NewReader([]byte{})
	}
	req, _ := http.NewRequest(method, path, bodyReader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestContractBaseline_ExecutionSchemes(t *testing.T) {
	env := setupContractBaselineRouter(t)

	env.cfg.PipelineSystem.PipelineLinkTemplate = "https://pipeline.example.com/p/{pipeline_id}?ws={workspace_id}"
	env.cfg.PipelineSystem.LinkCheckerTaskURL = "https://checker.example.com/task/{task_id}"

	repo := models.Repository{
		Name:     "demo/contract-repo",
		URL:      "git@example.com:demo/contract-repo.git",
		IsActive: true,
	}
	if err := env.db.Create(&repo).Error; err != nil {
		t.Fatalf("failed to seed repo: %v", err)
	}

	pipeline := models.Pipeline{
		PipelineID:  "pipe-1001",
		Name:        "Main Pipeline",
		Type:        "MR",
		Status:      "active",
		WorkspaceID: "ws-1",
	}
	if err := env.db.Create(&pipeline).Error; err != nil {
		t.Fatalf("failed to seed pipeline: %v", err)
	}

	scheme := models.ExecutionScheme{
		Name:              "scheme-contract-1",
		RepositoryID:      repo.ID,
		Branch:            "master",
		LocalPipelineID:   pipeline.ID,
		Password:          "sec",
		CodeCheckerTaskID: "ck_1",
		CustomAttributes:  `{"k":"v"}`,
	}
	if err := env.db.Create(&scheme).Error; err != nil {
		t.Fatalf("failed to seed execution scheme: %v", err)
	}

	w := performBaselineRequest(env.r, http.MethodGet, "/api/execution-schemes", env.token, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/execution-schemes status = %d, body = %s", w.Code, w.Body.String())
	}

	var items []map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &items); err != nil {
		t.Fatalf("failed to unmarshal execution-schemes array: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 execution scheme, got %d", len(items))
	}

	item := items[0]
	if item["branchs"] != "master" {
		t.Fatalf("expected branchs='master', got %v", item["branchs"])
	}
	if item["password"] != "sec" {
		t.Fatalf("expected password='sec', got %v", item["password"])
	}
	if item["custom_attributes"] != `{"k":"v"}` {
		t.Fatalf("expected custom_attributes='{\"k\":\"v\"}', got %v", item["custom_attributes"])
	}
	if item["code_checker_task_web_url"] == "" {
		t.Fatalf("expected non-empty code_checker_task_web_url")
	}
	nestedPipeline, ok := item["pipeline"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected nested pipeline object, got %T", item["pipeline"])
	}
	if nestedPipeline["web_url"] == "" {
		t.Fatalf("expected non-empty pipeline.web_url")
	}
}

func TestContractBaseline_MergeGate(t *testing.T) {
	env := setupContractBaselineRouter(t)

	wVerify := performBaselineRequest(env.r, http.MethodGet, "/api/merge-gate/verify", "", nil)
	if wVerify.Code != http.StatusOK {
		t.Fatalf("GET /api/merge-gate/verify status = %d, want 200", wVerify.Code)
	}
	var verifyMap map[string]interface{}
	if err := json.Unmarshal(wVerify.Body.Bytes(), &verifyMap); err != nil {
		t.Fatalf("invalid verify json: %v", err)
	}
	if verifyMap["Status"] != "success" {
		t.Fatalf("expected Status='success', got %v", verifyMap["Status"])
	}
	if _, hasMsg := verifyMap["Message"]; !hasMsg {
		t.Fatalf("expected uppercase Message key in response: %v", verifyMap)
	}
	if _, hasLower := verifyMap["status"]; hasLower {
		t.Fatalf("must not return lowercase status key: %v", verifyMap)
	}

	wInvalid := performBaselineRequest(env.r, http.MethodGet, "/api/merge-gate/projects/not_int/merge_requests/1/username/u1", "", nil)
	if wInvalid.Code != http.StatusOK {
		t.Fatalf("invalid project_id status = %d, want 200", wInvalid.Code)
	}
	var invalidMap map[string]interface{}
	if err := json.Unmarshal(wInvalid.Body.Bytes(), &invalidMap); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if invalidMap["Status"] != "failed" || invalidMap["Message"] == "" {
		t.Fatalf("expected Status='failed' and non-empty Message, got %v", invalidMap)
	}

	committer := models.ManagedCommitter{
		Account:     "z0001",
		Status:      "active",
		AppointedAt: time.Now(),
	}
	if err := env.db.Create(&committer).Error; err != nil {
		t.Fatalf("failed to seed committer: %v", err)
	}
	if err := env.svc.Committers.RefreshCache(context.Background()); err != nil {
		t.Fatalf("failed to refresh committer cache: %v", err)
	}

	wPass := performBaselineRequest(env.r, http.MethodGet, "/api/merge-gate/projects/100/merge_requests/1/username/z0001", "", nil)
	if wPass.Code != http.StatusOK {
		t.Fatalf("check merge gate status = %d, want 200", wPass.Code)
	}
	var passMap map[string]interface{}
	if err := json.Unmarshal(wPass.Body.Bytes(), &passMap); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if passMap["Status"] != "success" {
		t.Fatalf("expected Status='success', got %v", passMap["Status"])
	}
}

func TestContractBaseline_PaginationAndListShapes(t *testing.T) {
	env := setupContractBaselineRouter(t)

	wRepos := performBaselineRequest(env.r, http.MethodGet, "/api/repos", env.token, nil)
	if wRepos.Code != http.StatusOK {
		t.Fatalf("GET /api/repos status = %d", wRepos.Code)
	}
	var reposResp map[string]interface{}
	if err := json.Unmarshal(wRepos.Body.Bytes(), &reposResp); err != nil {
		t.Fatalf("GET /api/repos invalid json: %v", err)
	}
	for _, key := range []string{"items", "total", "page", "page_size"} {
		if _, ok := reposResp[key]; !ok {
			t.Fatalf("GET /api/repos missing key %q in %v", key, reposResp)
		}
	}

	wManaged := performBaselineRequest(env.r, http.MethodGet, "/api/managed-repos", env.token, nil)
	if wManaged.Code != http.StatusOK {
		t.Fatalf("GET /api/managed-repos status = %d", wManaged.Code)
	}
	var managedArr []interface{}
	if err := json.Unmarshal(wManaged.Body.Bytes(), &managedArr); err != nil {
		t.Fatalf("GET /api/managed-repos must return JSON array, got error: %v, body: %s", err, wManaged.Body.String())
	}

	wCommitters := performBaselineRequest(env.r, http.MethodGet, "/api/managed-repos/committers", env.token, nil)
	if wCommitters.Code != http.StatusOK {
		t.Fatalf("GET /api/managed-repos/committers status = %d", wCommitters.Code)
	}
	var committersResp map[string]interface{}
	if err := json.Unmarshal(wCommitters.Body.Bytes(), &committersResp); err != nil {
		t.Fatalf("GET /api/managed-repos/committers invalid json: %v", err)
	}
	for _, key := range []string{"items", "total", "page", "page_size"} {
		if _, ok := committersResp[key]; !ok {
			t.Fatalf("GET /api/managed-repos/committers missing key %q in %v", key, committersResp)
		}
	}

	wMrHook := performBaselineRequest(env.r, http.MethodGet, "/api/mr/hook", env.token, nil)
	if wMrHook.Code != http.StatusOK {
		t.Fatalf("GET /api/mr/hook status = %d", wMrHook.Code)
	}
	var mrHookResp map[string]interface{}
	if err := json.Unmarshal(wMrHook.Body.Bytes(), &mrHookResp); err != nil {
		t.Fatalf("GET /api/mr/hook invalid json: %v", err)
	}
	for _, key := range []string{"items", "total", "page", "pageSize", "totalPages"} {
		if _, ok := mrHookResp[key]; !ok {
			t.Fatalf("GET /api/mr/hook missing key %q in %v", key, mrHookResp)
		}
	}
}

func TestContractBaseline_DeprecatedRoutesReturn404(t *testing.T) {
	env := setupContractBaselineRouter(t)

	cases := []struct {
		method string
		path   string
		body   []byte
	}{
		{http.MethodPost, "/api/managed-repos/batch-create-branch", []byte(`{}`)},
		{http.MethodGet, "/api/managed-repos/batch-branch-logs", nil},
		{http.MethodGet, "/api/managed-repos/protected-rules", nil},
		{http.MethodPost, "/api/managed-repos/protected-rules", []byte(`{}`)},
		{http.MethodPost, "/api/managed-repos", []byte(`{}`)},
	}

	for _, tc := range cases {
		w := performBaselineRequest(env.r, tc.method, tc.path, env.token, tc.body)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s %s status = %d, want 404 (body: %s)", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}
