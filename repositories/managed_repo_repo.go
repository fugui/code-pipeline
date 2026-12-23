package repositories

import (
	"context"

	"code-pipeline/models"

	"gorm.io/gorm"
)

// ManagedRepoListFilter 定义被管仓库列表筛选条件
type ManagedRepoListFilter struct {
	GroupID         *uint
	ProductID       *uint
	SubsystemID     *uint
	IncludeArchived bool
	IncludeHidden   bool
}

// ManagedRepoLinkageFilter 定义三端关联聚合查询条件
type ManagedRepoLinkageFilter struct {
	RepoIDs       []uint
	GroupID       *uint
	IncludeHidden bool
}

// ManagedRepoDashboardCounts 定义管控大盘仓库维度计数
type ManagedRepoDashboardCounts struct {
	TotalRepos          int64
	ActiveRepos         int64
	ArchivedRepos       int64
	HiddenRepos         int64
	WebhookRegistered   int64
	ReposWithOwner      int64
	ReposWithProtection int64
	TotalStaleUnmerged  int64
	TotalStaleMerged    int64
}

// StaleRepoTopItem 定义僵死分支 Top5 排行项
type StaleRepoTopItem struct {
	RepoID             uint   `json:"repo_id"`
	RepoName           string `json:"repo_name"`
	HTTPURL            string `json:"http_url,omitempty"`
	SSHURL             string `json:"ssh_url,omitempty"`
	StaleUnmergedCount int    `json:"stale_unmerged_count"`
}

// ManagedRepoRepository 定义被管仓库、分支监控与保护规则访问契约
type ManagedRepoRepository interface {
	FindByID(ctx context.Context, id uint) (*models.ManagedRepository, error)
	FindByIDPreloaded(ctx context.Context, id uint) (*models.ManagedRepository, error)
	ExistsByGroupAndName(ctx context.Context, groupID uint, name string) (bool, error)
	FindByGroupAndName(ctx context.Context, groupID uint, name string) (*models.ManagedRepository, error)
	ListByName(ctx context.Context, name string, limit int) ([]models.ManagedRepository, error)
	List(ctx context.Context, filter ManagedRepoListFilter) ([]models.ManagedRepository, error)
	ListByIDs(ctx context.Context, ids []uint) ([]models.ManagedRepository, error)
	ListForLinkage(ctx context.Context, filter ManagedRepoLinkageFilter) ([]models.ManagedRepository, error)
	ListActiveVisible(ctx context.Context) ([]models.ManagedRepository, error)
	ListIDsByGroupIDs(ctx context.Context, groupIDs []uint) ([]uint, error)
	Create(ctx context.Context, repo *models.ManagedRepository) error
	UpdateFields(ctx context.Context, id uint, updates map[string]interface{}) error
	BatchUpdateFields(ctx context.Context, ids []uint, updates map[string]interface{}) error
	DeleteByIDs(ctx context.Context, ids []uint) error
	CountAll(ctx context.Context) (int64, error)
	CountDashboardRepoStats(ctx context.Context) (ManagedRepoDashboardCounts, error)
	ListStaleTop5(ctx context.Context) ([]StaleRepoTopItem, error)

	ListBranchMonitors(ctx context.Context, repoID uint, status string) ([]models.ManagedBranchMonitor, error)
	CountProtectedBranchMonitor(ctx context.Context, repoID uint, branchName string) (int64, error)
	UpdateBranchMonitorProtected(ctx context.Context, repoID uint, branchName string, isProtected bool) error
	DeleteBranchMonitorsByRepoIDs(ctx context.Context, repoIDs []uint) error

	ListProtectedBranchRules(ctx context.Context, repoID uint) ([]models.ManagedProtectedBranchRule, error)
	CreateProtectedBranchRule(ctx context.Context, rule *models.ManagedProtectedBranchRule) error
	DeleteProtectedBranchRulesByRepoIDs(ctx context.Context, repoIDs []uint) error
}

// GormManagedRepoRepository 为 ManagedRepoRepository 的 GORM 实现
type GormManagedRepoRepository struct {
	db *gorm.DB
}

// NewGormManagedRepoRepository 构造注入 *gorm.DB 的被管仓库仓储
func NewGormManagedRepoRepository(db *gorm.DB) *GormManagedRepoRepository {
	return &GormManagedRepoRepository{db: db}
}

func (r *GormManagedRepoRepository) FindByID(ctx context.Context, id uint) (*models.ManagedRepository, error) {
	var repo models.ManagedRepository
	if err := r.db.WithContext(ctx).First(&repo, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &repo, nil
}

func (r *GormManagedRepoRepository) ExistsByGroupAndName(ctx context.Context, groupID uint, name string) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&models.ManagedRepository{}).
		Where("managed_group_id = ? AND LOWER(name) = LOWER(?)", groupID, name).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *GormManagedRepoRepository) FindByGroupAndName(ctx context.Context, groupID uint, name string) (*models.ManagedRepository, error) {
	var repo models.ManagedRepository
	if err := r.db.WithContext(ctx).
		Preload("ManagedGroup").
		Where("managed_group_id = ? AND LOWER(name) = LOWER(?)", groupID, name).
		First(&repo).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &repo, nil
}

