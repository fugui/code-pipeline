package pipeline

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	commonAuth "code-common/backend/auth"
	"code-pipeline/models"

	"github.com/gin-gonic/gin"
)

func TestClearMrEvents_ParamsRBACAndIndex(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, cfg := setupTestDB(t)
	h := newTestPipelineHandler(db, cfg)

	// 校验 mr_events.created_at 索引已创建
	if !db.Migrator().HasIndex(&models.MrEvent{}, "CreatedAt") {
		t.Fatalf("expected index on mr_events.created_at")
	}

	// 插入 20 天前与 3 天前两条记录
	oldEvent := models.MrEvent{
		MrID:      101,
		MrNum:     1,
		RepoName:  "repo-old",
		Action:    "open",
		Payload:   `{"old":true}`,
		CreatedAt: time.Now().AddDate(0, 0, -20),
	}
	recentEvent := models.MrEvent{
		MrID:      102,
		MrNum:     2,
		RepoName:  "repo-recent",
		Action:    "merge",
		Payload:   `{"recent":true}`,
		CreatedAt: time.Now().AddDate(0, 0, -3),
	}
	if err := db.Create(&oldEvent).Error; err != nil {
		t.Fatalf("seed old event failed: %v", err)
	}
	if err := db.Create(&recentEvent).Error; err != nil {
		t.Fatalf("seed recent event failed: %v", err)
	}

	newRouter := func(userID uint, roles []string) *gin.Engine {
		r := gin.New()
		api := r.Group("/api")
		api.Use(func(c *gin.Context) {
			commonAuth.SetUserContext(c, &commonAuth.UserContext{
				UserID: userID,
				Roles:  roles,
			})
			c.Next()
		})
		api.Use(commonAuth.RequireAdmin("pipeline_admin"))
		api.DELETE("/mr/hook", h.ClearMrEvents)
		return r
	}

	// 1. 普通用户越权访问返回 403
	{
		r := newRouter(10, []string{"user"})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodDelete, "/api/mr/hook?days=15", nil)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for non-admin, got %d body=%s", w.Code, w.Body.String())
		}
	}

	adminRouter := newRouter(1, []string{"pipeline_admin"})

	// 2. 非法 days 参数返回 400
	for _, query := range []string{"", "?days=0", "?days=-5", "?days=abc"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodDelete, "/api/mr/hook"+query, nil)
		adminRouter.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("query=%q expected 400, got %d body=%s", query, w.Code, w.Body.String())
		}
	}

	// 3. 管理员执行清理 days=15，仅删除 20 天前的记录
	{
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodDelete, "/api/mr/hook?days=15", nil)
		adminRouter.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			Deleted int64  `json:"deleted"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if resp.Deleted != 1 {
			t.Fatalf("expected deleted=1, got %d (body=%s)", resp.Deleted, w.Body.String())
		}
	}

	var remaining []models.MrEvent
	if err := db.Find(&remaining).Error; err != nil {
		t.Fatalf("query remaining mr_events failed: %v", err)
	}
	if len(remaining) != 1 || remaining[0].RepoName != "repo-recent" {
		t.Fatalf("expected only repo-recent remaining, got %+v", remaining)
	}
}
