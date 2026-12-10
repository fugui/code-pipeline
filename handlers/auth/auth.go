package auth

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	commonModels "code-common/backend/models"
	"code-pipeline/models"

	"code-pipeline/handlers/httpx"
	authsvc "code-pipeline/services/auth"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type PortalClaims = commonAuth.PortalClaims

// ProvisionPipelineUser SSO 用户自动注册与 Email 优先匹配（供 commonAuth.AuthMiddleware 回调）
func ProvisionPipelineUser(c *gin.Context, claims *commonAuth.PortalClaims, db *gorm.DB) (*models.User, error) {
	var user models.User

	if claims.Email != "" {
		if err := db.Where("LOWER(email) = LOWER(?)", claims.Email).First(&user).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("[Auth] Warning: query user by email %s failed: %v", claims.Email, err)
		}
		if user.ID != 0 {
			claims.UserID = user.ID
			updates := map[string]interface{}{}
			if claims.Name != "" && user.Name != claims.Name {
				updates["name"] = claims.Name
				user.Name = claims.Name
			}
			if claims.EmployeeID != "" && user.EmployeeID != claims.EmployeeID {
				updates["employee_id"] = claims.EmployeeID
				user.EmployeeID = claims.EmployeeID
			}
			if len(updates) > 0 {
				if updErr := db.Model(&user).Updates(updates).Error; updErr != nil {
					log.Printf("[Auth] Warning: sync provisioned user %d failed: %v", user.ID, updErr)
				}
			}
			return &user, nil
		}
	}

	user = models.User{
		Email:      claims.Email,
		Username:   claims.Email,
		Name:       claims.Name,
		EmployeeID: claims.EmployeeID,
		IsActive:   true,
		Password:   "SSO_USER_NO_PASSWORD",
	}
	if errCreate := db.Create(&user).Error; errCreate != nil {
		return nil, errCreate
	}
	claims.UserID = user.ID
	return &user, nil
}

// SyncPipelineUser 用户已存在时同步字段
func SyncPipelineUser(c *gin.Context, claims *commonAuth.PortalClaims, user *models.User, db *gorm.DB) {
	updates := map[string]interface{}{}
	if claims.Name != "" && user.Name != claims.Name {
		updates["name"] = claims.Name
		user.Name = claims.Name
	}
	if claims.EmployeeID != "" && user.EmployeeID != claims.EmployeeID {
		updates["employee_id"] = claims.EmployeeID
		user.EmployeeID = claims.EmployeeID
	}
	if len(updates) > 0 {
		if updErr := db.Model(user).Updates(updates).Error; updErr != nil {
			log.Printf("[Auth] Warning: sync user %d failed: %v", user.ID, updErr)
		}
	}
}

func (h *Handler) GetAuthConfig(c *gin.Context) {
	c.JSON(http.StatusOK, h.authSvc.GetAuthConfig())
}

type LoginRequest struct {
	Email    string `json:"email"`
	Username string `json:"username"`
	Password string `json:"password" binding:"required"`
}

func (h *Handler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid login request format"})
		return
	}

	result, err := h.authSvc.Login(c.Request.Context(), req.Email, req.Username, req.Password, c.ClientIP())
	if err != nil {
		var auditFail *authsvc.LoginAuditFailure
		if errors.As(err, &auditFail) {
			commonAudit.SetAuditContext(c, "auth", "login", commonModels.AuditLevelP2,
				auditFail.Summary,
				"user", auditFail.TargetID, auditFail.TargetName, nil, nil)
			c.JSON(auditFail.StatusCode, gin.H{"error": auditFail.Message})
			return
		}
		httpx.RespondServiceError(c, err)
		return
	}

	user := result.User
	displayName := user.Name
	if displayName == "" {
		displayName = user.Email
	}

	commonAuth.SetUserContext(c, &commonAuth.UserContext{
		UserID:   user.ID,
		Username: user.Email,
		Name:     user.Name,
		Email:    user.Email,
		Roles:    user.GetRoles(),
	})

	commonAudit.SetAuditContext(c, "auth", "login", commonModels.AuditLevelP2,
		fmt.Sprintf("用户 [%s] 登录系统成功 (IP: %s)", displayName, c.ClientIP()),
		"user", fmt.Sprintf("%d", user.ID), displayName, nil, nil)

	c.JSON(http.StatusOK, gin.H{
		"token": result.Token,
		"user": gin.H{
			"id":    user.ID,
			"email": user.Email,
			"name":  user.Name,
			"roles": user.GetRoles(),
		},
	})
}

