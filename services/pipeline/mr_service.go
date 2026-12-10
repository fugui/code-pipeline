package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/svcerr"
)

const defaultIgnoredWebhookLogInterval = 5 * time.Minute

// WebhookCodeChange 表示 Webhook 回调中的代码变更路径项
type WebhookCodeChange struct {
	OldPath string `json:"old_path"`
	NewPath string `json:"new_path"`
}

// WebhookPayload 表示代码托管平台 MR Webhook 回调载荷
type WebhookPayload struct {
	ObjectKind string `json:"object_kind"`
	Project    struct {
		Name       string `json:"name"`
		HttpUrl    string `json:"git_http_url"`
		HttpUrlAlt string `json:"http_url"`
	} `json:"project"`
	Repository struct {
		Name    string `json:"name"`
		HttpUrl string `json:"homepage"`
	} `json:"repository"`
	User struct {
		Name     string `json:"name"`
		Username string `json:"username"`
	} `json:"user"`
	ObjectAttributes struct {
		Id           int64               `json:"id"`
		Iid          int64               `json:"iid"`
		Title        string              `json:"title"`
		SourceBranch string              `json:"source_branch"`
		TargetBranch string              `json:"target_branch"`
		Action       string              `json:"action"`
		Url          string              `json:"url"`
		CodeChanges  []WebhookCodeChange `json:"code_changes"`
	} `json:"object_attributes"`
	CodeChanges []WebhookCodeChange `json:"code_changes"`
}

// WebhookHandleResult 表示 Webhook 处理结果
type WebhookHandleResult struct {
	Ignored bool
	Reason  string
	EventID uint
}

// MRService 封装 MR Webhook 入库、事件查询与托管平台实时 MR 并发聚合服务
type MRService struct {
	mrExecRepo    repositories.MrExecutionRepository
	codeRepoRepo  repositories.CodeRepoRepository
	codehubClient codehub.Client

	ignoredLogMu       sync.Mutex
	ignoredLogInterval time.Duration
	ignoredLastLogAt   time.Time
	ignoredCount       uint64
	ignoredByKind      map[string]uint64
	logf               func(string, ...interface{})
}

// NewMRService 构造 MR 领域服务
func NewMRService(
	mrExecRepo repositories.MrExecutionRepository,
	codeRepoRepo repositories.CodeRepoRepository,
	codehubClient codehub.Client,
) *MRService {
	return &MRService{
		mrExecRepo:         mrExecRepo,
		codeRepoRepo:       codeRepoRepo,
		codehubClient:      codehubClient,
		ignoredLogInterval: defaultIgnoredWebhookLogInterval,
		ignoredByKind:      make(map[string]uint64),
		logf:               log.Printf,
	}
}

// ListMrEvents 分页查询 MR Webhook 事件
func (s *MRService) ListMrEvents(ctx context.Context, filter repositories.MrEventListFilter) ([]models.MrEvent, int64, error) {
	events, total, err := s.mrExecRepo.ListMrEventsPaginated(ctx, filter)
	if err != nil {
		return nil, 0, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch events", err)
	}
	return events, total, nil
}

// GetMrEventDetail 查询单条 MR Webhook 事件详情
func (s *MRService) GetMrEventDetail(ctx context.Context, id uint) (*models.MrEvent, error) {
	event, err := s.mrExecRepo.FindMrEventByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "Event not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch event", err)
	}
	return event, nil
}

// GetMrListFromGit 按仓库或全量活跃仓库有界并发拉取远程 MR 列表
func (s *MRService) GetMrListFromGit(ctx context.Context, repoID *uint, headers map[string]string) ([]codehub.GitMr, error) {
	var targetRepos []models.Repository
	if repoID != nil {
		repo, err := s.codeRepoRepo.FindActiveByID(ctx, *repoID)
		if err != nil {
			if errors.Is(err, repositories.ErrNotFound) {
				return nil, svcerr.NewServiceError(http.StatusNotFound, "Repository not found or inactive")
			}
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch repository", err)
		}
		if repo.ProjectID == "" {
			return []codehub.GitMr{}, nil
		}
		targetRepos = append(targetRepos, *repo)
	} else {
		repos, err := s.codeRepoRepo.ListActive(ctx)
		if err != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to fetch repositories", err)
		}
		targetRepos = repos
	}

	return FetchReposMRsConcurrently(ctx, targetRepos, headers, s.codehubClient, DefaultMRMaxConcurrency), nil
}

