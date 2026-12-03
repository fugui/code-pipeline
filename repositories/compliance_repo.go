package repositories

import (
	"context"
	"errors"
	"strings"
	"time"

	"code-pipeline/models"

	"gorm.io/gorm"
)

// ComplianceReportListFilter 定义全域合规台账分页查询筛选条件
type ComplianceReportListFilter struct {
	Grade        string
	FailedKey    string
	DepartmentID *uint
	SubsystemID  *uint
	Page         int
	PageSize     int
}

// ComplianceDashboardCounts 定义合规大盘聚合统计数据
type ComplianceDashboardCounts struct {
	TotalReports int64
	GradeA       int64
	GradeB       int64
	GradeC       int64
	GradeD       int64
	AvgScore     float64
}

// ComplianceBottomItem 定义合规评分最低 Top5 排行项
type ComplianceBottomItem struct {
	RepoID   uint   `json:"repo_id"`
	RepoName string `json:"repo_name"`
	Score    int    `json:"score"`
	Grade    string `json:"grade"`
}

// ComplianceRepository 定义合规基线与合规报告访问契约
type ComplianceRepository interface {
	CountDefaultBaselines(ctx context.Context) (int64, error)
	FindDefaultBaseline(ctx context.Context) (*models.ComplianceBaseline, error)
	FindFirstBaseline(ctx context.Context) (*models.ComplianceBaseline, error)
	FindBaselineByID(ctx context.Context, id uint) (*models.ComplianceBaseline, error)
	ListBaselines(ctx context.Context) ([]models.ComplianceBaseline, error)
	CreateBaseline(ctx context.Context, baseline *models.ComplianceBaseline) error
	UpdateBaselineFields(ctx context.Context, id uint, updates map[string]interface{}) error
	ClearDefaultBaselines(ctx context.Context, excludeID uint) error
	DeleteBaseline(ctx context.Context, id uint) error

	ReplaceRepoReport(ctx context.Context, repoID uint, report *models.RepoComplianceReport) error
	DeleteReportsByRepoIDs(ctx context.Context, repoIDs []uint) error
	FindLatestReportByRepoID(ctx context.Context, repoID uint) (*models.RepoComplianceReport, error)
	ListLatestReports(ctx context.Context, filter ComplianceReportListFilter) ([]models.RepoComplianceReport, int64, error)
	ListHistoryByRepoID(ctx context.Context, repoID uint, days int) ([]models.RepoComplianceReport, error)
	CleanupOldSnapshots(ctx context.Context, retentionDays int) (int64, error)
	CreateAuditJob(ctx context.Context, job *models.ComplianceAuditJob) error
	FindAuditJobByID(ctx context.Context, id uint) (*models.ComplianceAuditJob, error)
	FindActiveAuditJob(ctx context.Context) (*models.ComplianceAuditJob, error)
	UpdateAuditJobFields(ctx context.Context, id uint, updates map[string]interface{}) error
	CancelActiveAuditJobs(ctx context.Context, reason string) (int64, error)
	CreateRemediationLog(ctx context.Context, entry *models.ComplianceRemediationLog) error
	UpdateRemediationLogFields(ctx context.Context, id uint, updates map[string]interface{}) error
	FindRemediationLogByID(ctx context.Context, id uint) (*models.ComplianceRemediationLog, error)
	ListRemediationLogsByRepoID(ctx context.Context, repoID uint, limit int) ([]models.ComplianceRemediationLog, error)
	FindPreviousSnapshotByRepoID(ctx context.Context, repoID uint, beforeSnapshotDate string) (*models.RepoComplianceReport, error)
	CreateExemption(ctx context.Context, entry *models.ComplianceExemption) error
	FindExemptionByID(ctx context.Context, id uint) (*models.ComplianceExemption, error)
	ListExemptionsByRepoID(ctx context.Context, repoID uint) ([]models.ComplianceExemption, error)
	ListActiveExemptionsByRepoID(ctx context.Context, repoID uint, now time.Time) ([]models.ComplianceExemption, error)
	UpdateExemptionFields(ctx context.Context, id uint, updates map[string]interface{}) error
	GetComplianceDashboardStats(ctx context.Context) (ComplianceDashboardCounts, error)
	ListComplianceBottom5(ctx context.Context) ([]ComplianceBottomItem, error)
}

// GormComplianceRepository 为 ComplianceRepository 的 GORM 实现
type GormComplianceRepository struct {
	db *gorm.DB
}

