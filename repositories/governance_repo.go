package repositories

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"code-pipeline/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// NotificationFilter 定义站内通知分页查询条件
type NotificationFilter struct {
	RecipientID uint
	UnreadOnly  bool
	Category    string
	Page        int
	PageSize    int
}

// BranchClaimFilter 定义未合并分支认领台账查询条件
type BranchClaimFilter struct {
	Status     string
	RepoID     *uint
	ClaimantID *uint
	ClaimToken string
	Search     string
	Statuses   []string
}

// GovernanceRepository 定义代码仓治理专项的数据访问契约
type GovernanceRepository interface {
	// 每日治理汇总快照
	UpsertDailySnapshot(ctx context.Context, snap *models.GovernanceDailySnapshot) error
	ListDailySnapshots(ctx context.Context, scopeType string, scopeID uint, sinceDate string) ([]models.GovernanceDailySnapshot, error)
	FindLatestSnapshotOnOrBefore(ctx context.Context, scopeType string, targetDate string) (map[uint]models.GovernanceDailySnapshot, error)
	CleanupOldDailySnapshots(ctx context.Context, retentionDays int) (int64, error)

	// 站内通知
	CreateNotification(ctx context.Context, n *models.Notification) (bool, error)
	UpdateNotificationWebhook(ctx context.Context, id uint, status, errMsg string) error
	ListNotifications(ctx context.Context, filter NotificationFilter) ([]models.Notification, int64, error)
	CountUnreadNotifications(ctx context.Context, recipientID uint) (int64, error)
	MarkNotificationRead(ctx context.Context, recipientID, id uint, readAt time.Time) (*models.Notification, error)
	MarkAllNotificationsRead(ctx context.Context, recipientID uint, readAt time.Time) (int64, error)

	// 跨仓批量分支清理
	CreateCleanupJob(ctx context.Context, job *models.BranchCleanupJob, items []models.BranchCleanupItem) error
	FindCleanupJobByID(ctx context.Context, id uint) (*models.BranchCleanupJob, error)
	ListCleanupJobs(ctx context.Context, page, pageSize int) ([]models.BranchCleanupJob, int64, error)
	UpdateCleanupJobFields(ctx context.Context, id uint, updates map[string]interface{}) error
	CancelActiveCleanupJobs(ctx context.Context, reason string) (int64, error)
	ListCleanupItemsByJobID(ctx context.Context, jobID uint) ([]models.BranchCleanupItem, error)
	FindCleanupItemByID(ctx context.Context, itemID uint) (*models.BranchCleanupItem, error)
	UpdateCleanupItemFields(ctx context.Context, itemID uint, updates map[string]interface{}) error
	SumCleanedBranches(ctx context.Context) (int64, error)

	// 未合并分支认领与超期升级
	UpsertBranchClaim(ctx context.Context, claim *models.BranchClaim) (created bool, err error)
	FindBranchClaimByID(ctx context.Context, id uint) (*models.BranchClaim, error)
	FindBranchClaimByToken(ctx context.Context, token string) (*models.BranchClaim, error)
	FindBranchClaimByRepoBranch(ctx context.Context, repoID uint, branchName string) (*models.BranchClaim, error)
	ListBranchClaims(ctx context.Context, filter BranchClaimFilter) ([]models.BranchClaim, error)
	UpdateBranchClaimFields(ctx context.Context, id uint, updates map[string]interface{}) error

	// 治理看板与数据采集辅助查询
	CountExecutionSchemesByRepoIDs(ctx context.Context, repoIDs []uint) (map[uint]int, error)
	GetLatestBranchMonitorCutoff(ctx context.Context) (*time.Time, error)
	ListBranchMonitorsByStatuses(ctx context.Context, repoIDs []uint, statuses []string) ([]models.ManagedBranchMonitor, error)
	ListAllLatestComplianceReports(ctx context.Context) ([]models.RepoComplianceReport, error)
	ListApprovedExemptions(ctx context.Context) ([]models.ComplianceExemption, error)
	CountRemediationLogsSince(ctx context.Context, since time.Time) (int64, error)
}

