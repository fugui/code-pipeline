package handlers

import (
	commonAuth "code-common/backend/auth"
	authhandler "code-pipeline/handlers/auth"

	"github.com/gin-gonic/gin"
)

// RegisterRoutes 注册 code-pipeline 全部 HTTP API 路由并委派给各业务域子包
func RegisterRoutes(r *gin.Engine, h *Handlers) {
	pub := r.Group("/api")

	authed := r.Group("/api")
	authed.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
		JWTSecretGetter: func() string { return h.cfg.Auth.JWTSecret },
		DB:              h.authDB,
		MergeDBRoles:    true,
		OnUserNotFound:  authhandler.ProvisionPipelineUser,
		OnUserSynced:    authhandler.SyncPipelineUser,
	}))

	admin := authed.Group("")
	admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))

	h.Auth.RegisterRoutes(pub, authed, admin)
	h.Pipeline.RegisterRoutes(pub, authed, admin)
	h.Repo.RegisterRoutes(pub, authed, admin)
	h.Compliance.RegisterRoutes(pub, authed, admin)
	h.Governance.RegisterRoutes(pub, authed, admin)
}
