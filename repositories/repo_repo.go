package repositories

import (
	"context"
	"strings"

	"code-pipeline/models"

	"gorm.io/gorm"
)

// CodeRepoListFilter 定义代码仓镜像分页查询条件
type CodeRepoListFilter struct {
	Search       string
	ProductID    *uint
	SubsystemID  *uint
	ServiceGroup string
	OwnerName    string
	HasScheme    string
	Page         int
	PageSize     int
}

// CodeRepoRepository 定义代码仓镜像表访问契约
type CodeRepoRepository interface {
	HasRepoTable(ctx context.Context) bool
	FindByID(ctx context.Context, id uint) (*models.Repository, error)
	FindActiveByID(ctx context.Context, id uint) (*models.Repository, error)
	ListActive(ctx context.Context) ([]models.Repository, error)
	ListAll(ctx context.Context) ([]models.Repository, error)
	ListForLinkage(ctx context.Context) ([]models.Repository, error)
	ListOwnerRefs(ctx context.Context) ([]models.Repository, error)
	ListDistinctServiceGroups(ctx context.Context) ([]string, error)
	ListPaginated(ctx context.Context, filter CodeRepoListFilter) ([]models.Repository, int64, error)
	UpdateWebhookRegistered(ctx context.Context, repoID uint, registered bool) error
	UpdateCheckerTask(ctx context.Context, repoID uint, taskID, taskName string) error
	CountAll(ctx context.Context) (int64, error)
}

// GormCodeRepoRepository 为 CodeRepoRepository 的 GORM 实现
type GormCodeRepoRepository struct {
	db *gorm.DB
}

// NewGormCodeRepoRepository 构造注入 *gorm.DB 的代码仓镜像仓储
func NewGormCodeRepoRepository(db *gorm.DB) *GormCodeRepoRepository {
	return &GormCodeRepoRepository{db: db}
}

func (r *GormCodeRepoRepository) HasRepoTable(ctx context.Context) bool {
	return r.db.WithContext(ctx).Migrator().HasTable(&models.Repository{})
}

