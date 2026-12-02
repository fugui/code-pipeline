package handlers

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// ParsePagination 统一解析分页参数：默认 page=1、pageSize=defaultSize（默认 25），
// 优先读取 page_size，回退读取 pageSize；超过 maxSize 时截断为 maxSize。
func ParsePagination(c *gin.Context, defaultSize, maxSize int) (int, int) {
	if defaultSize <= 0 {
		defaultSize = 25
	}

	page := 1
	if rawPage := strings.TrimSpace(c.Query("page")); rawPage != "" {
		if parsed, err := strconv.Atoi(rawPage); err == nil && parsed >= 1 {
			page = parsed
		}
	}

	pageSize := defaultSize
	rawSize := strings.TrimSpace(c.Query("page_size"))
	if rawSize == "" {
		rawSize = strings.TrimSpace(c.Query("pageSize"))
	}
	if rawSize != "" {
		if parsed, err := strconv.Atoi(rawSize); err == nil && parsed >= 1 {
			pageSize = parsed
		}
	}
	if maxSize > 0 && pageSize > maxSize {
		pageSize = maxSize
	}
	return page, pageSize
}
