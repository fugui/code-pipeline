package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
)

func TestCreateExecutionScheme_RoutingPriorityAndNoFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, cfg := setupTestDB(t)

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			if strings.Contains(r.URL.RawQuery, "pipelineId") {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{
					"status": "success",
					"entities": [
						{"id": "ext-scheme-123", "name": "scheme-by-group"},
						{"id": "ext-scheme-456", "name": "scheme-by-specific-pipeline"}
					]
				}`))
				return
			}
			if strings.Contains(r.URL.RawQuery, "search") {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{
					"status": "success",
					"result": {
						"info": [
							{"id": "mock-task-123", "name": "scheme-by-group"},
							{"id": "mock-task-456", "name": "scheme-by-specific-pipeline"}
						]
					}
				}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status": "success", "entities": [{"id": "cred-123"}]}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success","result":"success","id":"mock-task-123","execution_scheme_id":"ext-scheme-123","mr_binding_id":"mr-binding-123"}`))
	}))
	defer mockServer.Close()

	cfg.PipelineSystem.CreateCheckerTaskURL = mockServer.URL
	cfg.PipelineSystem.QueryCheckerTaskURL = mockServer.URL
	cfg.PipelineSystem.GetExecutionSchemeURL = mockServer.URL
	cfg.PipelineSystem.CreateExecutionSchemeURL = mockServer.URL
	cfg.PipelineSystem.CreateMRBindingURL = mockServer.URL
	cfg.PipelineSystem.CreateExecutionPlanURL = mockServer.URL
	cfg.PipelineSystem.GetExecutionPlanURL = mockServer.URL
	cfg.PipelineSystem.RepoAuthCheckURL = mockServer.URL

	h := New(services.NewContainer(db, cfg, nil), cfg, db)

	deptID := uint(1)
	repo := models.Repository{
		ID:           9988,
		DepartmentID: &deptID,
		OwnerID:      1,
		Name:         "test-handler-repo",
	}
	db.Create(&repo)

	group := models.PipelineGroup{
		GroupKey: fmt.Sprintf("test-h-group-%d", time.Now().UnixNano()),
		Name:     "Handler测试组",
		Type:     "MR",
		IsActive: true,
	}
	db.Create(&group)

	p1 := models.Pipeline{
		PipelineID: fmt.Sprintf("pipe-h-1-%d", time.Now().UnixNano()),
		Name:       "Node-1",
		Type:       "MR",
		GroupID:    &group.ID,
		Status:     "active",
	}
	p2 := models.Pipeline{
		PipelineID: fmt.Sprintf("pipe-h-2-%d", time.Now().UnixNano()),
		Name:       "Node-2",
		Type:       "MR",
		GroupID:    &group.ID,
		Status:     "active",
	}
	db.Create(&p1)
	db.Create(&p2)

	r := gin.New()
	r.POST("/api/execution-schemes", h.CreateExecutionScheme)

	// 场景 A: 既不传 group_id 也不传 pipeline_id -> 400
	{
		body, _ := json.Marshal(map[string]interface{}{
			"repository_id": repo.ID,
			"name":          "scheme-no-target",
			"branchs":       "master",
			"languages":     "Go",
		})
		req, _ := http.NewRequest(http.MethodPost, "/api/execution-schemes", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("预期返回 400 Bad Request, 实际返回: %d, body: %s", w.Code, w.Body.String())
		}
	}

	mrTriggerFalse := false
	dailyBuildFalse := false

	// 场景 B: 仅传 group_id -> 组智能调度分配 Node-1
	{
		body, _ := json.Marshal(map[string]interface{}{
			"repository_id": repo.ID,
			"group_id":      group.ID,
			"name":          "scheme-by-group",
			"branchs":       "master",
			"languages":     "Go",
			"mr_trigger":    &mrTriggerFalse,
			"daily_build":   &dailyBuildFalse,
		})
		req, _ := http.NewRequest(http.MethodPost, "/api/execution-schemes", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusCreated {
			t.Fatalf("按组创建方案失败, status: %d, body: %s", w.Code, w.Body.String())
		}

		var created models.ExecutionScheme
		db.Where("name = ?", "scheme-by-group").First(&created)
		if created.LocalPipelineID != p1.ID {
			t.Fatalf("预期智能分配至 Node-1 (%d), 实际分配至: %d", p1.ID, created.LocalPipelineID)
		}
	}

	// 场景 C: 同时传 group_id 和 pipeline_id -> pipeline_id 优先覆盖
	{
		body, _ := json.Marshal(map[string]interface{}{
			"repository_id": repo.ID,
			"group_id":      group.ID,
			"pipeline_id":   p2.ID,
			"name":          "scheme-by-specific-pipeline",
			"branchs":       "master",
			"languages":     "Go",
			"mr_trigger":    &mrTriggerFalse,
			"daily_build":   &dailyBuildFalse,
		})
		req, _ := http.NewRequest(http.MethodPost, "/api/execution-schemes", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusCreated {
			t.Fatalf("指定物理流水线创建方案失败, status: %d, body: %s", w.Code, w.Body.String())
		}

		var created models.ExecutionScheme
		db.Where("name = ?", "scheme-by-specific-pipeline").First(&created)
		if created.LocalPipelineID != p2.ID {
			t.Fatalf("预期精准绑定至 Node-2 (%d), 实际绑定至: %d", p2.ID, created.LocalPipelineID)
		}
	}
}

func TestAttachDetachPipelinesToGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, cfg := setupTestDB(t)
	h := New(services.NewContainer(db, cfg, nil), cfg, db)

	group := models.PipelineGroup{
		GroupKey: fmt.Sprintf("test-attach-group-%d", time.Now().UnixNano()),
		Name:     "附加测试组",
		IsActive: true,
	}
	db.Create(&group)

	p1 := models.Pipeline{
		PipelineID: fmt.Sprintf("p-attach-1-%d", time.Now().UnixNano()),
		Name:       "Pipeline-1",
		Type:       "MR",
	}
	p2 := models.Pipeline{
		PipelineID: fmt.Sprintf("p-attach-2-%d", time.Now().UnixNano()),
		Name:       "Pipeline-2",
		Type:       "每日构建",
	}
	db.Create(&p1)
	db.Create(&p2)

	r := gin.New()
	r.POST("/api/pipeline-groups/:id/pipelines", h.AttachDetachPipelinesToGroup)

	{
		body, _ := json.Marshal(AttachDetachPipelinesRequest{
			PipelineIDs: []uint{p1.ID, p2.ID},
			Action:      "attach",
		})
		req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("/api/pipeline-groups/%d/pipelines", group.ID), bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("流水线批量加入组失败, status: %d, body: %s", w.Code, w.Body.String())
		}

		var checkP1, checkP2 models.Pipeline
		db.First(&checkP1, p1.ID)
		db.First(&checkP2, p2.ID)
		if checkP1.GroupID == nil || *checkP1.GroupID != group.ID || checkP2.GroupID == nil || *checkP2.GroupID != group.ID {
			t.Fatalf("流水线 group_id 未正确更新")
		}
	}

	{
		body, _ := json.Marshal(AttachDetachPipelinesRequest{
			PipelineIDs: []uint{p1.ID},
			Action:      "detach",
		})
		req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("/api/pipeline-groups/%d/pipelines", group.ID), bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("流水线移出组失败, status: %d, body: %s", w.Code, w.Body.String())
		}

		var checkP1 models.Pipeline
		db.First(&checkP1, p1.ID)
		if checkP1.GroupID != nil {
			t.Fatalf("流水线移出组后 group_id 应为 nil")
		}
	}
}
