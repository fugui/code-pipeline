package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"code-pipeline/models"
	"code-pipeline/repositories"
	pipelineclient "code-pipeline/services/clients/pipeline"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

// PipelineGroupInput 流水线组创建/更新入参
type PipelineGroupInput struct {
	GroupKey    string `json:"group_key" binding:"required"`
	Name        string `json:"name" binding:"required"`
	IsActive    *bool  `json:"is_active"`
	Description string `json:"description"`
}

// PipelineGroupSummary 流水线组响应结构（含实时方案数统计）
type PipelineGroupSummary struct {
	models.PipelineGroup
	PipelineCount int `json:"pipeline_count"`
	UsedSchemes   int `json:"used_schemes"`
}

// PipelineInput 物理流水线创建/更新入参
type PipelineInput struct {
	PipelineID  string `json:"pipeline_id" binding:"required"`
	Name        string `json:"name" binding:"required"`
	Type        string `json:"type" binding:"required"`
	GroupID     *uint  `json:"group_id"`
	Status      string `json:"status"`
	GroupName   string `json:"group_name"`
	Description string `json:"description"`
	ServiceID   string `json:"service_id"`
	WorkspaceID string `json:"workspace_id"`
	OwnerID     string `json:"owner_id"`
	OwnerName   string `json:"owner_name"`
	ServiceName string `json:"service_name"`
}

// GenerateWebURL 使用公共模板占位符替换函数生成流水线外链
func GenerateWebURL(p *models.Pipeline, template string) string {
	if template == "" || p == nil {
		return ""
	}
	return utils.ReplacePlaceholders(template, map[string]string{
		"{OWNER_ID}":    p.OwnerID,
		"{SERVICE_ID}":  p.ServiceID,
		"{PIPELINE_ID}": p.PipelineID,
	})
}

// GenerateTaskWebURL 使用公共模板占位符替换函数生成代码检查任务外链
func GenerateTaskWebURL(taskID string, template string) string {
	if template == "" || taskID == "" {
		return ""
	}
	return utils.ReplacePlaceholders(template, map[string]string{
		"{TASK_ID}": taskID,
	})
}

// PipelineService 封装流水线组与物理流水线编排业务
type PipelineService struct {
	pipelineRepo   repositories.PipelineRepository
	txManager      repositories.TxManager
	pipelineClient pipelineclient.Client
	cfg            *models.Config
}

// NewPipelineService 构造流水线领域服务
func NewPipelineService(
	pipelineRepo repositories.PipelineRepository,
	txManager repositories.TxManager,
	pipelineClient pipelineclient.Client,
	cfg *models.Config,
) *PipelineService {
	return &PipelineService{
		pipelineRepo:   pipelineRepo,
		txManager:      txManager,
		pipelineClient: pipelineClient,
		cfg:            cfg,
	}
}

// SelectPipelineInGroup 在指定流水线组中选出负载最低（方案数最少）的物理流水线
func (s *PipelineService) SelectPipelineInGroup(ctx context.Context, groupID uint) (*models.Pipeline, error) {
	selected, count, err := s.pipelineRepo.SelectLeastLoadedPipelineInGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}
	log.Printf("[PipelineGroup] Selected pipeline %s (ID: %d) in group ID %d (current schemes: %d)",
		selected.Name, selected.ID, groupID, count)
	return selected, nil
}

// ListPipelineGroups 查询流水线组及其下属物理流水线实时方案数统计
func (s *PipelineService) ListPipelineGroups(ctx context.Context, search string) ([]PipelineGroupSummary, error) {
	groups, err := s.pipelineRepo.ListPipelineGroups(ctx, search)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "获取流水线组列表失败", err)
	}

	schemeCountMap, err := s.pipelineRepo.CountSchemesByPipeline(ctx)
	if err != nil {
		log.Printf("[PipelineService] Warning: failed to count schemes by pipeline: %v", err)
		schemeCountMap = make(map[uint]int)
	}

	responses := make([]PipelineGroupSummary, 0, len(groups))
	for _, g := range groups {
		used := 0
		for _, p := range g.Pipelines {
			used += schemeCountMap[p.ID]
		}
		responses = append(responses, PipelineGroupSummary{
			PipelineGroup: g,
			PipelineCount: len(g.Pipelines),
			UsedSchemes:   used,
		})
	}
	return responses, nil
}

