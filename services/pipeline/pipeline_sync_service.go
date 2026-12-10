package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	pipelineclient "code-pipeline/services/clients/pipeline"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

const defaultPipelineSyncDBTimeout = 10 * time.Second

func isRemoteTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func wrapRemoteSyncError(msg string, err error) error {
	if isRemoteTimeoutError(err) {
		return svcerr.WrapServiceError(http.StatusGatewayTimeout, msg, err)
	}
	return svcerr.WrapServiceError(http.StatusBadGateway, msg, err)
}

// DiffItemChange 单条属性差异明细
type DiffItemChange struct {
	Category  string `json:"category"`   // "scheme", "mr_binding", "execution_plan"
	FieldName string `json:"field_name"` // e.g. "MR触发生效分支", "MR触发绑定", "每日构建计划"
	OldValue  string `json:"old_value"`
	NewValue  string `json:"new_value"`
}

// AddDiffItem 远端新增差异项
type AddDiffItem struct {
	RemoteSchemeID string                 `json:"remote_scheme_id"`
	Name           string                 `json:"name"`
	RepositoryID   uint                   `json:"repository_id"`
	RepositoryName string                 `json:"repository_name"`
	Branch         string                 `json:"branchs"`
	MRTrigger      bool                   `json:"mr_trigger"`
	DailyBuild     bool                   `json:"daily_build"`
	SchemeData     models.ExecutionScheme `json:"scheme_data"`
}

// UpdateDiffItem 双方属性差异项
type UpdateDiffItem struct {
	LocalID        uint                   `json:"local_id"`
	RemoteSchemeID string                 `json:"remote_scheme_id"`
	Name           string                 `json:"name"`
	RepositoryName string                 `json:"repository_name"`
	Branch         string                 `json:"branchs"`
	Changes        []DiffItemChange       `json:"changes"`
	NewSchemeData  models.ExecutionScheme `json:"new_scheme_data"`
}

// DeleteDiffItem 本地多余差异项
type DeleteDiffItem struct {
	LocalID        uint   `json:"local_id"`
	RemoteSchemeID string `json:"remote_scheme_id"`
	Name           string `json:"name"`
	RepositoryName string `json:"repository_name"`
	Branch         string `json:"branchs"`
	HadMRTrigger   bool   `json:"had_mr_trigger"`
	HadDailyBuild  bool   `json:"had_daily_build"`
}

// UnchangedDiffItem 已同步一致项
type UnchangedDiffItem struct {
	LocalID        uint   `json:"local_id"`
	RemoteSchemeID string `json:"remote_scheme_id"`
	Name           string `json:"name"`
	RepositoryName string `json:"repository_name"`
	Branch         string `json:"branchs"`
}

// CalculateDiffResponse 全维度差异计算响应
type CalculateDiffResponse struct {
	PipelineID   uint   `json:"pipeline_id"`
	PipelineCode string `json:"pipeline_code"`
	PipelineName string `json:"pipeline_name"`
	Summary      struct {
		AddCount       int `json:"add_count"`
		UpdateCount    int `json:"update_count"`
		DeleteCount    int `json:"delete_count"`
		UnchangedCount int `json:"unchanged_count"`
	} `json:"summary"`
	DiffDetails struct {
		AddList       []AddDiffItem       `json:"add_list"`
		UpdateList    []UpdateDiffItem    `json:"update_list"`
		DeleteList    []DeleteDiffItem    `json:"delete_list"`
		UnchangedList []UnchangedDiffItem `json:"unchanged_list"`
	} `json:"diff_details"`
}

// ConfirmSyncRequest 确认同步提交 Payload
type ConfirmSyncRequest struct {
	PipelineID     uint                     `json:"pipeline_id" binding:"required"`
	AddSchemes     []models.ExecutionScheme `json:"add_schemes"`
	UpdateSchemes  []models.ExecutionScheme `json:"update_schemes"`
	DeleteLocalIDs []uint                   `json:"delete_local_ids"`
}

// SyncSingleItemRequest 单条/分项定向同步请求
type SyncSingleItemRequest struct {
	PipelineID     uint                   `json:"pipeline_id" binding:"required"`
	Direction      string                 `json:"direction" binding:"required"` // "pull_to_local" | "push_to_remote"
	Category       string                 `json:"category"`                     // "full", "scheme", "mr_binding", "execution_plan"
	Action         string                 `json:"action"`                       // "upsert", "delete", "create_remote", "update_remote", "delete_remote"
	LocalID        uint                   `json:"local_id"`
	RemoteSchemeID string                 `json:"remote_scheme_id"`
	SchemeData     models.ExecutionScheme `json:"scheme_data"`
}

// SyncExecutionSchemesResult 全量覆盖同步结果
type SyncExecutionSchemesResult struct {
	Pipeline *models.Pipeline
	Count    int
}

