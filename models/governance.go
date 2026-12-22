package models

import (
	"time"

	"gorm.io/datatypes"
)

// 治理每日快照作用域常量
const (
	GovernanceScopeGlobal       = "global"
	GovernanceScopeDepartment   = "department"
	GovernanceScopeManagedGroup = "managed_group"
)

// 站内通知类别与严重度常量
const (
	NotificationCategoryBranchClaim       = "branch_claim"
	NotificationCategoryBranchOverdue     = "branch_overdue"
	NotificationCategoryExemptionExpiring = "exemption_expiring"
	NotificationCategoryRepoArchive       = "repo_archive"

	NotificationSeverityInfo     = "info"
	NotificationSeverityWarning  = "warning"
	NotificationSeverityCritical = "critical"

	WebhookStatusSkipped = "skipped"
	WebhookStatusSent    = "sent"
	WebhookStatusFailed  = "failed"
)

// 批量分支清理任务及明细状态常量
const (
	BranchCleanupJobPending       = "pending"
	BranchCleanupJobRunning       = "running"
	BranchCleanupJobCompleted     = "completed"
	BranchCleanupJobPartialFailed = "partial_failed"
	BranchCleanupJobFailed        = "failed"
	BranchCleanupJobCancelled     = "cancelled"

	BranchCleanupItemPending  = "pending"
	BranchCleanupItemDeleted  = "deleted"
	BranchCleanupItemFailed   = "failed"
	BranchCleanupItemRestored = "restored"
	BranchCleanupItemSkipped  = "skipped"
)

// 未合并分支认领状态常量
const (
	BranchClaimUnclaimed        = "unclaimed"
	BranchClaimClaimed          = "claimed"
	BranchClaimOverdue          = "overdue"
	BranchClaimCleanupCandidate = "cleanup_candidate"
	BranchClaimResolved         = "resolved"
)

// GovernanceDailySnapshot 按日固化的治理汇总指标快照（供 R6 趋势图与周环比使用）
type GovernanceDailySnapshot struct {
	ID                    uint      `gorm:"primaryKey" json:"id"`
	SnapshotDate          string    `gorm:"size:10;not null;uniqueIndex:idx_gov_snap_date_scope" json:"snapshot_date"` // YYYY-MM-DD
	ScopeType             string    `gorm:"size:20;not null;uniqueIndex:idx_gov_snap_date_scope" json:"scope_type"`    // global | department | managed_group
	ScopeID               uint      `gorm:"not null;default:0;uniqueIndex:idx_gov_snap_date_scope" json:"scope_id"`
	ScopeName             string    `gorm:"size:200;not null;default:''" json:"scope_name"`
	TotalRepos            int       `gorm:"not null;default:0" json:"total_repos"`
	ActiveRepos           int       `gorm:"not null;default:0" json:"active_repos"`
	ArchivedRepos         int       `gorm:"not null;default:0" json:"archived_repos"`
	ArchBoundRepos        int       `gorm:"not null;default:0" json:"arch_bound_repos"`
	CIConnectedRepos      int       `gorm:"not null;default:0" json:"ci_connected_repos"`
	ExemptRepos           int       `gorm:"not null;default:0" json:"exempt_repos"`
	ArchiveCandidateRepos int       `gorm:"not null;default:0" json:"archive_candidate_repos"`
	BindRequiredRepos     int       `gorm:"not null;default:0" json:"bind_required_repos"`
	PendingRefreshRepos   int       `gorm:"not null;default:0" json:"pending_refresh_repos"`
	TotalBranches         int       `gorm:"not null;default:0" json:"total_branches"`
	StaleUnmergedBranches int       `gorm:"not null;default:0" json:"stale_unmerged_branches"`
	StaleMergedBranches   int       `gorm:"not null;default:0" json:"stale_merged_branches"`
	ComplianceReportCount int       `gorm:"not null;default:0" json:"compliance_report_count"`
	ComplianceAvgScore    float64   `gorm:"not null;default:0" json:"compliance_avg_score"`
	ComplianceABCount     int       `gorm:"not null;default:0" json:"compliance_ab_count"`
	ActiveExemptions      int       `gorm:"not null;default:0" json:"active_exemptions"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

func (GovernanceDailySnapshot) TableName() string {
	return "pipeline_governance_daily_snapshots"
}

// Notification 平台轻量化站内通知记录（支持幂等 DedupeKey 与外部 Webhook 投递状态跟踪）
type Notification struct {
	ID            uint       `gorm:"primaryKey" json:"id"`
	RecipientID   uint       `gorm:"index:idx_notif_recipient_read;not null" json:"recipient_id"`
	Category      string     `gorm:"size:40;index;not null" json:"category"`
	Severity      string     `gorm:"size:20;not null;default:'info'" json:"severity"`
	Title         string     `gorm:"size:255;not null" json:"title"`
	Content       string     `gorm:"type:text;not null" json:"content"`
	LinkPath      string     `gorm:"size:255;default:''" json:"link_path"`
	ResourceType  string     `gorm:"size:60;default:''" json:"resource_type"`
	ResourceID    string     `gorm:"size:80;default:''" json:"resource_id"`
	DedupeKey     *string    `gorm:"size:180;uniqueIndex" json:"dedupe_key,omitempty"`
	IsRead        bool       `gorm:"index:idx_notif_recipient_read;not null;default:false" json:"is_read"`
	ReadAt        *time.Time `json:"read_at,omitempty"`
	WebhookStatus string     `gorm:"size:20;not null;default:'skipped'" json:"webhook_status"`
	WebhookError  string     `gorm:"type:text;default:''" json:"webhook_error,omitempty"`
	CreatedAt     time.Time  `gorm:"index" json:"created_at"`
}

func (Notification) TableName() string {
	return "pipeline_notifications"
}

// BranchCleanupJob 跨仓批量分支清理异步任务单
type BranchCleanupJob struct {
	ID                uint           `gorm:"primaryKey" json:"id"`
	OperatorID        uint           `gorm:"not null" json:"operator_id"`
	OperatorName      string         `gorm:"size:100;not null;default:''" json:"operator_name"`
	Status            string         `gorm:"size:20;index;not null;default:'pending'" json:"status"`
	FilterSnapshot    datatypes.JSON `gorm:"type:jsonb" json:"filter_snapshot"`
	TotalBranches     int            `gorm:"not null;default:0" json:"total_branches"`
	CompletedBranches int            `gorm:"not null;default:0" json:"completed_branches"`
	SuccessCount      int            `gorm:"not null;default:0" json:"success_count"`
	FailCount         int            `gorm:"not null;default:0" json:"fail_count"`
	ErrorMessage      string         `gorm:"type:text;default:''" json:"error_message"`
	StartedAt         *time.Time     `json:"started_at,omitempty"`
	FinishedAt        *time.Time     `json:"finished_at,omitempty"`
	CreatedAt         time.Time      `gorm:"index" json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}