// CreatePipelineGroup 创建流水线组
func (s *PipelineService) CreatePipelineGroup(ctx context.Context, req PipelineGroupInput) (*models.PipelineGroup, error) {
	groupKey := strings.TrimSpace(req.GroupKey)
	name := strings.TrimSpace(req.Name)
	if groupKey == "" || name == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "流水线组唯一标识 (group_key) 和展示名称 (name) 不能为空")
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	group := &models.PipelineGroup{
		GroupKey:    groupKey,
		Name:        name,
		IsActive:    isActive,
		Description: req.Description,
	}
	if err := s.pipelineRepo.CreatePipelineGroup(ctx, group); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("创建流水线组失败 (标识可能已存在): %v", err), err)
	}
	return group, nil
}

// UpdatePipelineGroup 更新流水线组，返回变更前后快照
func (s *PipelineService) UpdatePipelineGroup(ctx context.Context, id uint, req PipelineGroupInput) (*models.PipelineGroup, *models.PipelineGroup, error) {
	group, err := s.pipelineRepo.FindPipelineGroupByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "流水线组不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询流水线组失败", err)
	}
	before := *group

	if req.Name != "" {
		group.Name = strings.TrimSpace(req.Name)
	}
	if req.GroupKey != "" {
		group.GroupKey = strings.TrimSpace(req.GroupKey)
	}
	if req.IsActive != nil {
		group.IsActive = *req.IsActive
	}
	group.Description = req.Description

	if err := s.pipelineRepo.SavePipelineGroup(ctx, group); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("更新流水线组失败: %v", err), err)
	}
	return &before, group, nil
}

// DeletePipelineGroup 删除空流水线组
func (s *PipelineService) DeletePipelineGroup(ctx context.Context, id uint) (*models.PipelineGroup, error) {
	group, err := s.pipelineRepo.FindPipelineGroupByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "流水线组不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询流水线组失败", err)
	}

	pipelineCount, err := s.pipelineRepo.CountPipelinesInGroup(ctx, group.ID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询组内流水线失败", err)
	}
	if pipelineCount > 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest,
			fmt.Sprintf("无法删除该流水线组: 组内仍有 %d 条关联的物理流水线，请先将流水线移出或解绑", pipelineCount))
	}

	if err := s.pipelineRepo.DeletePipelineGroup(ctx, group.ID); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "删除流水线组失败", err)
	}
	return group, nil
}

// AttachDetachPipelinesToGroup 批量挂载或解绑组内物理流水线
func (s *PipelineService) AttachDetachPipelinesToGroup(ctx context.Context, groupID uint, pipelineIDs []uint, action string) (*models.PipelineGroup, error) {
	group, err := s.pipelineRepo.FindPipelineGroupByID(ctx, groupID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "流水线组不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询流水线组失败", err)
	}
	if len(pipelineIDs) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "未选择任何流水线")
	}

	switch action {
	case "attach":
		if err := s.pipelineRepo.AttachPipelinesToGroup(ctx, group.ID, pipelineIDs); err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "批量加入流水线组失败", err)
		}
	case "detach":
		if err := s.pipelineRepo.DetachPipelinesFromGroup(ctx, group.ID, pipelineIDs); err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "批量移出流水线组失败", err)
		}
	default:
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "无效的操作类型 (仅支持 attach 或 detach)")
	}
	return group, nil
}

// ListPipelines 查询物理流水线列表并补全外链 WebURL
func (s *PipelineService) ListPipelines(ctx context.Context, search string, groupID *uint) ([]models.Pipeline, error) {
	pipelines, err := s.pipelineRepo.ListPipelines(ctx, search, groupID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch pipelines", err)
	}
	template := ""
	if s.cfg != nil {
		template = s.cfg.PipelineSystem.PipelineLinkTemplate
	}
	if template != "" {
		for i := range pipelines {
			pipelines[i].WebURL = GenerateWebURL(&pipelines[i], template)
		}
	}
	return pipelines, nil
}