// PipelineSyncService 封装三方流水线元数据拉取、执行方案差异计算、全量/批量/单条双向同步服务
type PipelineSyncService struct {
	pipelineRepo   repositories.PipelineRepository
	codeRepoRepo   repositories.CodeRepoRepository
	txManager      repositories.TxManager
	pipelineClient pipelineclient.Client
}

// NewPipelineSyncService 构造执行方案同步服务
func NewPipelineSyncService(
	pipelineRepo repositories.PipelineRepository,
	codeRepoRepo repositories.CodeRepoRepository,
	txManager repositories.TxManager,
	pipelineClient pipelineclient.Client,
) *PipelineSyncService {
	return &PipelineSyncService{
		pipelineRepo:   pipelineRepo,
		codeRepoRepo:   codeRepoRepo,
		txManager:      txManager,
		pipelineClient: pipelineClient,
	}
}

// FetchRemotePipelineInfo 拉取远程流水线元数据
func (s *PipelineSyncService) FetchRemotePipelineInfo(ctx context.Context, pipelineID string, headers map[string]string) (*models.Pipeline, error) {
	if pipelineID == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "pipeline_id is required")
	}
	info, err := s.pipelineClient.FetchRemotePipelineInfo(ctx, pipelineID, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, err.Error(), err)
	}
	return info, nil
}

// SyncExecutionSchemes 从三方系统全量覆盖同步指定流水线的执行方案
func (s *PipelineSyncService) SyncExecutionSchemes(ctx context.Context, pipelineBusinessID string, headers map[string]string) (*SyncExecutionSchemesResult, error) {
	if pipelineBusinessID == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "pipeline_id is required")
	}

	p, err := s.pipelineRepo.FindPipelineByBusinessID(ctx, pipelineBusinessID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Pipeline not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query pipeline", err)
	}

	mrBindings, err := s.pipelineClient.FetchRemoteMRBindings(ctx, p.PipelineID, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to fetch MR bindings: %v", err), err)
	}
	log.Printf("[SyncExecutionSchemes] Fetched %d MR bindings from remote", len(mrBindings))

	remoteSchemesData, err := s.pipelineClient.FetchRemoteExecutionSchemes(ctx, p.PipelineID, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, err.Error(), err)
	}

	plans, err := s.pipelineClient.FetchRemoteExecutionPlans(ctx, p.PipelineID, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to fetch execution plans: %v", err), err)
	}
	log.Printf("[SyncExecutionSchemes] Fetched %d execution plans from remote", len(plans))

	repoMap := s.loadRepoURLMap(ctx)
	assembled := s.assembleRemoteSchemes(ctx, p.ID, remoteSchemesData, mrBindings, plans, repoMap, headers, true)

	var finalSchemes []models.ExecutionScheme
	for _, scheme := range assembled {
		if scheme.RepositoryID == 0 {
			log.Printf("[SyncExecutionSchemes] Warning: skipped execution scheme %s because repository ID is 0", scheme.ExecutionSchemeID)
			continue
		}
		finalSchemes = append(finalSchemes, scheme)
	}

	applyFn := func(pr repositories.PipelineRepository) error {
		if delErr := pr.DeleteSchemesByPipelineID(ctx, p.ID); delErr != nil {
			return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to clear old execution schemes", delErr)
		}
		for i := range finalSchemes {
			if crErr := pr.CreateSchemeOmitAssoc(ctx, &finalSchemes[i]); crErr != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to save synced execution schemes", crErr)
			}
		}
		return nil
	}

	if s.txManager != nil {
		if txErr := s.txManager.WithinTx(ctx, func(r repositories.Repos) error {
			return applyFn(r.Pipelines)
		}); txErr != nil {
			return nil, txErr
		}
	} else if err := applyFn(s.pipelineRepo); err != nil {
		return nil, err
	}

	for _, sc := range finalSchemes {
		s.syncRepoCheckerTaskCache(ctx, sc.RepositoryID, sc.CodeCheckerTaskID, sc.CodeCheckerTaskName)
	}

	return &SyncExecutionSchemesResult{
		Pipeline: p,
		Count:    len(finalSchemes),
	}, nil
}

