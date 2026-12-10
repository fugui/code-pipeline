package auth

import (
	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	authsvc "code-pipeline/services/auth"

	"github.com/gin-gonic/gin"
)

// Handler 聚合认证、系统下拉字典与用户态 CodeHub OAuth HTTP 处理器
type Handler struct {
	authSvc       *authsvc.AuthService
	sysOptionsSvc *authsvc.SystemOptionsService
	oauthMgr      *authsvc.OAuthTokenManager
	cfg           *models.Config
	oauth2States  *commonAuth.StateStore
}

// NewHandler 构造注入认证域服务、配置与一次性 OAuth2 state 存储的处理器
func NewHandler(
	authSvc *authsvc.AuthService,
	sysOptionsSvc *authsvc.SystemOptionsService,
	oauthMgr *authsvc.OAuthTokenManager,
	cfg *models.Config,
) *Handler {
	if cfg == nil {
		cfg = &models.Config{}
	}
	return &Handler{
		authSvc:       authSvc,
		sysOptionsSvc: sysOptionsSvc,
		oauthMgr:      oauthMgr,
		cfg:           cfg,
		oauth2States:  commonAuth.NewStateStore(),
	}
}

// RegisterRoutes 注册认证、系统选项与 CodeHub OAuth 相关路由
func (h *Handler) RegisterRoutes(pub, authed, _ *gin.RouterGroup) {
	// 免密路由
	pub.POST("/login", h.Login)
	pub.GET("/auth/config", h.GetAuthConfig)
	pub.GET("/oauth2/authorize", h.StartOAuth2Flow)
	pub.GET("/oauth2/callback", h.OAuth2Callback)
	pub.GET("/codehub/oauth/callback", h.CodeHubOAuthCallback)

	// 登录态路由
	authed.GET("/me", h.GetMe)
	authed.PATCH("/password", h.UpdatePassword)
	authed.GET("/system-options", h.GetSystemOptions)
	authed.GET("/users", h.GetUsers)
	authed.GET("/codehub/oauth/authorize", h.StartCodeHubOAuth)
	authed.GET("/codehub/oauth/status", h.GetCodeHubOAuthStatus)
	authed.DELETE("/codehub/oauth", h.DeleteCodeHubOAuth)
}
