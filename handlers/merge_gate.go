package handlers

import (
	"net/http"
	"strconv"

	reposvc "code-pipeline/services/repo"
	"github.com/gin-gonic/gin"
)

// MergeGateResponse 门禁 API 统一响应格式（契约锁定大写 Status / Message，永远返回 HTTP 200）
type MergeGateResponse struct {
	Status  string `json:"Status"`
	Message string `json:"Message"`
}

// MergeGateVerify 门禁健康检查端点
func (h *Handlers) MergeGateVerify(c *gin.Context) {
	c.JSON(http.StatusOK, MergeGateResponse{
		Status:  "success",
		Message: "",
	})
}

// CheckMergeGate 合并门禁检查端点
func (h *Handlers) CheckMergeGate(c *gin.Context) {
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

	res := h.svc.MergeGate.Check(c.Request.Context(), reposvc.MergeGateParams{
		ProjectID: projectID,
		MRIid:     mrIid,
		Username:  username,
	})

	status := "failed"
	if res.Passed {
		status = "success"
	}
	c.JSON(http.StatusOK, MergeGateResponse{
		Status:  status,
		Message: res.Message,
	})
}