// CalculateDiff 计算本地数据库与三方控制台执行方案全维度差异（Add/Update/Delete/Unchanged）
func (s *PipelineSyncService) CalculateDiff(ctx context.Context, pipelineIDOrCode string, headers map[string]string) (*CalculateDiffResponse, error) {
	if pipelineIDOrCode == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "pipeline_id query parameter is required")
	}

	p, err := s.pipelineRepo.FindPipelineByBusinessOrLocalID(ctx, pipelineIDOrCode)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Pipeline not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query pipeline", err)
	}

	localSchemes, err := s.pipelineRepo.ListSchemesByPipelineID(ctx, p.ID, true)
	if err != nil {
		log.Printf("[CalculateDiff] Warning: failed to query local schemes for pipeline %d: %v", p.ID, err)
	}

	mrBindings, err := s.pipelineClient.FetchRemoteMRBindings(ctx, p.PipelineID, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to fetch remote MR bindings: %v", err), err)
	}
	remoteSchemesData, err := s.pipelineClient.FetchRemoteExecutionSchemes(ctx, p.PipelineID, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to fetch remote schemes: %v", err), err)
	}
	plans, err := s.pipelineClient.FetchRemoteExecutionPlans(ctx, p.PipelineID, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to fetch remote plans: %v", err), err)
	}

	repoMap := s.loadRepoURLMap(ctx)
	remoteSchemes := s.assembleRemoteSchemes(ctx, p.ID, remoteSchemesData, mrBindings, plans, repoMap, headers, false)

	localBySchemeID := make(map[string]*models.ExecutionScheme)
	localByRepoBranch := make(map[string]*models.ExecutionScheme)
	localByRepoURLBranch := make(map[string]*models.ExecutionScheme)
	localByName := make(map[string]*models.ExecutionScheme)

	for i := range localSchemes {
		l := &localSchemes[i]
		if l.ExecutionSchemeID != "" {
			localBySchemeID[l.ExecutionSchemeID] = l
		}
		if l.RepositoryID != 0 && l.Branch != "" {
			localByRepoBranch[fmt.Sprintf("%d_%s", l.RepositoryID, l.Branch)] = l
		}
		if l.Repository != nil && l.Repository.URL != "" && l.Branch != "" {
			if normURL := utils.NormalizeGitURL(l.Repository.URL); normURL != "" {
				localByRepoURLBranch[fmt.Sprintf("%s_%s", normURL, l.Branch)] = l
			}
		}
		if l.Name != "" {
			localByName[l.Name] = l
		}
	}

	matchedLocalIDs := make(map[uint]bool)

	resp := &CalculateDiffResponse{
		PipelineID:   p.ID,
		PipelineCode: p.PipelineID,
		PipelineName: p.Name,
	}
	resp.DiffDetails.AddList = make([]AddDiffItem, 0)
	resp.DiffDetails.UpdateList = make([]UpdateDiffItem, 0)
	resp.DiffDetails.DeleteList = make([]DeleteDiffItem, 0)
	resp.DiffDetails.UnchangedList = make([]UnchangedDiffItem, 0)

	for _, r := range remoteSchemes {
		var matchedLocal *models.ExecutionScheme

		if r.ExecutionSchemeID != "" {
			if l, found := localBySchemeID[r.ExecutionSchemeID]; found {
				matchedLocal = l
			}
		}
		if matchedLocal == nil && r.RepositoryID != 0 && r.Branch != "" {
			if l, found := localByRepoBranch[fmt.Sprintf("%d_%s", r.RepositoryID, r.Branch)]; found {
				matchedLocal = l
			}
		}
		if matchedLocal == nil && r.Branch != "" {
			codeURL := ""
			if r.MRBindingID != "" {
				for _, mb := range mrBindings {
					if mb.ID == r.MRBindingID {
						codeURL = mb.CodeURL
						break
					}
				}
			}
			if codeURL != "" {
				if normURL := utils.NormalizeGitURL(codeURL); normURL != "" {
					if l, found := localByRepoURLBranch[fmt.Sprintf("%s_%s", normURL, r.Branch)]; found {
						matchedLocal = l
					}
				}
			}
		}
		if matchedLocal == nil && r.Name != "" {
			if l, found := localByName[r.Name]; found {
				matchedLocal = l
			}
		}

		if matchedLocal != nil {
			matchedLocalIDs[matchedLocal.ID] = true
			if r.RepositoryID == 0 && matchedLocal.RepositoryID != 0 {
				r.RepositoryID = matchedLocal.RepositoryID
				r.Repository = matchedLocal.Repository
			}
		}

		repoName := "未知代码仓"
		if r.Repository != nil && r.Repository.Name != "" {
			repoName = r.Repository.Name
		} else if r.RepositoryID != 0 {
			repoName = fmt.Sprintf("仓 ID: %d", r.RepositoryID)
		}

		if matchedLocal == nil {
			resp.DiffDetails.AddList = append(resp.DiffDetails.AddList, AddDiffItem{
				RemoteSchemeID: r.ExecutionSchemeID,
				Name:           r.Name,
				RepositoryID:   r.RepositoryID,
				RepositoryName: repoName,
				Branch:         r.Branch,
				MRTrigger:      r.MRTrigger,
				DailyBuild:     r.DailyBuild,
				SchemeData:     r,
			})
		} else {
			var changes []DiffItemChange

			if matchedLocal.Branch != r.Branch {
				changes = append(changes, DiffItemChange{
					Category:  "scheme",
					FieldName: "MR触发生效分支",
					OldValue:  matchedLocal.Branch,
					NewValue:  r.Branch,
				})
			}
			if matchedLocal.Languages != r.Languages && r.Languages != "" {
				changes = append(changes, DiffItemChange{
					Category:  "scheme",
					FieldName: "编程语言",
					OldValue:  matchedLocal.Languages,
					NewValue:  r.Languages,
				})
			}

			if matchedLocal.MRTrigger != r.MRTrigger {
				oldState := "未开启"
				if matchedLocal.MRTrigger {
					oldState = fmt.Sprintf("开启 (%s)", matchedLocal.MRBindingName)
				}
				newState := "未开启"
				if r.MRTrigger {
					newState = fmt.Sprintf("开启 (%s)", r.MRBindingName)
				}
				changes = append(changes, DiffItemChange{
					Category:  "mr_binding",
					FieldName: "MR 触发绑定",
					OldValue:  oldState,
					NewValue:  newState,
				})
			}

			if matchedLocal.DailyBuild != r.DailyBuild {
				oldPlan := "未开启"
				if matchedLocal.DailyBuild {
					oldPlan = fmt.Sprintf("开启 (%s)", matchedLocal.ExecutionPlanName)
				}
				newPlan := "未开启"
				if r.DailyBuild {
					newPlan = fmt.Sprintf("开启 (%s)", r.ExecutionPlanName)
				}
				changes = append(changes, DiffItemChange{
					Category:  "execution_plan",
					FieldName: "每日构建计划",
					OldValue:  oldPlan,
					NewValue:  newPlan,
				})
			} else if matchedLocal.DailyBuild && matchedLocal.ExecutionPlanName != r.ExecutionPlanName {
				changes = append(changes, DiffItemChange{
					Category:  "execution_plan",
					FieldName: "执行计划名称",
					OldValue:  matchedLocal.ExecutionPlanName,
					NewValue:  r.ExecutionPlanName,
				})
			}

			newSchemeData := r
			newSchemeData.ID = matchedLocal.ID

			if len(changes) > 0 {
				resp.DiffDetails.UpdateList = append(resp.DiffDetails.UpdateList, UpdateDiffItem{
					LocalID:        matchedLocal.ID,
					RemoteSchemeID: r.ExecutionSchemeID,
					Name:           r.Name,
					RepositoryName: repoName,
					Branch:         r.Branch,
					Changes:        changes,
					NewSchemeData:  newSchemeData,
				})
			} else {
				resp.DiffDetails.UnchangedList = append(resp.DiffDetails.UnchangedList, UnchangedDiffItem{
					LocalID:        matchedLocal.ID,
					RemoteSchemeID: r.ExecutionSchemeID,
					Name:           matchedLocal.Name,
					RepositoryName: repoName,
					Branch:         matchedLocal.Branch,
				})
			}
		}
	}

	for _, l := range localSchemes {
		if !matchedLocalIDs[l.ID] {
			repoName := fmt.Sprintf("仓 ID: %d", l.RepositoryID)
			if l.Repository != nil && l.Repository.Name != "" {
				repoName = l.Repository.Name
			}
			resp.DiffDetails.DeleteList = append(resp.DiffDetails.DeleteList, DeleteDiffItem{
				LocalID:        l.ID,
				RemoteSchemeID: l.ExecutionSchemeID,
				Name:           l.Name,
				RepositoryName: repoName,
				Branch:         l.Branch,
				HadMRTrigger:   l.MRTrigger,
				HadDailyBuild:  l.DailyBuild,
			})
		}
	}

	resp.Summary.AddCount = len(resp.DiffDetails.AddList)
	resp.Summary.UpdateCount = len(resp.DiffDetails.UpdateList)
	resp.Summary.DeleteCount = len(resp.DiffDetails.DeleteList)
	resp.Summary.UnchangedCount = len(resp.DiffDetails.UnchangedList)

	return resp, nil
}

