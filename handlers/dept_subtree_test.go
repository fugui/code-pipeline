package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPipelineDepartmentSubtreeAndOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testutil.SetupIsolatedTestDB(t, "pipeline_dept_subtree")
	cfg := testutil.LoadTestConfig(t)
	cfg.Server.ExecutionLogDir = t.TempDir()
	svc := services.NewContainer(db, cfg, nil)
	h := New(svc, cfg, db)

	root := models.Department{Name: "研发部", Level: 0}
	require.NoError(t, db.Create(&root).Error)
	root.IDPath = fmt.Sprintf("/%d/", root.ID)
	root.DeptPath = "研发部"
	require.NoError(t, db.Save(&root).Error)

	child := models.Department{Name: "架构组", ParentID: &root.ID, Level: 1}
	require.NoError(t, db.Create(&child).Error)
	child.IDPath = fmt.Sprintf("/%d/%d/", root.ID, child.ID)
	child.DeptPath = "研发部/架构组"
	require.NoError(t, db.Save(&child).Error)

	uRoot := models.User{Username: "u_r", Name: "根人员", Email: "ur@example.com", DepartmentID: &root.ID}
	uChild := models.User{Username: "u_c", Name: "子人员", Email: "uc@example.com", DepartmentID: &child.ID}
	uNone := models.User{Username: "u_n", Name: "未分配人员", Email: "un@example.com"}
	require.NoError(t, db.Create(&uRoot).Error)
	require.NoError(t, db.Create(&uChild).Error)
	require.NoError(t, db.Create(&uNone).Error)

	require.NoError(t, db.Create(&models.ManagedCommitter{
		UserID:      &uChild.ID,
		Account:     "u_c",
		AppointedAt: time.Now(),
		Status:      "active",
	}).Error)
	require.NoError(t, db.Create(&models.ManagedCommitter{
		UserID:      &uNone.ID,
		Account:     "u_n",
		AppointedAt: time.Now(),
		Status:      "active",
	}).Error)

	r := gin.New()
	r.GET("/api/system-options", h.Auth.GetSystemOptions)
	r.GET("/api/users", h.Auth.GetUsers)
	r.GET("/api/managed-repos/committers", h.Repo.GetCommitters)
	r.GET("/api/managed-repos/committers/filter-options", h.Repo.GetCommitterFilterOptions)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/system-options", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var sysOpts struct {
		Departments []struct {
			ID       uint   `json:"id"`
			Name     string `json:"name"`
			DeptPath string `json:"dept_path"`
			Level    int    `json:"level"`
		} `json:"departments"`
		Users []struct {
			ID             uint   `json:"id"`
			DepartmentName string `json:"department_name"`
		} `json:"users"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &sysOpts))
	require.GreaterOrEqual(t, len(sysOpts.Departments), 2)
	var foundChild bool
	for _, d := range sysOpts.Departments {
		if d.ID == child.ID {
			foundChild = true
			assert.Equal(t, "研发部/架构组", d.DeptPath)
			assert.Equal(t, 1, d.Level)
		}
	}
	assert.True(t, foundChild)

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/managed-repos/committers?department_id=%d", root.ID), nil))
	require.Equal(t, http.StatusOK, w.Code)
	var cmResp struct {
		Total int64 `json:"total"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &cmResp))
	assert.Equal(t, int64(1), cmResp.Total)

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/managed-repos/committers?department_id=0", nil))
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &cmResp))
	assert.Equal(t, int64(1), cmResp.Total)

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/users?department_id=%d", root.ID), nil))
	require.Equal(t, http.StatusOK, w.Code)
	var userResp struct {
		Total int64 `json:"total"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &userResp))
	assert.Equal(t, int64(2), userResp.Total)

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/users?department_id=0", nil))
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &userResp))
	assert.Equal(t, int64(1), userResp.Total)

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/managed-repos/committers/filter-options", nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "研发部/架构组")
}
