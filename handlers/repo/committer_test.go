package repo

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func setupCommitterTestEnv(t *testing.T) (*gorm.DB, *services.Container, *Handler) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	db := testdb.SetupIsolatedDB(t, "pipeline_committer", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}
	cfg := &models.Config{}
	svc := services.NewContainer(db, cfg, nil)
	h := NewHandler(svc.ManagedRepos, svc.ManagedGroups, svc.Approvals, svc.ApprovalReviewers, svc.Committers, svc.MergeGate)
	return db, svc, h
}

func injectSuperAdmin(c *gin.Context) {
	commonAuth.SetUserContext(c, &commonAuth.UserContext{
		UserID: 1,
		Roles:  []string{commonAuth.RoleSuperAdmin},
	})
}

func TestManagedCommitterCRUDAndLifecycle(t *testing.T) {
	db, svc, h := setupCommitterTestEnv(t)

	// 0. 非超级管理员禁止创建 (403 Forbidden)
	{
		body, _ := json.Marshal(map[string]interface{}{"account": "x00010001"})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request, _ = http.NewRequest(http.MethodPost, "/managed-repos/committers", bytes.NewBuffer(body))
		c.Request.Header.Set("Content-Type", "application/json")
		commonAuth.SetUserContext(c, &commonAuth.UserContext{UserID: 2, Roles: []string{"pipeline_admin"}})

		h.CreateCommitter(c)
		if w.Code != http.StatusForbidden {
			t.Fatalf("Expected 403 Forbidden for non-super_admin, got %d: %s", w.Code, w.Body.String())
		}
	}

	// 1. 超级管理员任命 Committer (201 Created)
	var created models.ManagedCommitter
	{
		body, _ := json.Marshal(map[string]interface{}{
			"account":       "x00017108",
			"role":          "Committer",
			"position_type": "软件开发",
			"note":          "初始任命",
		})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request, _ = http.NewRequest(http.MethodPost, "/managed-repos/committers", bytes.NewBuffer(body))
		c.Request.Header.Set("Content-Type", "application/json")
		injectSuperAdmin(c)

		h.CreateCommitter(c)
		if w.Code != http.StatusCreated {
			t.Fatalf("Expected status 201 Created, got %d: %s", w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
			t.Fatalf("Failed to parse created response: %v", err)
		}
		if created.Account != "x00017108" || created.Status != "active" || !svc.CommitterCache.IsActive("x00017108") {
			t.Fatalf("Unexpected created committer: %+v", created)
		}
	}

	// 1.5 重复 account 返回 409 Conflict
	{
		body, _ := json.Marshal(map[string]interface{}{"account": "x00017108"})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request, _ = http.NewRequest(http.MethodPost, "/managed-repos/committers", bytes.NewBuffer(body))
		c.Request.Header.Set("Content-Type", "application/json")
		injectSuperAdmin(c)

		h.CreateCommitter(c)
		if w.Code != http.StatusConflict {
			t.Fatalf("Expected 409 Conflict for duplicate account, got %d: %s", w.Code, w.Body.String())
		}
	}

	// 2. 分页列表 & 详情 & 筛选项查询
	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request, _ = http.NewRequest(http.MethodGet, "/managed-repos/committers?q=x00017108&status=active", nil)
		h.GetCommitters(c)
		if w.Code != http.StatusOK {
			t.Fatalf("GetCommitters failed: %d %s", w.Code, w.Body.String())
		}
		var listResp struct {
			Items []models.ManagedCommitter `json:"items"`
			Total int64                     `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
			t.Fatalf("Failed to parse GetCommitters: %v", err)
		}
		if listResp.Total != 1 || len(listResp.Items) != 1 {
			t.Fatalf("Expected 1 committer, got total=%d len=%d", listResp.Total, len(listResp.Items))
		}

		w = httptest.NewRecorder()
		c, _ = gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(int(created.ID))}}
		c.Request, _ = http.NewRequest(http.MethodGet, "/managed-repos/committers/"+strconv.Itoa(int(created.ID)), nil)
		h.GetCommitter(c)
		if w.Code != http.StatusOK {
			t.Fatalf("GetCommitter failed: %d %s", w.Code, w.Body.String())
		}

		w = httptest.NewRecorder()
		c, _ = gin.CreateTestContext(w)
		c.Request, _ = http.NewRequest(http.MethodGet, "/managed-repos/committers/filter-options", nil)
		h.GetCommitterFilterOptions(c)
		if w.Code != http.StatusOK {
			t.Fatalf("GetCommitterFilterOptions failed: %d %s", w.Code, w.Body.String())
		}
	}

	// 3. 更新 Committer
	{
		body, _ := json.Marshal(map[string]interface{}{
			"role":          "Senior Committer",
			"position_type": "架构设计",
		})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(int(created.ID))}}
		c.Request, _ = http.NewRequest(http.MethodPut, "/managed-repos/committers/"+strconv.Itoa(int(created.ID)), bytes.NewBuffer(body))
		c.Request.Header.Set("Content-Type", "application/json")
		injectSuperAdmin(c)

		h.UpdateCommitter(c)
		if w.Code != http.StatusOK {
			t.Fatalf("UpdateCommitter failed: %d %s", w.Code, w.Body.String())
		}
		var updated models.ManagedCommitter
		_ = json.Unmarshal(w.Body.Bytes(), &updated)
		if updated.Role != "Senior Committer" || updated.PositionType != "架构设计" {
			t.Fatalf("Unexpected updated fields: %+v", updated)
		}
	}

	// 4. 免职 (Dismiss)
	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(int(created.ID))}}
		c.Request, _ = http.NewRequest(http.MethodPost, "/managed-repos/committers/"+strconv.Itoa(int(created.ID))+"/dismiss", nil)
		injectSuperAdmin(c)

		h.DismissCommitter(c)
		if w.Code != http.StatusOK {
			t.Fatalf("DismissCommitter failed: %d %s", w.Code, w.Body.String())
		}
		var dismissed models.ManagedCommitter
		_ = json.Unmarshal(w.Body.Bytes(), &dismissed)
		if dismissed.Status != "deactive" || dismissed.DismissedAt == nil || svc.CommitterCache.IsActive("x00017108") {
			t.Fatalf("Dismiss did not deactivate committer properly: %+v", dismissed)
		}
		var logs []changeLogEntry
		_ = json.Unmarshal(dismissed.ChangeLog, &logs)
		if len(logs) != 2 || logs[1].Action != "dismiss" {
			t.Fatalf("Expected 2 change log entries ending with dismiss, got %+v", logs)
		}
	}

	// 5. 复任 (Reactivate)
	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(int(created.ID))}}
		c.Request, _ = http.NewRequest(http.MethodPost, "/managed-repos/committers/"+strconv.Itoa(int(created.ID))+"/reactivate", nil)
		injectSuperAdmin(c)

		h.ReactivateCommitter(c)
		if w.Code != http.StatusOK {
			t.Fatalf("ReactivateCommitter failed: %d %s", w.Code, w.Body.String())
		}
		var reactivated models.ManagedCommitter
		_ = json.Unmarshal(w.Body.Bytes(), &reactivated)
		if reactivated.Status != "active" || reactivated.DismissedAt != nil || !svc.CommitterCache.IsActive("x00017108") {
			t.Fatalf("Reactivate failed: %+v", reactivated)
		}
	}

	// 6. 删除 Committer
	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: strconv.Itoa(int(created.ID))}}
		c.Request, _ = http.NewRequest(http.MethodDelete, "/managed-repos/committers/"+strconv.Itoa(int(created.ID)), nil)
		injectSuperAdmin(c)

		h.DeleteCommitter(c)
		if w.Code != http.StatusOK {
			t.Fatalf("DeleteCommitter failed: %d %s", w.Code, w.Body.String())
		}
		var check models.ManagedCommitter
		if err := db.First(&check, created.ID).Error; err == nil {
			t.Fatalf("Expected record to be deleted")
		}
	}
}

func TestMergeGateHandlersAndLogs(t *testing.T) {
	db, svc, h := setupCommitterTestEnv(t)

	db.Create(&models.ManagedCommitter{
		Account:     "g00020001",
		AppointedAt: time.Now(),
		Status:      "active",
		Role:        "Committer",
	})
	if err := svc.Committers.RefreshCache(context.Background()); err != nil {
		t.Fatalf("RefreshCache failed: %v", err)
	}

	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request, _ = http.NewRequest(http.MethodGet, "/merge-gate/verify", nil)
		h.MergeGateVerify(c)
		if w.Code != http.StatusOK {
			t.Fatalf("MergeGateVerify status = %d", w.Code)
		}
		var resp MergeGateResponse
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp.Status != "success" {
			t.Fatalf("Expected success, got %+v", resp)
		}
	}

	r := gin.New()
	r.GET("/api/merge-gate/projects/:project_id/merge_requests/:mr_iid/username/:username", h.CheckMergeGate)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/api/merge-gate/projects/42/merge_requests/7/username/g00020001", nil)
	r.ServeHTTP(w, req)
	var passResp MergeGateResponse
	_ = json.Unmarshal(w.Body.Bytes(), &passResp)
	if passResp.Status != "success" {
		t.Fatalf("Expected active committer to pass, got %+v", passResp)
	}

	w = httptest.NewRecorder()
	req, _ = http.NewRequest(http.MethodGet, "/api/merge-gate/projects/42/merge_requests/8/username/unknown_user", nil)
	r.ServeHTTP(w, req)
	var failResp MergeGateResponse
	_ = json.Unmarshal(w.Body.Bytes(), &failResp)
	if failResp.Status != "failed" || failResp.Message == "" {
		t.Fatalf("Expected unknown user to fail, got %+v", failResp)
	}

	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request, _ = http.NewRequest(http.MethodGet, "/managed-repos/merge-gate-logs?passed=false", nil)
		h.GetMergeGateLogs(c)
		if w.Code != http.StatusOK {
			t.Fatalf("GetMergeGateLogs failed: %d %s", w.Code, w.Body.String())
		}
		var logResp struct {
			Items []models.MergeGateLog `json:"items"`
			Total int64                 `json:"total"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &logResp)
		if logResp.Total != 1 || len(logResp.Items) != 1 || logResp.Items[0].Username != "unknown_user" {
			t.Fatalf("Expected 1 failed gate log for unknown_user, got %+v", logResp)
		}
	}

	db.Model(&models.MergeGateLog{}).Where("username = ?", "unknown_user").
		Update("created_at", time.Now().AddDate(0, 0, -40))
	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request, _ = http.NewRequest(http.MethodDelete, "/managed-repos/merge-gate-logs?days=30", nil)
		h.ClearMergeGateLogs(c)
		if w.Code != http.StatusOK {
			t.Fatalf("ClearMergeGateLogs failed: %d %s", w.Code, w.Body.String())
		}
		var clearResp struct {
			Deleted int64 `json:"deleted"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &clearResp)
		if clearResp.Deleted != 1 {
			t.Fatalf("Expected 1 old gate log deleted, got %d", clearResp.Deleted)
		}
	}
}
