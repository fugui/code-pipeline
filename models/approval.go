package models

import (
	"time"

	"gorm.io/datatypes"
)

// ApprovalArchBindingItem 表示绑定已有架构元素的单条配置及路径快照
type ApprovalArchBindingItem struct {
	ElementID    uint   `json:"element_id"`
	Subdirectory string `json:"subdirectory,omitempty"`
	BuildDir     string `json:"build_dir,omitempty"`
	PathSnapshot string `json:"path_snapshot,omitempty"`
	Identifier   string `json:"identifier,omitempty"`
	NameCn       string `json:"name_cn,omitempty"`
	Type         string `json:"type,omitempty"`
	FDCode       string `json:"fd_code,omitempty"`
}

// ApprovalArchCreateSpec 表示提单时同步申报新建的架构元素规格
type ApprovalArchCreateSpec struct {
	ParentID           uint   `json:"parent_id"`
	ParentPathSnapshot string `json:"parent_path_snapshot,omitempty"`
	Type               string `json:"type"` // "module" | "group"
	Identifier         string `json:"identifier"`
	NameCn             string `json:"name_cn"`
	NameEn             string `json:"name_en"`
	FDCode             string `json:"fd_code,omitempty"`
	Subdirectory       string `json:"subdirectory,omitempty"`
	BuildDir           string `json:"build_dir,omitempty"`
	Artifacts          string `json:"artifacts,omitempty"`
	Description        string `json:"description,omitempty"`
}

// ManagedRepoApproval 被管代码仓与保护分支审批单
type ManagedRepoApproval struct {
	ID                  uint               `gorm:"primaryKey" json:"id"`
	Type                string             `gorm:"size:30;not null" json:"type"` // "repo_create" | "protected_branch" | "batch_branch"
	ApplicantID         uint               `gorm:"not null" json:"applicant_id"`
	Applicant           User               `gorm:"foreignKey:ApplicantID" json:"applicant"`
	ManagedGroupID      uint               `json:"managed_group_id"`
	Group               *ManagedGroup      `gorm:"foreignKey:ManagedGroupID" json:"group,omitempty"`
	RepoName            string             `gorm:"size:255" json:"repo_name"`
	RepoID              *uint              `json:"repo_id"`
	Repo                *ManagedRepository `gorm:"foreignKey:RepoID" json:"repo,omitempty"`
	TargetBranch        string             `gorm:"size:120;default:'master'" json:"target_branch"`
	BaseBranch          string             `gorm:"size:120;default:'master'" json:"base_branch"`
	MultiRepoIDs        datatypes.JSON     `json:"multi_repo_ids"` // 跨仓分支时选择的 Repository ID 列表
	OwnerID             *uint              `json:"owner_id,omitempty"`
	Owner               *User              `gorm:"foreignKey:OwnerID" json:"owner,omitempty"`
	DepartmentID        *uint              `json:"department_id,omitempty"`
	Department          *Department        `gorm:"foreignKey:DepartmentID" json:"department,omitempty"`
	SubsystemID         *uint              `json:"subsystem_id,omitempty"`
	Subsystem           *Subsystem         `gorm:"foreignKey:SubsystemID" json:"subsystem,omitempty"`
	Language            string             `gorm:"size:50;default:''" json:"language"`
	MachineType         string             `gorm:"size:255;default:''" json:"machine_type"`
	Tags                string             `gorm:"size:255;default:''" json:"tags"`
	Description         string             `gorm:"type:text" json:"description"`
	DefaultBranch       string             `gorm:"size:50;default:'master'" json:"default_branch"`
	SyncToBench         bool               `gorm:"default:true" json:"sync_to_bench"`
	ArchBindMode        string             `gorm:"size:20;default:''" json:"arch_bind_mode"` // "existing" | "create"
	ArchBindings        datatypes.JSON     `json:"arch_bindings,omitempty"`
	ArchCreateSpec      datatypes.JSON     `json:"arch_create_spec,omitempty"`
	BenchRepoID         *uint              `json:"bench_repo_id,omitempty"`
	BoundArchElementIDs datatypes.JSON     `json:"bound_arch_element_ids,omitempty"`
	ProvisionStatus     string             `gorm:"size:20;default:''" json:"provision_status"` // "" | "running" | "completed" | "partial_failed"
	ProvisionError      string             `gorm:"type:text" json:"provision_error,omitempty"`
	Reason              string             `gorm:"type:text" json:"reason"`
	Status              string             `gorm:"size:20;default:'pending'" json:"status"` // "pending", "approving", "approved", "rejected", "withdrawn"
	ApproverID          *uint              `json:"approver_id"`
	Approver            *User              `gorm:"foreignKey:ApproverID" json:"approver,omitempty"`
	ApprovalComment     string             `gorm:"type:text" json:"approval_comment"`
	CanReview           bool               `gorm:"-" json:"can_review"`
	CanWithdraw         bool               `gorm:"-" json:"can_withdraw"`
	CanRetryProvision   bool               `gorm:"-" json:"can_retry_provision"`
	CreatedAt           time.Time          `json:"created_at"`
	UpdatedAt           time.Time          `json:"updated_at"`
}

