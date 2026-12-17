package governance

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/utils"
)

// BranchAuditor 定义分支清理与恢复完成后刷新单仓分支缓存的最小接口
type BranchAuditor interface {
	AuditSingleRepoBranches(ctx context.Context, repoID uint) error
}

// Service 聚合代码仓治理专项（站内通知、R1 四象限评估、R3/R4/R5/R6）所需依赖与配置
type Service struct {
	govRepo       repositories.GovernanceRepository
	managedRepo   repositories.ManagedRepoRepository
	groupRepo     repositories.ManagedGroupRepository
	userRepo      repositories.UserDeptRepository
	codeRepoRepo  repositories.CodeRepoRepository
	approvalRepo  repositories.ApprovalRepository
	codehubClient codehub.Client
	branchAuditor BranchAuditor
	cfg           *models.Config
	httpClient    *http.Client

	cleanupMu         sync.Mutex
	cleanupRootCtx    context.Context
	cleanupRootCancel context.CancelFunc
	cleanupJobCancels map[uint]context.CancelFunc
	cleanupWG         sync.WaitGroup
}

// NewService 构造注入治理仓储、基础仓储与外部客户端的治理领域服务
func NewService(
	govRepo repositories.GovernanceRepository,
	managedRepo repositories.ManagedRepoRepository,
	groupRepo repositories.ManagedGroupRepository,
	userRepo repositories.UserDeptRepository,
	codeRepoRepo repositories.CodeRepoRepository,
	approvalRepo repositories.ApprovalRepository,
	codehubClient codehub.Client,
	branchAuditor BranchAuditor,
	cfg *models.Config,
	httpClient *http.Client,
) *Service {
	if httpClient == nil {
		httpClient = utils.NewInsecureHTTPClient(0)
	}
	return &Service{
		govRepo:           govRepo,
		managedRepo:       managedRepo,
		groupRepo:         groupRepo,
		userRepo:          userRepo,
		codeRepoRepo:      codeRepoRepo,
		approvalRepo:      approvalRepo,
		codehubClient:     codehubClient,
		branchAuditor:     branchAuditor,
		cfg:               cfg,
		httpClient:        httpClient,
		cleanupJobCancels: make(map[uint]context.CancelFunc),
	}
}

// StartBackground 初始化治理后台上下文并回收上次进程意外中断遗留的清理任务
func (s *Service) StartBackground(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.cleanupMu.Lock()
	if s.cleanupRootCtx == nil {
		s.cleanupRootCtx, s.cleanupRootCancel = context.WithCancel(ctx)
	}
	s.cleanupMu.Unlock()

	if s.govRepo != nil {
		if affected, err := s.govRepo.CancelActiveCleanupJobs(ctx, "服务重启，上次批量分支清理任务已异常中断"); err != nil {
			log.Printf("[Governance] 清理遗留批量分支清理任务失败: %v", err)
		} else if affected > 0 {
			log.Printf("[Governance] 启动恢复：已将 %d 个遗留未完成分支清理任务标记为 cancelled", affected)
		}
	}
}

// Stop 发送取消信号通知所有运行中的批量清理 Worker 退出
func (s *Service) Stop() {
	s.cleanupMu.Lock()
	cancel := s.cleanupRootCancel
	s.cleanupRootCancel = nil
	s.cleanupRootCtx = nil
	s.cleanupMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Wait 阻塞等待所有批量清理后台协程退出
func (s *Service) Wait() {
	s.cleanupWG.Wait()
}

func (s *Service) effectiveExemptTags() []string {
	if s != nil && s.cfg != nil && len(s.cfg.Governance.ExemptRepoTags) > 0 {
		return s.cfg.Governance.ExemptRepoTags
	}
	return []string{"tool", "verify", "validation", "demo", "sandbox", "工具仓", "验证仓"}
}

func (s *Service) effectiveCleanupWhitelist() []string {
	if s != nil && s.cfg != nil && len(s.cfg.Governance.BranchCleanupWhitelist) > 0 {
		return s.cfg.Governance.BranchCleanupWhitelist
	}
	return []string{"master", "main", "develop", "release/*", "hotfix/*"}
}

func (s *Service) effectiveCleanupConcurrency() int {
	if s != nil && s.cfg != nil && s.cfg.Governance.BranchCleanupConcurrency > 0 {
		return s.cfg.Governance.BranchCleanupConcurrency
	}
	return 5
}

func (s *Service) effectiveUnmergedCandidateDays() int {
	if s != nil && s.cfg != nil && s.cfg.Governance.UnmergedCandidateDays > 0 {
		return s.cfg.Governance.UnmergedCandidateDays
	}
	return 365
}

func (s *Service) effectiveOverdueCooldownHours() int {
	if s != nil && s.cfg != nil && s.cfg.Governance.OverdueEscalationCooldownHours > 0 {
		return s.cfg.Governance.OverdueEscalationCooldownHours
	}
	return 72
}

func (s *Service) effectiveExemptionRemindDays() []int {
	if s != nil && s.cfg != nil && len(s.cfg.Governance.ExemptionRemindDays) > 0 {
		return s.cfg.Governance.ExemptionRemindDays
	}
	return []int{7, 3}
}

func (s *Service) effectiveDailySnapshotRetentionDays() int {
	if s != nil && s.cfg != nil && s.cfg.Governance.DailySnapshotRetentionDays > 0 {
		return s.cfg.Governance.DailySnapshotRetentionDays
	}
	return 180
}

// ParseRepoTags 解析逗号/空格/JSON 数组格式的仓库标签列表并做去重清洗
func ParseRepoTags(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var rawItems []string
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		if err := json.Unmarshal([]byte(trimmed), &rawItems); err != nil {
			inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, "["), "]")
			rawItems = strings.FieldsFunc(inner, isTagSeparator)
		}
	} else {
		rawItems = strings.FieldsFunc(trimmed, isTagSeparator)
	}
	seen := make(map[string]bool, len(rawItems))
	out := make([]string, 0, len(rawItems))
	for _, it := range rawItems {
		clean := strings.TrimSpace(strings.Trim(it, "\"'`"))
		if clean == "" {
			continue
		}
		lower := strings.ToLower(clean)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, clean)
	}
	return out
}

func isTagSeparator(r rune) bool {
	return r == ',' || r == '，' || r == ';' || r == '；' || r == ' ' || r == '\t' || r == '\n'
}

// MatchExemptTag 判断仓库标签是否命中标准豁免标签集（大小写不敏感），返回命中的标准标签
func MatchExemptTag(rawTags string, exemptTags []string) (string, bool) {
	parsed := ParseRepoTags(rawTags)
	if len(parsed) == 0 || len(exemptTags) == 0 {
		return "", false
	}
	exemptSet := make(map[string]string, len(exemptTags))
	for _, et := range exemptTags {
		c := strings.TrimSpace(et)
		if c != "" {
			exemptSet[strings.ToLower(c)] = c
		}
	}
	for _, t := range parsed {
		if matched, ok := exemptSet[strings.ToLower(t)]; ok {
			return matched, true
		}
	}
	return "", false
}