func (r *GormCodeRepoRepository) FindByID(ctx context.Context, id uint) (*models.Repository, error) {
	var repo models.Repository
	if err := r.db.WithContext(ctx).First(&repo, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &repo, nil
}

func (r *GormCodeRepoRepository) FindActiveByID(ctx context.Context, id uint) (*models.Repository, error) {
	var repo models.Repository
	if err := r.db.WithContext(ctx).Where("id = ? AND is_active = ?", id, true).First(&repo).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &repo, nil
}

func (r *GormCodeRepoRepository) ListActive(ctx context.Context) ([]models.Repository, error) {
	var repos []models.Repository
	if err := r.db.WithContext(ctx).Where("is_active = ?", true).Find(&repos).Error; err != nil {
		return nil, err
	}
	return repos, nil
}

func (r *GormCodeRepoRepository) ListAll(ctx context.Context) ([]models.Repository, error) {
	var repos []models.Repository
	if err := r.db.WithContext(ctx).Find(&repos).Error; err != nil {
		return nil, err
	}
	return repos, nil
}

func (r *GormCodeRepoRepository) ListForLinkage(ctx context.Context) ([]models.Repository, error) {
	var repos []models.Repository
	if err := r.db.WithContext(ctx).
		Select("id, name, project_id, url, http_url, owner_id, department_id, subsystem_id, service_group, is_active, is_archived, source_type, managed_group_path").
		Find(&repos).Error; err != nil {
		return nil, err
	}
	return repos, nil
}

func (r *GormCodeRepoRepository) ListOwnerRefs(ctx context.Context) ([]models.Repository, error) {
	var repos []models.Repository
	if err := r.db.WithContext(ctx).Select("owner_id, owner_name").Find(&repos).Error; err != nil {
		return nil, err
	}
	return repos, nil
}

func (r *GormCodeRepoRepository) ListDistinctServiceGroups(ctx context.Context) ([]string, error) {
	var groups []string
	if err := r.db.WithContext(ctx).
		Model(&models.Repository{}).
		Distinct("service_group").
		Where("service_group != ''").
		Order("service_group ASC").
		Pluck("service_group", &groups).Error; err != nil {
		return nil, err
	}
	return groups, nil
}

func (r *GormCodeRepoRepository) ListPaginated(ctx context.Context, filter CodeRepoListFilter) ([]models.Repository, int64, error) {
	db := r.db.WithContext(ctx)
	query := db.Model(&models.Repository{})
	hasSubsystemTable := db.Migrator().HasTable(&models.Subsystem{})

	if filter.Search != "" {
		like := "%" + filter.Search + "%"
		query = query.Where("name LIKE ? OR service_group LIKE ? OR owner_name LIKE ?", like, like, like)
	}
	if filter.SubsystemID != nil && *filter.SubsystemID > 0 {
		subID := *filter.SubsystemID
		if hasSubsystemTable {
			var subElem models.Subsystem
			if err := db.Where("id = ? AND type = ?", subID, "subsystem").First(&subElem).Error; err == nil {
				keys := collectSubsystemFilterKeys(subElem)
				if len(keys) > 0 {
					query = query.Where("(subsystem_id = ? OR (subsystem_id IS NULL AND LOWER(service_group) IN ?))", subID, keys)
				} else {
					query = query.Where("subsystem_id = ?", subID)
				}
			} else {
				query = query.Where("subsystem_id = ?", subID)
			}
		} else {
			query = query.Where("subsystem_id = ?", subID)
		}
	} else if filter.ProductID != nil && *filter.ProductID > 0 {
		if hasSubsystemTable {
			var subs []models.Subsystem
			if err := db.Where("type = ? AND parent_id = ?", "subsystem", *filter.ProductID).Find(&subs).Error; err == nil && len(subs) > 0 {
				subIDs := make([]uint, 0, len(subs))
				for _, s := range subs {
					subIDs = append(subIDs, s.ID)
				}
				query = query.Where("subsystem_id IN ?", subIDs)
			} else {
				query = query.Where("1 = 0")
			}
		} else {
			query = query.Where("1 = 0")
		}
	} else if filter.ServiceGroup != "" {
		query = query.Where("service_group = ?", filter.ServiceGroup)
	}

	if filter.OwnerName != "" {
		query = query.Where("owner_name = ?", filter.OwnerName)
	}
	switch filter.HasScheme {
	case "yes":
		query = query.Where("id IN (SELECT repository_id FROM execution_schemes)")
	case "no":
		query = query.Where("id NOT IN (SELECT repository_id FROM execution_schemes)")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var repos []models.Repository
	offset := (filter.Page - 1) * filter.PageSize
	preloadQuery := query.Preload("Schemes").Preload("Schemes.PipelineInfo")
	if hasSubsystemTable {
		preloadQuery = preloadQuery.Preload("Subsystem").Preload("Subsystem.Parent")
	}
	if err := preloadQuery.Order("name ASC").Offset(offset).Limit(filter.PageSize).Find(&repos).Error; err != nil {
		return nil, 0, err
	}
	return repos, total, nil
}

func (r *GormCodeRepoRepository) UpdateWebhookRegistered(ctx context.Context, repoID uint, registered bool) error {
	return r.db.WithContext(ctx).Model(&models.Repository{}).Where("id = ?", repoID).Update("webhook_registered", registered).Error
}

func (r *GormCodeRepoRepository) UpdateCheckerTask(ctx context.Context, repoID uint, taskID, taskName string) error {
	return r.db.WithContext(ctx).Model(&models.Repository{}).Where("id = ?", repoID).Updates(map[string]interface{}{
		"code_checker_task_id":   taskID,
		"code_checker_task_name": taskName,
	}).Error
}

func (r *GormCodeRepoRepository) CountAll(ctx context.Context) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.Repository{}).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func collectSubsystemFilterKeys(el models.Subsystem) []string {
	seen := make(map[string]struct{}, 3)
	out := make([]string, 0, 3)
	for _, raw := range []string{el.Identifier, el.NameCn, el.NameEn} {
		k := strings.ToLower(strings.TrimSpace(raw))
		if k != "" {
			if _, ok := seen[k]; !ok {
				seen[k] = struct{}{}
				out = append(out, k)
			}
		}
	}
	return out
}