// NewGormComplianceRepository 构造注入 *gorm.DB 的合规仓储
func NewGormComplianceRepository(db *gorm.DB) *GormComplianceRepository {
	return &GormComplianceRepository{db: db}
}

func (r *GormComplianceRepository) CountDefaultBaselines(ctx context.Context) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.ComplianceBaseline{}).Where("is_default = ?", true).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *GormComplianceRepository) FindDefaultBaseline(ctx context.Context) (*models.ComplianceBaseline, error) {
	var baseline models.ComplianceBaseline
	if err := r.db.WithContext(ctx).Where("is_default = ?", true).First(&baseline).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &baseline, nil
}

func (r *GormComplianceRepository) FindFirstBaseline(ctx context.Context) (*models.ComplianceBaseline, error) {
	var baseline models.ComplianceBaseline
	if err := r.db.WithContext(ctx).First(&baseline).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &baseline, nil
}

func (r *GormComplianceRepository) FindBaselineByID(ctx context.Context, id uint) (*models.ComplianceBaseline, error) {
	var baseline models.ComplianceBaseline
	if err := r.db.WithContext(ctx).First(&baseline, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &baseline, nil
}

func (r *GormComplianceRepository) ListBaselines(ctx context.Context) ([]models.ComplianceBaseline, error) {
	var items []models.ComplianceBaseline
	if err := r.db.WithContext(ctx).
		Order("is_default DESC, id ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormComplianceRepository) CreateBaseline(ctx context.Context, baseline *models.ComplianceBaseline) error {
	return r.db.WithContext(ctx).Create(baseline).Error
}

func (r *GormComplianceRepository) UpdateBaselineFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.ComplianceBaseline{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormComplianceRepository) ClearDefaultBaselines(ctx context.Context, excludeID uint) error {
	query := r.db.WithContext(ctx).Model(&models.ComplianceBaseline{}).Where("is_default = ?", true)
	if excludeID > 0 {
		query = query.Where("id != ?", excludeID)
	}
	return query.Update("is_default", false).Error
}

func (r *GormComplianceRepository) DeleteBaseline(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&models.ComplianceBaseline{}, id).Error
}

func (r *GormComplianceRepository) ReplaceRepoReport(ctx context.Context, repoID uint, report *models.RepoComplianceReport) error {
	if report == nil {
		return errors.New("compliance report cannot be nil")
	}
	now := time.Now()
	if report.AuditedAt.IsZero() {
		report.AuditedAt = now
	}
	if report.CreatedAt.IsZero() {
		report.CreatedAt = report.AuditedAt
	}
	if strings.TrimSpace(report.SnapshotDate) == "" {
		report.SnapshotDate = report.AuditedAt.Format("2006-01-02")
	}
	report.ManagedRepositoryID = repoID
	report.IsLatest = true

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.RepoComplianceReport{}).
			Where("managed_repository_id = ? AND is_latest = ?", repoID, true).
			Update("is_latest", false).Error; err != nil {
			return err
		}

		var existing models.RepoComplianceReport
		err := tx.Where("managed_repository_id = ? AND snapshot_date = ?", repoID, report.SnapshotDate).
			Order("id DESC").
			First(&existing).Error
		if err == nil {
			report.ID = existing.ID
			return tx.Model(&models.RepoComplianceReport{}).
				Where("id = ?", existing.ID).
				Updates(map[string]interface{}{
					"baseline_id":     report.BaselineID,
					"score":           report.Score,
					"grade":           report.Grade,
					"total_checks":    report.TotalChecks,
					"passed_checks":   report.PassedChecks,
					"failed_checks":   report.FailedChecks,
					"unknown_checks":  report.UnknownChecks,
					"exempted_checks": report.ExemptedChecks,
					"is_latest":       true,
					"snapshot_date":   report.SnapshotDate,
					"details":         string(report.Details),
					"audited_at":      report.AuditedAt,
				}).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		return tx.Create(report).Error
	})
}

