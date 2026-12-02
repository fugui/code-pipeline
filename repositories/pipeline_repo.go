package repositories

import (
	"context"
	"fmt"
	"strconv"

	"code-pipeline/models"

	"gorm.io/gorm"
)

// PipelineRepository 定义流水线组、流水线与执行方案访问契约
type PipelineRepository interface {
	ListPipelineGroups(ctx context.Context, search string) ([]models.PipelineGroup, error)
	CountSchemesByPipeline(ctx context.Context) (map[uint]int, error)
	FindPipelineGroupByID(ctx context.Context, id uint) (*models.PipelineGroup, error)
	CreatePipelineGroup(ctx context.Context, group *models.PipelineGroup) error
	SavePipelineGroup(ctx context.Context, group *models.PipelineGroup) error
	CountPipelinesInGroup(ctx context.Context, groupID uint) (int64, error)
	DeletePipelineGroup(ctx context.Context, id uint) error
	AttachPipelinesToGroup(ctx context.Context, groupID uint, pipelineIDs []uint) error
	DetachPipelinesFromGroup(ctx context.Context, groupID uint, pipelineIDs []uint) error
	SelectLeastLoadedPipelineInGroup(ctx context.Context, groupID uint) (*models.Pipeline, int64, error)

	ListPipelines(ctx context.Context, search string, groupID *uint) ([]models.Pipeline, error)
	FindPipelineByID(ctx context.Context, id uint) (*models.Pipeline, error)
	FindPipelineByIDWithGroup(ctx context.Context, id uint) (*models.Pipeline, error)
	FindPipelineByBusinessID(ctx context.Context, pipelineID string) (*models.Pipeline, error)
	FindPipelineByBusinessOrLocalID(ctx context.Context, idOrCode string) (*models.Pipeline, error)
	CreatePipeline(ctx context.Context, p *models.Pipeline) error
	SavePipeline(ctx context.Context, p *models.Pipeline) error
	DeletePipeline(ctx context.Context, id uint) error

	ListSchemes(ctx context.Context, pipelineID *uint, repoID *uint) ([]models.ExecutionScheme, error)
	ListSchemesByPipelineID(ctx context.Context, pipelineID uint, preloadRepo bool) ([]models.ExecutionScheme, error)
	FindSchemeByID(ctx context.Context, id uint) (*models.ExecutionScheme, error)
	FindSchemeByIDPreloaded(ctx context.Context, id uint) (*models.ExecutionScheme, error)
	FindSchemeByIDAndPipelineID(ctx context.Context, id, pipelineID uint) (*models.ExecutionScheme, error)
	FindSchemeByRepoAndBranch(ctx context.Context, repoID uint, branch string) (*models.ExecutionScheme, error)
	CreateScheme(ctx context.Context, scheme *models.ExecutionScheme) error
	CreateSchemeOmitAssoc(ctx context.Context, scheme *models.ExecutionScheme) error
	SaveSchemeOmitAssoc(ctx context.Context, scheme *models.ExecutionScheme) error
	UpdateSchemeFields(ctx context.Context, id uint, updates map[string]interface{}) error
	DeleteScheme(ctx context.Context, id uint) error
	DeleteSchemesByIDsAndPipeline(ctx context.Context, ids []uint, pipelineID uint) error
	DeleteSchemesByPipelineID(ctx context.Context, pipelineID uint) error
	CountAllSchemes(ctx context.Context) (int64, error)
	CountActiveSchedulerSchemes(ctx context.Context) (int64, error)
}

// GormPipelineRepository 为 PipelineRepository 的 GORM 实现
type GormPipelineRepository struct {
	db *gorm.DB
}

// NewGormPipelineRepository 构造注入 *gorm.DB 的流水线仓储
func NewGormPipelineRepository(db *gorm.DB) *GormPipelineRepository {
	return &GormPipelineRepository{db: db}
}

func (r *GormPipelineRepository) ListPipelineGroups(ctx context.Context, search string) ([]models.PipelineGroup, error) {
	query := r.db.WithContext(ctx).Model(&models.PipelineGroup{}).Preload("Pipelines")
	if search != "" {
		query = query.Where("name LIKE ? OR group_key LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	var groups []models.PipelineGroup
	if err := query.Order("id ASC").Find(&groups).Error; err != nil {
		return nil, err
	}
	return groups, nil
}

func (r *GormPipelineRepository) CountSchemesByPipeline(ctx context.Context) (map[uint]int, error) {
	type countRow struct {
		PipelineID uint  `gorm:"column:pipeline_id"`
		Count      int64 `gorm:"column:count"`
	}
	var rows []countRow
	if err := r.db.WithContext(ctx).Raw(`
		SELECT pipeline_id, COUNT(*) AS count
		FROM execution_schemes
		GROUP BY pipeline_id
	`).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uint]int, len(rows))
	for _, row := range rows {
		out[row.PipelineID] = int(row.Count)
	}
	return out, nil
}

