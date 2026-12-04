package database

import (
	"code-common/backend/gormdb"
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
	}
}

func InitDB() {
	var err error

	DB, err = gormdb.Connect(models.AppConfig.Database, gormdb.Options{
		ServiceName:   "Pipeline-DB",
		SlowThreshold: 200 * time.Millisecond,
	})
	if err != nil {
		log.Fatalf("[Database] Failed to connect database: %v", err)
	}

	log.Println("[Database] AutoMigrating database schema...")
	err = DB.AutoMigrate(OwnModels()...)
	if err != nil {
		log.Fatalf("[Database] Migration failed: %v", err)
	}

	// 自动迁移并初始化默认流水线组
	migratePipelineGroups(DB)
}

// migratePipelineGroups 统一初始化所有 status 为空或为未设置状态的流水线为 active
func migratePipelineGroups(db *gorm.DB) {
	// 统一初始化所有 status 为空或为未设置状态的流水线为 active
	db.Model(&models.Pipeline{}).
		Where("status = '' OR status IS NULL").
		Update("status", "active")
}
