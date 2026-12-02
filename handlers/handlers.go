package handlers

import (
	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	"code-pipeline/services"

	"gorm.io/gorm"
)

// Handlers 聚合所有 HTTP Handler 所需的领域服务容器、配置指针与认证 DB 引用
type Handlers struct {
	svc          *services.Container
	cfg          *models.Config
	authDB       *gorm.DB
	oauth2States *commonAuth.StateStore
}

// New 构造注入领域服务容器与配置指针的 Handlers 实例
func New(svc *services.Container, cfg *models.Config, authDB *gorm.DB) *Handlers {
	if cfg == nil && svc != nil {
		cfg = svc.Cfg
	}
	if cfg == nil {
		cfg = &models.Config{}
	}
	return &Handlers{
		svc:          svc,
		cfg:          cfg,
		authDB:       authDB,
		oauth2States: commonAuth.NewStateStore(),
	}
}