func (s *MRService) recordIgnoredWebhook(kind, eventHeader string) {
	normalizedKind := strings.TrimSpace(kind)
	if normalizedKind == "" {
		normalizedKind = "<empty>"
	}

	s.ignoredLogMu.Lock()
	defer s.ignoredLogMu.Unlock()

	interval := s.ignoredLogInterval
	if interval <= 0 {
		interval = defaultIgnoredWebhookLogInterval
	}
	logFn := s.logf
	if logFn == nil {
		logFn = log.Printf
	}

	now := time.Now()
	if s.ignoredLastLogAt.IsZero() {
		s.ignoredLastLogAt = now
		logFn("[Webhook] Ignored non-MR event: kind=%q, header=%q (后续非 MR 事件将每 %s 汇总输出)", kind, eventHeader, interval)
		return
	}

	s.ignoredCount++
	if s.ignoredByKind == nil {
		s.ignoredByKind = make(map[string]uint64)
	}
	s.ignoredByKind[normalizedKind]++

	elapsed := now.Sub(s.ignoredLastLogAt)
	if elapsed < interval {
		return
	}

	keys := make([]string, 0, len(s.ignoredByKind))
	for k := range s.ignoredByKind {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, s.ignoredByKind[k]))
	}

	logFn("[Webhook] Ignored %d non-MR events in last %s (%s)", s.ignoredCount, elapsed.Round(time.Millisecond), strings.Join(parts, ", "))
	s.ignoredCount = 0
	s.ignoredByKind = make(map[string]uint64)
	s.ignoredLastLogAt = now
}

// HandleWebhook 解析并入库 MR Webhook 回调事件
func (s *MRService) HandleWebhook(ctx context.Context, rawBytes []byte, eventHeader string) (*WebhookHandleResult, error) {
	rawJSON := string(rawBytes)
	var payload WebhookPayload
	if err := json.Unmarshal(rawBytes, &payload); err != nil {
		log.Printf("[Webhook] JSON parse error: %v. Raw body: %s", err, rawJSON)
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "Invalid JSON format")
	}

	isMR := payload.ObjectKind == "merge_request" || eventHeader == "Merge Request Hook" || eventHeader == "Merge Request"
	if !isMR {
		s.recordIgnoredWebhook(payload.ObjectKind, eventHeader)
		return &WebhookHandleResult{
			Ignored: true,
			Reason:  "not a merge request event",
		}, nil
	}

	repoName := payload.Project.Name
	if repoName == "" {
		repoName = payload.Repository.Name
	}
	if repoName == "" {
		repoName = "未知仓库"
	}

	repoURL := payload.Project.HttpUrl
	if repoURL == "" {
		repoURL = payload.Project.HttpUrlAlt
	}
	if repoURL == "" {
		repoURL = payload.Repository.HttpUrl
	}

	authorName := payload.User.Name
	if authorName == "" {
		authorName = payload.User.Username
	}
	if authorName == "" {
		authorName = "匿名推送者"
	}

	action := payload.ObjectAttributes.Action
	if action == "" {
		action = "push"
	}

	allChanges := append([]WebhookCodeChange{}, payload.CodeChanges...)
	if payload.ObjectAttributes.CodeChanges != nil {
		allChanges = append(allChanges, payload.ObjectAttributes.CodeChanges...)
	}

	var protoFiles []string
	isProtoChange := false
	for _, change := range allChanges {
		filePath := change.NewPath
		if filePath == "" {
			filePath = change.OldPath
		}
		if filePath != "" && (strings.HasSuffix(filePath, ".proto") || strings.Contains(filePath, "pg/")) {
			isProtoChange = true
			exists := false
			for _, f := range protoFiles {
				if f == filePath {
					exists = true
					break
				}
			}
			if !exists {
				protoFiles = append(protoFiles, filePath)
			}
		}
	}

	protoFilesJSON := "[]"
	if len(protoFiles) > 0 {
		if jBytes, errMarshal := json.Marshal(protoFiles); errMarshal == nil {
			protoFilesJSON = string(jBytes)
		}
	}

	event := models.MrEvent{
		MrID:           payload.ObjectAttributes.Id,
		MrNum:          payload.ObjectAttributes.Iid,
		RepoName:       repoName,
		RepoURL:        repoURL,
		Title:          payload.ObjectAttributes.Title,
		SourceBranch:   payload.ObjectAttributes.SourceBranch,
		TargetBranch:   payload.ObjectAttributes.TargetBranch,
		Author:         authorName,
		Action:         action,
		MrURL:          payload.ObjectAttributes.Url,
		Payload:        rawJSON,
		IsProtoChange:  isProtoChange,
		InterfaceFiles: protoFilesJSON,
		CreatedAt:      time.Now(),
	}

	if err := s.mrExecRepo.CreateMrEvent(ctx, &event); err != nil {
		log.Printf("[Webhook] Database insert failed: %v", err)
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to save webhook event", err)
	}

	log.Printf("[Webhook] Successfully recorded MR event: %s (#%d) action=%s by %s", repoName, event.MrNum, action, authorName)
	return &WebhookHandleResult{EventID: event.ID}, nil
}
