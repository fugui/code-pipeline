package pipeline

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) (*gorm.DB, *models.Config) {
	t.Helper()
	cfg := testutil.LoadTestConfig(t)
	cfg.Server.ExecutionLogDir = t.TempDir()
	db := testutil.SetupIsolatedTestDB(t, "pipeline_execution")
	return db, cfg
}

func newTestPipelineHandler(db *gorm.DB, cfg *models.Config) *Handler {
	svc := services.NewContainer(db, cfg, nil)
	return NewHandler(svc.Pipelines, svc.Schemes, svc.PipelineSync, svc.Execution, svc.Languages, svc.Repos, svc.MR, cfg)
}

func TestReportExecutionLogAndDashboardStats(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, cfg := setupTestDB(t)
	h := newTestPipelineHandler(db, cfg)

	r := gin.New()
	api := r.Group("/api")
	{
		api.POST("/v1/report/code-check-log", h.ReportExecutionLog)
		api.GET("/dashboard/stats", h.GetDashboardStats)
	}

	payload := map[string]interface{}{
		"task_id":              "check_task_test_001",
		"task_type":            "code_check",
		"code_checker_task_id": "checker_task_8891",
		"repo_url":             "http://192.168.56.18:9080/tech/infra/auth-service.git",
		"branch":               "feature/auth-v2",
		"commit_id":            "a1b2c3d4e5f678901234567890abcdef12345678",
		"status":               "success",
		"duration_sec":         90,
		"trigger_type":         "mr",
		"trigger_user":         "lisi",
		"code_check_details": map[string]interface{}{
			"gate_status":           "passed",
			"lines_scanned":         15420,
			"files_scanned":         86,
			"total_issues":          4,
			"fatal_issues":          0,
			"critical_issues":       1,
			"major_issues":          3,
			"minor_issues":          0,
			"code_duplication_rate": "1.2%",
			"checker_report_url":    "http://192.168.56.18:9080/shield/public/report/checker_task_8891",
		},
		"log_content":      "2026-07-24 14:00:01 [INFO] Starting static code analysis...",
		"external_log_url": "http://192.168.56.18:9080/pipelines/check-logs/check_task_test_001",
	}

	payloadBytes, _ := json.Marshal(payload)
	req, _ := http.NewRequest("POST", "/api/v1/report/code-check-log", bytes.NewBuffer(payloadBytes))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d, body: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if code, ok := resp["code"].(float64); !ok || code != 0 {
		t.Fatalf("Expected response code 0, got %v", resp["code"])
	}

	reqStats, _ := http.NewRequest("GET", "/api/dashboard/stats", nil)
	wStats := httptest.NewRecorder()
	r.ServeHTTP(wStats, reqStats)

	if wStats.Code != http.StatusOK {
		t.Fatalf("Expected stats status 200, got %d", wStats.Code)
	}

	var statsResp map[string]interface{}
	_ = json.Unmarshal(wStats.Body.Bytes(), &statsResp)
	recentRuns, ok := statsResp["recent_runs"].([]interface{})
	if !ok || len(recentRuns) == 0 {
		t.Fatalf("Expected non-empty recent_runs in stats response")
	}

	firstRun := recentRuns[0].(map[string]interface{})
	if firstRun["task_id"] != "check_task_test_001" {
		t.Errorf("Expected first run task_id to be 'check_task_test_001', got '%v'", firstRun["task_id"])
	}
	if firstRun["task_type"] != "code_check" {
		t.Errorf("Expected task_type 'code_check', got '%v'", firstRun["task_type"])
	}
}

