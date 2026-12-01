package handlers

import (
	"log"
	"net/http"

	"code-pipeline/services"

	"github.com/gin-gonic/gin"
)

// GetSupportedLanguages 下发当前三方流水线系统支持的编程语言候选集。
// 候选集唯一来源为配置 pipeline_system.rule_sets，供前端“支持的编程语言”多选渲染，
// 保证 UI 可选项与远程 ruleSet 映射配置完全一致。
func GetSupportedLanguages(c *gin.Context) {
	resp, err := services.GetSupportedLanguages()
	if err != nil {
		log.Printf("[GetSupportedLanguages] Failed to derive supported languages: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取支持的编程语言配置失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, resp)
}
