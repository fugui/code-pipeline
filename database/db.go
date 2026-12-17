package database

import (
	"code-common/backend/gormdb"
	"fmt"
	"log"
	"time"

	"code-pipeline/models"

	"gorm.io/gorm"
)

var DB *gorm.DB

// OwnModels 返回 code-pipeline 自有业务模型（严禁在生产启动时迁移 User/Department/Repository/SysAuditLog 等共享表）。
func OwnModels() []interface{} {
	return []interface{}{
		&models.PipelineGroup{},
		&models.Pipeline{},
		&models.ExecutionScheme{},
		&models.MrEvent{},
		&models.ManagedGroup{},
		&models.ManagedRepository{},
		&models.ManagedMemberAccess{},
		&models.ManagedBranchMonitor{},
		&models.ExecutionReport{},
		&models.ManagedRepoApproval{},
		&models.ManagedBatchBranchLog{},
		&models.ManagedProtectedBranchRule{},
		&models.ComplianceBaseline{},
		&models.RepoComplianceReport{},
		&models.ComplianceAuditJob{},
		&models.ComplianceRemediationLog{},
		&models.ComplianceExemption{},
		&models.ManagedCommitter{},
		&models.MergeGateLog{},
		&models.ApprovalReviewer{},
		&models.UserOAuthToken{},
		&models.GovernanceDailySnapshot{},
		&models.Notification{},
		&models.BranchCleanupJob{},
		&models.BranchCleanupItem{},
		&models.BranchClaim{},
	}
}

// ConnectDB 建立数据库连接并赋值全局 DB 实例（不自动执行 Schema 迁移）
func ConnectDB() (*gorm.DB, error) {
	db, err := gormdb.Connect(models.AppConfig.Database, gormdb.Options{
		ServiceName:   "Pipeline-DB",
		SlowThreshold: 200 * time.Millisecond,
	})
	if err != nil {
		return nil, err
	}
	DB = db
	return db, nil
}

// MigrateDB 显式执行自有业务模型 Schema 迁移与默认数据初始化
func MigrateDB(db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("database handle is nil")
	}
	log.Println("[Database] Migrating database schema...")
	if err := db.AutoMigrate(OwnModels()...); err != nil {
		return err
	}

	// 自动迁移并初始化默认流水线组
	migratePipelineGroups(db)
	return nil
}

func InitDB() {
	db, err := ConnectDB()
	if err != nil {
		log.Fatalf("[Database] Failed to connect database: %v", err)
	}

	if !models.AppConfig.Server.ShouldAutoMigrate() {
		log.Println("[Database] server.auto_migrate=false，跳过启动期自动迁移（请通过 -migrate 显式执行）")
		return
	}

	if err := MigrateDB(db); err != nil {
		log.Fatalf("[Database] Migration failed: %v", err)
	}
}

// migratePipelineGroups 统一初始化所有 status 为空或为未设置状态的流水线为 active
func migratePipelineGroups(db *gorm.DB) {
	// 统一初始化所有 status 为空或为未设置状态的流水线为 active
	db.Model(&models.Pipeline{}).
		Where("status = '' OR status IS NULL").
		Update("status", "active")
}
