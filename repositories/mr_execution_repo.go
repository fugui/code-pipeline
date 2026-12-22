package repositories

import (
	"context"
	"time"

	"code-pipeline/models"

	"gorm.io/gorm"
)

// MrEventListFilter 定义 MR Webhook 事件分页查询条件
type MrEventListFilter struct {
	RepoFilter   string
	AuthorFilter string
	Page         int
	PageSize     int
}

// FailedRepoStat 高频失败仓库统计项
type FailedRepoStat struct {
	RepoName    string `json:"repo_name"`
	RepoURL     string `json:"repo_url,omitempty"`
	FailedCount int64  `json:"failed_count"`
}

// ExecutionDashboardData 定义构建看板执行报告聚合统计原始数据
type ExecutionDashboardData struct {
	TotalRuns        int64
	SuccessfulRuns   int64
	FailedRuns       int64
	RunningCount     int64
	PendingCount     int64
	BuildCount       int64
	CodeCheckCount   int64
	AvgDuration      float64
	CodeCheckReports []models.ExecutionReport
	TopFailedRepos   []FailedRepoStat
	RecentRuns       []models.ExecutionReport
}

// MrExecutionRepository 定义 MR 事件与执行报告访问契约
type MrExecutionRepository interface {
	CreateMrEvent(ctx context.Context, event *models.MrEvent) error
	ListMrEventsPaginated(ctx context.Context, filter MrEventListFilter) ([]models.MrEvent, int64, error)
	FindMrEventByID(ctx context.Context, id uint) (*models.MrEvent, error)
	DeleteMrEventsBefore(ctx context.Context, cutoff time.Time) (int64, error)

	FindExecutionReportByTaskID(ctx context.Context, taskID string) (*models.ExecutionReport, error)
	FindExecutionReportByID(ctx context.Context, id uint) (*models.ExecutionReport, error)
	CreateExecutionReport(ctx context.Context, report *models.ExecutionReport) error
	UpdateExecutionReportFields(ctx context.Context, id uint, updates map[string]interface{}) error
	GetExecutionDashboardData(ctx context.Context) (ExecutionDashboardData, error)
}

// GormMrExecutionRepository 为 MrExecutionRepository 的 GORM 实现
type GormMrExecutionRepository struct {
	db *gorm.DB
}

// NewGormMrExecutionRepository 构造注入 *gorm.DB 的 MR 与执行报告仓储
func NewGormMrExecutionRepository(db *gorm.DB) *GormMrExecutionRepository {
	return &GormMrExecutionRepository{db: db}
}

func (r *GormMrExecutionRepository) CreateMrEvent(ctx context.Context, event *models.MrEvent) error {
	return r.db.WithContext(ctx).Create(event).Error
}

func (r *GormMrExecutionRepository) ListMrEventsPaginated(ctx context.Context, filter MrEventListFilter) ([]models.MrEvent, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.MrEvent{})
	if filter.RepoFilter != "" {
		query = query.Where("repo_name LIKE ?", "%"+filter.RepoFilter+"%")
	}
	if filter.AuthorFilter != "" {
		query = query.Where("author LIKE ?", "%"+filter.AuthorFilter+"%")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var events []models.MrEvent
	offset := (filter.Page - 1) * filter.PageSize
	if err := query.Order("id desc").Offset(offset).Limit(filter.PageSize).Find(&events).Error; err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

func (r *GormMrExecutionRepository) FindMrEventByID(ctx context.Context, id uint) (*models.MrEvent, error) {
	var event models.MrEvent
	if err := r.db.WithContext(ctx).First(&event, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &event, nil
}

func (r *GormMrExecutionRepository) DeleteMrEventsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&models.MrEvent{})
	return res.RowsAffected, res.Error
}

func (r *GormMrExecutionRepository) FindExecutionReportByTaskID(ctx context.Context, taskID string) (*models.ExecutionReport, error) {
	var report models.ExecutionReport
	if err := r.db.WithContext(ctx).Where("task_id = ?", taskID).First(&report).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &report, nil
}

func (r *GormMrExecutionRepository) FindExecutionReportByID(ctx context.Context, id uint) (*models.ExecutionReport, error) {
	var report models.ExecutionReport
	if err := r.db.WithContext(ctx).First(&report, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &report, nil
}

func (r *GormMrExecutionRepository) CreateExecutionReport(ctx context.Context, report *models.ExecutionReport) error {
	return r.db.WithContext(ctx).Create(report).Error
}

func (r *GormMrExecutionRepository) UpdateExecutionReportFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.ExecutionReport{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormMrExecutionRepository) GetExecutionDashboardData(ctx context.Context) (ExecutionDashboardData, error) {
	db := r.db.WithContext(ctx)
	var out ExecutionDashboardData

	if err := db.Model(&models.ExecutionReport{}).Count(&out.TotalRuns).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ExecutionReport{}).Where("status = ?", "success").Count(&out.SuccessfulRuns).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ExecutionReport{}).Where("status = ?", "failed").Count(&out.FailedRuns).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ExecutionReport{}).Where("status = ?", "running").Count(&out.RunningCount).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ExecutionReport{}).Where("status = ?", "pending").Count(&out.PendingCount).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ExecutionReport{}).
		Where("task_type = ? OR task_type = '' OR task_type IS NULL", "build").
		Count(&out.BuildCount).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ExecutionReport{}).Where("task_type = ?", "code_check").Count(&out.CodeCheckCount).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ExecutionReport{}).
		Where("duration_sec > 0 AND status IN (?)", []string{"success", "failed"}).
		Select("COALESCE(AVG(duration_sec), 0)").
		Scan(&out.AvgDuration).Error; err != nil {
		return out, err
	}
	if err := db.Where("task_type = ? OR (code_checker_task_id IS NOT NULL AND code_checker_task_id != '') OR code_check_details IS NOT NULL", "code_check").
		Find(&out.CodeCheckReports).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ExecutionReport{}).
		Select("repo_name, MAX(repo_url) as repo_url, COUNT(*) as failed_count").
		Where("status = ?", "failed").
		Group("repo_name").
		Order("failed_count DESC").
		Limit(5).
		Scan(&out.TopFailedRepos).Error; err != nil {
		return out, err
	}
	if out.TopFailedRepos == nil {
		out.TopFailedRepos = []FailedRepoStat{}
	}
	out.RecentRuns = make([]models.ExecutionReport, 0)
	if err := db.Order("created_at DESC").Limit(50).Find(&out.RecentRuns).Error; err != nil {
		return out, err
	}
	return out, nil
}
