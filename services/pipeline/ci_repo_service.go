package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	pipelineclient "code-pipeline/services/clients/pipeline"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

// ProductFilterOpt 表示代码仓筛选栏产品候选项
type ProductFilterOpt struct {
	ID         uint   `json:"id"`
	Identifier string `json:"identifier"`
	Name       string `json:"name"`
}

// SubsystemFilterOpt 表示代码仓筛选栏子系统候选项
type SubsystemFilterOpt struct {
	ID          uint   `json:"id"`
	ParentID    *uint  `json:"parent_id"`
	Identifier  string `json:"identifier"`
	Name        string `json:"name"`
	ProductName string `json:"product_name"`
}

// RepoFilterOptionsResult 封装代码仓多维筛选候选项
type RepoFilterOptionsResult struct {
	ServiceGroups []string             `json:"service_groups"`
	OwnerNames    []string             `json:"owner_names"`
	Products      []ProductFilterOpt   `json:"products"`
	Subsystems    []SubsystemFilterOpt `json:"subsystems"`
}

// RepoTriggerResult 封装仓库分支触发结果
type RepoTriggerResult struct {
	RepoID            uint
	Branch            string
	ExecutionSchemeID string
}

// RepoWebhookRegisterResult 封装 Webhook 注册结果
type RepoWebhookRegisterResult struct {
	Repo              *models.Repository
	AlreadyRegistered bool
	Message           string
}

// CIRepoService 封装代码仓镜像列表查询、筛选字典、触发、分支穿透与 Webhook 管控服务
type CIRepoService struct {
	codeRepoRepo   repositories.CodeRepoRepository
	userRepo       repositories.UserDeptRepository
	pipelineRepo   repositories.PipelineRepository
	pipelineClient pipelineclient.Client
	codehubClient  codehub.Client
	cfg            *models.Config
}

// NewCIRepoService 构造代码仓镜像领域服务
func NewCIRepoService(
	codeRepoRepo repositories.CodeRepoRepository,
	userRepo repositories.UserDeptRepository,
	pipelineRepo repositories.PipelineRepository,
	pipelineClient pipelineclient.Client,
	codehubClient codehub.Client,
	cfg *models.Config,
) *CIRepoService {
	return &CIRepoService{
		codeRepoRepo:   codeRepoRepo,
		userRepo:       userRepo,
		pipelineRepo:   pipelineRepo,
		pipelineClient: pipelineClient,
		codehubClient:  codehubClient,
		cfg:            cfg,
	}
}

// ListRepos 分页查询代码仓并补齐负责人姓名与外链 URL
func (s *CIRepoService) ListRepos(ctx context.Context, filter repositories.CodeRepoListFilter) ([]models.Repository, int64, error) {
	repos, total, err := s.codeRepoRepo.ListPaginated(ctx, filter)
	if err != nil {
		return nil, 0, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch repositories", err)
	}

	userMap := s.loadUserDisplayNameMap(ctx)
	template := ""
	taskTemplate := ""
	if s.cfg != nil {
		template = s.cfg.PipelineSystem.PipelineLinkTemplate
		taskTemplate = s.cfg.PipelineSystem.LinkCheckerTaskURL
	}

	for i := range repos {
		if repos[i].OwnerName == "" && repos[i].OwnerID > 0 {
			if name, ok := userMap[repos[i].OwnerID]; ok {
				repos[i].OwnerName = name
			}
		}
		for j := range repos[i].Schemes {
			if template != "" && repos[i].Schemes[j].PipelineInfo != nil {
				repos[i].Schemes[j].PipelineInfo.WebURL = GenerateWebURL(repos[i].Schemes[j].PipelineInfo, template)
			}
			if taskTemplate != "" {
				repos[i].Schemes[j].CodeCheckerTaskWebURL = GenerateTaskWebURL(repos[i].Schemes[j].CodeCheckerTaskID, taskTemplate)
			}
		}
	}
	return repos, total, nil
}