// GormGovernanceRepository 为 GovernanceRepository 的 GORM 实现
type GormGovernanceRepository struct {
	db *gorm.DB
}

// NewGormGovernanceRepository 构造注入 *gorm.DB 的治理仓储
func NewGormGovernanceRepository(db *gorm.DB) *GormGovernanceRepository {
	return &GormGovernanceRepository{db: db}
}

func (r *GormGovernanceRepository) UpsertDailySnapshot(ctx context.Context, snap *models.GovernanceDailySnapshot) error {
	if snap == nil {
		return nil
	}
	now := time.Now()
	if snap.CreatedAt.IsZero() {
		snap.CreatedAt = now
	}
	snap.UpdatedAt = now
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "snapshot_date"},
				{Name: "scope_type"},
				{Name: "scope_id"},
			},
			DoUpdates: clause.AssignmentColumns([]string{
				"scope_name",
				"total_repos",
				"active_repos",
				"archived_repos",
				"arch_bound_repos",
				"ci_connected_repos",
				"exempt_repos",
				"archive_candidate_repos",
				"bind_required_repos",
				"pending_refresh_repos",
				"total_branches",
				"stale_unmerged_branches",
				"stale_merged_branches",
				"compliance_report_count",
				"compliance_avg_score",
				"compliance_ab_count",
				"active_exemptions",
				"updated_at",
			}),
		}).
		Create(snap).Error
}

func (r *GormGovernanceRepository) ListDailySnapshots(ctx context.Context, scopeType string, scopeID uint, sinceDate string) ([]models.GovernanceDailySnapshot, error) {
	query := r.db.WithContext(ctx).
		Model(&models.GovernanceDailySnapshot{}).
		Where("scope_type = ? AND scope_id = ?", scopeType, scopeID)
	if strings.TrimSpace(sinceDate) != "" {
		query = query.Where("snapshot_date >= ?", strings.TrimSpace(sinceDate))
	}
	var items []models.GovernanceDailySnapshot
	if err := query.Order("snapshot_date ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormGovernanceRepository) FindLatestSnapshotOnOrBefore(ctx context.Context, scopeType string, targetDate string) (map[uint]models.GovernanceDailySnapshot, error) {
	var all []models.GovernanceDailySnapshot
	if err := r.db.WithContext(ctx).
		Where("scope_type = ? AND snapshot_date <= ?", scopeType, targetDate).
		Order("snapshot_date DESC").
		Find(&all).Error; err != nil {
		return nil, err
	}
	out := make(map[uint]models.GovernanceDailySnapshot)
	for _, s := range all {
		if _, exists := out[s.ScopeID]; !exists {
			out[s.ScopeID] = s
		}
	}
	return out, nil
}

func (r *GormGovernanceRepository) CleanupOldDailySnapshots(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays).Format("2006-01-02")
	res := r.db.WithContext(ctx).
		Where("snapshot_date < ?", cutoff).
		Delete(&models.GovernanceDailySnapshot{})
	return res.RowsAffected, res.Error
}

func (r *GormGovernanceRepository) CreateNotification(ctx context.Context, n *models.Notification) (bool, error) {
	if n == nil {
		return false, nil
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = time.Now().UTC()
	}
	if strings.TrimSpace(n.WebhookStatus) == "" {
		n.WebhookStatus = models.WebhookStatusSkipped
	}
	if n.DedupeKey != nil {
		dk := strings.TrimSpace(*n.DedupeKey)
		if dk == "" {
			n.DedupeKey = nil
		} else {
			n.DedupeKey = &dk
		}
	}
	res := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "dedupe_key"}},
			DoNothing: true,
		}).
		Create(n)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *GormGovernanceRepository) UpdateNotificationWebhook(ctx context.Context, id uint, status, errMsg string) error {
	return r.db.WithContext(ctx).
		Model(&models.Notification{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"webhook_status": status,
			"webhook_error":  errMsg,
		}).Error
}

