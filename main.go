package main

import (
	"context"
	"embed"
	"flag"
	"log"
	"os"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	commonServer "code-common/backend/server"
	commonVersion "code-common/backend/version"
	"code-pipeline/database"
	"code-pipeline/handlers"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
)

//go:embed all:frontend/dist
var frontendFS embed.FS

func main() {
	showVersion := flag.Bool("version", false, "显示版本信息并退出")
	runMigrate := flag.Bool("migrate", false, "显式执行数据库 Schema 迁移并退出")
	flag.Parse()

	if *showVersion {
		commonVersion.PrintCLI("code-pipeline")
		os.Exit(0)
	}

	// 1. 加载配置文件
	if err := models.LoadConfig("config.yaml"); err != nil {
		log.Fatalf("[Server] Failed to load config.yaml: %v", err)
	}

	if *runMigrate {
		db, err := database.ConnectDB()
		if err != nil {
			log.Fatalf("[Database] Failed to connect database: %v", err)
		}
		if err := database.MigrateDB(db); err != nil {
			log.Fatalf("[Database] Migration failed: %v", err)
		}
		log.Println("[Database] Schema migration completed successfully.")
		os.Exit(0)
	}

	commonVersion.LogStartup("Code-Pipeline", "启动微前端业务子服务")

	// 2. 初始化数据库
	database.InitDB()

	// 初始化系统全局操作审计引擎
	commonAudit.Init(database.DB)

	// 确保至少存在默认管理员账号（用于独立部署模式）
	if err := commonAuth.EnsureSeedAdmin(database.DB, "pipeline_admin"); err != nil {
		log.Printf("[Server] Warning: Failed to ensure seed admin: %v", err)
	}

	// 3. 装配三层 DI 容器（Repositories -> Clients -> Services -> Handlers）
	svcContainer := services.NewContainer(database.DB, &models.AppConfig, nil)

	// 初始化默认合规基线模板
	svcContainer.Compliance.EnsureDefaultBaseline(context.Background())

	// 初始化 Committer 门禁缓存
	if err := svcContainer.Committers.RefreshCache(context.Background()); err != nil {
		log.Printf("[Server] Warning: Failed to initialize committer cache: %v", err)
	}

	// 启动后台嵌套组同步队列、治理清理池与合规调度器（支持优雅停机）
	svcContainer.GroupSyncQueue.Start(context.Background())
	svcContainer.Governance.StartBackground(context.Background())
	svcContainer.ComplianceScheduler.Start(context.Background())
	svcContainer.OAuthTokenManager.StartBackground(context.Background())
	svcContainer.MR.StartBackground(context.Background())

	appHandlers := handlers.New(svcContainer, &models.AppConfig, database.DB)

	// 4. 启动统一服务器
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
			svcContainer.MR.Stop()
			svcContainer.MR.Wait()
			svcContainer.OAuthTokenManager.Stop()
			svcContainer.ComplianceScheduler.Stop()
			svcContainer.ComplianceScheduler.Wait()
			svcContainer.Governance.Stop()
			svcContainer.Governance.Wait()
			svcContainer.GroupSyncQueue.Stop()
			svcContainer.GroupSyncQueue.Wait()
			if closeErr := commonAudit.Close(ctx); closeErr != nil {
				log.Printf("[Server] Warning: Failed to close audit engine: %v", closeErr)
			}
		},
		RegisterRoutes: func(r *gin.Engine) {
			handlers.RegisterRoutes(r, appHandlers)
		},
	})
	if err != nil {
		log.Fatalf("[Server] Server error: %v", err)
	}
}