// ConfirmSync 在单一事务中应用用户确认的批量差异同步变更
func (s *PipelineSyncService) ConfirmSync(ctx context.Context, req ConfirmSyncRequest) error {
	applyFn := func(pr repositories.PipelineRepository) error {
		if len(req.DeleteLocalIDs) > 0 {
			if err := pr.DeleteSchemesByIDsAndPipeline(ctx, req.DeleteLocalIDs, req.PipelineID); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "删除废弃方案失败", err)
			}
		}
		for i := range req.AddSchemes {
			req.AddSchemes[i].LocalPipelineID = req.PipelineID
			req.AddSchemes[i].ID = 0
			if err := pr.CreateSchemeOmitAssoc(ctx, &req.AddSchemes[i]); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "新增执行方案失败", err)
			}
		}
		for i := range req.UpdateSchemes {
			req.UpdateSchemes[i].LocalPipelineID = req.PipelineID
			if err := pr.SaveSchemeOmitAssoc(ctx, &req.UpdateSchemes[i]); err != nil {
				return svcerr.WrapServiceError(http.StatusInternalServerError, "更新执行方案失败", err)
			}
		}
		return nil
	}

	if s.txManager != nil {
		return s.txManager.WithinTx(ctx, func(r repositories.Repos) error {
			return applyFn(r.Pipelines)
		})
	}
	return applyFn(s.pipelineRepo)
}

