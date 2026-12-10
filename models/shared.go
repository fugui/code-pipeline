package models

import (
	commonModels "code-common/backend/models"
	"time"

	"gorm.io/gorm"
)

type User = commonModels.User
type Department = commonModels.Department
type SysAuditLog = commonModels.SysAuditLog
type AuditLevel = commonModels.AuditLevel

const (
	AuditLevelP0 = commonModels.AuditLevelP0
	AuditLevelP1 = commonModels.AuditLevelP1
	AuditLevelP2 = commonModels.AuditLevelP2
)

// Subsystem 归属子系统 (关联映射 code-bench 中的四级架构元素表 architecture_elements)
type Subsystem struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	Identifier   string     `gorm:"not null;default:''" json:"identifier"`
	NameCn       string     `gorm:"not null;default:''" json:"name_cn"`
	NameEn       string     `gorm:"not null;default:''" json:"name_en"`
	Name         string     `gorm:"-" json:"name"`                            // 兼容显示字段
	Type         string     `gorm:"not null;default:'subsystem'" json:"type"` // "product" | "subsystem" | "group" | "module"
	ParentID     *uint      `gorm:"index" json:"parent_id"`
	Parent       *Subsystem `gorm:"foreignKey:ParentID" json:"parent,omitempty"`
	RepoID       *uint      `gorm:"index" json:"repo_id,omitempty"`
	Subdirectory string     `gorm:"default:''" json:"subdirectory"`
	Artifacts    string     `gorm:"type:text;default:''" json:"artifacts"`
	FDCode       string     `gorm:"column:fd_code;size:10;default:''" json:"fd_code"`
	Description  string     `gorm:"default:''" json:"description"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func (Subsystem) TableName() string {
	return "architecture_elements"
}

func (s *Subsystem) AfterFind(tx *gorm.DB) (err error) {
	if s.NameCn != "" {
		s.Name = s.NameCn
	} else if s.NameEn != "" {
		s.Name = s.NameEn
	} else {
		s.Name = s.Identifier
	}
	return
}

// Repository 代码仓镜像表（由 code-bench 维护，code-pipeline 只读关联）
type Repository struct {
	ID                  uint              `gorm:"primaryKey" json:"id"`
	DepartmentID        *uint             `gorm:"index" json:"department_id"`
	Name                string            `gorm:"uniqueIndex;not null;default:''" json:"name"`
	ProjectID           string            `gorm:"default:''" json:"project_id"`
	URL                 string            `gorm:"default:''" json:"url"`
	HTTPURL             string            `gorm:"default:''" json:"http_url"`
	OwnerID             uint              `json:"owner_id"`
	OwnerName           string            `gorm:"index;default:''" json:"owner_name"`
	Branch              string            `gorm:"default:master" json:"branch"`
	SubsystemID         *uint             `gorm:"index" json:"subsystem_id"`
	Subsystem           *Subsystem        `gorm:"foreignKey:SubsystemID" json:"subsystem,omitempty"`
	ServiceGroup        string            `gorm:"index;default:''" json:"service_group"`
	IsActive            bool              `gorm:"index;default:true" json:"is_active"`
	WebhookRegistered   bool              `gorm:"default:false" json:"webhook_registered"`
	CodeCheckerTaskID   string            `gorm:"default:''" json:"code_checker_task_id"`
	CodeCheckerTaskName string            `gorm:"default:''" json:"code_checker_task_name"`
	Schemes             []ExecutionScheme `gorm:"foreignKey:RepositoryID" json:"schemes"`
	SourceType          string            `gorm:"size:20;default:'manual';index" json:"source_type"`
	ManagedGroupPath    string            `gorm:"size:255;default:''" json:"managed_group_path"`
	IsArchived          bool              `gorm:"default:false;index" json:"is_archived"`
	SourceSyncedAt      *time.Time        `json:"source_synced_at,omitempty"`
	CreatedAt           time.Time         `json:"created_at"`
}

func (Repository) TableName() string {
	return "repositories"
}

// DeptOptionItem 表示系统下拉部门选项
type DeptOptionItem struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	ParentID *uint  `json:"parent_id,omitempty"`
	Level    int    `json:"level"`
	IDPath   string `json:"id_path,omitempty"`
	DeptPath string `json:"dept_path,omitempty"`
}
