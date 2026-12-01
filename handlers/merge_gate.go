package handlers

import (
	"net/http"
	"strconv"
	"time"

	"code-pipeline/database"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
)

// MergeGateResponse 门禁 API 统一响应格式
type MergeGateResponse struct {
	Status  string `json:"Status"`
	Message string `json:"Message"`
}

// MergeGateVerify 门禁健康检查端点
func MergeGateVerify(c *gin.Context) {
	c.JSON(http.StatusOK, MergeGateResponse{
		Status:  "success",
		Message: "",
	})
}

// CheckMergeGate 合并门禁检查端点
// GET /api/merge-gate/projects/:project_id/merge_requests/:mr_iid/username/:username
func CheckMergeGate(c *gin.Context) {
	projectID, err := strconv.Atoi(c.Param("project_id"))
	if err != nil {
		c.JSON(http.StatusOK, MergeGateResponse{
			Status:  "failed",
			Message: "无效的项目 ID",
		})
		return
	}

	mrIid, err := strconv.Atoi(c.Param("mr_iid"))
	if err != nil {
		c.JSON(http.StatusOK, MergeGateResponse{
			Status:  "failed",
			Message: "无效的 MR 序号",
		})
		return
	}

	username := c.Param("username")
	if username == "" {
		c.JSON(http.StatusOK, MergeGateResponse{
			Status:  "failed",
			Message: "用户名不能为空",
		})
		return
	}

	params := services.MergeGateParams{
		ProjectID: projectID,
		MRIid:     mrIid,
		Username:  username,
	}

	// 执行拦截器链 (短路策略, fail-close 降级)
	passed, message, interceptorName := services.DefaultMergeGateEngine.Execute(c.Request.Context(), params)

	// 记录门禁日志
	var committerID *uint
	if passed {
		committer, _ := services.FindActiveCommitterByAccount(username)
		if committer != nil {
			committerID = &committer.ID
		}
	}

	logEntry := models.MergeGateLog{
		ProjectID:   projectID,
		MRIid:       mrIid,
		Username:    username,
		CommitterID: committerID,
		Passed:      passed,
		Interceptor: interceptorName,
		Message:     message,
		CreatedAt:   time.Now(),
	}
	if err := database.DB.Create(&logEntry).Error; err != nil {
		// 日志写入失败不影响门禁判定结果
	}

	status := "failed"
	if passed {
		status = "success"
	}
	c.JSON(http.StatusOK, MergeGateResponse{
		Status:  status,
		Message: message,
	})
}