func (r *GormManagedRepoRepository) ListByName(ctx context.Context, name string, limit int) ([]models.ManagedRepository, error) {
	if limit <= 0 {
		limit = 10
	}
	var repos []models.ManagedRepository
	if err := r.db.WithContext(ctx).
		Preload("ManagedGroup").
		Where("LOWER(name) = LOWER(?)", name).
		Order("is_archived ASC, id ASC").
		Limit(limit).
		Find(&repos).Error; err != nil {
		return nil, err
	}
	return repos, nil
}

func (r *GormManagedRepoRepository) FindByIDPreloaded(ctx context.Context, id uint) (*models.ManagedRepository, error) {
	var repo models.ManagedRepository
	if err := r.db.WithContext(ctx).
		Preload("ManagedGroup").
		Preload("Owner").
		Preload("Department").
		Preload("Subsystem").
		Preload("Subsystem.Parent").
		First(&repo, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &repo, nil
}

func (r *GormManagedRepoRepository) List(ctx context.Context, filter ManagedRepoListFilter) ([]models.ManagedRepository, error) {
	db := r.db.WithContext(ctx)
	query := db.Model(&models.ManagedRepository{})

	if filter.GroupID != nil {
		query = query.Where("managed_group_id = ?", *filter.GroupID)
	}

	if filter.SubsystemID != nil && *filter.SubsystemID > 0 {
		query = query.Where("subsystem_id = ?", *filter.SubsystemID)
	} else if filter.ProductID != nil && *filter.ProductID > 0 {
		if db.Migrator().HasTable(&models.Subsystem{}) {
			var subIDs []uint
			if err := db.Model(&models.Subsystem{}).
				Where("type = ? AND parent_id = ?", "subsystem", *filter.ProductID).
				Pluck("id", &subIDs).Error; err == nil && len(subIDs) > 0 {
				query = query.Where("subsystem_id IN ?", subIDs)
			} else {
				query = query.Where("1 = 0")
			}
		} else {
			query = query.Where("1 = 0")
		}
	}

	if !filter.IncludeArchived {
		query = query.Where("is_archived = ?", false)
	}
	if !filter.IncludeHidden {
		query = query.Where("is_hidden = ?", false)
	}

	var repos []models.ManagedRepository
	if err := query.
		Preload("ManagedGroup").
		Preload("Owner").
		Preload("Department").
		Preload("Subsystem").
		Preload("Subsystem.Parent").
		Find(&repos).Error; err != nil {
		return nil, err
	}
	return repos, nil
}

func (r *GormManagedRepoRepository) ListByIDs(ctx context.Context, ids []uint) ([]models.ManagedRepository, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var repos []models.ManagedRepository
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&repos).Error; err != nil {
		return nil, err
	}
	return repos, nil
}

func (r *GormManagedRepoRepository) ListForLinkage(ctx context.Context, filter ManagedRepoLinkageFilter) ([]models.ManagedRepository, error) {
	query := r.db.WithContext(ctx).Model(&models.ManagedRepository{})
	if len(filter.RepoIDs) > 0 {
		query = query.Where("id IN ?", filter.RepoIDs)
	} else {
		if filter.GroupID != nil && *filter.GroupID > 0 {
			query = query.Where("managed_group_id = ?", *filter.GroupID)
		}
		if !filter.IncludeHidden {
			query = query.Where("is_hidden = ?", false)
		}
	}
	var repos []models.ManagedRepository
	if err := query.Find(&repos).Error; err != nil {
		return nil, err
	}
	return repos, nil
}

func (r *GormManagedRepoRepository) ListActiveVisible(ctx context.Context) ([]models.ManagedRepository, error) {
	var repos []models.ManagedRepository
	if err := r.db.WithContext(ctx).
		Where("is_active = ? AND is_archived = ? AND is_hidden = ?", true, false, false).
		Find(&repos).Error; err != nil {
		return nil, err
	}
	return repos, nil
}

func (r *GormManagedRepoRepository) ListIDsByGroupIDs(ctx context.Context, groupIDs []uint) ([]uint, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}
	var ids []uint
	if err := r.db.WithContext(ctx).
		Model(&models.ManagedRepository{}).
		Where("managed_group_id IN ?", groupIDs).
		Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

func (r *GormManagedRepoRepository) Create(ctx context.Context, repo *models.ManagedRepository) error {
	return r.db.WithContext(ctx).Create(repo).Error
}

func (r *GormManagedRepoRepository) UpdateFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.ManagedRepository{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormManagedRepoRepository) BatchUpdateFields(ctx context.Context, ids []uint, updates map[string]interface{}) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&models.ManagedRepository{}).Where("id IN ?", ids).Updates(updates).Error
}