func (r *GormComplianceRepository) DeleteReportsByRepoIDs(ctx context.Context, repoIDs []uint) error {
	if len(repoIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("managed_repository_id IN ?", repoIDs).Delete(&models.RepoComplianceReport{}).Error
}

func (r *GormComplianceRepository) FindLatestReportByRepoID(ctx context.Context, repoID uint) (*models.RepoComplianceReport, error) {
	var report models.RepoComplianceReport
	if err := r.db.WithContext(ctx).
		Where("managed_repository_id = ? AND is_latest = ?", repoID, true).
		Preload("Baseline").
		Order("audited_at DESC, id DESC").
		First(&report).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &report, nil
}

func (r *GormComplianceRepository) ListLatestReports(ctx context.Context, filter ComplianceReportListFilter) ([]models.RepoComplianceReport, int64, error) {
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

	query := r.db.WithContext(ctx).
		Model(&models.RepoComplianceReport{}).
		Joins("JOIN managed_repositories ON managed_repositories.id = repo_compliance_reports.managed_repository_id").
		Where("repo_compliance_reports.is_latest = ? AND managed_repositories.is_hidden = ?", true, false)

	if grade := strings.TrimSpace(strings.ToUpper(filter.Grade)); grade != "" {
		query = query.Where("repo_compliance_reports.grade = ?", grade)
	}
	if filter.DepartmentID != nil && *filter.DepartmentID > 0 {
		query = query.Where("managed_repositories.department_id = ?", *filter.DepartmentID)
	}
	if filter.SubsystemID != nil && *filter.SubsystemID > 0 {
		query = query.Where("managed_repositories.subsystem_id = ?", *filter.SubsystemID)
	}
	if failedKey := strings.TrimSpace(filter.FailedKey); failedKey != "" {
		query = query.Where(
			`EXISTS (
				SELECT 1 FROM jsonb_array_elements(
					CASE
						WHEN left(ltrim(COALESCE(repo_compliance_reports.details::text, '')), 1) = '['
						THEN repo_compliance_reports.details::jsonb
						ELSE '[]'::jsonb
					END
				) AS elem
				WHERE elem->>'check_key' = ?
				  AND (elem->>'status' = 'failed' OR (COALESCE(elem->>'status', '') = '' AND LOWER(COALESCE(elem->>'passed', 'true')) = 'false'))
			)`,
			failedKey,
		)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var items []models.RepoComplianceReport
	if err := query.
		Preload("Repo").
		Preload("Baseline").
		Order("repo_compliance_reports.score ASC, repo_compliance_reports.audited_at DESC, repo_compliance_reports.id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *GormComplianceRepository) ListHistoryByRepoID(ctx context.Context, repoID uint, days int) ([]models.RepoComplianceReport, error) {
	if days <= 0 {
		days = 90
	}
	if days > 365 {
		days = 365
	}
	cutoff := time.Now().AddDate(0, 0, -days)
	cutoffDate := cutoff.Format("2006-01-02")

	var items []models.RepoComplianceReport
	if err := r.db.WithContext(ctx).
		Where("managed_repository_id = ? AND ((snapshot_date <> '' AND snapshot_date >= ?) OR (snapshot_date = '' AND audited_at >= ?))",
			repoID, cutoffDate, cutoff).
		Order("snapshot_date ASC, audited_at ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormComplianceRepository) CleanupOldSnapshots(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		retentionDays = 90
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays)
	cutoffDate := cutoff.Format("2006-01-02")

	res := r.db.WithContext(ctx).
		Where("is_latest = ? AND ((snapshot_date <> '' AND snapshot_date < ?) OR (snapshot_date = '' AND audited_at < ?))",
			false, cutoffDate, cutoff).
		Delete(&models.RepoComplianceReport{})
	return res.RowsAffected, res.Error
}

func (r *GormComplianceRepository) CreateAuditJob(ctx context.Context, job *models.ComplianceAuditJob) error {
	return r.db.WithContext(ctx).Create(job).Error
}

func (r *GormComplianceRepository) FindAuditJobByID(ctx context.Context, id uint) (*models.ComplianceAuditJob, error) {
	var job models.ComplianceAuditJob
	if err := r.db.WithContext(ctx).First(&job, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &job, nil
}

func (r *GormComplianceRepository) FindActiveAuditJob(ctx context.Context) (*models.ComplianceAuditJob, error) {
	var job models.ComplianceAuditJob
	if err := r.db.WithContext(ctx).
		Where("status IN ?", []string{models.AuditJobStatusPending, models.AuditJobStatusRunning}).
		Order("id DESC").
		First(&job).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &job, nil
}

func (r *GormComplianceRepository) UpdateAuditJobFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.ComplianceAuditJob{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormComplianceRepository) CancelActiveAuditJobs(ctx context.Context, reason string) (int64, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).
		Model(&models.ComplianceAuditJob{}).
		Where("status IN ?", []string{models.AuditJobStatusPending, models.AuditJobStatusRunning}).
		Updates(map[string]interface{}{
			"status":        models.AuditJobStatusCancelled,
			"error_message": strings.TrimSpace(reason),
			"finished_at":   now,
			"updated_at":    now,
		})
	return res.RowsAffected, res.Error
}

func (r *GormComplianceRepository) CreateRemediationLog(ctx context.Context, entry *models.ComplianceRemediationLog) error {
	if entry == nil {
		return errors.New("remediation log cannot be nil")
	}
	return r.db.WithContext(ctx).Create(entry).Error
}

func (r *GormComplianceRepository) UpdateRemediationLogFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.ComplianceRemediationLog{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormComplianceRepository) FindRemediationLogByID(ctx context.Context, id uint) (*models.ComplianceRemediationLog, error) {
	var entry models.ComplianceRemediationLog
	if err := r.db.WithContext(ctx).First(&entry, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &entry, nil
}

func (r *GormComplianceRepository) ListRemediationLogsByRepoID(ctx context.Context, repoID uint, limit int) ([]models.ComplianceRemediationLog, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	var items []models.ComplianceRemediationLog
	if err := r.db.WithContext(ctx).
		Where("managed_repository_id = ?", repoID).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormComplianceRepository) GetComplianceDashboardStats(ctx context.Context) (ComplianceDashboardCounts, error) {
	db := r.db.WithContext(ctx)
	var out ComplianceDashboardCounts
	if err := db.Model(&models.RepoComplianceReport{}).Where("is_latest = ?", true).Count(&out.TotalReports).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Where("is_latest = ? AND grade = 'A'", true).Count(&out.GradeA).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Where("is_latest = ? AND grade = 'B'", true).Count(&out.GradeB).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Where("is_latest = ? AND grade = 'C'", true).Count(&out.GradeC).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Where("is_latest = ? AND grade = 'D'", true).Count(&out.GradeD).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Where("is_latest = ?", true).Select("COALESCE(AVG(score), 0)").Scan(&out.AvgScore).Error; err != nil {
		return out, err
	}
	return out, nil
}

func (r *GormComplianceRepository) ListComplianceBottom5(ctx context.Context) ([]ComplianceBottomItem, error) {
	var items []ComplianceBottomItem
	if err := r.db.WithContext(ctx).
		Table("repo_compliance_reports").
		Select("repo_compliance_reports.managed_repository_id as repo_id, managed_repositories.name as repo_name, repo_compliance_reports.score, repo_compliance_reports.grade").
		Joins("JOIN managed_repositories ON managed_repositories.id = repo_compliance_reports.managed_repository_id").
		Where("repo_compliance_reports.is_latest = ? AND managed_repositories.is_active = ? AND managed_repositories.is_archived = ?", true, true, false).
		Order("repo_compliance_reports.score ASC").
		Limit(5).
		Scan(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormComplianceRepository) FindPreviousSnapshotByRepoID(ctx context.Context, repoID uint, beforeSnapshotDate string) (*models.RepoComplianceReport, error) {
	var report models.RepoComplianceReport
	if err := r.db.WithContext(ctx).
		Where("managed_repository_id = ? AND snapshot_date < ?", repoID, strings.TrimSpace(beforeSnapshotDate)).
		Order("snapshot_date DESC, id DESC").
		First(&report).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &report, nil
}

func (r *GormComplianceRepository) CreateExemption(ctx context.Context, entry *models.ComplianceExemption) error {
	if entry == nil {
		return errors.New("compliance exemption cannot be nil")
	}
	return r.db.WithContext(ctx).Create(entry).Error
}

func (r *GormComplianceRepository) FindExemptionByID(ctx context.Context, id uint) (*models.ComplianceExemption, error) {
	var entry models.ComplianceExemption
	if err := r.db.WithContext(ctx).First(&entry, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &entry, nil
}

func (r *GormComplianceRepository) ListExemptionsByRepoID(ctx context.Context, repoID uint) ([]models.ComplianceExemption, error) {
	var items []models.ComplianceExemption
	if err := r.db.WithContext(ctx).
		Where("managed_repository_id = ?", repoID).
		Order("created_at DESC, id DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormComplianceRepository) ListActiveExemptionsByRepoID(ctx context.Context, repoID uint, now time.Time) ([]models.ComplianceExemption, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var items []models.ComplianceExemption
	if err := r.db.WithContext(ctx).
		Where("managed_repository_id = ? AND status = ? AND expires_at > ?", repoID, models.ExemptionStatusApproved, now).
		Order("expires_at DESC, id DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormComplianceRepository) UpdateExemptionFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.ComplianceExemption{}).Where("id = ?", id).Updates(updates).Error
}
