package auth

import (
	"net/http"
	"strconv"
	"strings"

	"code-pipeline/repositories"

	"code-pipeline/handlers/httpx"
	"github.com/gin-gonic/gin"
)

// GetSystemOptions 返回系统关联的用户、部门、子系统等下拉候选项实体
func (h *Handler) GetSystemOptions(c *gin.Context) {
	result, err := h.sysOptionsSvc.GetSystemOptions(c.Request.Context())
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// GetUsers 分页与关键字模糊搜索用户列表，支持 MultiMemberSearchSelect 统一组件调用
func (h *Handler) GetUsers(c *gin.Context) {
	page, pageSize := httpx.ParsePagination(c, 25, 1000)

	filter := repositories.UserListFilter{
		Search:   strings.TrimSpace(c.Query("search")),
		Page:     page,
		PageSize: pageSize,
	}

	deptIDStr := strings.TrimSpace(c.Query("department_id"))
	if deptIDStr != "" {
		if deptIDStr == "0" || strings.EqualFold(deptIDStr, "unassigned") {
			filter.UnassignedDept = true
		} else if deptID, err := strconv.Atoi(deptIDStr); err == nil && deptID > 0 {
			d := uint(deptID)
			filter.DepartmentID = &d
		}
	}

	if idStr := c.Query("id"); idStr != "" {
		if id, err := strconv.Atoi(idStr); err == nil && id > 0 {
			u := uint(id)
			filter.UserID = &u
		}
	}

	users, total, err := h.sysOptionsSvc.ListUsers(c.Request.Context(), filter)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"items":     users,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}