func (r *GormManagedRepoRepository) DeleteByIDs(ctx context.Context, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&models.ManagedRepository{}).Error
}

func (r *GormManagedRepoRepository) CountAll(ctx context.Context) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.ManagedRepository{}).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *GormManagedRepoRepository) CountDashboardRepoStats(ctx context.Context) (ManagedRepoDashboardCounts, error) {
	db := r.db.WithContext(ctx)
	var out ManagedRepoDashboardCounts

	if err := db.Model(&models.ManagedRepository{}).Count(&out.TotalRepos).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ManagedRepository{}).
		Where("is_active = ? AND is_archived = ? AND is_hidden = ?", true, false, false).
		Count(&out.ActiveRepos).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ManagedRepository{}).Where("is_archived = ?", true).Count(&out.ArchivedRepos).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ManagedRepository{}).Where("is_hidden = ?", true).Count(&out.HiddenRepos).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ManagedBranchMonitor{}).Where("status = 'unmerged_stale'").Count(&out.TotalStaleUnmerged).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ManagedBranchMonitor{}).Where("status = 'merged_stale'").Count(&out.TotalStaleMerged).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ManagedRepository{}).
		Where("is_active = ? AND is_archived = ? AND is_hidden = ? AND webhook_registered = ?", true, false, false, true).
		Count(&out.WebhookRegistered).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ManagedProtectedBranchRule{}).Distinct("managed_repository_id").Count(&out.ReposWithProtection).Error; err != nil {
		return out, err
	}
	if err := db.Model(&models.ManagedRepository{}).
		Where("is_active = ? AND is_archived = ? AND is_hidden = ? AND owner_id > 0", true, false, false).
		Count(&out.ReposWithOwner).Error; err != nil {
		return out, err
	}
	return out, nil
}

func (r *GormManagedRepoRepository) ListStaleTop5(ctx context.Context) ([]StaleRepoTopItem, error) {
	var staleTop5 []StaleRepoTopItem
	if err := r.db.WithContext(ctx).
		Model(&models.ManagedRepository{}).
		Select("id as repo_id, name as repo_name, http_url, ssh_url, stale_unmerged_count").
		Where("is_active = ? AND is_archived = ? AND is_hidden = ? AND stale_unmerged_count > 0", true, false, false).
		Order("stale_unmerged_count DESC").
		Limit(5).
		Scan(&staleTop5).Error; err != nil {
		return nil, err
	}
	return staleTop5, nil
}

func (r *GormManagedRepoRepository) ListBranchMonitors(ctx context.Context, repoID uint, status string) ([]models.ManagedBranchMonitor, error) {
	query := r.db.WithContext(ctx).Where("managed_repository_id = ?", repoID)
	if status != "" && status != "all" {
		query = query.Where("status = ?", status)
	}
	var audits []models.ManagedBranchMonitor
	if err := query.Order("last_commit_time DESC").Find(&audits).Error; err != nil {
		return nil, err
	}
	return audits, nil
}

func (r *GormManagedRepoRepository) CountProtectedBranchMonitor(ctx context.Context, repoID uint, branchName string) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&models.ManagedBranchMonitor{}).
		Where("managed_repository_id = ? AND branch_name = ? AND is_protected = ?", repoID, branchName, true).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *GormManagedRepoRepository) UpdateBranchMonitorProtected(ctx context.Context, repoID uint, branchName string, isProtected bool) error {
	return r.db.WithContext(ctx).
		Model(&models.ManagedBranchMonitor{}).
		Where("managed_repository_id = ? AND branch_name = ?", repoID, branchName).
		Update("is_protected", isProtected).Error
}

func (r *GormManagedRepoRepository) DeleteBranchMonitorsByRepoIDs(ctx context.Context, repoIDs []uint) error {
	if len(repoIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("managed_repository_id IN ?", repoIDs).Delete(&models.ManagedBranchMonitor{}).Error
}

func (r *GormManagedRepoRepository) ListProtectedBranchRules(ctx context.Context, repoID uint) ([]models.ManagedProtectedBranchRule, error) {
	var rules []models.ManagedProtectedBranchRule
	if err := r.db.WithContext(ctx).Where("managed_repository_id = ?", repoID).Find(&rules).Error; err != nil {
		return nil, err
	}
	return rules, nil
}

func (r *GormManagedRepoRepository) CreateProtectedBranchRule(ctx context.Context, rule *models.ManagedProtectedBranchRule) error {
	return r.db.WithContext(ctx).Create(rule).Error
}

func (r *GormManagedRepoRepository) DeleteProtectedBranchRulesByRepoIDs(ctx context.Context, repoIDs []uint) error {
	if len(repoIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("managed_repository_id IN ?", repoIDs).Delete(&models.ManagedProtectedBranchRule{}).Error
}
