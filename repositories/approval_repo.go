package repositories

import (
	"context"

	"code-pipeline/models"

	"gorm.io/gorm"
)

// ApprovalListFilter 定义审批单查询条件
type ApprovalListFilter struct {
	ApplicantID *uint
	Status      string
	Type        string
}

// ApprovalRepository 定义被管仓库审批单访问契约
type ApprovalRepository interface {
	List(ctx context.Context, filter ApprovalListFilter) ([]models.ManagedRepoApproval, error)
	ListActiveByType(ctx context.Context, appType string) ([]models.ManagedRepoApproval, error)
	ListActiveByTypes(ctx context.Context, appTypes []string) ([]models.ManagedRepoApproval, error)
	FindByID(ctx context.Context, id uint) (*models.ManagedRepoApproval, error)
	FindByIDPreloaded(ctx context.Context, id uint, full bool) (*models.ManagedRepoApproval, error)
	Create(ctx context.Context, approval *models.ManagedRepoApproval) error
	Save(ctx context.Context, approval *models.ManagedRepoApproval) error
	TransitionStatus(ctx context.Context, id uint, fromStatus, toStatus string, extra map[string]interface{}) (int64, error)
	UpdateFields(ctx context.Context, id uint, updates map[string]interface{}) error
	CountPending(ctx context.Context) (int64, error)
}

// GormApprovalRepository 为 ApprovalRepository 的 GORM 实现
type GormApprovalRepository struct {
	db *gorm.DB
}

// NewGormApprovalRepository 构造注入 *gorm.DB 的审批单仓储
func NewGormApprovalRepository(db *gorm.DB) *GormApprovalRepository {
	return &GormApprovalRepository{db: db}
}

func (r *GormApprovalRepository) List(ctx context.Context, filter ApprovalListFilter) ([]models.ManagedRepoApproval, error) {
	query := r.db.WithContext(ctx).Model(&models.ManagedRepoApproval{})
	if filter.ApplicantID != nil {
		query = query.Where("applicant_id = ?", *filter.ApplicantID)
	}
	if filter.Status != "" && filter.Status != "all" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.Type != "" && filter.Type != "all" {
		query = query.Where("type = ?", filter.Type)
	}

	var approvals []models.ManagedRepoApproval
	if err := query.
		Preload("Applicant").
		Preload("Approver").
		Preload("Group").
		Preload("Repo").
		Preload("Owner").
		Preload("Department").
		Preload("Subsystem").
		Preload("Subsystem.Parent").
		Order("created_at DESC").
		Find(&approvals).Error; err != nil {
		return nil, err
	}
	return approvals, nil
}

func (r *GormApprovalRepository) FindByID(ctx context.Context, id uint) (*models.ManagedRepoApproval, error) {
	var approval models.ManagedRepoApproval
	if err := r.db.WithContext(ctx).First(&approval, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &approval, nil
}

func (r *GormApprovalRepository) FindByIDPreloaded(ctx context.Context, id uint, full bool) (*models.ManagedRepoApproval, error) {
	query := r.db.WithContext(ctx).Preload("Applicant").Preload("Group").Preload("Repo")
	if full {
		query = query.Preload("Owner").Preload("Department").Preload("Subsystem").Preload("Subsystem.Parent")
	} else {
		query = query.Preload("Approver")
	}
	var approval models.ManagedRepoApproval
	if err := query.First(&approval, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &approval, nil
}

func (r *GormApprovalRepository) Create(ctx context.Context, approval *models.ManagedRepoApproval) error {
	return r.db.WithContext(ctx).Create(approval).Error
}

func (r *GormApprovalRepository) Save(ctx context.Context, approval *models.ManagedRepoApproval) error {
	return r.db.WithContext(ctx).Save(approval).Error
}

func (r *GormApprovalRepository) ListActiveByType(ctx context.Context, appType string) ([]models.ManagedRepoApproval, error) {
	if appType == "" {
		return r.ListActiveByTypes(ctx, nil)
	}
	return r.ListActiveByTypes(ctx, []string{appType})
}

func (r *GormApprovalRepository) ListActiveByTypes(ctx context.Context, appTypes []string) ([]models.ManagedRepoApproval, error) {
	query := r.db.WithContext(ctx).Model(&models.ManagedRepoApproval{}).
		Where("status IN ? OR (status = ? AND provision_status = ?)",
			[]string{"pending", "approving"}, "approved", "partial_failed")
	if len(appTypes) > 0 {
		query = query.Where("type IN ?", appTypes)
	}
	var items []models.ManagedRepoApproval
	if err := query.Order("id ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormApprovalRepository) TransitionStatus(ctx context.Context, id uint, fromStatus, toStatus string, extra map[string]interface{}) (int64, error) {
	updates := map[string]interface{}{
		"status": toStatus,
	}
	for k, v := range extra {
		updates[k] = v
	}
	res := r.db.WithContext(ctx).Model(&models.ManagedRepoApproval{}).
		Where("id = ? AND status = ?", id, fromStatus).
		Updates(updates)
	return res.RowsAffected, res.Error
}

func (r *GormApprovalRepository) UpdateFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	if len(updates) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&models.ManagedRepoApproval{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormApprovalRepository) CountPending(ctx context.Context) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.ManagedRepoApproval{}).Where("status = 'pending'").Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}