func (r *GormGovernanceRepository) ListNotifications(ctx context.Context, filter NotificationFilter) ([]models.Notification, int64, error) {
	page := filter.Page
	if page <= 0 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize <= 0 {
		pageSize = 25
	}
	if pageSize > 100 {
		pageSize = 100
	}

	query := r.db.WithContext(ctx).Model(&models.Notification{}).Where("recipient_id = ?", filter.RecipientID)
	if filter.UnreadOnly {
		query = query.Where("is_read = ?", false)
	}
	if cat := strings.TrimSpace(filter.Category); cat != "" {
		query = query.Where("category = ?", cat)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var items []models.Notification
	if err := query.Order("is_read ASC, created_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *GormGovernanceRepository) CountUnreadNotifications(ctx context.Context, recipientID uint) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&models.Notification{}).
		Where("recipient_id = ? AND is_read = ?", recipientID, false).
		Count(&count).Error
	return count, err
}

func (r *GormGovernanceRepository) MarkNotificationRead(ctx context.Context, recipientID, id uint, readAt time.Time) (*models.Notification, error) {
	var n models.Notification
	if err := r.db.WithContext(ctx).
		Where("id = ? AND recipient_id = ?", id, recipientID).
		First(&n).Error; err != nil {
		return nil, mapNotFound(err)
	}
	if !n.IsRead {
		if err := r.db.WithContext(ctx).
			Model(&n).
			Updates(map[string]interface{}{
				"is_read": true,
				"read_at": readAt,
			}).Error; err != nil {
			return nil, err
		}
		n.IsRead = true
		n.ReadAt = &readAt
	}
	return &n, nil
}

func (r *GormGovernanceRepository) MarkAllNotificationsRead(ctx context.Context, recipientID uint, readAt time.Time) (int64, error) {
	res := r.db.WithContext(ctx).
		Model(&models.Notification{}).
		Where("recipient_id = ? AND is_read = ?", recipientID, false).
		Updates(map[string]interface{}{
			"is_read": true,
			"read_at": readAt,
		})
	return res.RowsAffected, res.Error
}

func (r *GormGovernanceRepository) CreateCleanupJob(ctx context.Context, job *models.BranchCleanupJob, items []models.BranchCleanupItem) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(job).Error; err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		for i := range items {
			items[i].JobID = job.ID
		}
		return tx.CreateInBatches(items, 200).Error
	})
}

