package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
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

// renderCodeHubOAuthPopupHTML 返回极简同源 HTML，通过 BroadcastChannel + window.opener.postMessage 双通道通知主窗口并尝试自动关窗。
func renderCodeHubOAuthPopupHTML(c *gin.Context, status, title, desc string, grantedResources []string) {
	safeStatus := "error"
	if status == "success" {
		safeStatus = "success"
	}
	resources := make([]string, 0, len(grantedResources))
	resources = append(resources, grantedResources...)
	payloadBytes, err := json.Marshal(struct {
		Type             string   `json:"type"`
		Status           string   `json:"status"`
		GrantedResources []string `json:"granted_resources"`
	}{
		Type:             "codehub_oauth_result",
		Status:           safeStatus,
		GrantedResources: resources,
	})
	if err != nil {
		log.Printf("[CodeHubOAuth] Failed to marshal popup payload: %v", err)
		c.String(http.StatusInternalServerError, "CodeHub 授权回调渲染失败，请关闭窗口后重试")
		return
	}

	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", "text/html; charset=utf-8")

	escapedTitle := html.EscapeString(title)
	escapedDesc := html.EscapeString(desc)
	page := fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>%s</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center; background: #f8fafc; color: #0f172a; }
  .card { max-width: 380px; width: 90%%; background: #ffffff; border: 1px solid #e2e8f0; border-radius: 12px; padding: 28px 24px; text-align: center; box-shadow: 0 10px 25px rgba(15, 23, 42, 0.08); }
  h1 { font-size: 18px; margin: 0 0 10px; }
  p { font-size: 14px; color: #475569; margin: 0 0 20px; line-height: 1.6; }
  button { border: 1px solid #cbd5e1; background: #f1f5f9; color: #0f172a; border-radius: 8px; padding: 8px 18px; font-size: 14px; cursor: pointer; }
  button:hover { background: #e2e8f0; }
</style>
</head>
<body>
  <div class="card">
    <h1>%s</h1>
    <p>%s</p>
    <button type="button" onclick="window.close()">关闭窗口</button>
  </div>
  <script>
    (function () {
      var payload = %s;
      try {
        if (typeof BroadcastChannel !== 'undefined') {
          var ch = new BroadcastChannel('codehub_oauth');
          ch.postMessage(payload);
          ch.close();
        }
      } catch (e) {}
      try {
        if (window.opener && !window.opener.closed) {
          window.opener.postMessage(payload, window.location.origin);
        }
      } catch (e) {}
      setTimeout(function () {
        try { window.close(); } catch (e) {}
      }, 150);
    })();
  </script>
</body>
</html>`, escapedTitle, escapedTitle, escapedDesc, string(payloadBytes))
	c.String(http.StatusOK, page)
}

// StartCodeHubOAuth 生成一次性 state 并返回授权跳转地址（GET /api/codehub/oauth/authorize，JWT）。
// 支持 ?format=json 返回 {"authorize_url": "..."}（前端通过 Authorization 头调用，避免 URL 暴露 JWT）；默认 302 跳转。
// 支持 ?mode=popup 标记弹窗授权模式，回调完成后返回同源通知 HTML 并尝试自动关闭弹窗。
func (h *Handler) StartCodeHubOAuth(c *gin.Context) {
	mgr := h.oauthMgr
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
	popup := strings.EqualFold(strings.TrimSpace(c.Query("mode")), "popup")
	redirect, err := mgr.BuildAuthorizeURLWithOptions(c.Request.Context(), uc.UserID, authsvc.OAuthAuthorizeOptions{
		ReturnTo:  returnTo,
		Resources: resources,
		Popup:     popup,
	})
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
func (h *Handler) CodeHubOAuthCallback(c *gin.Context) {
	mgr := h.oauthMgr
	if mgr == nil || !mgr.Enabled() {
		c.String(http.StatusNotFound, "CodeHub OAuth 授权功能未启用")
		return
	}

	if oauthErr := strings.TrimSpace(c.Query("error")); oauthErr != "" {
		st, ok := mgr.ConsumeStateDetailed(c.Query("state"))
		userID := uint(0)
		returnTo := ""
		isPopup := false
		if ok && st != nil {
			userID = st.UserID
			returnTo = st.ReturnTo
			isPopup = st.Popup
		}
		log.Printf("[CodeHubOAuth] Authorization denied/failed at IdP: error=%s desc=%q valid_state=%v user=%d popup=%v",
			oauthErr, strings.TrimSpace(c.Query("error_description")), ok, userID, isPopup)
		if ok && isPopup {
			renderCodeHubOAuthPopupHTML(c, "error", "CodeHub 授权未完成", "授权已取消或被拒绝，请关闭此窗口后重试。", nil)
			return
		}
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
		if res != nil && res.Popup {
			renderCodeHubOAuthPopupHTML(c, "error", "CodeHub 授权失败", "无法完成授权凭证换发，请关闭此窗口后重试。", nil)
			return
		}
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

	if res.Popup {
		renderCodeHubOAuthPopupHTML(c, "success", "CodeHub 身份授权成功", "已完成授权，窗口即将自动关闭。", res.GrantedResources)
		return
	}
	if res.ReturnTo != "" {
		c.Redirect(http.StatusFound, appendQueryParam(res.ReturnTo, "codehub_oauth", "success"))
		return
	}
	c.String(http.StatusOK, "CodeHub 授权成功（用户 %d），请返回平台查看授权状态", res.UserID)
}

// GetCodeHubOAuthStatus 返回当前用户的 CodeHub 授权状态（GET /api/codehub/oauth/status[?resource=org/repo]，JWT）
func (h *Handler) GetCodeHubOAuthStatus(c *gin.Context) {
	mgr := h.oauthMgr
	if mgr == nil || !mgr.Enabled() {
		c.JSON(http.StatusOK, gin.H{"enabled": false, "authorized": false})
		return
	}
	uc := commonAuth.GetUserContext(c)
	if uc == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未识别的登录用户"})
		return
	}
	resource := strings.TrimSpace(c.Query("resource"))
	c.JSON(http.StatusOK, mgr.StatusForRepo(c.Request.Context(), uc.UserID, resource))
}

// DeleteCodeHubOAuth 当前用户自助解除 CodeHub 授权（DELETE /api/codehub/oauth[?resource=org/repo]，JWT）
func (h *Handler) DeleteCodeHubOAuth(c *gin.Context) {
	mgr := h.oauthMgr
	if mgr == nil || !mgr.Enabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "CodeHub OAuth 授权功能未启用"})
		return
	}
	uc := commonAuth.GetUserContext(c)
	if uc == nil || uc.UserID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未识别的登录用户"})
		return
	}
	resource := strings.TrimSpace(c.Query("resource"))
	if err := mgr.RevokeResource(c.Request.Context(), uc.UserID, resource); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("解除授权失败: %s", strings.TrimSpace(err.Error()))})
		return
	}

	targetName := strings.TrimSpace(uc.Username)
	if targetName == "" {
		targetName = fmt.Sprintf("user:%d", uc.UserID)
	}
	auditDesc := fmt.Sprintf("用户 [%s] 解除 CodeHub OAuth 身份授权", targetName)
	auditNew := map[string]interface{}{
		"provider": models.OAuthProviderCodeHub,
		"status":   models.OAuthTokenStatusRevoked,
	}
	msg := "已解除 CodeHub 授权（如需彻底撤销，请在 CodeHub 个人设置中移除应用授权）"
	if resource != "" {
		auditDesc = fmt.Sprintf("用户 [%s] 解除仓库 %s 的 CodeHub OAuth 授权", targetName, resource)
		auditNew["resource"] = resource
		msg = "已解除当前仓库 CodeHub 授权（不影响其他已授权仓库）"
	}
	commonAudit.SetAuditContext(c, "codehub_oauth", "revoke", commonModels.AuditLevelP1,
		auditDesc,
		"user_oauth_token", strconv.FormatUint(uint64(uc.UserID), 10), targetName,
		nil, auditNew)

	c.JSON(http.StatusOK, gin.H{"message": msg})
}
