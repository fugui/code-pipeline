package repositories

import (
	"context"

	"code-pipeline/models"

	"gorm.io/gorm"
)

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
	CreateBaseline(ctx context.Context, baseline *models.ComplianceBaseline) error
	UpdateBaselineFields(ctx context.Context, id uint, updates map[string]interface{}) error
	ClearDefaultBaselines(ctx context.Context, excludeID uint) error
	DeleteBaseline(ctx context.Context, id uint) error

	ReplaceRepoReport(ctx context.Context, repoID uint, report *models.RepoComplianceReport) error
	DeleteReportsByRepoIDs(ctx context.Context, repoIDs []uint) error
	FindLatestReportByRepoID(ctx context.Context, repoID uint) (*models.RepoComplianceReport, error)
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
	db := r.db.WithContext(ctx)
	if err := db.Where("managed_repository_id = ?", repoID).Delete(&models.RepoComplianceReport{}).Error; err != nil {
		return err
	}
	return db.Create(report).Error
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
		Where("managed_repository_id = ?", repoID).
		Preload("Baseline").
		Order("audited_at DESC").
		First(&report).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &report, nil
}

func (r *GormComplianceRepository) GetComplianceDashboardStats(ctx context.Context) (ComplianceDashboardCounts, error) {
	db := r.db.WithContext(ctx)
	var out ComplianceDashboardCounts
	if err := db.Model(&models.RepoComplianceReport{}).Count(&out.TotalReports).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Where("grade = 'A'").Count(&out.GradeA).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Where("grade = 'B'").Count(&out.GradeB).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Where("grade = 'C'").Count(&out.GradeC).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Where("grade = 'D'").Count(&out.GradeD).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.RepoComplianceReport{}).Select("COALESCE(AVG(score), 0)").Scan(&out.AvgScore).Error; err != nil {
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
		Where("managed_repositories.is_active = ? AND managed_repositories.is_archived = ?", true, false).
		Order("repo_compliance_reports.score ASC").
		Limit(5).
		Scan(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}
