package models

import (
	"time"

	"gorm.io/datatypes"
)

// ManagedGroup 新系统独立的嵌套组表
type ManagedGroup struct {
	ID        uint          `gorm:"primaryKey" json:"id"`                                      // 对应托管平台的 Group ID
	Name      string        `gorm:"size:100;not null;default:''" json:"name"`                  // 组名称
	Path      string        `gorm:"size:100;index;not null;default:''" json:"path"`            // 组相对路径
	FullPath  string        `gorm:"size:255;uniqueIndex;not null;default:''" json:"full_path"` // 组完整路径，如 "tech/infra"
	ParentID  *uint         `gorm:"index" json:"parent_id"`                                    // 父组 ID (空代表根组)
	Parent    *ManagedGroup `gorm:"foreignKey:ParentID" json:"-"`
	SyncedAt  *time.Time    `json:"synced_at"`                      // 最后的同步时间 (nil代表未同步)
	IsHidden  bool          `gorm:"default:false" json:"is_hidden"` // 是否被隐藏/屏蔽管理
	CreatedAt time.Time     `json:"created_at"`
}

func (ManagedGroup) TableName() string {
	return "managed_groups"
}

// ManagedRepository 新系统独立的被管代码仓表
type ManagedRepository struct {
	ID                 uint           `gorm:"primaryKey" json:"id"`                                                     // 对应托管平台的 Project ID
	ManagedGroupID     uint           `gorm:"index;uniqueIndex:idx_mg_repo;not null;default:0" json:"managed_group_id"` // 关联被管组
	ManagedGroup       ManagedGroup   `gorm:"foreignKey:ManagedGroupID" json:"group"`
	Name               string         `gorm:"uniqueIndex:idx_mg_repo;not null;default:''" json:"name"`
	SSHURL             string         `gorm:"not null;default:''" json:"ssh_url"` // SSH 克隆地址
	HTTPURL            string         `gorm:"default:''" json:"http_url"`         // HTTP 访问地址
	OwnerID            uint           `gorm:"index" json:"owner_id"`              // 负责人 ID (系统 User)
	Owner              *User          `gorm:"foreignKey:OwnerID" json:"owner,omitempty"`
	DepartmentID       *uint          `gorm:"index" json:"department_id,omitempty"`
	Department         *Department    `gorm:"foreignKey:DepartmentID" json:"department,omitempty"`
	SubsystemID        *uint          `gorm:"index" json:"subsystem_id,omitempty"`
	Subsystem          *Subsystem     `gorm:"foreignKey:SubsystemID" json:"subsystem,omitempty"`
	Language           string         `gorm:"size:50;default:''" json:"language"`
	MachineType        string         `gorm:"size:255;default:''" json:"machine_type"`
	Tags               string         `gorm:"size:255;default:''" json:"tags"`
	Description        string         `gorm:"type:text" json:"description"`
	DefaultBranch      string         `gorm:"size:50;default:'master'" json:"default_branch"`
	IsActive           bool           `gorm:"default:true" json:"is_active"`
	IsArchived         bool           `gorm:"default:false;index" json:"is_archived"` // 是否已被归档 (归档时 IsActive=false, IsHidden=true)
	IsHidden           bool           `gorm:"default:false;index" json:"is_hidden"`   // 是否已被隐藏
	WebhookRegistered  bool           `gorm:"default:false" json:"webhook_registered"`
	BranchCount        int            `gorm:"default:0" json:"branch_count"`         // 仓库分支总数
	ActiveCount        int            `gorm:"default:0" json:"active_count"`         // 活跃分支数
	StaleUnmergedCount int            `gorm:"default:0" json:"stale_unmerged_count"` // 未合并僵尸分支数
	StaleMergedCount   int            `gorm:"default:0" json:"stale_merged_count"`   // 已合并待清理分支数
	LastCommitTime     *time.Time     `json:"last_commit_time"`                      // 所有分支中最新的提交时间
	RelatedMembers     datatypes.JSON `json:"related_members"`                       // 抄送/相关人员列表
	SyncToBench        bool           `gorm:"default:false;index" json:"sync_to_bench"`
	BenchSyncStatus    string         `gorm:"size:20;default:''" json:"bench_sync_status"` // "" | "synced" | "failed"
	BenchSyncError     string         `gorm:"type:text" json:"bench_sync_error,omitempty"`
	BenchSyncedAt      *time.Time     `json:"bench_synced_at,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
}

func (ManagedRepository) TableName() string {
	return "managed_repositories"
}

// ManagedMemberAccess 本地存储的成员/群组权限设置记录表
type ManagedMemberAccess struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	SourceType    string    `gorm:"size:20;index:idx_mma_source;index:idx_mma_lookup"`                      // "group" 或 "repository"
	SourceID      uint      `gorm:"index:idx_mma_source;index:idx_mma_lookup"`                              // 对应 ManagedGroupID 或 ManagedRepositoryID
	PrincipalType string    `gorm:"size:20;index:idx_mma_lookup;not null;default:''" json:"principal_type"` // 授权主体类型: "user" 或 "user_group"
	PrincipalID   uint      `gorm:"index;index:idx_mma_lookup;not null;default:0" json:"principal_id"`      // 对应的 User ID 或 外部 UserGroup ID
	PrincipalName string    `gorm:"size:100;default:''" json:"principal_name"`                              // 展示名缓存
	AccessLevel   int       `gorm:"not null;default:0" json:"access_level"`                                 // 权限等级: 10(Reporter), 30(Developer), 50(Owner)
	SyncStatus    string    `gorm:"size:20;default:'pending'" json:"sync_status"`                           // "pending" | "synced" | "failed"
	SyncError     string    `gorm:"type:text" json:"sync_error,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (ManagedMemberAccess) TableName() string {
	return "managed_member_accesses"
}

// ManagedBranchMonitor 本地非活动分支监控表
type ManagedBranchMonitor struct {
	ID                  uint      `gorm:"primaryKey" json:"id"`
	ManagedRepositoryID uint      `gorm:"index;index:idx_mbm_repo_status;not null;default:0" json:"managed_repository_id"`
	BranchName          string    `gorm:"size:120;index;not null;default:''" json:"branch_name"`
	LastCommitHash      string    `gorm:"size:60" json:"last_commit_hash"`
	LastCommitTime      time.Time `gorm:"index" json:"last_commit_time"`
	LastAuthor          string    `gorm:"size:100" json:"last_author"`
	LastAuthorEmail     string    `gorm:"size:180;default:''" json:"last_author_email"`
	IsMerged            bool      `gorm:"index" json:"is_merged"`
	IsProtected         bool      `gorm:"index" json:"is_protected"`
	Status              string    `gorm:"size:20;index:idx_mbm_repo_status" json:"status"` // "active" | "merged_stale" | "unmerged_stale"
	UpdatedAt           time.Time `json:"updated_at"`
}

func (ManagedBranchMonitor) TableName() string {
	return "managed_branch_monitors"
}