// SyncSingleItem 执行单个执行方案或分项模块的双向定向同步，返回提示消息
func (s *PipelineSyncService) SyncSingleItem(ctx context.Context, req SyncSingleItemRequest, headers map[string]string) (string, error) {
	p, err := s.pipelineRepo.FindPipelineByID(ctx, req.PipelineID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return "", svcerr.NewServiceError(http.StatusNotFound, "流水线记录不存在")
		}
		return "", svcerr.WrapServiceError(http.StatusInternalServerError, "查询流水线失败", err)
	}

	if req.Direction == "pull_to_local" {
		return s.syncSinglePullToLocal(ctx, req)
	}
	if req.Direction == "push_to_remote" {
		return s.syncSinglePushToRemote(ctx, p, req, headers)
	}
	return "", svcerr.NewServiceError(http.StatusBadRequest, "无效的同步方向参数")
}

func (s *PipelineSyncService) syncSinglePullToLocal(ctx context.Context, req SyncSingleItemRequest) (string, error) {
	if req.Action == "delete" {
		if req.LocalID != 0 {
			if err := s.pipelineRepo.DeleteSchemesByIDsAndPipeline(ctx, []uint{req.LocalID}, req.PipelineID); err != nil {
				return "", svcerr.WrapServiceError(http.StatusInternalServerError, "清理本地记录失败", err)
			}
		}
		return "已成功下架清理本地方案记录", nil
	}

	if req.LocalID == 0 {
		req.SchemeData.LocalPipelineID = req.PipelineID
		req.SchemeData.ID = 0
		if err := s.pipelineRepo.CreateSchemeOmitAssoc(ctx, &req.SchemeData); err != nil {
			return "", svcerr.WrapServiceError(http.StatusInternalServerError, "导入新增方案至本地失败", err)
		}
		s.syncRepoCheckerTaskCache(ctx, req.SchemeData.RepositoryID, req.SchemeData.CodeCheckerTaskID, req.SchemeData.CodeCheckerTaskName)
		return "已成功导入方案至本地数据库", nil
	}

	existing, err := s.pipelineRepo.FindSchemeByIDAndPipelineID(ctx, req.LocalID, req.PipelineID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return "", svcerr.NewServiceError(http.StatusNotFound, "本地方案记录不存在")
		}
		return "", svcerr.WrapServiceError(http.StatusInternalServerError, "查询本地方案失败", err)
	}

	switch req.Category {
	case "mr_binding":
		existing.MRTrigger = req.SchemeData.MRTrigger
		existing.MRBindingID = req.SchemeData.MRBindingID
		existing.MRBindingName = req.SchemeData.MRBindingName
		if req.SchemeData.Branch != "" {
			existing.Branch = req.SchemeData.Branch
		}
	case "execution_plan":
		existing.DailyBuild = req.SchemeData.DailyBuild
		existing.ExecutionPlanID = req.SchemeData.ExecutionPlanID
		existing.ExecutionPlanName = req.SchemeData.ExecutionPlanName
	case "scheme", "full":
		existing.Branch = req.SchemeData.Branch
		if req.SchemeData.Languages != "" {
			existing.Languages = req.SchemeData.Languages
		}
		if req.SchemeData.ExecutionSchemeID != "" {
			existing.ExecutionSchemeID = req.SchemeData.ExecutionSchemeID
		}
		existing.ExecutionSchemeName = req.SchemeData.Name
		existing.Name = req.SchemeData.Name
		existing.CustomAttributes = req.SchemeData.CustomAttributes
		existing.Username = req.SchemeData.Username
		existing.Password = req.SchemeData.Password
		existing.CodeCheckerTaskID = req.SchemeData.CodeCheckerTaskID
		existing.CodeCheckerTaskName = req.SchemeData.CodeCheckerTaskName
		if req.Category == "full" {
			existing.MRTrigger = req.SchemeData.MRTrigger
			existing.MRBindingID = req.SchemeData.MRBindingID
			existing.MRBindingName = req.SchemeData.MRBindingName
			existing.DailyBuild = req.SchemeData.DailyBuild
			existing.ExecutionPlanID = req.SchemeData.ExecutionPlanID
			existing.ExecutionPlanName = req.SchemeData.ExecutionPlanName
		}
	default:
		existing.Branch = req.SchemeData.Branch
		existing.MRTrigger = req.SchemeData.MRTrigger
		existing.DailyBuild = req.SchemeData.DailyBuild
	}

	if err := s.pipelineRepo.SaveSchemeOmitAssoc(ctx, existing); err != nil {
		return "", svcerr.WrapServiceError(http.StatusInternalServerError, "更新本地数据库失败", err)
	}
	s.syncRepoCheckerTaskCache(ctx, existing.RepositoryID, existing.CodeCheckerTaskID, existing.CodeCheckerTaskName)
	return "已成功更新同步至本地数据库", nil
}

