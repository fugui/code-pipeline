package models

import (
	"time"

	"gorm.io/datatypes"
)

// 合规检查结果四态常量
const (
	ComplianceStatusPassed   = "passed"
	ComplianceStatusFailed   = "failed"
	ComplianceStatusUnknown  = "unknown"
	ComplianceStatusExempted = "exempted"
)

// 合规规则可修复性与风险等级常量
const (
	RemediationTypeAuto   = "auto"
	RemediationTypeGuided = "guided"
	RemediationTypeManual = "manual"

	RiskLevelSafe     = "safe"
	RiskLevelBlocking = "blocking"
	RiskLevelHighRisk = "high_risk"
)

// 异步合规巡检任务状态与触发类型常量
const (
	AuditJobStatusPending   = "pending"
	AuditJobStatusRunning   = "running"
	AuditJobStatusCompleted = "completed"
	AuditJobStatusFailed    = "failed"
	AuditJobStatusCancelled = "cancelled"

	AuditJobTriggerManual    = "manual"
	AuditJobTriggerScheduled = "scheduled"
)

// ComplianceBaseline 合规基线模板
type ComplianceBaseline struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	Name        string         `gorm:"size:100;uniqueIndex;not null;default:''" json:"name"`
	Description string         `gorm:"type:text" json:"description"`
	IsDefault   bool           `gorm:"default:false;index" json:"is_default"` // 是否为系统默认模板，新纳管仓自动应用
	Rules       datatypes.JSON `gorm:"type:text" json:"rules"`                // 检查规则集 JSON ([]ComplianceRule)
	GroupIDs    datatypes.JSON `gorm:"type:text" json:"group_ids"`            // 绑定的 Group ID 列表 ([]uint)
	CreatorID   uint           `json:"creator_id"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

func (ComplianceBaseline) TableName() string {
	return "compliance_baselines"
}

// ComplianceRule 合规检查规则（序列化为 JSON 存储在 ComplianceBaseline.Rules 中）
type ComplianceRule struct {
	Dimension string `json:"dimension"` // 维度: global_config / branch_protection / engineering / ownership / branch_hygiene / permission
	CheckKey  string `json:"check_key"` // 检查项标识
	Label     string `json:"label"`     // 检查项中文名
	Severity  string `json:"severity"`  // 严重度: critical / important / suggestion
	Enabled   bool   `json:"enabled"`   // 是否启用
	Threshold int    `json:"threshold"` // 阈值参数（如僵死分支数上限），0 表示不适用
}

// RepoComplianceReport 仓库合规报告快照
type RepoComplianceReport struct {
	ID                  uint                `gorm:"primaryKey" json:"id"`
	ManagedRepositoryID uint                `gorm:"index;not null" json:"managed_repository_id"`
	Repo                ManagedRepository   `gorm:"foreignKey:ManagedRepositoryID" json:"repo,omitempty"`
	BaselineID          uint                `gorm:"index;not null" json:"baseline_id"`
	Baseline            *ComplianceBaseline `gorm:"foreignKey:BaselineID" json:"baseline,omitempty"`
	Score               int                 `gorm:"default:0" json:"score"`          // 合规总分 0-100
	Grade               string              `gorm:"size:2;default:'D'" json:"grade"` // A / B / C / D
	TotalChecks         int                 `gorm:"default:0" json:"total_checks"`
	PassedChecks        int                 `gorm:"default:0" json:"passed_checks"`
	FailedChecks        int                 `gorm:"default:0" json:"failed_checks"`
	UnknownChecks       int                 `gorm:"default:0" json:"unknown_checks"`
	ExemptedChecks      int                 `gorm:"default:0" json:"exempted_checks"`
	IsLatest            bool                `gorm:"default:true;index" json:"is_latest"`
	SnapshotDate        string              `gorm:"size:10;default:'';index" json:"snapshot_date"` // 按日快照日期 (YYYY-MM-DD)
	Details             datatypes.JSON      `gorm:"type:text" json:"details"`                      // 各检查项详细结果 ([]ComplianceCheckResult)
	AuditedAt           time.Time           `gorm:"index" json:"audited_at"`
	CreatedAt           time.Time           `json:"created_at"`
}

func (RepoComplianceReport) TableName() string {
	return "repo_compliance_reports"
}

// ComplianceCheckResult 单个检查项的执行结果（序列化为 JSON 存储在 RepoComplianceReport.Details 中）
type ComplianceCheckResult struct {
	CheckKey        string `json:"check_key"`
	Dimension       string `json:"dimension"`
	Label           string `json:"label"`
	Severity        string `json:"severity"`
	Status          string `json:"status"`         // passed | failed | unknown | exempted
	Passed          bool   `json:"passed"`         // 兼容字段：仅 passed/exempted 时为 true
	CurrentValue    string `json:"current_value"`  // 当前值，如 "stale_unmerged_count: 12"
	ExpectedValue   string `json:"expected_value"` // 期望值，如 "≤ 5"
	ErrorReason     string `json:"error_reason"`
	RemediationType string `json:"remediation_type"` // auto | guided | manual
	RiskLevel       string `json:"risk_level"`       // safe | blocking | high_risk
	ExemptionID     *uint  `json:"exemption_id,omitempty"`
}

// ComplianceAuditJob 异步全量合规巡检任务记录
type ComplianceAuditJob struct {
	ID             uint       `gorm:"primaryKey" json:"id"`
	TriggerType    string     `gorm:"size:20;not null;default:'manual'" json:"trigger_type"`                             // manual | scheduled
	TriggeredBy    uint       `gorm:"not null;default:0" json:"triggered_by"`                                            // 触发人 ID（定时任务为 0）
	Status         string     `gorm:"size:20;not null;default:'pending';index:idx_comp_audit_jobs_status" json:"status"` // pending | running | completed | failed | cancelled
	TotalRepos     int        `gorm:"not null;default:0" json:"total_repos"`
	CompletedRepos int        `gorm:"not null;default:0" json:"completed_repos"`
	SuccessCount   int        `gorm:"not null;default:0" json:"success_count"`
	FailCount      int        `gorm:"not null;default:0" json:"fail_count"`
	ErrorMessage   string     `gorm:"type:text;not null;default:''" json:"error_message"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	CreatedAt      time.Time  `gorm:"index:idx_comp_audit_jobs_status" json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (ComplianceAuditJob) TableName() string {
	return "pipeline_compliance_audit_jobs"
}

// 一键合格与回滚流水动作类型及状态常量
const (
	RemediationActionApply        = "apply"
	RemediationActionRollback     = "rollback"
	RemediationActionInitOnCreate = "init_on_create"

	RemediationStatusRunning       = "running"
	RemediationStatusSuccess       = "success"
	RemediationStatusPartialFailed = "partial_failed"
	RemediationStatusFailed        = "failed"
)

// RemediationItemResult 单条修复或回滚项的执行结果明细
type RemediationItemResult struct {
	CheckKey    string `json:"check_key"`
	Label       string `json:"label"`
	Status      string `json:"status"` // success | failed | skipped
	BeforeValue string `json:"before_value"`
	TargetValue string `json:"target_value"`
	ErrorCode   string `json:"error_code,omitempty"`
	ErrorReason string `json:"error_reason,omitempty"`
}

// ComplianceRemediationLog 一键合格下发与基于快照回滚的审计流水记录
type ComplianceRemediationLog struct {
	ID                  uint           `gorm:"primaryKey" json:"id"`
	ManagedRepositoryID uint           `gorm:"index:idx_comp_rem_logs_repo;not null" json:"managed_repository_id"`
	ActionType          string         `gorm:"size:20;not null;default:'apply'" json:"action_type"` // apply | rollback | init_on_create
	RollbackFromID      *uint          `json:"rollback_from_id,omitempty"`
	OperatorID          uint           `gorm:"not null;default:0" json:"operator_id"`
	OperatorName        string         `gorm:"size:100;not null;default:''" json:"operator_name"`
	Status              string         `gorm:"size:20;not null;default:'running'" json:"status"` // running | success | partial_failed | failed
	ExecIdentity        string         `gorm:"size:64;not null;default:''" json:"exec_identity"` // CodeHub 调用身份：user:<id>(source) 或 service [fallback 原因]
	SelectedKeys        datatypes.JSON `gorm:"type:jsonb" json:"selected_keys"`
	BeforeSnapshot      datatypes.JSON `gorm:"type:jsonb" json:"before_snapshot"`
	AfterSnapshot       datatypes.JSON `gorm:"type:jsonb" json:"after_snapshot"`
	ItemResults         datatypes.JSON `gorm:"type:jsonb" json:"item_results"`
	ReportIDAfter       *uint          `json:"report_id_after,omitempty"`
	CreatedAt           time.Time      `gorm:"index:idx_comp_rem_logs_repo" json:"created_at"`
	FinishedAt          *time.Time     `json:"finished_at,omitempty"`
}

func (ComplianceRemediationLog) TableName() string {
	return "pipeline_compliance_remediation_logs"
}

// 合规豁免单状态常量
const (
	ExemptionStatusPending  = "pending"
	ExemptionStatusApproved = "approved"
	ExemptionStatusRejected = "rejected"
	ExemptionStatusExpired  = "expired"
	ExemptionStatusRevoked  = "revoked"
)

// ComplianceExemption 单仓规则豁免审批记录（支持有效期自动失效与撤销）
type ComplianceExemption struct {
	ID                  uint      `gorm:"primaryKey" json:"id"`
	ManagedRepositoryID uint      `gorm:"index:idx_comp_exemptions_lookup;not null" json:"managed_repository_id"`
	CheckKey            string    `gorm:"size:80;index:idx_comp_exemptions_lookup;not null" json:"check_key"`
	Reason              string    `gorm:"type:text;not null" json:"reason"`
	ApplicantID         uint      `gorm:"not null" json:"applicant_id"`
	ApproverID          *uint     `json:"approver_id,omitempty"`
	Status              string    `gorm:"size:20;index:idx_comp_exemptions_lookup;not null;default:'approved'" json:"status"`
	ExpiresAt           time.Time `gorm:"not null" json:"expires_at"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

func (ComplianceExemption) TableName() string {
	return "pipeline_compliance_exemptions"
}
