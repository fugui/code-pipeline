package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/handlers/httpx"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

func TestAuditLogPersistenceForNewlyCoveredWriteEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)

	allModels := append(testutil.PipelineModels(), &models.SysAuditLog{})
	db := testdb.SetupIsolatedDB(t, "pipeline_audit_verify", allModels...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	// 确保测试结束后关闭全局审计单例，避免影响其他隔离库测试
	t.Cleanup(func() {
		_ = commonAudit.Close(context.Background())
	})
	// 先关闭可能存在的旧实例再以当前隔离库初始化
	_ = commonAudit.Close(context.Background())
	commonAudit.Init(db)

	cfg := &models.Config{}
	cfg.Auth.JWTSecret = "audit-test-secret-123456"
	cfg.Server.ExecutionLogDir = t.TempDir()

	admin := models.User{
		Username: "superadmin",
		Email:    "superadmin@example.com",
		Name:     "SuperAdmin",
		IsAdmin:  true,
		IsActive: true,
		Roles:    datatypes.JSON([]byte(`["super_admin","pipeline_admin"]`)),
	}
	if err := db.Create(&admin).Error; err != nil {
		t.Fatalf("seed admin: %v", err)
	}

	token, err := commonAuth.GenerateToken(
		admin.ID, admin.Username, admin.Email, admin.Name, true,
		[]string{commonAuth.RoleSuperAdmin, commonAuth.RolePipelineAdmin},
		cfg.Auth.JWTSecret, time.Hour,
	)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	dept := models.Department{Name: "审计测试部"}
	if err := db.Create(&dept).Error; err != nil {
		t.Fatalf("seed dept: %v", err)
	}
	prod := models.Subsystem{Identifier: "AUD_PROD", NameCn: "审计产品", NameEn: "AudProd", Type: "product"}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatalf("seed prod: %v", err)
	}
	sub := models.Subsystem{Identifier: "AUD_SUB", NameCn: "审计子系统", NameEn: "AudSub", Type: "subsystem", ParentID: &prod.ID}
	if err := db.Create(&sub).Error; err != nil {
		t.Fatalf("seed sub: %v", err)
	}
	mod := models.Subsystem{Identifier: "AUD_MOD", NameCn: "审计模块", NameEn: "AudMod", Type: "module", ParentID: &sub.ID}
	if err := db.Create(&mod).Error; err != nil {
		t.Fatalf("seed mod: %v", err)
	}

	grp := models.ManagedGroup{ID: 8001, Name: "audit-grp", Path: "audit-grp", FullPath: "org/audit-grp"}
	if err := db.Create(&grp).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}

	svc := services.NewContainer(db, cfg, nil)
	h := New(svc, cfg, db)
	r := gin.New()
	r.Use(commonAudit.Middleware("pipeline"))
	RegisterRoutes(r, h)

	// 1. 创建审批单 (POST /api/managed-approvals)
	wApp := performBaselineRequest(r, http.MethodPost, "/api/managed-approvals", token,
		[]byte(fmt.Sprintf(`{"type":"repo_create","managed_group_id":8001,"repo_name":"audit-repo","department_id":%d,"arch_bind_mode":"existing","arch_bindings":[{"element_id":%d}]}`, dept.ID, mod.ID)))
	if wApp.Code != http.StatusCreated {
		t.Fatalf("create approval status=%d body=%s", wApp.Code, wApp.Body.String())
	}

	// 2. 创建 Committer (POST /api/managed-repos/committers)
	wCm := performBaselineRequest(r, http.MethodPost, "/api/managed-repos/committers", token,
		[]byte(`{"account":"a0099999","role":"Committer"}`))
	if wCm.Code != http.StatusCreated {
		t.Fatalf("create committer status=%d body=%s", wCm.Code, wCm.Body.String())
	}

	// 3. 创建合规基线模板 (POST /api/managed-repos/compliance/baselines)
	wBase := performBaselineRequest(r, http.MethodPost, "/api/managed-repos/compliance/baselines", token,
		[]byte(`{"name":"审计验证基线","description":"test"}`))
	if wBase.Code != http.StatusCreated {
		t.Fatalf("create baseline status=%d body=%s", wBase.Code, wBase.Body.String())
	}

	// 4. 删除被管组 (DELETE /api/managed-groups/8001)
	wDel := performBaselineRequest(r, http.MethodDelete, "/api/managed-groups/8001", token, nil)
	if wDel.Code != http.StatusOK {
		t.Fatalf("delete managed group status=%d body=%s", wDel.Code, wDel.Body.String())
	}

	// 强制刷盘审计队列后查询 sys_audit_logs
	if err := commonAudit.Close(context.Background()); err != nil {
		t.Fatalf("close/flush audit failed: %v", err)
	}

	var auditLogs []models.SysAuditLog
	if err := db.Order("id ASC").Find(&auditLogs).Error; err != nil {
		t.Fatalf("query sys_audit_logs: %v", err)
	}

	foundActions := make(map[string]bool)
	for _, al := range auditLogs {
		foundActions[al.Module+":"+al.Action] = true
	}

	expected := []string{
		"managed_approval:create",
		"committer:create",
		"compliance:create_baseline",
		"managed_group:delete",
	}
	for _, key := range expected {
		if !foundActions[key] {
			t.Errorf("expected audit log %q in sys_audit_logs, got logs: %+v", key, foundActions)
		}
	}
}