func (r *GormGovernanceRepository) FindCleanupJobByID(ctx context.Context, id uint) (*models.BranchCleanupJob, error) {
	var job models.BranchCleanupJob
	if err := r.db.WithContext(ctx).First(&job, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &job, nil
}

func (r *GormGovernanceRepository) ListCleanupJobs(ctx context.Context, page, pageSize int) ([]models.BranchCleanupJob, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 25
	}
	if pageSize > 100 {
		pageSize = 100
	}
	var total int64
	if err := r.db.WithContext(ctx).Model(&models.BranchCleanupJob{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []models.BranchCleanupJob
	if err := r.db.WithContext(ctx).
		Order("created_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *GormGovernanceRepository) UpdateCleanupJobFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.BranchCleanupJob{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormGovernanceRepository) CancelActiveCleanupJobs(ctx context.Context, reason string) (int64, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).
		Model(&models.BranchCleanupJob{}).
		Where("status IN ?", []string{models.BranchCleanupJobPending, models.BranchCleanupJobRunning}).
		Updates(map[string]interface{}{
			"status":        models.BranchCleanupJobCancelled,
			"error_message": reason,
			"finished_at":   now,
			"updated_at":    now,
		})
	return res.RowsAffected, res.Error
}

func (r *GormGovernanceRepository) ListCleanupItemsByJobID(ctx context.Context, jobID uint) ([]models.BranchCleanupItem, error) {
	var items []models.BranchCleanupItem
	if err := r.db.WithContext(ctx).
		Where("job_id = ?", jobID).
		Order("id ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormGovernanceRepository) FindCleanupItemByID(ctx context.Context, itemID uint) (*models.BranchCleanupItem, error) {
	var item models.BranchCleanupItem
	if err := r.db.WithContext(ctx).First(&item, itemID).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &item, nil
}

func (r *GormGovernanceRepository) UpdateCleanupItemFields(ctx context.Context, itemID uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.BranchCleanupItem{}).Where("id = ?", itemID).Updates(updates).Error
}

func (r *GormGovernanceRepository) SumCleanedBranches(ctx context.Context) (int64, error) {
	var total int64
	err := r.db.WithContext(ctx).
		Model(&models.BranchCleanupItem{}).
		Where("status = ?", models.BranchCleanupItemDeleted).
		Count(&total).Error
	return total, err
}

func (r *GormGovernanceRepository) UpsertBranchClaim(ctx context.Context, claim *models.BranchClaim) (bool, error) {
	if claim == nil {
		return false, nil
	}
	var existing models.BranchClaim
	err := r.db.WithContext(ctx).
		Where("managed_repository_id = ? AND branch_name = ?", claim.ManagedRepositoryID, claim.BranchName).
		First(&existing).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, err
		}
		if createErr := r.db.WithContext(ctx).Create(claim).Error; createErr != nil {
			return false, createErr
		}
		return true, nil
	}

	updates := map[string]interface{}{
		"repo_name":         claim.RepoName,
		"last_commit_hash":  claim.LastCommitHash,
		"last_commit_time":  claim.LastCommitTime,
		"last_author":       claim.LastAuthor,
		"last_author_email": claim.LastAuthorEmail,
		"updated_at":        time.Now(),
	}
	if claim.NotifiedUserID != nil {
		updates["notified_user_id"] = claim.NotifiedUserID
	}
	if claim.LastNotifiedAt != nil {
		updates["last_notified_at"] = claim.LastNotifiedAt
	}
	// 若之前已被标记为 resolved 但同名僵尸分支再次出现，重新激活为 unclaimed
	if existing.Status == models.BranchClaimResolved && claim.Status != "" {
		updates["status"] = claim.Status
		updates["resolved_at"] = nil
		updates["escalation_level"] = 0
	}
	if err := r.db.WithContext(ctx).Model(&existing).Updates(updates).Error; err != nil {
		return false, err
	}
	*claim = existing
	if s, ok := updates["status"].(string); ok {
		claim.Status = s
	}
	return false, nil
}

func (r *GormGovernanceRepository) FindBranchClaimByID(ctx context.Context, id uint) (*models.BranchClaim, error) {
	var item models.BranchClaim
	if err := r.db.WithContext(ctx).Preload("Claimant").First(&item, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &item, nil
}

func (r *GormGovernanceRepository) FindBranchClaimByToken(ctx context.Context, token string) (*models.BranchClaim, error) {
	var item models.BranchClaim
	if err := r.db.WithContext(ctx).Preload("Claimant").Where("claim_token = ?", strings.TrimSpace(token)).First(&item).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &item, nil
}

func (r *GormGovernanceRepository) FindBranchClaimByRepoBranch(ctx context.Context, repoID uint, branchName string) (*models.BranchClaim, error) {
	var item models.BranchClaim
	if err := r.db.WithContext(ctx).
		Preload("Claimant").
		Where("managed_repository_id = ? AND branch_name = ?", repoID, branchName).
		First(&item).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &item, nil
}

func (r *GormGovernanceRepository) ListBranchClaims(ctx context.Context, filter BranchClaimFilter) ([]models.BranchClaim, error) {
	query := r.db.WithContext(ctx).Preload("Claimant").Model(&models.BranchClaim{})
	if len(filter.Statuses) > 0 {
		query = query.Where("status IN ?", filter.Statuses)
	} else if st := strings.TrimSpace(filter.Status); st != "" && st != "all" {
		query = query.Where("status = ?", st)
	}
	if filter.RepoID != nil && *filter.RepoID > 0 {
		query = query.Where("managed_repository_id = ?", *filter.RepoID)
	}
	if filter.ClaimantID != nil && *filter.ClaimantID > 0 {
		query = query.Where("(claimant_id = ? OR (claimant_id IS NULL AND notified_user_id = ?))", *filter.ClaimantID, *filter.ClaimantID)
	}
	if tk := strings.TrimSpace(filter.ClaimToken); tk != "" {
		query = query.Where("claim_token = ?", tk)
	}
	if s := strings.TrimSpace(filter.Search); s != "" {
		like := "%" + s + "%"
		query = query.Where("(repo_name ILIKE ? OR branch_name ILIKE ? OR last_author ILIKE ? OR last_author_email ILIKE ?)", like, like, like, like)
	}

	var items []models.BranchClaim
	if err := query.Order("updated_at DESC, id DESC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormGovernanceRepository) UpdateBranchClaimFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.BranchClaim{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormGovernanceRepository) CountExecutionSchemesByRepoIDs(ctx context.Context, repoIDs []uint) (map[uint]int, error) {
	out := make(map[uint]int)
	if len(repoIDs) == 0 || !r.db.WithContext(ctx).Migrator().HasTable(&models.ExecutionScheme{}) {
		return out, nil
	}
	type row struct {
		RepositoryID uint
		Cnt          int
	}
	var rows []row
	if err := r.db.WithContext(ctx).
		Model(&models.ExecutionScheme{}).
		Select("repository_id, COUNT(*) AS cnt").
		Where("repository_id IN ?", repoIDs).
		Group("repository_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, item := range rows {
		out[item.RepositoryID] = item.Cnt
	}
	return out, nil
}

func (r *GormGovernanceRepository) GetLatestBranchMonitorCutoff(ctx context.Context) (*time.Time, error) {
	var cutoff sql.NullTime
	if err := r.db.WithContext(ctx).
		Model(&models.ManagedBranchMonitor{}).
		Select("MAX(updated_at)").
		Scan(&cutoff).Error; err != nil {
		return nil, err
	}
	if !cutoff.Valid {
		return nil, nil
	}
	t := cutoff.Time
	return &t, nil
}

func (r *GormGovernanceRepository) ListBranchMonitorsByStatuses(ctx context.Context, repoIDs []uint, statuses []string) ([]models.ManagedBranchMonitor, error) {
	query := r.db.WithContext(ctx).Model(&models.ManagedBranchMonitor{})
	if len(repoIDs) > 0 {
		query = query.Where("managed_repository_id IN ?", repoIDs)
	}
	if len(statuses) > 0 {
		query = query.Where("status IN ?", statuses)
	}
	var items []models.ManagedBranchMonitor
	if err := query.Order("managed_repository_id ASC, last_commit_time ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormGovernanceRepository) ListAllLatestComplianceReports(ctx context.Context) ([]models.RepoComplianceReport, error) {
	var reports []models.RepoComplianceReport
	if err := r.db.WithContext(ctx).
		Where("is_latest = ?", true).
		Find(&reports).Error; err != nil {
		return nil, err
	}
	return reports, nil
}

func (r *GormGovernanceRepository) ListApprovedExemptions(ctx context.Context) ([]models.ComplianceExemption, error) {
	var items []models.ComplianceExemption
	if err := r.db.WithContext(ctx).
		Where("status = ?", models.ExemptionStatusApproved).
		Order("expires_at ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormGovernanceRepository) CountRemediationLogsSince(ctx context.Context, since time.Time) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&models.ComplianceRemediationLog{}).
		Where("action_type = ? AND status IN ? AND created_at >= ?",
			models.RemediationActionApply,
			[]string{models.RemediationStatusSuccess, models.RemediationStatusPartialFailed},
			since).
		Count(&count).Error
	return count, err
}
