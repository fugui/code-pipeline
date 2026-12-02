package handlers

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

// GetSupportedLanguages 下发当前三方流水线系统支持的编程语言候选集
func (h *Handlers) GetSupportedLanguages(c *gin.Context) {
	resp, err := h.svc.Languages.GetSupportedLanguages()
	if err != nil {
		log.Printf("[GetSupportedLanguages] Failed to derive supported languages: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取支持的编程语言配置失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, resp)
}
