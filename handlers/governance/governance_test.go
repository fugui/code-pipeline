package governance

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"
	govsvc "code-pipeline/services/governance"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

func TestGovernanceNotificationsQuadrantsAndHousekeepingHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := testutil.LoadTestConfig(t)
	cfg.Auth.JWTSecret = "gov-handler-test-secret-123456"
	cfg.Server.ExecutionLogDir = t.TempDir()

	db := testutil.SetupIsolatedTestDB(t, "pipeline_gov_http")
	_ = commonAudit.Close(context.Background())
	commonAudit.Init(db)
	t.Cleanup(func() { _ = commonAudit.Close(context.Background()) })

	u1 := models.User{Username: "g_user1", Email: "g_user1@example.com", Name: "User1", IsActive: true, Roles: datatypes.JSON(`["user"]`)}
	u2 := models.User{Username: "g_user2", Email: "g_user2@example.com", Name: "User2", IsActive: true, Roles: datatypes.JSON(`["user"]`)}
	adminU := models.User{Username: "g_admin", Email: "g_admin@example.com", Name: "Admin", IsAdmin: true, IsActive: true, Roles: datatypes.JSON(`["pipeline_admin"]`)}
	db.Create(&u1)
	db.Create(&u2)
	db.Create(&adminU)

	grp := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "tech/grp"}
	db.Create(&grp)
	now := time.Now().UTC()
	db.Create(&models.ManagedRepository{
		ID: 301, ManagedGroupID: 1, Name: "active-unbound", OwnerID: u1.ID, BranchCount: 4, LastCommitTime: &now, IsActive: true,
	})

	svc := services.NewContainer(db, cfg, nil)
	h := NewHandler(svc.Governance)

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

	makeTok := func(u models.User, roles []string, isAdmin bool) string {
		tok, err := commonAuth.GenerateToken(u.ID, u.Username, u.Email, u.Name, isAdmin, roles, cfg.Auth.JWTSecret, time.Hour)
		if err != nil {
			t.Fatalf("GenerateToken failed: %v", err)
		}
		return tok
	}
	tok1 := makeTok(u1, []string{"user"}, false)
	tok2 := makeTok(u2, []string{"user"}, false)
	tokAdmin := makeTok(adminU, []string{"pipeline_admin"}, true)

	// 1. 站内通知：写入 u1 通知，u2 不可读取或标已读
	n, _, err := svc.Governance.SendNotification(context.Background(), govsvc.SendNotificationInput{
		RecipientID: u1.ID,
		Category:    models.NotificationCategoryBranchClaim,
		Title:       "分支提醒",
		Content:     "请处理",
	})
	if err != nil {
		t.Fatalf("SendNotification failed: %v", err)
	}

	wUnread := testutil.PerformJSONRequest(r, http.MethodGet, "/api/notifications/unread-count", tok1, nil)
	if wUnread.Code != http.StatusOK || !strings.Contains(wUnread.Body.String(), `"unread_count":1`) {
		t.Fatalf("unexpected unread count response: %d %s", wUnread.Code, wUnread.Body.String())
	}

	wCrossRead := testutil.PerformJSONRequest(r, http.MethodPost, "/api/notifications/"+strconv.Itoa(int(n.ID))+"/read", tok2, nil)
	if wCrossRead.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when u2 reads u1 notification, got %d", wCrossRead.Code)
	}

	wList := testutil.PerformJSONRequest(r, http.MethodGet, "/api/notifications?unread_only=true", tok1, nil)
	if wList.Code != http.StatusOK || !strings.Contains(wList.Body.String(), "分支提醒") {
		t.Fatalf("unexpected notifications list: %d %s", wList.Code, wList.Body.String())
	}

	wReadAll := testutil.PerformJSONRequest(r, http.MethodPost, "/api/notifications/read-all", tok1, nil)
	if wReadAll.Code != http.StatusOK {
		t.Fatalf("expected 200 read-all, got %d", wReadAll.Code)
	}

	// 2. 四象限查询与导出
	wQuad := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/governance/quadrants", tok1, nil)
	if wQuad.Code != http.StatusOK {
		t.Fatalf("expected 200 quadrants, got %d %s", wQuad.Code, wQuad.Body.String())
	}
	var quadResp govsvc.QuadrantEvaluationResult
	_ = json.Unmarshal(wQuad.Body.Bytes(), &quadResp)
	if quadResp.Summary.Total != 1 || quadResp.Summary.BindRequired != 1 {
		t.Fatalf("unexpected quadrant resp: %+v", quadResp)
	}

	wExport := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/governance/quadrants/export", tok1, nil)
	if wExport.Code != http.StatusOK || !strings.Contains(wExport.Header().Get("Content-Type"), "text/csv") || !strings.Contains(wExport.Body.String(), "active-unbound") {
		t.Fatalf("unexpected export resp: %d ct=%s", wExport.Code, wExport.Header().Get("Content-Type"))
	}

	// 3. 手动触发每日治理收尾：普通用户 403，管理员 200 + P2 审计
	wHkForbidden := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/governance/housekeeping", tok1, nil)
	if wHkForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin housekeeping, got %d", wHkForbidden.Code)
	}
	wHkOK := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/governance/housekeeping", tokAdmin, nil)
	if wHkOK.Code != http.StatusOK {
		t.Fatalf("expected 200 housekeeping, got %d %s", wHkOK.Code, wHkOK.Body.String())
	}

	// 4. R3 批量分支清理与 R4 认领 HTTP 路由 RBAC 校验
	db.Create(&models.ManagedBranchMonitor{
		ManagedRepositoryID: 301, BranchName: "feat/old-merged", LastCommitHash: "sha-m1",
		LastCommitTime: now.Add(-15 * 24 * time.Hour), IsMerged: true, Status: "merged_stale",
	})
	db.Create(&models.ManagedBranchMonitor{
		ManagedRepositoryID: 301, BranchName: "feat/old-unmerged", LastCommitHash: "sha-u1",
		LastCommitTime: now.Add(-45 * 24 * time.Hour), LastAuthor: "User1", LastAuthorEmail: u1.Email, IsMerged: false, Status: "unmerged_stale",
	})

	if wDryForbidden := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/governance/branch-cleanup/dry-run", tok1, []byte(`{}`)); wDryForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin cleanup dry-run, got %d", wDryForbidden.Code)
	}
	wDryOK := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/governance/branch-cleanup/dry-run", tokAdmin, []byte(`{"min_stale_days":7}`))
	if wDryOK.Code != http.StatusOK || !strings.Contains(wDryOK.Body.String(), "feat/old-merged") {
		t.Fatalf("unexpected dry-run resp: %d %s", wDryOK.Code, wDryOK.Body.String())
	}

	wBatchNotify := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/governance/branch-claims/notify", tokAdmin, []byte(`{}`))
	if wBatchNotify.Code != http.StatusOK || !strings.Contains(wBatchNotify.Body.String(), `"notified_count":1`) {
		t.Fatalf("unexpected batch notify resp: %d %s", wBatchNotify.Code, wBatchNotify.Body.String())
	}
	claimPayload, _ := json.Marshal(map[string]interface{}{
		"repo_id":           301,
		"branch_name":       "feat/old-unmerged",
		"expected_action":   "keep",
		"expected_deadline": now.Add(14 * 24 * time.Hour).Format("2006-01-02"),
		"reason":            "大版本特性保留",
	})
	wClaim := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/governance/branch-claims/claim", tok1, claimPayload)
	if wClaim.Code != http.StatusOK || !strings.Contains(wClaim.Body.String(), `"status":"claimed"`) {
		t.Fatalf("unexpected claim resp: %d %s", wClaim.Code, wClaim.Body.String())
	}
	wClaimExport := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/governance/branch-claims/export", tok1, nil)
	if wClaimExport.Code != http.StatusOK || !strings.Contains(wClaimExport.Body.String(), "feat/old-unmerged") {
		t.Fatalf("unexpected claim export resp: %d %s", wClaimExport.Code, wClaimExport.Body.String())
	}

	// 5. R6 治理看板：leaderboard / trends / progress / weekly-report
	wLB := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/governance/leaderboard?group_by=department", tok1, nil)
	if wLB.Code != http.StatusOK || !strings.Contains(wLB.Body.String(), "未归属部门") {
		t.Fatalf("unexpected leaderboard resp: %d %s", wLB.Code, wLB.Body.String())
	}
	wTrends := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/governance/trends?scope_type=global&days=30", tok1, nil)
	if wTrends.Code != http.StatusOK || !strings.Contains(wTrends.Body.String(), `"points"`) {
		t.Fatalf("unexpected trends resp: %d %s", wTrends.Code, wTrends.Body.String())
	}
	wProg := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/governance/progress", tok1, nil)
	if wProg.Code != http.StatusOK || !strings.Contains(wProg.Body.String(), `"total_active_repos"`) {
		t.Fatalf("unexpected progress resp: %d %s", wProg.Code, wProg.Body.String())
	}
	wWeeklyMD := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/governance/weekly-report?format=markdown", tok1, nil)
	if wWeeklyMD.Code != http.StatusOK || !strings.Contains(wWeeklyMD.Body.String(), "代码仓治理专项周报") {
		t.Fatalf("unexpected weekly markdown resp: %d %s", wWeeklyMD.Code, wWeeklyMD.Body.String())
	}
	wWeeklyCSV := testutil.PerformJSONRequest(r, http.MethodGet, "/api/managed-repos/governance/weekly-report?format=csv", tok1, nil)
	if wWeeklyCSV.Code != http.StatusOK || !strings.Contains(wWeeklyCSV.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("unexpected weekly csv resp: %d ct=%s", wWeeklyCSV.Code, wWeeklyCSV.Header().Get("Content-Type"))
	}
}