func (s *PipelineSyncService) syncSinglePushToRemote(ctx context.Context, p *models.Pipeline, req SyncSingleItemRequest, headers map[string]string) (string, error) {
	if req.Action == "delete_remote" {
		if err := s.pipelineClient.SyncDeleteExecutionSchemeRemote(ctx, req.SchemeData, headers); err != nil {
			return "", wrapRemoteSyncError(fmt.Sprintf("清理三方远程方案失败: %v", err), err)
		}
		return "已成功在三方系统中物理下架该方案", nil
	}

	if req.Action == "create_remote" || (req.LocalID != 0 && req.RemoteSchemeID == "") {
		localScheme := req.SchemeData
		if req.LocalID != 0 {
			if loaded, err := s.pipelineRepo.FindSchemeByIDPreloaded(ctx, req.LocalID); err == nil && loaded != nil {
				localScheme = *loaded
			}
		}

		newExtID, err := s.pipelineClient.SyncCreateExecutionSchemeRemote(ctx, p.PipelineID, &localScheme, headers)
		if err != nil {
			return "", wrapRemoteSyncError(fmt.Sprintf("在三方系统中创建方案失败: %v", err), err)
		}

		if req.LocalID != 0 {
			execSchemeName := strings.TrimSpace(localScheme.ExecutionSchemeName)
			if execSchemeName == "" {
				execSchemeName = localScheme.Name
			}
			dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultPipelineSyncDBTimeout)
			updErr := s.pipelineRepo.UpdateSchemeFields(dbCtx, req.LocalID, map[string]interface{}{
				"execution_scheme_id":    newExtID,
				"execution_scheme_name":  execSchemeName,
				"mr_binding_id":          localScheme.MRBindingID,
				"mr_binding_name":        localScheme.MRBindingName,
				"execution_plan_id":      localScheme.ExecutionPlanID,
				"execution_plan_name":    localScheme.ExecutionPlanName,
				"code_checker_task_id":   localScheme.CodeCheckerTaskID,
				"code_checker_task_name": localScheme.CodeCheckerTaskName,
			})
			dbCancel()
			if updErr != nil {
				log.Printf("[SyncSingleItem] Warning: failed writing back remote IDs for scheme %d: %v", req.LocalID, updErr)
			}
		}
		s.syncRepoCheckerTaskCache(ctx, localScheme.RepositoryID, localScheme.CodeCheckerTaskID, localScheme.CodeCheckerTaskName)
		return "已成功推送并在三方系统中新建该方案", nil
	}

	schemeTarget := req.SchemeData
	if req.LocalID != 0 {
		if loaded, err := s.pipelineRepo.FindSchemeByIDPreloaded(ctx, req.LocalID); err == nil && loaded != nil {
			schemeTarget = *loaded
		}
	}
	if schemeTarget.ExecutionSchemeID == "" {
		schemeTarget.ExecutionSchemeID = req.RemoteSchemeID
	}

	repoURL := ""
	if schemeTarget.Repository != nil {
		repoURL = schemeTarget.Repository.HTTPURL
		if repoURL == "" {
			repoURL = schemeTarget.Repository.URL
		}
	}
	if repoURL == "" && schemeTarget.RepositoryID != 0 && s.codeRepoRepo != nil {
		if r, err := s.codeRepoRepo.FindByID(ctx, schemeTarget.RepositoryID); err == nil && r != nil {
			repoURL = r.HTTPURL
			if repoURL == "" {
				repoURL = r.URL
			}
		}
	}

	switch req.Category {
	case "mr_binding":
		if schemeTarget.MRTrigger {
			if schemeTarget.MRBindingID == "" {
				newBindingID, err := s.pipelineClient.CreateMRBindingStep(ctx, p.PipelineID, &schemeTarget, schemeTarget.ExecutionSchemeID, repoURL, headers)
				if err != nil {
					return "", wrapRemoteSyncError(fmt.Sprintf("在三方创建 MR 绑定失败: %v", err), err)
				}
				schemeTarget.MRBindingID = newBindingID
				if req.LocalID != 0 {
					dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultPipelineSyncDBTimeout)
					updErr := s.pipelineRepo.UpdateSchemeFields(dbCtx, req.LocalID, map[string]interface{}{
						"mr_trigger":      true,
						"mr_binding_id":   newBindingID,
						"mr_binding_name": schemeTarget.Name,
					})
					dbCancel()
					if updErr != nil {
						log.Printf("[SyncSingleItem] Warning: failed updating MR binding fields for scheme %d: %v", req.LocalID, updErr)
					}
				}
			} else {
				if err := s.pipelineClient.SyncUpdateMRBindingRemote(ctx, &schemeTarget, repoURL, headers); err != nil {
					return "", wrapRemoteSyncError(fmt.Sprintf("更新三方 MR 绑定失败: %v", err), err)
				}
			}
		} else if schemeTarget.MRBindingID != "" {
			dummyScheme := models.ExecutionScheme{
				LocalPipelineID: req.PipelineID,
				MRBindingID:     schemeTarget.MRBindingID,
			}
			if err := s.pipelineClient.SyncDeleteExecutionSchemeRemote(ctx, dummyScheme, headers); err != nil {
				return "", wrapRemoteSyncError(fmt.Sprintf("解绑三方 MR 触发失败: %v", err), err)
			}
			if req.LocalID != 0 {
				dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultPipelineSyncDBTimeout)
				updErr := s.pipelineRepo.UpdateSchemeFields(dbCtx, req.LocalID, map[string]interface{}{
					"mr_trigger":      false,
					"mr_binding_id":   "",
					"mr_binding_name": "",
				})
				dbCancel()
				if updErr != nil {
					log.Printf("[SyncSingleItem] Warning: failed clearing MR binding fields for scheme %d: %v", req.LocalID, updErr)
				}
			}
		}
		return "已成功将 MR 触发配置推送同步至三方系统", nil

	case "execution_plan":
		if schemeTarget.DailyBuild {
			newPlanID, err := s.pipelineClient.CreateExecutionPlanStep(ctx, p.PipelineID, &schemeTarget, schemeTarget.ExecutionSchemeID, headers)
			if err != nil {
				return "", wrapRemoteSyncError(fmt.Sprintf("在三方创建执行计划失败: %v", err), err)
			}
			schemeTarget.ExecutionPlanID = newPlanID
			if req.LocalID != 0 {
				dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultPipelineSyncDBTimeout)
				updErr := s.pipelineRepo.UpdateSchemeFields(dbCtx, req.LocalID, map[string]interface{}{
					"daily_build":         true,
					"execution_plan_id":   newPlanID,
					"execution_plan_name": schemeTarget.Name,
				})
				dbCancel()
				if updErr != nil {
					log.Printf("[SyncSingleItem] Warning: failed updating execution plan fields for scheme %d: %v", req.LocalID, updErr)
				}
			}
		} else if schemeTarget.ExecutionPlanID != "" {
			dummyScheme := models.ExecutionScheme{
				ExecutionPlanID: schemeTarget.ExecutionPlanID,
			}
			if err := s.pipelineClient.SyncDeleteExecutionSchemeRemote(ctx, dummyScheme, headers); err != nil {
				return "", wrapRemoteSyncError(fmt.Sprintf("删除三方每日构建计划失败: %v", err), err)
			}
			if req.LocalID != 0 {
				dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultPipelineSyncDBTimeout)
				updErr := s.pipelineRepo.UpdateSchemeFields(dbCtx, req.LocalID, map[string]interface{}{
					"daily_build":         false,
					"execution_plan_id":   "",
					"execution_plan_name": "",
				})
				dbCancel()
				if updErr != nil {
					log.Printf("[SyncSingleItem] Warning: failed clearing execution plan fields for scheme %d: %v", req.LocalID, updErr)
				}
			}
		}
		return "已成功将每日构建计划推送同步至三方系统", nil

	default:
		if err := s.pipelineClient.SyncUpdateExecutionSchemeRemote(ctx, &schemeTarget, repoURL, headers); err != nil {
			return "", wrapRemoteSyncError(fmt.Sprintf("推送修改三方方案失败: %v", err), err)
		}
		return "已成功将执行方案配置推送修改至三方系统", nil
	}
}