func (r *GormPipelineRepository) FindPipelineGroupByID(ctx context.Context, id uint) (*models.PipelineGroup, error) {
	var group models.PipelineGroup
	if err := r.db.WithContext(ctx).First(&group, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &group, nil
}

func (r *GormPipelineRepository) CreatePipelineGroup(ctx context.Context, group *models.PipelineGroup) error {
	return r.db.WithContext(ctx).Create(group).Error
}

func (r *GormPipelineRepository) SavePipelineGroup(ctx context.Context, group *models.PipelineGroup) error {
	return r.db.WithContext(ctx).Save(group).Error
}

func (r *GormPipelineRepository) CountPipelinesInGroup(ctx context.Context, groupID uint) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.Pipeline{}).Where("group_id = ?", groupID).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *GormPipelineRepository) DeletePipelineGroup(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&models.PipelineGroup{}, id).Error
}

func (r *GormPipelineRepository) AttachPipelinesToGroup(ctx context.Context, groupID uint, pipelineIDs []uint) error {
	return r.db.WithContext(ctx).
		Model(&models.Pipeline{}).
		Where("id IN ?", pipelineIDs).
		Updates(map[string]interface{}{"group_id": groupID}).Error
}

func (r *GormPipelineRepository) DetachPipelinesFromGroup(ctx context.Context, groupID uint, pipelineIDs []uint) error {
	return r.db.WithContext(ctx).
		Model(&models.Pipeline{}).
		Where("id IN ? AND group_id = ?", pipelineIDs, groupID).
		Updates(map[string]interface{}{"group_id": nil}).Error
}

// SelectLeastLoadedPipelineInGroup 在指定流水线组中按方案数升序、ID 升序选出负载最低的物理流水线
func (r *GormPipelineRepository) SelectLeastLoadedPipelineInGroup(ctx context.Context, groupID uint) (*models.Pipeline, int64, error) {
	db := r.db.WithContext(ctx)
	var group models.PipelineGroup
	if err := db.First(&group, groupID).Error; err != nil {
		return nil, 0, fmt.Errorf("流水线组 (ID: %d) 不存在: %w", groupID, err)
	}
	if !group.IsActive {
		return nil, 0, fmt.Errorf("流水线组 [%s] 当前处于禁用状态", group.Name)
	}

	type candidate struct {
		models.Pipeline
		SchemeCount int64 `gorm:"column:scheme_count"`
	}
	var candidates []candidate
	if err := db.Raw(`
		SELECT p.*, COALESCE(c.cnt, 0) AS scheme_count
		FROM pipelines p
		LEFT JOIN (
			SELECT pipeline_id, COUNT(*) AS cnt
			FROM execution_schemes
			GROUP BY pipeline_id
		) c ON c.pipeline_id = p.id
		WHERE p.group_id = ?
		ORDER BY scheme_count ASC, p.id ASC
	`, groupID).Scan(&candidates).Error; err != nil {
		return nil, 0, fmt.Errorf("查询流水线组节点负载失败: %w", err)
	}

	if len(candidates) == 0 {
		return nil, 0, fmt.Errorf("流水线组 [%s] 下暂无可用物理流水线，请联系管理员添加流水线", group.Name)
	}
	selected := candidates[0]
	return &selected.Pipeline, selected.SchemeCount, nil
}

func (r *GormPipelineRepository) ListPipelines(ctx context.Context, search string, groupID *uint) ([]models.Pipeline, error) {
	query := r.db.WithContext(ctx).Model(&models.Pipeline{}).Preload("Group")
	if search != "" {
		query = query.Where("name LIKE ? OR pipeline_id LIKE ? OR group_name LIKE ?", "%"+search+"%", "%"+search+"%", "%"+search+"%")
	}
	if groupID != nil {
		query = query.Where("group_id = ?", *groupID)
	}
	var pipelines []models.Pipeline
	if err := query.Find(&pipelines).Error; err != nil {
		return nil, err
	}
	return pipelines, nil
}

