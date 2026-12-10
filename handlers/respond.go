package handlers

import (
	"net/http"

	"code-pipeline/services/svcerr"

	"github.com/gin-gonic/gin"
)

// respondServiceError 统一将领域服务错误映射为 HTTP JSON 响应，优先处理 SSO 过期哨兵
func respondServiceError(c *gin.Context, err error) {
	if HandleSSOExpired(c, err) {
		return
	}
	if se, ok := svcerr.AsServiceError(err); ok {
		status := se.StatusCode
		if status <= 0 {
			status = http.StatusInternalServerError
		}
		payload := gin.H{"error": se.Error()}
		for k, v := range se.Details {
			payload[k] = v
		}
		c.JSON(status, payload)
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
}
