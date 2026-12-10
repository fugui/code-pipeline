package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	commonModels "code-common/backend/models"
	"code-pipeline/models"

	authsvc "code-pipeline/services/auth"
	"github.com/gin-gonic/gin"
)

// appendQueryParam 向已通过安全校验的站内相对路径追加单个查询参数。
func appendQueryParam(relativePath, key, val string) string {
	u, err := url.Parse(relativePath)
	if err != nil {
		return relativePath
	}
	q := u.Query()
	q.Set(key, val)
	u.RawQuery = q.Encode()
	return u.RequestURI()
}

// parseQueryResources 解析查询参数中的 resources（支持逗号分隔与同名多值）；全部为空时返回 nil 触发配置回落。
func parseQueryResources(rawValues []string) []string {
	var out []string
	for _, raw := range rawValues {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		for _, part := range strings.Split(trimmed, ",") {
			p := strings.TrimSpace(part)
			if p != "" {
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// StartCodeHubOAuth 生成一次性 state 并返回授权跳转地址（GET /api/codehub/oauth/authorize，JWT）。
// 支持 ?format=json 返回 {"authorize_url": "..."}（前端通过 Authorization 头调用，避免 URL 暴露 JWT）；默认 302 跳转。
func (h *Handlers) StartCodeHubOAuth(c *gin.Context) {
	mgr := h.svc.OAuthTokenManager
	if mgr == nil || !mgr.Enabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "CodeHub OAuth 授权功能未启用"})
		return
	}
	uc := commonAuth.GetUserContext(c)
	if uc == nil || uc.UserID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未识别的登录用户"})
		return
	}
	returnTo := c.Query("return_to")
	// 可选 ?resources=CMC/demo1,group/repo2 或多值 ?resources=...&resources=...：按需申请仓库级授权（缺省回落配置 codehub_oauth.resources）
	resources := parseQueryResources(c.QueryArray("resources"))
	redirect, err := mgr.BuildAuthorizeURLWithResources(c.Request.Context(), uc.UserID, returnTo, resources)
	if err != nil {
		if errors.Is(err, authsvc.ErrInvalidOAuthResources) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "授权仓库列表超出长度限制或格式非法"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成授权跳转失败"})
		return
	}
	if strings.EqualFold(strings.TrimSpace(c.Query("format")), "json") {
		c.JSON(http.StatusOK, gin.H{"authorize_url": redirect})
		return
	}
	c.Redirect(http.StatusFound, redirect)
}

// CodeHubOAuthCallback 接收 CodeHub 授权码回调（GET /api/codehub/oauth/callback，免密路由）。
// 安全性由一次性 state 票据保障（浏览器重定向不携带 JWT）。
func (h *Handlers) CodeHubOAuthCallback(c *gin.Context) {
	mgr := h.svc.OAuthTokenManager
	if mgr == nil || !mgr.Enabled() {
		c.String(http.StatusNotFound, "CodeHub OAuth 授权功能未启用")
		return
	}

	if oauthErr := strings.TrimSpace(c.Query("error")); oauthErr != "" {
		userID, returnTo, ok := mgr.ConsumeState(c.Query("state"))
		log.Printf("[CodeHubOAuth] Authorization denied/failed at IdP: error=%s desc=%q valid_state=%v user=%d",
			oauthErr, strings.TrimSpace(c.Query("error_description")), ok, userID)
		if ok && returnTo != "" {
			c.Redirect(http.StatusFound, appendQueryParam(returnTo, "codehub_oauth", "error"))
			return
		}
		c.String(http.StatusBadRequest, "CodeHub 授权未完成（%s），请返回平台重新发起授权", oauthErr)
		return
	}

	res, err := mgr.ExchangeCallbackDetailed(c.Request.Context(), c.Query("code"), c.Query("state"))
	if err != nil {
		log.Printf("[CodeHubOAuth] Callback exchange failed: %v", err)
		if res != nil && res.ReturnTo != "" {
			c.Redirect(http.StatusFound, appendQueryParam(res.ReturnTo, "codehub_oauth", "error"))
			return
		}
		c.String(http.StatusBadRequest, "CodeHub 授权失败，请返回平台重新发起授权")
		return
	}

	auditNewValue := map[string]interface{}{
		"provider": models.OAuthProviderCodeHub,
		"status":   models.OAuthTokenStatusActive,
	}
	if len(res.GrantedResources) > 0 {
		auditNewValue["granted_resources"] = res.GrantedResources
	}
	commonAudit.SetAuditContext(c, "codehub_oauth", "authorize", commonModels.AuditLevelP1,
		fmt.Sprintf("用户 ID:%d 完成 CodeHub OAuth 身份授权", res.UserID),
		"user_oauth_token", strconv.FormatUint(uint64(res.UserID), 10), fmt.Sprintf("user:%d", res.UserID),
		nil, auditNewValue)

	if res.ReturnTo != "" {
		c.Redirect(http.StatusFound, appendQueryParam(res.ReturnTo, "codehub_oauth", "success"))
		return
	}
	c.String(http.StatusOK, "CodeHub 授权成功（用户 %d），请返回平台查看授权状态", res.UserID)
}

// GetCodeHubOAuthStatus 返回当前用户的 CodeHub 授权状态（GET /api/codehub/oauth/status，JWT）
func (h *Handlers) GetCodeHubOAuthStatus(c *gin.Context) {
	mgr := h.svc.OAuthTokenManager
	if mgr == nil || !mgr.Enabled() {
		c.JSON(http.StatusOK, gin.H{"enabled": false, "authorized": false})
		return
	}
	uc := commonAuth.GetUserContext(c)
	if uc == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未识别的登录用户"})
		return
	}
	c.JSON(http.StatusOK, mgr.Status(c.Request.Context(), uc.UserID))
}

// DeleteCodeHubOAuth 当前用户自助解除 CodeHub 授权（DELETE /api/codehub/oauth，JWT）
func (h *Handlers) DeleteCodeHubOAuth(c *gin.Context) {
	mgr := h.svc.OAuthTokenManager
	if mgr == nil || !mgr.Enabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "CodeHub OAuth 授权功能未启用"})
		return
	}
	uc := commonAuth.GetUserContext(c)
	if uc == nil || uc.UserID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未识别的登录用户"})
		return
	}
	if err := mgr.Revoke(c.Request.Context(), uc.UserID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("解除授权失败: %s", strings.TrimSpace(err.Error()))})
		return
	}

	targetName := strings.TrimSpace(uc.Username)
	if targetName == "" {
		targetName = fmt.Sprintf("user:%d", uc.UserID)
	}
	commonAudit.SetAuditContext(c, "codehub_oauth", "revoke", commonModels.AuditLevelP1,
		fmt.Sprintf("用户 [%s] 解除 CodeHub OAuth 身份授权", targetName),
		"user_oauth_token", strconv.FormatUint(uint64(uc.UserID), 10), targetName,
		nil, map[string]interface{}{
			"provider": models.OAuthProviderCodeHub,
			"status":   models.OAuthTokenStatusRevoked,
		})

	c.JSON(http.StatusOK, gin.H{"message": "已解除 CodeHub 授权（如需彻底撤销，请在 CodeHub 个人设置中移除应用授权）"})
}