func (r *GormPipelineRepository) FindPipelineByID(ctx context.Context, id uint) (*models.Pipeline, error) {
	var p models.Pipeline
	if err := r.db.WithContext(ctx).First(&p, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &p, nil
}

func (r *GormPipelineRepository) FindPipelineByIDWithGroup(ctx context.Context, id uint) (*models.Pipeline, error) {
	var p models.Pipeline
	if err := r.db.WithContext(ctx).Preload("Group").First(&p, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &p, nil
}

func (r *GormPipelineRepository) FindPipelineByBusinessID(ctx context.Context, pipelineID string) (*models.Pipeline, error) {
	var p models.Pipeline
	if err := r.db.WithContext(ctx).Where("pipeline_id = ?", pipelineID).First(&p).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &p, nil
}

func (r *GormPipelineRepository) FindPipelineByBusinessOrLocalID(ctx context.Context, idOrCode string) (*models.Pipeline, error) {
	var p models.Pipeline
	query := r.db.WithContext(ctx).Model(&models.Pipeline{})
	if numID, err := strconv.ParseUint(idOrCode, 10, 64); err == nil {
		query = query.Where("pipeline_id = ? OR id = ?", idOrCode, uint(numID))
	} else {
		query = query.Where("pipeline_id = ?", idOrCode)
	}
	if err := query.First(&p).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &p, nil
}

func (r *GormPipelineRepository) CreatePipeline(ctx context.Context, p *models.Pipeline) error {
	return r.db.WithContext(ctx).Create(p).Error
}

func (r *GormPipelineRepository) SavePipeline(ctx context.Context, p *models.Pipeline) error {
	return r.db.WithContext(ctx).Save(p).Error
}

func (r *GormPipelineRepository) DeletePipeline(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&models.Pipeline{}, id).Error
}

func (r *GormPipelineRepository) ListSchemes(ctx context.Context, pipelineID *uint, repoID *uint) ([]models.ExecutionScheme, error) {
	query := r.db.WithContext(ctx).Preload("Repository").Preload("PipelineInfo")
	if pipelineID != nil {
		query = query.Where("pipeline_id = ?", *pipelineID)
	}
	if repoID != nil {
		query = query.Where("repository_id = ?", *repoID)
	}
	var schemes []models.ExecutionScheme
	if err := query.Find(&schemes).Error; err != nil {
		return nil, err
	}
	return schemes, nil
}

func (r *GormPipelineRepository) ListSchemesByPipelineID(ctx context.Context, pipelineID uint, preloadRepo bool) ([]models.ExecutionScheme, error) {
	query := r.db.WithContext(ctx).Where("pipeline_id = ?", pipelineID)
	if preloadRepo {
		query = query.Preload("Repository")
	}
	var schemes []models.ExecutionScheme
	if err := query.Find(&schemes).Error; err != nil {
		return nil, err
	}
	return schemes, nil
}

func (r *GormPipelineRepository) FindSchemeByID(ctx context.Context, id uint) (*models.ExecutionScheme, error) {
	var scheme models.ExecutionScheme
	if err := r.db.WithContext(ctx).First(&scheme, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &scheme, nil
}

func (r *GormPipelineRepository) FindSchemeByIDPreloaded(ctx context.Context, id uint) (*models.ExecutionScheme, error) {
	var scheme models.ExecutionScheme
	if err := r.db.WithContext(ctx).Preload("Repository").Preload("PipelineInfo").First(&scheme, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &scheme, nil
}

func (r *GormPipelineRepository) FindSchemeByIDAndPipelineID(ctx context.Context, id, pipelineID uint) (*models.ExecutionScheme, error) {
	var scheme models.ExecutionScheme
	if err := r.db.WithContext(ctx).Where("id = ? AND pipeline_id = ?", id, pipelineID).First(&scheme).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &scheme, nil
}

func (r *GormPipelineRepository) FindSchemeByRepoAndBranch(ctx context.Context, repoID uint, branch string) (*models.ExecutionScheme, error) {
	var scheme models.ExecutionScheme
	if err := r.db.WithContext(ctx).Where("repository_id = ? AND branch = ?", repoID, branch).First(&scheme).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &scheme, nil
}

func (r *GormPipelineRepository) CreateScheme(ctx context.Context, scheme *models.ExecutionScheme) error {
	return r.db.WithContext(ctx).Create(scheme).Error
}

func (r *GormPipelineRepository) CreateSchemeOmitAssoc(ctx context.Context, scheme *models.ExecutionScheme) error {
	return r.db.WithContext(ctx).Omit("Repository", "PipelineInfo").Create(scheme).Error
}

func (r *GormPipelineRepository) SaveSchemeOmitAssoc(ctx context.Context, scheme *models.ExecutionScheme) error {
	return r.db.WithContext(ctx).Omit("Repository", "PipelineInfo").Save(scheme).Error
}

func (r *GormPipelineRepository) UpdateSchemeFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&models.ExecutionScheme{}).Where("id = ?", id).Updates(updates).Error
}

func (r *GormPipelineRepository) DeleteScheme(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&models.ExecutionScheme{}, id).Error
}

func (r *GormPipelineRepository) DeleteSchemesByIDsAndPipeline(ctx context.Context, ids []uint, pipelineID uint) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ? AND pipeline_id = ?", ids, pipelineID).Delete(&models.ExecutionScheme{}).Error
}

func (r *GormPipelineRepository) DeleteSchemesByPipelineID(ctx context.Context, pipelineID uint) error {
	return r.db.WithContext(ctx).Where("pipeline_id = ?", pipelineID).Delete(&models.ExecutionScheme{}).Error
}

func (r *GormPipelineRepository) CountAllSchemes(ctx context.Context) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.ExecutionScheme{}).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *GormPipelineRepository) CountActiveSchedulerSchemes(ctx context.Context) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&models.ExecutionScheme{}).
		Where("daily_build = ? OR (execution_plan_id IS NOT NULL AND execution_plan_id != '')", true).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}