func TestReportExecutionLogAndWebhookAuditSkip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, cfg := setupTestDB(t)
	h := newTestPipelineHandler(db, cfg)

	r := gin.New()
	skippedCheckLogged := false
	r.Use(func(c *gin.Context) {
		c.Next()
		if skipVal, exists := c.Get("audit_skip"); exists {
			if skip, ok := skipVal.(bool); ok && skip {
				skippedCheckLogged = true
			}
		}
	})

	api := r.Group("/api")
	{
		api.POST("/v1/report/code-check-log", h.ReportExecutionLog)
		api.POST("/webhook", h.HandleWebhook)
	}

	payload := map[string]interface{}{
		"task_id":      "check_task_audit_skip_001",
		"task_type":    "code_check",
		"repo_url":     "http://192.168.56.18:9080/tech/infra/demo.git",
		"branch":       "master",
		"status":       "success",
		"duration_sec": 10,
	}
	payloadBytes, _ := json.Marshal(payload)
	reqLog, _ := http.NewRequest("POST", "/api/v1/report/code-check-log", bytes.NewBuffer(payloadBytes))
	reqLog.Header.Set("Content-Type", "application/json")
	wLog := httptest.NewRecorder()
	skippedCheckLogged = false
	r.ServeHTTP(wLog, reqLog)

	if !skippedCheckLogged {
		t.Errorf("expected audit_skip to be true for ReportExecutionLog, got false")
	}

	webhookPayload := map[string]interface{}{
		"object_kind": "merge_request",
		"project": map[string]string{
			"name":         "test-repo",
			"git_http_url": "http://192.168.56.18:9080/tech/demo.git",
		},
		"user": map[string]string{
			"name": "developer",
		},
		"object_attributes": map[string]interface{}{
			"id":            1,
			"source_branch": "feature/1",
			"target_branch": "master",
			"action":        "open",
			"url":           "http://192.168.56.18:9080/tech/demo/merge_requests/1",
		},
	}
	whBytes, _ := json.Marshal(webhookPayload)
	reqWh, _ := http.NewRequest("POST", "/api/webhook", bytes.NewBuffer(whBytes))
	reqWh.Header.Set("Content-Type", "application/json")
	wWh := httptest.NewRecorder()
	skippedCheckLogged = false
	r.ServeHTTP(wWh, reqWh)

	if !skippedCheckLogged {
		t.Errorf("expected audit_skip to be true for HandleWebhook, got false")
	}
}

func TestReportExecutionLog_CustomLogDir(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, cfg := setupTestDB(t)

	customDir := t.TempDir()
	cfg.Server.ExecutionLogDir = customDir
	h := newTestPipelineHandler(db, cfg)

	r := gin.New()
	r.POST("/api/v1/report/build-log", h.ReportExecutionLog)

	payload := map[string]interface{}{
		"task_id":      "custom_dir_task_01",
		"task_type":    "build",
		"repo_url":     "http://192.168.56.18:9080/tech/infra/demo.git",
		"branch":       "master",
		"status":       "success",
		"duration_sec": 12,
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, "/api/v1/report/build-log", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d, body: %s", w.Code, w.Body.String())
	}

	detailLog := filepath.Join(customDir, "build_logs", "custom_dir_task_01.log")
	detailBytes, err := os.ReadFile(detailLog)
	if err != nil {
		t.Fatalf("Expected detail log file at %s, got error: %v", detailLog, err)
	}
	if len(detailBytes) == 0 {
		t.Fatalf("Expected non-empty detail log file at %s", detailLog)
	}

	summaryLog := filepath.Join(customDir, "execution_reports.log")
	summaryBytes, err := os.ReadFile(summaryLog)
	if err != nil {
		t.Fatalf("Expected summary log file at %s, got error: %v", summaryLog, err)
	}
	if len(summaryBytes) == 0 {
		t.Fatalf("Expected non-empty summary log file at %s", summaryLog)
	}

	if _, statErr := os.Stat(filepath.Join("logs", "build_logs", "custom_dir_task_01.log")); !os.IsNotExist(statErr) {
		t.Fatalf("Expected custom_dir_task_01.log not to be written into handlers/logs/, got err=%v", statErr)
	}
}
