package main

import (
	"context"
	"embed"
	"log"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	commonServer "code-common/backend/server"
	"code-pipeline/database"
	"code-pipeline/handlers"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
)

//go:embed all:frontend/dist
var frontendFS embed.FS

func main() {
	log.Println("[Server] Initializing code-pipeline...")

	// 1. 加载配置文件
	if err := models.LoadConfig("config.yaml"); err != nil {
		log.Fatalf("[Server] Failed to load config.yaml: %v", err)
	}

	// 2. 初始化数据库
	database.InitDB()

	// 初始化系统全局操作审计引擎
	commonAudit.Init(database.DB)

	// 确保至少存在默认管理员账号（用于独立部署模式）
	if err := commonAuth.EnsureSeedAdmin(database.DB, "pipeline_admin"); err != nil {
		log.Printf("[Server] Warning: Failed to ensure seed admin: %v", err)
	}

	// 初始化默认合规基线模板
	services.EnsureDefaultBaseline()

	// 初始化 Committer 门禁缓存
	if err := services.RefreshCommitterCache(); err != nil {
		log.Printf("[Server] Warning: Failed to initialize committer cache: %v", err)
	}

	// 初始化 Git 平台基准地址配置
	services.InitGitPlatform()

	// 装配并启动后台嵌套组同步队列（支持优雅停机）
	codehubClient := services.DefaultCodeHubClient()
	benchSyncClient := services.DefaultBenchSyncClient()
	branchAuditor := services.NewBranchAuditor(database.DB, codehubClient)
	syncQueue := services.NewGroupSyncQueue(database.DB, codehubClient, benchSyncClient, branchAuditor, services.DefaultGroupSyncStepDelay)
	services.SetDefaultGroupSyncQueue(syncQueue)
	syncQueue.Start(context.Background())

	// 3. 启动统一服务器
	err := commonServer.Run(commonServer.Options{
		ServiceName:  "code-pipeline",
		Prefix:       "pipeline",
		Port:         models.AppConfig.Server.Port,
		GinLog:       models.AppConfig.Server.GinLog,
		ReadTimeout:  models.AppConfig.Server.ReadTimeout,
		WriteTimeout: models.AppConfig.Server.WriteTimeout,
		FrontendFS:   &frontendFS,
		CustomMiddlewares: []gin.HandlerFunc{
			commonAudit.Middleware("pipeline"),
		},
		OnShutdown: func(ctx context.Context) {
			syncQueue.Stop()
			syncQueue.Wait()
			if closeErr := commonAudit.Close(ctx); closeErr != nil {
				log.Printf("[Server] Warning: Failed to close audit engine: %v", closeErr)
			}
		},
		RegisterRoutes: handlers.RegisterRoutes,
	})
	if err != nil {
		log.Fatalf("[Server] Server error: %v", err)
	}
}
