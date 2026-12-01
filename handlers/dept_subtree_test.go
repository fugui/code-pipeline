package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"code-pipeline/database"
	"code-pipeline/models"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPipelineDepartmentSubtreeAndOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupTestDB(t)

	root := models.Department{Name: "研发部", Level: 0}
	require.NoError(t, database.DB.Create(&root).Error)
	root.IDPath = fmt.Sprintf("/%d/", root.ID)
	root.DeptPath = "研发部"
	require.NoError(t, database.DB.Save(&root).Error)

	child := models.Department{Name: "架构组", ParentID: &root.ID, Level: 1}
	require.NoError(t, database.DB.Create(&child).Error)
	child.IDPath = fmt.Sprintf("/%d/%d/", root.ID, child.ID)
	child.DeptPath = "研发部/架构组"
	require.NoError(t, database.DB.Save(&child).Error)

	uRoot := models.User{Username: "u_r", Name: "根人员", Email: "ur@example.com", DepartmentID: &root.ID}
	uChild := models.User{Username: "u_c", Name: "子人员", Email: "uc@example.com", DepartmentID: &child.ID}
	uNone := models.User{Username: "u_n", Name: "未分配人员", Email: "un@example.com"}
	require.NoError(t, database.DB.Create(&uRoot).Error)
	require.NoError(t, database.DB.Create(&uChild).Error)
	require.NoError(t, database.DB.Create(&uNone).Error)

	require.NoError(t, database.DB.Create(&models.ManagedCommitter{
		UserID:      &uChild.ID,
		Account:     "u_c",
		AppointedAt: time.Now(),
		Status:      "active",
	}).Error)
	require.NoError(t, database.DB.Create(&models.ManagedCommitter{
		UserID:      &uNone.ID,
		Account:     "u_n",
		AppointedAt: time.Now(),
		Status:      "active",
	}).Error)

	r := gin.New()
	r.GET("/api/system-options", GetSystemOptions)
	r.GET("/api/users", GetUsers)
	r.GET("/api/managed-repos/committers", GetCommitters)
	r.GET("/api/managed-repos/committers/filter-options", GetCommitterFilterOptions)

	// 1. GetSystemOptions 返回完整部门路径和层级字段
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

	// 2. GetCommitters 按根部门 ID 查出子部门的 Committer；按 0 查出未分配部门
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

	// 3. GetUsers 按根部门 ID 展开子树，按 0 过滤未分配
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

	// 4. GetCommitterFilterOptions 返回含 parent_id/dept_path 的部门清单
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/managed-repos/committers/filter-options", nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "研发部/架构组")
}