// CreatePipeline 创建物理流水线
func (s *PipelineService) CreatePipeline(ctx context.Context, req PipelineInput) (*models.Pipeline, error) {
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = "active"
	}

	p := &models.Pipeline{
		PipelineID:  req.PipelineID,
		Name:        req.Name,
		Type:        req.Type,
		GroupID:     req.GroupID,
		Status:      status,
		GroupName:   req.GroupName,
		Description: req.Description,
		ServiceID:   req.ServiceID,
		WorkspaceID: req.WorkspaceID,
		OwnerID:     req.OwnerID,
		OwnerName:   req.OwnerName,
		ServiceName: req.ServiceName,
	}
	if err := s.pipelineRepo.CreatePipeline(ctx, p); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to create pipelineclient. Pipeline ID might already exist.", err)
	}
	if s.cfg != nil && s.cfg.PipelineSystem.PipelineLinkTemplate != "" {
		p.WebURL = GenerateWebURL(p, s.cfg.PipelineSystem.PipelineLinkTemplate)
	}
	return p, nil
}

// UpdatePipeline 更新物理流水线并返回变更前后快照
func (s *PipelineService) UpdatePipeline(ctx context.Context, id uint, req PipelineInput) (*models.Pipeline, *models.Pipeline, error) {
	p, err := s.pipelineRepo.FindPipelineByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "Pipeline not found")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query pipeline", err)
	}
	before := *p

	p.PipelineID = req.PipelineID
	p.Name = req.Name
	p.Type = req.Type
	if req.GroupID != nil {
		p.GroupID = req.GroupID
	}
	if req.Status != "" {
		p.Status = req.Status
	}
	p.GroupName = req.GroupName
	p.Description = req.Description
	p.ServiceID = req.ServiceID
	p.WorkspaceID = req.WorkspaceID
	p.OwnerID = req.OwnerID
	p.OwnerName = req.OwnerName
	p.ServiceName = req.ServiceName

	if err := s.pipelineRepo.SavePipeline(ctx, p); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to update pipeline", err)
	}
	if s.cfg != nil && s.cfg.PipelineSystem.PipelineLinkTemplate != "" {
		p.WebURL = GenerateWebURL(p, s.cfg.PipelineSystem.PipelineLinkTemplate)
	}
	return &before, p, nil
}

// DeletePipeline 级联下架远端方案并在事务中原子删除本地执行方案与流水线
func (s *PipelineService) DeletePipeline(ctx context.Context, id uint, headers map[string]string) (*models.Pipeline, error) {
	p, err := s.pipelineRepo.FindPipelineByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Pipeline not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query pipeline", err)
	}

	schemes, err := s.pipelineRepo.ListSchemesByPipelineID(ctx, p.ID, false)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query associated execution schemes", err)
	}

	for _, scheme := range schemes {
		if scheme.ExecutionSchemeID != "" || scheme.MRBindingID != "" || scheme.ExecutionPlanID != "" || scheme.CodeCheckerTaskID != "" {
			if delErr := s.pipelineClient.SyncDeleteExecutionSchemeRemote(ctx, scheme, headers); delErr != nil {
				return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("下架关联执行方案[%s]失败: %v", scheme.Name, delErr), delErr)
			}
		}
	}

	if s.txManager != nil {
		if txErr := s.txManager.WithinTx(ctx, func(r repositories.Repos) error {
			if err := r.Pipelines.DeleteSchemesByPipelineID(ctx, p.ID); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete associated execution schemes", err)
			}
			if err := r.Pipelines.DeletePipeline(ctx, p.ID); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete pipeline", err)
			}
			return nil
		}); txErr != nil {
			return nil, txErr
		}
	} else {
		if err := s.pipelineRepo.DeleteSchemesByPipelineID(ctx, p.ID); err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete associated execution schemes", err)
		}
		if err := s.pipelineRepo.DeletePipeline(ctx, p.ID); err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to delete pipeline", err)
		}
	}

	return p, nil
}