func (h *Handler) UpdatePassword(c *gin.Context) {
	userID := httpx.GetCurrentUserID(c)
	if userID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User ID missing"})
		return
	}

	var req struct {
		OldPassword string `json:"old_password" binding:"required"`
		NewPassword string `json:"new_password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	user, err := h.authSvc.UpdatePassword(c.Request.Context(), userID, req.OldPassword, req.NewPassword)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	displayName := user.Name
	if displayName == "" {
		displayName = user.Email
	}
	commonAudit.SetAuditContext(c, "auth", "update_password", commonModels.AuditLevelP1,
		fmt.Sprintf("用户 [%s] 修改个人密码成功", displayName),
		"user", fmt.Sprintf("%d", user.ID), displayName, nil, nil)

	c.JSON(http.StatusOK, gin.H{"message": "密码修改成功"})
}

func (h *Handler) GetMe(c *gin.Context) {
	userID := httpx.GetCurrentUserID(c)
	user, roles, err := h.authSvc.GetMe(c.Request.Context(), userID)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":    user.ID,
		"email": user.Email,
		"name":  user.Name,
		"roles": roles,
	})
}

func (h *Handler) StartOAuth2Flow(c *gin.Context) {
	oauth2Cfg := h.cfg.Auth.OAuth2
	if !oauth2Cfg.Enabled {
		c.JSON(http.StatusNotFound, gin.H{"error": "OAuth2 SSO is not enabled"})
		return
	}

	state, _, codeChallenge, err := h.oauth2States.GenerateState()
	if err != nil {
		log.Printf("[OAuth2] Failed to generate state: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to initiate SSO login"})
		return
	}

	params := url.Values{
		"response_type":         {"code"},
		"client_id":             {oauth2Cfg.ClientID},
		"redirect_uri":          {oauth2Cfg.RedirectURL},
		"scope":                 {strings.Join(oauth2Cfg.Scopes, " ")},
		"state":                 {state},
		"code_challenge":        {codeChallenge},
		"code_challenge_method": {"S256"},
	}

	authURL := oauth2Cfg.AuthURL + "?" + params.Encode()
	c.Redirect(http.StatusFound, authURL)
}

func (h *Handler) OAuth2Callback(c *gin.Context) {
	oauth2Cfg := h.cfg.Auth.OAuth2
	if !oauth2Cfg.Enabled {
		c.JSON(http.StatusNotFound, gin.H{"error": "OAuth2 SSO is not enabled"})
		return
	}

	if errMsg := c.Query("error"); errMsg != "" {
		errDesc := c.Query("error_description")
		log.Printf("[OAuth2] IdP returned error: %s - %s", errMsg, errDesc)
		redirectPipelineSSOError(c, "SSO 登录失败: "+errDesc)
		return
	}

	code := c.Query("code")
	state := c.Query("state")
	if code == "" || state == "" {
		redirectPipelineSSOError(c, "SSO 回调参数缺失")
		return
	}

	codeVerifier, ok := h.oauth2States.ValidateAndConsume(state)
	if !ok {
		redirectPipelineSSOError(c, "SSO 登录超时或状态无效，请重试")
		return
	}

	result, err := h.authSvc.CompleteOAuth2Login(c.Request.Context(), code, codeVerifier, c.ClientIP())
	if err != nil {
		redirectPipelineSSOError(c, err.Error())
		return
	}

	user := result.User
	displayName := user.Name
	if displayName == "" {
		displayName = user.Email
	}

	commonAuth.SetUserContext(c, &commonAuth.UserContext{
		UserID:   user.ID,
		Username: user.Email,
		Name:     user.Name,
		Email:    user.Email,
		Roles:    user.GetRoles(),
	})

	commonAudit.SetAuditContext(c, "auth", "sso_login", commonModels.AuditLevelP2,
		fmt.Sprintf("用户 [%s] SSO单点登录系统成功 (IP: %s)", displayName, c.ClientIP()),
		"user", fmt.Sprintf("%d", user.ID), displayName, nil, nil)

	redirectTarget := "/?token=" + url.QueryEscape(result.Token)
	c.Redirect(http.StatusFound, redirectTarget)
}

func redirectPipelineSSOError(c *gin.Context, errorMsg string) {
	loginURL := "/login?sso_error=" + url.QueryEscape(errorMsg)
	c.Redirect(http.StatusFound, loginURL)
}