func (BranchCleanupJob) TableName() string {
	return "pipeline_branch_cleanup_jobs"
}

// BranchCleanupItem 跨仓批量分支清理逐分支快照与执行状态明细
type BranchCleanupItem struct {
	ID                  uint       `gorm:"primaryKey" json:"id"`
	JobID               uint       `gorm:"index;not null" json:"job_id"`
	ManagedRepositoryID uint       `gorm:"index;not null" json:"managed_repository_id"`
	RepoName            string     `gorm:"size:255;not null;default:''" json:"repo_name"`
	RepoURL             string     `gorm:"-" json:"repo_url,omitempty"`
	BranchName          string     `gorm:"size:255;not null" json:"branch_name"`
	CommitHash          string     `gorm:"size:64;not null;default:''" json:"commit_hash"`
	LastAuthor          string     `gorm:"size:100;default:''" json:"last_author"`
	LastAuthorEmail     string     `gorm:"size:180;default:''" json:"last_author_email"`
	LastCommitTime      time.Time  `json:"last_commit_time"`
	Status              string     `gorm:"size:20;index;not null;default:'pending'" json:"status"`
	ErrorMessage        string     `gorm:"type:text;default:''" json:"error_message"`
	ExecutedAt          *time.Time `json:"executed_at,omitempty"`
	RestoredAt          *time.Time `json:"restored_at,omitempty"`
	RestoredBy          *uint      `json:"restored_by,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func (BranchCleanupItem) TableName() string {
	return "pipeline_branch_cleanup_items"
}

// BranchClaim 未合并僵死分支认领与超期升级台账
type BranchClaim struct {
	ID                  uint       `gorm:"primaryKey" json:"id"`
	ManagedRepositoryID uint       `gorm:"uniqueIndex:idx_branch_claim_repo_branch;not null" json:"managed_repository_id"`
	RepoName            string     `gorm:"size:255;not null;default:''" json:"repo_name"`
	RepoURL             string     `gorm:"-" json:"repo_url,omitempty"`
	BranchName          string     `gorm:"size:255;uniqueIndex:idx_branch_claim_repo_branch;not null" json:"branch_name"`
	ClaimToken          string     `gorm:"size:64;uniqueIndex;not null" json:"claim_token"`
	LastCommitHash      string     `gorm:"size:64;default:''" json:"last_commit_hash"`
	LastCommitTime      time.Time  `gorm:"index" json:"last_commit_time"`
	LastAuthor          string     `gorm:"size:100;default:''" json:"last_author"`
	LastAuthorEmail     string     `gorm:"size:180;default:''" json:"last_author_email"`
	NotifiedUserID      *uint      `gorm:"index" json:"notified_user_id,omitempty"`
	ClaimantID          *uint      `gorm:"index" json:"claimant_id,omitempty"`
	Claimant            *User      `gorm:"foreignKey:ClaimantID" json:"claimant,omitempty"`
	Status              string     `gorm:"size:30;index;not null;default:'unclaimed'" json:"status"`
	ExpectedAction      string     `gorm:"size:20;default:''" json:"expected_action"` // merge | delete | keep
	ExpectedDeadline    *time.Time `gorm:"index" json:"expected_deadline,omitempty"`
	Reason              string     `gorm:"type:text;default:''" json:"reason"`
	EscalationLevel     int        `gorm:"not null;default:0" json:"escalation_level"` // 0:未升级 1:Owner/认领人提醒 2:部门负责人升级
	LastNotifiedAt      *time.Time `json:"last_notified_at,omitempty"`
	ClaimedAt           *time.Time `json:"claimed_at,omitempty"`
	ResolvedAt          *time.Time `json:"resolved_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func (BranchClaim) TableName() string {
	return "pipeline_branch_claims"
}
