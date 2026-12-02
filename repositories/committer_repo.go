package repositories

import (
	"context"
	"time"

	depttree "code-common/backend/depttree"
	"code-pipeline/models"

	"gorm.io/gorm"
)

// CommitterListFilter 定义 Committer 分页与排序查询条件
type CommitterListFilter struct {
	Query          string
	Status         string
	PositionType   string
	DepartmentID   *uint
	UnassignedDept bool
	SortField      string
	SortOrder      string
	Page           int
	PageSize       int
}

// MergeGateLogFilter 定义门禁日志分页筛选条件
type MergeGateLogFilter struct {
	Username  string
	Passed    *bool
	ProjectID *int
	Page      int
	PageSize  int
}

// CommitterRepository 定义 Committer 与 Merge Gate 拦截日志访问契约
type CommitterRepository interface {
	ListPaginated(ctx context.Context, filter CommitterListFilter) ([]models.ManagedCommitter, int64, error)
	ListDistinctPositionTypes(ctx context.Context) ([]string, error)
	FindByID(ctx context.Context, id uint) (*models.ManagedCommitter, error)
	FindByIDPreloaded(ctx context.Context, id uint) (*models.ManagedCommitter, error)
	FindByAccount(ctx context.Context, account string) (*models.ManagedCommitter, error)
	FindActiveByAccount(ctx context.Context, account string) (*models.ManagedCommitter, error)
	ListByAccounts(ctx context.Context, accounts []string) ([]models.ManagedCommitter, error)
	ListAll(ctx context.Context) ([]models.ManagedCommitter, error)
	ListActiveAccounts(ctx context.Context) ([]string, error)
	Create(ctx context.Context, committer *models.ManagedCommitter) error
	Save(ctx context.Context, committer *models.ManagedCommitter) error
	Delete(ctx context.Context, id uint) (int64, error)

	CreateMergeGateLog(ctx context.Context, entry *models.MergeGateLog) error
	ListMergeGateLogsPaginated(ctx context.Context, filter MergeGateLogFilter) ([]models.MergeGateLog, int64, error)
	DeleteMergeGateLogsBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

// GormCommitterRepository 为 CommitterRepository 的 GORM 实现
type GormCommitterRepository struct {
	db *gorm.DB
}

// NewGormCommitterRepository 构造注入 *gorm.DB 的 Committer 仓储
func NewGormCommitterRepository(db *gorm.DB) *GormCommitterRepository {
	return &GormCommitterRepository{db: db}
}

func (r *GormCommitterRepository) ListPaginated(ctx context.Context, filter CommitterListFilter) ([]models.ManagedCommitter, int64, error) {
	db := r.db.WithContext(ctx)
	query := db.Model(&models.ManagedCommitter{})

	if filter.Query != "" {
		pattern := "%" + filter.Query + "%"
		query = query.Where("account ILIKE ? OR role ILIKE ?", pattern, pattern)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.PositionType != "" {
		query = query.Where("position_type = ?", filter.PositionType)
	}

	needUsersJoin := false
	needDeptsJoin := false

	if filter.UnassignedDept {
		needUsersJoin = true
		query = query.Where("users.department_id IS NULL")
	} else if filter.DepartmentID != nil && *filter.DepartmentID > 0 {
		needUsersJoin = true
		if subtreeIDs, err := depttree.ResolveSubtreeIDs(db, *filter.DepartmentID); err == nil && len(subtreeIDs) > 0 {
			query = query.Where("users.department_id IN ?", subtreeIDs)
		} else {
			query = query.Where("users.department_id = ?", *filter.DepartmentID)
		}
	}

	sortOrder := "desc"
	if filter.SortOrder == "asc" {
		sortOrder = "asc"
	}

	var sortColumn string
	switch filter.SortField {
	case "role":
		sortColumn = "managed_committers.role"
	case "status":
		sortColumn = "managed_committers.status"
	case "department":
		needUsersJoin = true
		needDeptsJoin = true
		sortColumn = "COALESCE(NULLIF(departments.dept_path, ''), departments.name)"
	default:
		sortColumn = "managed_committers.appointed_at"
	}

	if needUsersJoin {
		query = query.Joins("LEFT JOIN users ON users.id = managed_committers.user_id")
	}
	if needDeptsJoin {
		query = query.Joins("LEFT JOIN departments ON departments.id = users.department_id")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var committers []models.ManagedCommitter
	offset := (filter.Page - 1) * filter.PageSize
	if err := query.
		Preload("User").
		Preload("User.Department").
		Order(sortColumn + " " + sortOrder).
		Offset(offset).
		Limit(filter.PageSize).
		Find(&committers).Error; err != nil {
		return nil, 0, err
	}
	return committers, total, nil
}

func (r *GormCommitterRepository) ListDistinctPositionTypes(ctx context.Context) ([]string, error) {
	var positionTypes []string
	if err := r.db.WithContext(ctx).
		Model(&models.ManagedCommitter{}).
		Where("position_type != ''").
		Distinct("position_type").
		Order("position_type ASC").
		Pluck("position_type", &positionTypes).Error; err != nil {
		return nil, err
	}
	return positionTypes, nil
}

func (r *GormCommitterRepository) FindByID(ctx context.Context, id uint) (*models.ManagedCommitter, error) {
	var committer models.ManagedCommitter
	if err := r.db.WithContext(ctx).First(&committer, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &committer, nil
}

func (r *GormCommitterRepository) FindByIDPreloaded(ctx context.Context, id uint) (*models.ManagedCommitter, error) {
	var committer models.ManagedCommitter
	if err := r.db.WithContext(ctx).Preload("User").Preload("User.Department").First(&committer, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &committer, nil
}

func (r *GormCommitterRepository) FindByAccount(ctx context.Context, account string) (*models.ManagedCommitter, error) {
	var committer models.ManagedCommitter
	if err := r.db.WithContext(ctx).Where("account = ?", account).First(&committer).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &committer, nil
}

func (r *GormCommitterRepository) FindActiveByAccount(ctx context.Context, account string) (*models.ManagedCommitter, error) {
	var committer models.ManagedCommitter
	if err := r.db.WithContext(ctx).Where("account = ? AND status = ?", account, "active").First(&committer).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &committer, nil
}

func (r *GormCommitterRepository) ListByAccounts(ctx context.Context, accounts []string) ([]models.ManagedCommitter, error) {
	if len(accounts) == 0 {
		return nil, nil
	}
	var committers []models.ManagedCommitter
	if err := r.db.WithContext(ctx).Where("account IN ?", accounts).Find(&committers).Error; err != nil {
		return nil, err
	}
	return committers, nil
}

func (r *GormCommitterRepository) ListAll(ctx context.Context) ([]models.ManagedCommitter, error) {
	var committers []models.ManagedCommitter
	if err := r.db.WithContext(ctx).Find(&committers).Error; err != nil {
		return nil, err
	}
	return committers, nil
}

func (r *GormCommitterRepository) ListActiveAccounts(ctx context.Context) ([]string, error) {
	var accounts []string
	if err := r.db.WithContext(ctx).
		Model(&models.ManagedCommitter{}).
		Where("status = ?", "active").
		Pluck("account", &accounts).Error; err != nil {
		return nil, err
	}
	return accounts, nil
}

func (r *GormCommitterRepository) Create(ctx context.Context, committer *models.ManagedCommitter) error {
	return r.db.WithContext(ctx).Create(committer).Error
}

func (r *GormCommitterRepository) Save(ctx context.Context, committer *models.ManagedCommitter) error {
	return r.db.WithContext(ctx).Save(committer).Error
}

func (r *GormCommitterRepository) Delete(ctx context.Context, id uint) (int64, error) {
	res := r.db.WithContext(ctx).Delete(&models.ManagedCommitter{}, id)
	return res.RowsAffected, res.Error
}

func (r *GormCommitterRepository) CreateMergeGateLog(ctx context.Context, entry *models.MergeGateLog) error {
	return r.db.WithContext(ctx).Create(entry).Error
}

func (r *GormCommitterRepository) ListMergeGateLogsPaginated(ctx context.Context, filter MergeGateLogFilter) ([]models.MergeGateLog, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.MergeGateLog{})
	if filter.Username != "" {
		query = query.Where("username = ?", filter.Username)
	}
	if filter.Passed != nil {
		query = query.Where("passed = ?", *filter.Passed)
	}
	if filter.ProjectID != nil {
		query = query.Where("project_id = ?", *filter.ProjectID)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var logs []models.MergeGateLog
	offset := (filter.Page - 1) * filter.PageSize
	if err := query.Order("id DESC").Offset(offset).Limit(filter.PageSize).Find(&logs).Error; err != nil {
		return nil, 0, err
	}
	return logs, total, nil
}

func (r *GormCommitterRepository) DeleteMergeGateLogsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&models.MergeGateLog{})
	return res.RowsAffected, res.Error
}