func (ManagedRepoApproval) TableName() string {
	return "managed_repo_approvals"
}

// ApprovalReviewer 独立审核人员配置表（与系统 admin 角色解耦）
type ApprovalReviewer struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	UserID       uint      `gorm:"not null;uniqueIndex:idx_reviewer_scope" json:"user_id"`
	User         *User     `gorm:"foreignKey:UserID" json:"user,omitempty"`
	ApprovalType string    `gorm:"size:30;not null;default:'all';uniqueIndex:idx_reviewer_scope" json:"approval_type"` // "all" | "repo_create" | "protected_branch"
	ScopeType    string    `gorm:"size:30;not null;default:'global';uniqueIndex:idx_reviewer_scope" json:"scope_type"` // "global" | "product" | "subsystem" | "managed_group"
	ScopeID      uint      `gorm:"not null;default:0;uniqueIndex:idx_reviewer_scope" json:"scope_id"`
	ScopeName    string    `gorm:"-" json:"scope_name,omitempty"`
	IsActive     bool      `gorm:"default:true;index" json:"is_active"`
	Remark       string    `gorm:"size:255;default:''" json:"remark"`
	CreatedBy    uint      `json:"created_by"`
	Creator      *User     `gorm:"foreignKey:CreatedBy" json:"creator,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (ApprovalReviewer) TableName() string {
	return "pipeline_approval_reviewers"
}

// ManagedBatchBranchLog 跨仓特性分支批量拉起记录表
type ManagedBatchBranchLog struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	BatchID     string         `gorm:"size:64;index" json:"batch_id"`
	FeatureName string         `gorm:"size:150;not null" json:"feature_name"`
	BaseBranch  string         `gorm:"size:100;default:'master'" json:"base_branch"`
	CreatorID   uint           `json:"creator_id"`
	Creator     User           `gorm:"foreignKey:CreatorID" json:"creator"`
	RepoIDs     datatypes.JSON `json:"repo_ids"` // 选中的仓库 ID 列表
	Results     datatypes.JSON `json:"results"`  // 各仓拉起结果 JSON 映射
	Description string         `gorm:"type:text" json:"description"`
	CreatedAt   time.Time      `json:"created_at"`
}

func (ManagedBatchBranchLog) TableName() string {
	return "managed_batch_branch_logs"
}

// ManagedProtectedBranchRule 保护分支规则配置表
type ManagedProtectedBranchRule struct {
	ID                  uint              `gorm:"primaryKey" json:"id"`
	ManagedRepositoryID uint              `gorm:"index;not null" json:"managed_repository_id"`
	Repo                ManagedRepository `gorm:"foreignKey:ManagedRepositoryID" json:"repo"`
	BranchPattern       string            `gorm:"size:120;not null" json:"branch_pattern"` // 如 "master", "release/*"
	AllowForcePush      bool              `gorm:"default:false" json:"allow_force_push"`
	RequireMrAudit      bool              `gorm:"default:true" json:"require_mr_audit"`
	CreatorID           uint              `json:"creator_id"`
	CreatedAt           time.Time         `json:"created_at"`
}

func (ManagedProtectedBranchRule) TableName() string {
	return "managed_protected_branch_rules"
}