func (s *PipelineSyncService) loadRepoURLMap(ctx context.Context) map[string]models.Repository {
	repoMap := make(map[string]models.Repository)
	if s.codeRepoRepo == nil {
		return repoMap
	}
	allRepos, err := s.codeRepoRepo.ListAll(ctx)
	if err != nil {
		log.Printf("[PipelineSync] Error pre-loading repositories from DB: %v", err)
		return repoMap
	}
	for _, r := range allRepos {
		if normalizedURL := utils.NormalizeGitURL(r.URL); normalizedURL != "" {
			repoMap[normalizedURL] = r
		}
	}
	return repoMap
}

func (s *PipelineSyncService) assembleRemoteSchemes(
	ctx context.Context,
	localPipelineID uint,
	remoteSchemesData []models.RemoteExecutionScheme,
	mrBindings []models.MRBinding,
	plans []models.RemoteExecutionPlan,
	repoMap map[string]models.Repository,
	headers map[string]string,
	logUnmatched bool,
) []models.ExecutionScheme {
	result := make([]models.ExecutionScheme, 0, len(remoteSchemesData))
	for _, remoteScheme := range remoteSchemesData {
		scheme := models.ExecutionScheme{
			ExecutionSchemeID:   remoteScheme.ID,
			ExecutionSchemeName: remoteScheme.Name,
			Name:                remoteScheme.Name,
			LocalPipelineID:     localPipelineID,
			CustomAttributes:    remoteScheme.CustomParameter,
			MRTrigger:           false,
			DailyBuild:          false,
		}

		var codeURL, branch string
		if remoteScheme.CustomParameter != "" {
			var cp struct {
				BuildParameters []struct {
					Name  string `json:"name"`
					Value string `json:"value"`
				} `json:"buildParameters"`
			}
			if err := json.Unmarshal([]byte(remoteScheme.CustomParameter), &cp); err == nil {
				for _, param := range cp.BuildParameters {
					switch param.Name {
					case "cmc_username":
						scheme.Username = param.Value
					case "cmc_password":
						scheme.Password = param.Value
					case "code_checker_task_id":
						scheme.CodeCheckerTaskID = param.Value
						if param.Value != "" {
							if taskName, nameErr := s.pipelineClient.GetCheckerTaskName(ctx, remoteScheme.Name, param.Value, headers); nameErr == nil {
								scheme.CodeCheckerTaskName = taskName
							} else {
								if logUnmatched {
									log.Printf("[SyncExecutionSchemes] Warning: failed to fetch checker task name for %s: %v", param.Value, nameErr)
								}
								scheme.CodeCheckerTaskName = remoteScheme.Name
							}
						}
					case "repository", "codehubTargetRepoHttpUrl":
						codeURL = param.Value
					case "branch", "selectedBranchs":
						branch = param.Value
					}
				}
			} else if logUnmatched {
				log.Printf("[SyncExecutionSchemes] Warning: failed to parse customParameter JSON for scheme %s: %v", remoteScheme.ID, err)
			}
		}

		for i := range mrBindings {
			if mrBindings[i].SchemeID == remoteScheme.ID {
				scheme.MRBindingID = mrBindings[i].ID
				scheme.MRBindingName = mrBindings[i].SchemeName
				scheme.MRTrigger = true
				if mrBindings[i].Branches != "" {
					branch = mrBindings[i].Branches
				}
				if mrBindings[i].CodeURL != "" {
					codeURL = mrBindings[i].CodeURL
				}
				break
			}
		}

		for i := range plans {
			if plans[i].PfkSchemeID == remoteScheme.ID {
				scheme.ExecutionPlanID = plans[i].ID
				scheme.ExecutionPlanName = plans[i].ScheduleName
				scheme.DailyBuild = true
				break
			}
		}

		scheme.Branch = branch

		if codeURL != "" {
			normalizedCodeURL := utils.NormalizeGitURL(codeURL)
			if r, found := repoMap[normalizedCodeURL]; found {
				rCopy := r
				scheme.RepositoryID = rCopy.ID
				scheme.Repository = &rCopy
			} else if logUnmatched {
				log.Printf("[SyncExecutionSchemes] Warning: CodeURL %s (normalized: %s) not found in local mirrors", codeURL, normalizedCodeURL)
			}
		}

		result = append(result, scheme)
	}
	return result
}

func (s *PipelineSyncService) syncRepoCheckerTaskCache(ctx context.Context, repoID uint, taskID, taskName string) {
	if s.codeRepoRepo == nil || repoID == 0 || taskID == "" {
		return
	}
	r, err := s.codeRepoRepo.FindByID(ctx, repoID)
	if err != nil || r == nil {
		return
	}
	if r.CodeCheckerTaskID != taskID || r.CodeCheckerTaskName != taskName {
		if updErr := s.codeRepoRepo.UpdateCheckerTask(ctx, r.ID, taskID, taskName); updErr != nil {
			log.Printf("[PipelineSync] Warning: failed to update repo checker cache (repo=%d): %v", repoID, updErr)
		}
	}
}