func TestUnifiedPagination_DualParamDefaultAndClamp(t *testing.T) {
	env := setupContractBaselineRouter(t)

	// 造一批 MR 事件用于验证分页参数
	for i := 1; i <= 30; i++ {
		if err := env.db.Create(&models.MrEvent{
			MrID:         int64(i),
			MrNum:        int64(i),
			RepoName:     fmt.Sprintf("repo-%02d", i),
			Author:       "tester",
			Action:       "open",
			SourceBranch: "feat",
			TargetBranch: "master",
			CreatedAt:    time.Now(),
		}).Error; err != nil {
			t.Fatalf("seed mr event: %v", err)
		}
	}

	// 1. 默认 pageSize = 25（保留 pageSize / totalPages 字段名）
	wDef := performBaselineRequest(env.r, http.MethodGet, "/api/mr/hook", env.token, nil)
	if wDef.Code != http.StatusOK {
		t.Fatalf("GET /api/mr/hook status=%d", wDef.Code)
	}
	var mrResp struct {
		Items      []models.MrEvent `json:"items"`
		Total      int64            `json:"total"`
		Page       int              `json:"page"`
		PageSize   int              `json:"pageSize"`
		TotalPages int              `json:"totalPages"`
	}
	if err := json.Unmarshal(wDef.Body.Bytes(), &mrResp); err != nil {
		t.Fatalf("unmarshal mr/hook: %v", err)
	}
	if mrResp.PageSize != 25 || len(mrResp.Items) != 25 || mrResp.TotalPages != 2 {
		t.Fatalf("expected default pageSize=25, len=25, totalPages=2; got pageSize=%d len=%d totalPages=%d",
			mrResp.PageSize, len(mrResp.Items), mrResp.TotalPages)
	}

	// 2. 同时支持 ?page_size=15 与 ?pageSize=15，且超出上限截断
	cases := []struct {
		url      string
		sizeKey  string
		wantSize int
	}{
		{"/api/mr/hook?page_size=15", "pageSize", 15},
		{"/api/mr/hook?pageSize=15", "pageSize", 15},
		{"/api/mr/hook?page_size=999", "pageSize", 100},
		{"/api/repos", "page_size", 25},
		{"/api/repos?pageSize=15", "page_size", 15},
		{"/api/repos?page_size=500", "page_size", 200},
		{"/api/users", "page_size", 25},
		{"/api/users?page_size=500", "page_size", 500},
		{"/api/users?pageSize=2000", "page_size", 1000},
		{"/api/managed-repos/committers?pageSize=15", "page_size", 15},
		{"/api/managed-repos/merge-gate-logs?pageSize=15", "page_size", 15},
	}

	for _, tc := range cases {
		w := performBaselineRequest(env.r, http.MethodGet, tc.url, env.token, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", tc.url, w.Code, w.Body.String())
		}
		var m map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
			t.Fatalf("GET %s invalid json: %v", tc.url, err)
		}
		got, ok := m[tc.sizeKey].(float64)
		if !ok || int(got) != tc.wantSize {
			t.Fatalf("GET %s: %s = %v, want %d", tc.url, tc.sizeKey, m[tc.sizeKey], tc.wantSize)
		}
	}

	// 3. 验证 ParsePagination 优先读 page_size（当两者同时传入时）
	wBoth := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(wBoth)
	c.Request, _ = http.NewRequest(http.MethodGet, "/test?page=2&page_size=15&pageSize=50", bytes.NewBuffer(nil))
	p, ps := httpx.ParsePagination(c, 25, 100)
	if p != 2 || ps != 15 {
		t.Fatalf("ParsePagination priority failed: page=%d pageSize=%d (want 2, 15)", p, ps)
	}
	_ = strconv.Itoa(p)
}