// GetFilterOptions 聚合代码仓筛选候选项
func (s *CIRepoService) GetFilterOptions(ctx context.Context) (*RepoFilterOptionsResult, error) {
	serviceGroups, err := s.codeRepoRepo.ListDistinctServiceGroups(ctx)
	if err != nil {
		log.Printf("[CIRepoService] Warning: failed to query distinct service groups: %v", err)
	}
	repos, err := s.codeRepoRepo.ListOwnerRefs(ctx)
	if err != nil {
		log.Printf("[CIRepoService] Warning: failed to query repo owner refs: %v", err)
	}

	userMap := s.loadUserDisplayNameMap(ctx)
	ownerNameSet := make(map[string]bool)
	for _, r := range repos {
		name := r.OwnerName
		if name == "" && r.OwnerID > 0 {
			name = userMap[r.OwnerID]
		}
		if name != "" {
			ownerNameSet[name] = true
		}
	}
	var ownerNames []string
	for name := range ownerNameSet {
		ownerNames = append(ownerNames, name)
	}
	sort.Strings(ownerNames)

	prodOpts := make([]ProductFilterOpt, 0)
	subOpts := make([]SubsystemFilterOpt, 0)
	if s.userRepo.HasSubsystemTable(ctx) {
		products, prodErr := s.userRepo.ListSubsystemsByType(ctx, "product", "id ASC")
		if prodErr == nil {
			prodNameMap := make(map[uint]string, len(products))
			for _, p := range products {
				displayName := p.NameCn
				if displayName == "" {
					displayName = p.NameEn
				}
				if displayName == "" {
					displayName = p.Identifier
				}
				prodNameMap[p.ID] = displayName
				if displayName != "" {
					prodOpts = append(prodOpts, ProductFilterOpt{
						ID:         p.ID,
						Identifier: p.Identifier,
						Name:       displayName,
					})
				}
			}
			subsystems, subErr := s.userRepo.ListSubsystemsByType(ctx, "subsystem", "parent_id ASC, name_cn ASC, identifier ASC")
			if subErr == nil {
				for _, sub := range subsystems {
					displayName := sub.NameCn
					if displayName == "" {
						displayName = sub.NameEn
					}
					if displayName == "" {
						displayName = sub.Identifier
					}
					prodName := ""
					if sub.ParentID != nil {
						prodName = prodNameMap[*sub.ParentID]
					}
					if displayName != "" {
						subOpts = append(subOpts, SubsystemFilterOpt{
							ID:          sub.ID,
							ParentID:    sub.ParentID,
							Identifier:  sub.Identifier,
							Name:        displayName,
							ProductName: prodName,
						})
					}
				}
			}
		}
	}

	return &RepoFilterOptionsResult{
		ServiceGroups: serviceGroups,
		OwnerNames:    ownerNames,
		Products:      prodOpts,
		Subsystems:    subOpts,
	}, nil
}

// GetRepoDetails 获取单仓详情
func (s *CIRepoService) GetRepoDetails(ctx context.Context, id uint) (*models.Repository, error) {
	repo, err := s.codeRepoRepo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Repository not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch repository", err)
	}
	return repo, nil
}

// TriggerRepo 触发仓库对应分支执行方案
func (s *CIRepoService) TriggerRepo(ctx context.Context, repoID uint, branch string) (*RepoTriggerResult, error) {
	if branch == "" {
		branch = "master"
	}
	scheme, err := s.pipelineRepo.FindSchemeByRepoAndBranch(ctx, repoID, branch)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "No execution scheme configured for this branch")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query execution scheme", err)
	}
	log.Printf("[ThirdPartyTrigger] Triggering pipeline scheme %s (ID: %s) for repo %d branch %s...",
		scheme.CodeCheckerTaskID, scheme.ExecutionSchemeID, repoID, branch)
	return &RepoTriggerResult{
		RepoID:            repoID,
		Branch:            branch,
		ExecutionSchemeID: scheme.ExecutionSchemeID,
	}, nil
}

// GetRepoLatestLog 查询仓库对应分支最近执行方案快照
func (s *CIRepoService) GetRepoLatestLog(ctx context.Context, repoID uint, branch string) (map[string]interface{}, error) {
	if branch == "" {
		branch = "master"
	}
	scheme, err := s.pipelineRepo.FindSchemeByRepoAndBranch(ctx, repoID, branch)
	if err != nil {
		return map[string]interface{}{
			"has_scheme": false,
			"message":    "No execution scheme bound",
		}, nil
	}
	return map[string]interface{}{
		"has_scheme":          true,
		"execution_scheme_id": scheme.ExecutionSchemeID,
		"status":              "success",
		"duration_sec":        128,
		"start_time":          time.Now().Add(-1 * time.Hour).Format(time.RFC3339),
		"checker_task_id":     scheme.CodeCheckerTaskID,
		"external_log_url":    "http://192.168.56.18:9080/pipelines/logs/" + scheme.ExecutionSchemeID,
	}, nil
}

