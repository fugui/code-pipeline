package repositories

import (
	"context"
	"errors"

	"code-pipeline/models"

	"gorm.io/gorm"
)

// ManagedGroupRepository 定义被管代码组及组权限访问契约
type ManagedGroupRepository interface {
	FindByID(ctx context.Context, id uint) (*models.ManagedGroup, error)
	ListAllOrdered(ctx context.Context) ([]models.ManagedGroup, error)
	Create(ctx context.Context, group *models.ManagedGroup) error
	UpdateFields(ctx context.Context, id uint, updates map[string]interface{}) error
	ListDescendantIDsByFullPath(ctx context.Context, fullPath string) ([]uint, error)
	DeleteByIDs(ctx context.Context, ids []uint) error
	DeleteGroupACLsBySourceIDs(ctx context.Context, groupIDs []uint) error
	DeleteRepoACLsBySourceIDs(ctx context.Context, repoIDs []uint) error
	UpsertMemberAccess(ctx context.Context, access *models.ManagedMemberAccess) error
	UpdateMemberAccessSyncStatus(ctx context.Context, id uint, status, syncErr string) error
	CountVisibleGroups(ctx context.Context) (int64, error)
}

// GormManagedGroupRepository 为 ManagedGroupRepository 的 GORM 实现
type GormManagedGroupRepository struct {
	db *gorm.DB
}

// NewGormManagedGroupRepository 构造注入 *gorm.DB 的被管代码组仓储
func NewGormManagedGroupRepository(db *gorm.DB) *GormManagedGroupRepository {
	return &GormManagedGroupRepository{db: db}
}

func (r *GormManagedGroupRepository) FindByID(ctx context.Context, id uint) (*models.ManagedGroup, error) {
	var group models.ManagedGroup
	if err := r.db.WithContext(ctx).First(&group, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &group, nil
}

func (r *GormManagedGroupRepository) ListAllOrdered(ctx context.Context) ([]models.ManagedGroup, error) {
	var groups []models.ManagedGroup
	if err := r.db.WithContext(ctx).Order("full_path ASC").Find(&groups).Error; err != nil {
		return nil, err
	}
	return groups, nil
}

func (r *GormManagedGroupRepository) Create(ctx context.Context, group *models.ManagedGroup) error {
	return r.db.WithContext(ctx).Create(group).Error
}

func (r *GormManagedGroupRepository) UpdateFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.ManagedGroup{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormManagedGroupRepository) ListDescendantIDsByFullPath(ctx context.Context, fullPath string) ([]uint, error) {
	var subGroupIDs []uint
	likePattern := fullPath + "/%"
	if err := r.db.WithContext(ctx).
		Model(&models.ManagedGroup{}).
		Where("full_path LIKE ?", likePattern).
		Pluck("id", &subGroupIDs).Error; err != nil {
		return nil, err
	}
	return subGroupIDs, nil
}

func (r *GormManagedGroupRepository) DeleteByIDs(ctx context.Context, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&models.ManagedGroup{}).Error
}

func (r *GormManagedGroupRepository) DeleteGroupACLsBySourceIDs(ctx context.Context, groupIDs []uint) error {
	if len(groupIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("source_type = 'group' AND source_id IN ?", groupIDs).Delete(&models.ManagedMemberAccess{}).Error
}

func (r *GormManagedGroupRepository) DeleteRepoACLsBySourceIDs(ctx context.Context, repoIDs []uint) error {
	if len(repoIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("source_type = 'repository' AND source_id IN ?", repoIDs).Delete(&models.ManagedMemberAccess{}).Error
}

func (r *GormManagedGroupRepository) UpsertMemberAccess(ctx context.Context, access *models.ManagedMemberAccess) error {
	db := r.db.WithContext(ctx)
	var existing models.ManagedMemberAccess
	err := db.Where("source_type = ? AND source_id = ? AND principal_type = ? AND principal_id = ?",
		access.SourceType, access.SourceID, access.PrincipalType, access.PrincipalID).First(&existing).Error
	if err == nil {
		access.ID = existing.ID
		return db.Save(access).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return db.Create(access).Error
}

func (r *GormManagedGroupRepository) UpdateMemberAccessSyncStatus(ctx context.Context, id uint, status, syncErr string) error {
	updates := map[string]interface{}{"sync_status": status}
	if syncErr != "" {
		updates["sync_error"] = syncErr
	}
	return r.db.WithContext(ctx).Model(&models.ManagedMemberAccess{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormManagedGroupRepository) CountVisibleGroups(ctx context.Context) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.ManagedGroup{}).Where("is_hidden = ?", false).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}
