package repositories

import (
	"context"

	"code-pipeline/models"

	"gorm.io/gorm"
)

// ApprovalReviewerFilter 定义审核人员列表查询过滤条件
type ApprovalReviewerFilter struct {
	ApprovalType string
	ScopeType    string
	ActiveOnly   bool
}

// ApprovalReviewerRepository 定义独立审核人员配置访问契约
type ApprovalReviewerRepository interface {
	List(ctx context.Context, filter ApprovalReviewerFilter) ([]models.ApprovalReviewer, error)
	ListActiveByUserID(ctx context.Context, userID uint) ([]models.ApprovalReviewer, error)
	FindByID(ctx context.Context, id uint) (*models.ApprovalReviewer, error)
	Create(ctx context.Context, reviewer *models.ApprovalReviewer) error
	Save(ctx context.Context, reviewer *models.ApprovalReviewer) error
	Delete(ctx context.Context, id uint) error
	ExistsDuplicate(ctx context.Context, excludeID uint, userID uint, approvalType, scopeType string, scopeID uint) (bool, error)
}

// GormApprovalReviewerRepository 为 ApprovalReviewerRepository 的 GORM 实现
type GormApprovalReviewerRepository struct {
	db *gorm.DB
}

// NewGormApprovalReviewerRepository 构造注入 *gorm.DB 的审核人员仓储
func NewGormApprovalReviewerRepository(db *gorm.DB) *GormApprovalReviewerRepository {
	return &GormApprovalReviewerRepository{db: db}
}

func (r *GormApprovalReviewerRepository) List(ctx context.Context, filter ApprovalReviewerFilter) ([]models.ApprovalReviewer, error) {
	query := r.db.WithContext(ctx).Model(&models.ApprovalReviewer{})
	if filter.ApprovalType != "" && filter.ApprovalType != "all" {
		query = query.Where("approval_type = ?", filter.ApprovalType)
	}
	if filter.ScopeType != "" && filter.ScopeType != "all" {
		query = query.Where("scope_type = ?", filter.ScopeType)
	}
	if filter.ActiveOnly {
		query = query.Where("is_active = ?", true)
	}

	var items []models.ApprovalReviewer
	if err := query.
		Preload("User").
		Preload("Creator").
		Order("is_active DESC, id DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormApprovalReviewerRepository) ListActiveByUserID(ctx context.Context, userID uint) ([]models.ApprovalReviewer, error) {
	if userID == 0 {
		return nil, nil
	}
	var items []models.ApprovalReviewer
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND is_active = ?", userID, true).
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormApprovalReviewerRepository) FindByID(ctx context.Context, id uint) (*models.ApprovalReviewer, error) {
	var item models.ApprovalReviewer
	if err := r.db.WithContext(ctx).
		Preload("User").
		Preload("Creator").
		First(&item, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &item, nil
}

func (r *GormApprovalReviewerRepository) Create(ctx context.Context, reviewer *models.ApprovalReviewer) error {
	return r.db.WithContext(ctx).Create(reviewer).Error
}

func (r *GormApprovalReviewerRepository) Save(ctx context.Context, reviewer *models.ApprovalReviewer) error {
	return r.db.WithContext(ctx).Save(reviewer).Error
}

func (r *GormApprovalReviewerRepository) Delete(ctx context.Context, id uint) error {
	res := r.db.WithContext(ctx).Delete(&models.ApprovalReviewer{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *GormApprovalReviewerRepository) ExistsDuplicate(ctx context.Context, excludeID uint, userID uint, approvalType, scopeType string, scopeID uint) (bool, error) {
	query := r.db.WithContext(ctx).Model(&models.ApprovalReviewer{}).
		Where("user_id = ? AND approval_type = ? AND scope_type = ? AND scope_id = ?", userID, approvalType, scopeType, scopeID)
	if excludeID > 0 {
		query = query.Where("id != ?", excludeID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