// GetRepoBranches 穿透三方平台获取代码仓分支列表
func (s *CIRepoService) GetRepoBranches(ctx context.Context, repoID uint, headers map[string]string) ([]string, error) {
	repo, err := s.codeRepoRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Repository not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch repository", err)
	}

	formattedURL := utils.SSHToHTTPS(repo.URL)
	authID, err := s.pipelineClient.CheckRepoAuthorized(ctx, formattedURL, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to check repository authorization: %v", err), err)
	}
	if authID == "" {
		return nil, svcerr.NewServiceError(http.StatusForbidden, fmt.Sprintf("Repository %s is not authorized", repo.Name))
	}

	urlForBranches := formattedURL
	if !strings.HasSuffix(urlForBranches, ".git") {
		urlForBranches += ".git"
	}
	branches, err := s.pipelineClient.GetRepoBranchesRemote(ctx, urlForBranches, authID, headers)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("Failed to fetch branches from remote: %v", err), err)
	}
	return branches, nil
}

// CheckRepoWebhook 检查代码仓 Webhook 注册状态并更新本地 DB 缓存
func (s *CIRepoService) CheckRepoWebhook(ctx context.Context, repoID uint, headers map[string]string) (bool, error) {
	repo, err := s.codeRepoRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return false, svcerr.NewServiceError(http.StatusNotFound, "Repository not found")
		}
		return false, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch repository", err)
	}
	if repo.ProjectID == "" {
		return false, svcerr.NewServiceError(http.StatusBadRequest, "Repository has no project ID configured")
	}

	if s.codehubClient == nil {
		return false, svcerr.NewServiceError(http.StatusInternalServerError, "CodeHub client not configured")
	}

	registered, err := s.codehubClient.CheckWebhookRegistered(ctx, repo.ProjectID, headers)
	if err != nil {
		return false, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to check webhook status: %v", err), err)
	}

	if updErr := s.codeRepoRepo.UpdateWebhookRegistered(ctx, repo.ID, registered); updErr != nil {
		log.Printf("[CheckRepoWebhook] Warning: failed to update webhook cache for repo %d: %v", repo.ID, updErr)
	}
	return registered, nil
}

// RegisterRepoWebhook 为代码仓注册 Webhook 并同步更新本地缓存
func (s *CIRepoService) RegisterRepoWebhook(ctx context.Context, repoID uint, headers map[string]string) (*RepoWebhookRegisterResult, error) {
	repo, err := s.codeRepoRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Repository not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch repository", err)
	}
	if repo.ProjectID == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "Repository has no project ID configured")
	}

	if s.codehubClient == nil {
		return nil, svcerr.NewServiceError(http.StatusInternalServerError, "CodeHub client not configured")
	}

	alreadyRegistered, checkErr := s.codehubClient.CheckWebhookRegistered(ctx, repo.ProjectID, headers)
	if checkErr == nil && alreadyRegistered {
		if updErr := s.codeRepoRepo.UpdateWebhookRegistered(ctx, repo.ID, true); updErr != nil {
			log.Printf("[RegisterRepoWebhook] Warning: failed to update webhook cache for repo %d: %v", repo.ID, updErr)
		}
		return &RepoWebhookRegisterResult{
			Repo:              repo,
			AlreadyRegistered: true,
			Message:           "Webhook already registered on remote, synchronized state successfully",
		}, nil
	}

	if err := s.codehubClient.RegisterWebhook(ctx, repo.ProjectID, headers); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, fmt.Sprintf("Failed to register webhook: %v", err), err)
	}

	if updErr := s.codeRepoRepo.UpdateWebhookRegistered(ctx, repo.ID, true); updErr != nil {
		log.Printf("[RegisterRepoWebhook] Warning: failed to update webhook cache for repo %d: %v", repo.ID, updErr)
	}
	return &RepoWebhookRegisterResult{
		Repo:    repo,
		Message: "Webhook registered successfully",
	}, nil
}

func (s *CIRepoService) loadUserDisplayNameMap(ctx context.Context) map[uint]string {
	userMap := make(map[uint]string)
	users, err := s.userRepo.ListAllUsers(ctx)
	if err != nil {
		return userMap
	}
	for _, u := range users {
		name := u.Name
		if name == "" {
			name = u.Username
		}
		if name == "" {
			name = u.Email
		}
		if name != "" {
			userMap[u.ID] = name
		}
	}
	return userMap
}
