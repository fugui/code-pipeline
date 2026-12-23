package compliance

import (
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultComplianceDBTimeout = 10 * time.Second
	defaultAuthDeniedCacheTTL  = 30 * time.Minute
)

// ErrComplianceExemptionLookupFailed 表示查询有效合规豁免失败（Fail-Closed，不允许用空豁免集继续算分落库）
var ErrComplianceExemptionLookupFailed = errors.New("查询有效合规豁免失败")

type authDeniedCacheEntry struct {
	err       error
	expiresAt time.Time
}

func newComplianceDBContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), defaultComplianceDBTimeout)
}

// ComplianceService 封装合规基线管理、单仓/全仓合规巡检与管控大盘统计服务
type ComplianceService struct {
	complianceRepo     repositories.ComplianceRepository
	managedRepo        repositories.ManagedRepoRepository
	groupRepo          repositories.ManagedGroupRepository
	approvalRepo       repositories.ApprovalRepository
	codehubClient      codehub.Client
	codeRepoRepo       repositories.CodeRepoRepository
	pipelineRepo       repositories.PipelineRepository
	committerRepo      repositories.CommitterRepository
	cfg                *models.Config
	oauthResolver      codehub.OAuthTokenResolver
	authDeniedMu       sync.RWMutex
	authDeniedCache    map[uint]authDeniedCacheEntry
	authDeniedCacheTTL time.Duration
}

// NewComplianceService 构造注入仓储、CodeHub 客户端与配置的合规服务
func NewComplianceService(
	complianceRepo repositories.ComplianceRepository,
	managedRepo repositories.ManagedRepoRepository,
	groupRepo repositories.ManagedGroupRepository,
	approvalRepo repositories.ApprovalRepository,
	codehubClient codehub.Client,
	codeRepoRepo repositories.CodeRepoRepository,
	pipelineRepo repositories.PipelineRepository,
	committerRepo repositories.CommitterRepository,
	cfg *models.Config,
) *ComplianceService {
	return &ComplianceService{
		complianceRepo:     complianceRepo,
		managedRepo:        managedRepo,
		groupRepo:          groupRepo,
		approvalRepo:       approvalRepo,
		codehubClient:      codehubClient,
		codeRepoRepo:       codeRepoRepo,
		pipelineRepo:       pipelineRepo,
		committerRepo:      committerRepo,
		cfg:                cfg,
		authDeniedCache:    make(map[uint]authDeniedCacheEntry),
		authDeniedCacheTTL: defaultAuthDeniedCacheTTL,
	}
}

// SetOAuthTokenResolver 注入用户 OAuth 凭证解析器（nil 时单仓复检全部回落服务 token）
func (s *ComplianceService) SetOAuthTokenResolver(resolver codehub.OAuthTokenResolver) {
	s.oauthResolver = resolver
}

func (s *ComplianceService) resolveRepoResourcePath(ctx context.Context, repo *models.ManagedRepository) string {
	if repo == nil {
		return ""
	}
	if p := codehub.ResolveRepoResourcePath(repo, ""); p != "" && (strings.Contains(p, "/") || repo.ManagedGroupID == 0) {
		return p
	}
	groupPath := strings.Trim(strings.TrimSpace(repo.ManagedGroup.FullPath), "/")
	if groupPath == "" && repo.ManagedGroupID != 0 && s.managedRepo != nil {
		if loaded, err := s.managedRepo.FindByIDPreloaded(ctx, repo.ID); err == nil && loaded != nil {
			groupPath = strings.Trim(strings.TrimSpace(loaded.ManagedGroup.FullPath), "/")
		}
	}
	return codehub.ResolveRepoResourcePath(repo, groupPath)
}

func (s *ComplianceService) resolveIdentity(ctx context.Context, userID uint, repo *models.ManagedRepository) (codehub.Client, string) {
	repoPath := ""
	if repo != nil && s.oauthResolver != nil && s.oauthResolver.Enabled() && userID != 0 {
		repoPath = s.resolveRepoResourcePath(ctx, repo)
	}
	return codehub.ResolveIdentityClient(ctx, s.codehubClient, s.oauthResolver, s.cfg, userID, repoPath)
}

// WithAuthDeniedCacheTTL 覆写后台巡检 401/403 仓库负缓存的有效期（<= 0 表示禁用负缓存）
func (s *ComplianceService) WithAuthDeniedCacheTTL(ttl time.Duration) *ComplianceService {
	s.authDeniedMu.Lock()
	s.authDeniedCacheTTL = ttl
	s.authDeniedMu.Unlock()
	return s
}

// ClearAuthDeniedCache 清除指定仓库的 401/403 负缓存（0 表示清空全部）
func (s *ComplianceService) ClearAuthDeniedCache(repoID uint) {
	s.authDeniedMu.Lock()
	defer s.authDeniedMu.Unlock()
	if s.authDeniedCache == nil {
		return
	}
	if repoID == 0 {
		s.authDeniedCache = make(map[uint]authDeniedCacheEntry)
		return
	}
	delete(s.authDeniedCache, repoID)
}

func (s *ComplianceService) getCachedAuthDeniedErr(repoID uint) (error, bool) {
	if s == nil || repoID == 0 {
		return nil, false
	}
	s.authDeniedMu.RLock()
	ttl := s.authDeniedCacheTTL
	entry, ok := s.authDeniedCache[repoID]
	s.authDeniedMu.RUnlock()
	if ttl <= 0 || !ok {
		return nil, false
	}
	if time.Now().After(entry.expiresAt) {
		s.authDeniedMu.Lock()
		if curr, exists := s.authDeniedCache[repoID]; exists && time.Now().After(curr.expiresAt) {
			delete(s.authDeniedCache, repoID)
		}
		s.authDeniedMu.Unlock()
		return nil, false
	}
	return entry.err, true
}

func (s *ComplianceService) setAuthDeniedCache(repoID uint, err error) {
	if s == nil || repoID == 0 || err == nil {
		return
	}
	s.authDeniedMu.Lock()
	defer s.authDeniedMu.Unlock()
	if s.authDeniedCacheTTL <= 0 {
		return
	}
	if s.authDeniedCache == nil {
		s.authDeniedCache = make(map[uint]authDeniedCacheEntry)
	}
	s.authDeniedCache[repoID] = authDeniedCacheEntry{
		err:       err,
		expiresAt: time.Now().Add(s.authDeniedCacheTTL),
	}
}

// severityWeight 返回严重度对应的权重
func severityWeight(severity string) int {
	switch severity {
	case "critical":
		return 3
	case "important":
		return 2
	case "suggestion":
		return 1
	default:
		return 1
	}
}

// calculateGrade 根据分数计算合规等级
func calculateGrade(score int) string {
	switch {
	case score >= 90:
		return "A"
	case score >= 70:
		return "B"
	case score >= 50:
		return "C"
	default:
		return "D"
	}
}

func (s *ComplianceService) resolveDelegatedCandidates(ctx context.Context, repo *models.ManagedRepository) []codehub.DelegatedTokenCandidate {
	if repo == nil || s.oauthResolver == nil || !s.oauthResolver.Enabled() {
		return nil
	}
	delegated, ok := s.oauthResolver.(codehub.DelegatedOAuthResolver)
	if !ok || !delegated.Enabled() {
		return nil
	}
	if _, ok := s.codehubClient.(codehub.IdentityClientProvider); !ok {
		return nil
	}
	repoPath := s.resolveRepoResourcePath(ctx, repo)
	return delegated.ResolveDelegatedTokensForRepo(ctx, repoPath, repo.OwnerID)
}

func (s *ComplianceService) saveComplianceReport(ctx context.Context, repoID uint, report *models.RepoComplianceReport) error {
	dbCtx, dbCancel := newComplianceDBContext(ctx)
	defer dbCancel()
	if err := s.complianceRepo.ReplaceRepoReport(dbCtx, repoID, report); err != nil {
		return fmt.Errorf("保存合规报告失败: %w", err)
	}
	return nil
}

// AuditRepoCompliance 对单个仓库执行 Fail-Closed 四态合规检查并生成按日快照报告。
// 身份策略：平台公共服务账号优先；当公共账号 401/403（或命中后台负缓存）时，
// 仅限本只读巡检路径按「Owner 有效授权优先 → 其余 active 授权按最近活跃时间倒序顺延」兜底。
func (s *ComplianceService) AuditRepoCompliance(ctx context.Context, repo *models.ManagedRepository, baseline *models.ComplianceBaseline) (*models.RepoComplianceReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, ctx.Err()
	}

	var (
		svcReport     *models.RepoComplianceReport
		svcAuthDenied bool
		svcErr        error
		skipService   bool
	)
	if repo != nil && utils.RateLimitPriorityFromContext(ctx) == utils.RateLimitPriorityBackground {
		if _, hit := s.getCachedAuthDeniedErr(repo.ID); hit {
			skipService = true
		}
	}

	if !skipService {
		svcReport, svcAuthDenied, svcErr = s.evaluateRepoComplianceWithClient(ctx, repo, baseline, s.codehubClient, false)
		if svcErr != nil {
			return nil, svcErr
		}
		if !svcAuthDenied {
			if err := s.saveComplianceReport(ctx, repo.ID, svcReport); err != nil {
				return nil, err
			}
			return svcReport, nil
		}
	}

	// 公共账号无权限（或命中负缓存）：按确定性优先级尝试委托授权候选（不读写公共账号负缓存）
	candidates := s.resolveDelegatedCandidates(ctx, repo)
	for _, cand := range candidates {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
		derived, ok := codehub.DeriveUserClient(s.codehubClient, s.cfg, cand.Token)
		if !ok {
			break
		}
		candReport, candAuthDenied, candErr := s.evaluateRepoComplianceWithClient(ctx, repo, baseline, derived, true)
		if candErr != nil {
			if errors.Is(candErr, context.Canceled) {
				return nil, candErr
			}
			log.Printf("[Compliance] 仓库 %s (ID:%d) 委托授权 delegated_user:%d 执行异常: %v", repo.Name, repo.ID, cand.UserID, candErr)
			continue
		}
		if !candAuthDenied {
			if err := s.saveComplianceReport(ctx, repo.ID, candReport); err != nil {
				return nil, err
			}
			log.Printf("[Compliance] 仓库 %s (ID:%d) 服务账号无权限，已使用委托授权 delegated_user:%d (owner=%v) 完成只读巡检 (得分:%d 等级:%s)",
				repo.Name, repo.ID, cand.UserID, repo.OwnerID > 0 && cand.UserID == repo.OwnerID, candReport.Score, candReport.Grade)
			return candReport, nil
		}
		log.Printf("[Compliance] 仓库 %s (ID:%d) 委托授权 delegated_user:%d 鉴权失败，尝试下一候选", repo.Name, repo.ID, cand.UserID)
	}

	if svcReport != nil {
		if err := s.saveComplianceReport(ctx, repo.ID, svcReport); err != nil {
			return nil, err
		}
		return svcReport, nil
	}
	return s.auditRepoComplianceWithClient(ctx, repo, baseline, s.codehubClient, false)
}

func (s *ComplianceService) auditRepoComplianceWithClient(ctx context.Context, repo *models.ManagedRepository, baseline *models.ComplianceBaseline, client codehub.Client, isUserIdentity bool) (*models.RepoComplianceReport, error) {
	report, _, err := s.evaluateRepoComplianceWithClient(ctx, repo, baseline, client, isUserIdentity)
	if err != nil {
		return nil, err
	}
	if err := s.saveComplianceReport(ctx, repo.ID, report); err != nil {
		return nil, err
	}
	return report, nil
}

func (s *ComplianceService) evaluateRepoComplianceWithClient(ctx context.Context, repo *models.ManagedRepository, baseline *models.ComplianceBaseline, client codehub.Client, isUserIdentity bool) (*models.RepoComplianceReport, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, false, ctx.Err()
	}
	var rules []models.ComplianceRule
	if err := json.Unmarshal(baseline.Rules, &rules); err != nil {
		return nil, false, fmt.Errorf("解析合规规则失败: %w", err)
	}

	defaultBranch := repo.DefaultBranch
	if defaultBranch == "" {
		defaultBranch = "master"
	}

	repoStrID := strconv.Itoa(int(repo.ID))
	var (
		remoteDetail            *codehub.RemoteRepoDetail
		rdErr                   error
		remoteMRSetting         *codehub.RemoteMrSetting
		msErr                   error
		remoteProtectedBranches []codehub.RemoteProtectedBranch
		pbErr                   error
		remoteVerifyServices    []codehub.RemoteVerifyService
		vsErr                   error
		remoteMembers           []codehub.RemoteRepoMember
		memErr                  error
		whRegistered            bool
		whErr                   error
	)

	hasUserBaseURL := isUserIdentity && s.cfg != nil && strings.TrimSpace(s.cfg.CodeHubOAuth.UserAPIBaseURL) != ""
	hasCodeHubBase := client != nil && (s.cfg == nil || strings.TrimSpace(s.cfg.CodeHub.BaseURL) != "" || hasUserBaseURL)
	hasMembersCfg := client != nil && (s.cfg == nil || strings.TrimSpace(s.cfg.CodeHub.BaseURL) != "" || strings.TrimSpace(s.cfg.CodeHub.GetMembersURL) != "" || hasUserBaseURL)

	var (
		needDetail            bool
		needMRSetting         bool
		needProtectedBranches bool
		needVerifyServices    bool
		needMembers           bool
		needWebhook           bool
	)
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		switch rule.CheckKey {
		case "private_repo_required", "non_open_source_required", "request_access_disabled", "repo_storage_limit":
			needDetail = true
		case "has_description":
			if strings.TrimSpace(repo.Description) == "" {
				needDetail = true
			}
		case "has_language":
			if strings.TrimSpace(repo.Language) == "" {
				needDetail = true
			}
		case "discussions_resolved_required", "pipeline_succeed_required":
			needDetail = true
			needMRSetting = true
		case "disable_merge_by_self", "can_force_merge_disabled", "reset_approvals_on_push",
			"approval_min_approvers", "must_pass_quality_gate", "mr_codecheck_enabled",
			"forced_rebuild_required", "must_relate_issue", "issues_check_passed_required",
			"auto_delete_source_branch":
			needMRSetting = true
		case "default_branch_protected", "force_push_disabled", "mr_audit_required":
			needProtectedBranches = true
		case "merge_gate_registered":
			needMRSetting = true
			needVerifyServices = true
		case "committer_group_required":
			needMembers = true
		case "webhook_registered":
			needWebhook = true
		}
	}

	var (
		rateLimitErr       error
		timeoutErr         error
		authDeniedErr      error
		freshAuthDenied    bool
		madeRemoteCall     bool
		anyRemoteSucceeded bool
	)
	// authDeniedCache 仅针对平台服务账号；用户身份巡检不得读写或清除公共账号负缓存
	if !isUserIdentity && utils.RateLimitPriorityFromContext(ctx) == utils.RateLimitPriorityBackground {
		if cachedErr, hit := s.getCachedAuthDeniedErr(repo.ID); hit {
			authDeniedErr = cachedErr
		}
	}
	recordShortCircuitErr := func(err error) {
		madeRemoteCall = true
		if err == nil {
			anyRemoteSucceeded = true
			return
		}
		if codehub.IsTooManyRequestsErr(err) && rateLimitErr == nil {
			rateLimitErr = err
		}
		if codehub.IsAuthDeniedErr(err) && authDeniedErr == nil {
			authDeniedErr = err
			freshAuthDenied = true
		}
		if (errors.Is(err, context.DeadlineExceeded) || codehub.ExecBudgetExhausted(ctx)) && timeoutErr == nil {
			timeoutErr = err
		}
	}
	shortCircuitErr := func() error {
		if rateLimitErr != nil {
			return rateLimitErr
		}
		if authDeniedErr != nil {
			return authDeniedErr
		}
		if timeoutErr != nil {
			return timeoutErr
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if codehub.ExecBudgetExhausted(ctx) {
			return context.DeadlineExceeded
		}
		return nil
	}

	if hasCodeHubBase {
		if needDetail {
			if scErr := shortCircuitErr(); scErr != nil {
				rdErr = scErr
			} else {
				remoteDetail, rdErr = client.GetRemoteRepoDetail(ctx, repoStrID)
				recordShortCircuitErr(rdErr)
			}
		}
		if needMRSetting {
			if scErr := shortCircuitErr(); scErr != nil {
				msErr = scErr
			} else {
				remoteMRSetting, msErr = client.GetRemoteMrSetting(ctx, repoStrID)
				recordShortCircuitErr(msErr)
			}
		}
		if needProtectedBranches {
			if scErr := shortCircuitErr(); scErr != nil {
				pbErr = scErr
			} else {
				remoteProtectedBranches, pbErr = client.GetRemoteProtectedBranches(ctx, repoStrID)
				recordShortCircuitErr(pbErr)
			}
		}
		if needVerifyServices {
			if scErr := shortCircuitErr(); scErr != nil {
				vsErr = scErr
			} else {
				remoteVerifyServices, vsErr = client.GetRemoteVerifyServices(ctx, repoStrID)
				recordShortCircuitErr(vsErr)
			}
		}
	} else {
		notCfgErr := errors.New("not_configured: codehub.base_url")
		rdErr, msErr, pbErr, vsErr = notCfgErr, notCfgErr, notCfgErr, notCfgErr
	}

	if needMembers {
		if hasMembersCfg {
			if scErr := shortCircuitErr(); scErr != nil {
				memErr = scErr
			} else {
				remoteMembers, memErr = client.GetRemoteRepoMembers(ctx, repoStrID)
				recordShortCircuitErr(memErr)
			}
		} else {
			memErr = errors.New("not_configured: codehub members endpoint")
		}
	}

	effectiveCH := s.cfg.EffectiveCodeHubConfig()
	hasWebhookCfg := client != nil && s.cfg != nil &&
		(strings.TrimSpace(effectiveCH.BaseURL) != "" || strings.TrimSpace(effectiveCH.GetWebhooksURL) != "" || hasUserBaseURL) &&
		strings.TrimSpace(effectiveCH.WebhookCallbackURL) != ""
	if needWebhook {
		if hasWebhookCfg {
			if scErr := shortCircuitErr(); scErr != nil {
				whErr = scErr
			} else {
				whRegistered, whErr = client.CheckWebhookRegistered(ctx, repoStrID, nil)
				recordShortCircuitErr(whErr)
				if whErr == nil && whRegistered != repo.WebhookRegistered {
					dbCtx, dbCancel := newComplianceDBContext(ctx)
					if updErr := s.managedRepo.UpdateFields(dbCtx, repo.ID, map[string]interface{}{
						"webhook_registered": whRegistered,
					}); updErr != nil {
						log.Printf("[Compliance] 回写修正仓库 %d WebhookRegistered=%v 失败: %v", repo.ID, whRegistered, updErr)
					} else {
						repo.WebhookRegistered = whRegistered
					}
					dbCancel()
				}
			}
		} else {
			whErr = errors.New("not_configured: webhook check")
		}
	}

	if !isUserIdentity {
		if freshAuthDenied && authDeniedErr != nil {
			s.setAuthDeniedCache(repo.ID, authDeniedErr)
		} else if madeRemoteCall && anyRemoteSucceeded && authDeniedErr == nil {
			s.ClearAuthDeniedCache(repo.ID)
		}
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, false, ctx.Err()
	}

	dbCtx, dbCancel := newComplianceDBContext(ctx)
	defer dbCancel()

	matchedProtected := findProtectedBranchMatch(remoteProtectedBranches, defaultBranch)

	exemptionMap := make(map[string]models.ComplianceExemption)
	activeExemptions, exErr := s.complianceRepo.ListActiveExemptionsByRepoID(dbCtx, repo.ID, time.Now().UTC())
	if exErr != nil {
		log.Printf("[Compliance] 查询仓库 %d 有效豁免失败: %v", repo.ID, exErr)
		return nil, false, fmt.Errorf("%w (repo=%d): %w", ErrComplianceExemptionLookupFailed, repo.ID, exErr)
	}
	for _, ex := range activeExemptions {
		if _, exists := exemptionMap[ex.CheckKey]; !exists {
			exemptionMap[ex.CheckKey] = ex
		}
	}

	var results []models.ComplianceCheckResult
	totalWeight := 0
	passedWeight := 0

	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}

		remType, riskLevel := ComplianceRuleMetadata(rule.CheckKey)
		result := models.ComplianceCheckResult{
			CheckKey:        rule.CheckKey,
			Dimension:       rule.Dimension,
			Label:           rule.Label,
			Severity:        rule.Severity,
			RemediationType: remType,
			RiskLevel:       riskLevel,
		}
		weight := severityWeight(rule.Severity)
		totalWeight += weight

		switch rule.CheckKey {
		case "private_repo_required":
			result.ExpectedValue = "必须设为 private 或 internal"
			if rdErr != nil || remoteDetail == nil {
				markResultUnknown(&result, rdErr, "远端项目详情不可达")
			} else {
				markResultBool(&result, remoteDetail.Visibility == "private" || remoteDetail.Visibility == "internal")
				result.CurrentValue = fmt.Sprintf("访问范围: %s", remoteDetail.Visibility)
			}

		case "non_open_source_required":
			result.ExpectedValue = "必须设为非开源仓"
			if rdErr != nil || remoteDetail == nil {
				markResultUnknown(&result, rdErr, "远端项目详情不可达")
			} else {
				markResultBool(&result, remoteDetail.Security != "" && remoteDetail.Security != "open_source")
				result.CurrentValue = fmt.Sprintf("开源属性: %s", remoteDetail.Security)
			}

		case "request_access_disabled":
			result.ExpectedValue = "禁止非成员主动申请加入权限 (false)"
			if rdErr != nil || remoteDetail == nil {
				markResultUnknown(&result, rdErr, "远端项目详情不可达")
			} else {
				markResultBool(&result, !remoteDetail.RequestAccessEnabled)
				result.CurrentValue = fmt.Sprintf("允许主动申请权限: %v", remoteDetail.RequestAccessEnabled)
			}

		case "repo_storage_limit":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 2048
			}
			result.ExpectedValue = fmt.Sprintf("≤ %d MB", threshold)
			if rdErr != nil || remoteDetail == nil {
				markResultUnknown(&result, rdErr, "远端容量统计不可达")
			} else {
				storageMB := remoteDetail.Statistics.StorageSize
				if s.cfg != nil && strings.EqualFold(strings.TrimSpace(s.cfg.CodeHub.StorageSizeUnit), "bytes") {
					storageMB = storageMB / (1024 * 1024)
				}
				markResultBool(&result, storageMB <= float64(threshold))
				result.CurrentValue = fmt.Sprintf("仓库总容量: %.2f MB", storageMB)
			}

		case "has_description":
			result.ExpectedValue = "仓库具备描述信息"
			desc := strings.TrimSpace(repo.Description)
			if desc == "" && remoteDetail != nil {
				desc = strings.TrimSpace(remoteDetail.Description)
			}
			if desc != "" {
				markResultBool(&result, true)
				result.CurrentValue = "有描述信息"
			} else if rdErr != nil {
				markResultUnknown(&result, rdErr, "远端项目详情不可达")
			} else {
				markResultBool(&result, false)
				result.CurrentValue = "无描述信息"
			}

		case "has_language":
			result.ExpectedValue = "已标识编程语言"
			lang := strings.TrimSpace(repo.Language)
			if lang == "" && remoteDetail != nil {
				lang = remoteDetail.MainRepositoryLanguage.String()
			}
			if lang != "" {
				markResultBool(&result, true)
				result.CurrentValue = fmt.Sprintf("语言: %s", lang)
			} else if rdErr != nil {
				markResultUnknown(&result, rdErr, "远端项目详情不可达")
			} else {
				markResultBool(&result, false)
				result.CurrentValue = "未标识语言"
			}

		case "disable_merge_by_self":
			result.ExpectedValue = "必须开启禁止自审自合 (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				markResultBool(&result, remoteMRSetting.MergeRequestSetting.DisableMergeBySelf)
				result.CurrentValue = fmt.Sprintf("禁止自审自合: %v", remoteMRSetting.MergeRequestSetting.DisableMergeBySelf)
			}

		case "can_force_merge_disabled":
			result.ExpectedValue = "严禁允许特权强制合并 (false)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				markResultBool(&result, !remoteMRSetting.MergeRequestSetting.CanForceMerge)
				result.CurrentValue = fmt.Sprintf("允许强制合并: %v", remoteMRSetting.MergeRequestSetting.CanForceMerge)
			}

		case "reset_approvals_on_push":
			result.ExpectedValue = "新代码推送必须重置 Approvals (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				markResultBool(&result, remoteMRSetting.MergeRequestSetting.ResetApprovalsOnPush)
				result.CurrentValue = fmt.Sprintf("新推送重置批准: %v", remoteMRSetting.MergeRequestSetting.ResetApprovalsOnPush)
			}

		case "discussions_resolved_required":
			result.ExpectedValue = "合入前解决所有评审意见 (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				resolved := remoteMRSetting.OnlyAllowMergeIfAllDiscussionsAreResolved || (remoteDetail != nil && remoteDetail.OnlyAllowMergeIfAllDiscussionsAreResolved)
				markResultBool(&result, resolved)
				result.CurrentValue = fmt.Sprintf("解决所有讨论才可合入: %v", resolved)
			}

		case "approval_min_approvers":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 1
			}
			result.ExpectedValue = fmt.Sprintf("≥ %d 位", threshold)
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				approvers := remoteMRSetting.MergeRequestSetting.ApprovalRequiredApprovers
				markResultBool(&result, approvers >= threshold)
				result.CurrentValue = fmt.Sprintf("法定审核人: %d 位", approvers)
			}

		case "pipeline_succeed_required":
			result.ExpectedValue = "流水线必须成功才允许合入 (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				succeed := remoteMRSetting.OnlyAllowMergeIfPipelineSucceeds || (remoteDetail != nil && remoteDetail.OnlyAllowMergeIfPipelineSucceeds)
				markResultBool(&result, succeed)
				result.CurrentValue = fmt.Sprintf("流水线成功才可合入: %v", succeed)
			}

		case "must_pass_quality_gate":
			result.ExpectedValue = "必须通过质量门禁 (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				markResultBool(&result, remoteMRSetting.MergeRequestSetting.MustPassQualityGate)
				result.CurrentValue = fmt.Sprintf("必须过质量门禁: %v", remoteMRSetting.MergeRequestSetting.MustPassQualityGate)
			}

		case "mr_codecheck_enabled":
			result.ExpectedValue = "必须开启 MR 代码静态检查 (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				markResultBool(&result, remoteMRSetting.MergeRequestSetting.MrCodeCheck)
				result.CurrentValue = fmt.Sprintf("开启代码静态检查: %v", remoteMRSetting.MergeRequestSetting.MrCodeCheck)
			}

		case "forced_rebuild_required":
			result.ExpectedValue = "合并前强制重新触发构建 (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				markResultBool(&result, remoteMRSetting.MergeRequestSetting.ForcedRebuildPipelineBeforeMerge)
				result.CurrentValue = fmt.Sprintf("合并前强制重跑: %v", remoteMRSetting.MergeRequestSetting.ForcedRebuildPipelineBeforeMerge)
			}

		case "must_relate_issue":
			result.ExpectedValue = "MR 必须关联需求/缺陷工作项 (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				markResultBool(&result, remoteMRSetting.MergeRequestSetting.MustRelateIssue)
				result.CurrentValue = fmt.Sprintf("必须关联工作项: %v", remoteMRSetting.MergeRequestSetting.MustRelateIssue)
			}

		case "issues_check_passed_required":
			result.ExpectedValue = "关联工作项状态必须校验通过 (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				markResultBool(&result, remoteMRSetting.MergeRequestSetting.NeedAllIssuesCheckPassed)
				result.CurrentValue = fmt.Sprintf("单据状态核验通过: %v", remoteMRSetting.MergeRequestSetting.NeedAllIssuesCheckPassed)
			}

		case "auto_delete_source_branch":
			result.ExpectedValue = "合入后自动清理源特性分支 (true)"
			if msErr != nil || remoteMRSetting == nil {
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			} else {
				markResultBool(&result, remoteMRSetting.MergeRequestSetting.DeleteSourceBranchWhenMerged)
				result.CurrentValue = fmt.Sprintf("合入后删除源分支: %v", remoteMRSetting.MergeRequestSetting.DeleteSourceBranchWhenMerged)
			}

		case "default_branch_protected":
			result.ExpectedValue = "默认分支已开启保护"
			if pbErr != nil {
				markResultUnknown(&result, pbErr, "远端保护分支策略不可达")
			} else if matchedProtected == nil {
				markResultBool(&result, false)
				result.CurrentValue = fmt.Sprintf("默认分支 %s 未受保护", defaultBranch)
			} else {
				markResultBool(&result, true)
				result.CurrentValue = fmt.Sprintf("默认分支 %s 保护: true", defaultBranch)
			}

		case "force_push_disabled":
			result.ExpectedValue = "禁止 Force Push / 禁止直接 Push"
			if pbErr != nil {
				markResultUnknown(&result, pbErr, "远端保护分支策略不可达")
			} else if matchedProtected == nil {
				markResultBool(&result, false)
				result.CurrentValue = fmt.Sprintf("默认分支 %s 未受保护", defaultBranch)
			} else if matchedProtected.HasPushPermission() {
				markResultBool(&result, false)
				result.CurrentValue = fmt.Sprintf("允许直推: %s", matchedProtected.PushAllowedSummary())
			} else {
				markResultBool(&result, true)
				result.CurrentValue = "禁止 Force Push / 禁直推: true"
			}

		case "mr_audit_required":
			result.ExpectedValue = "禁止直推且存在受控可合并角色"
			if pbErr != nil {
				markResultUnknown(&result, pbErr, "远端保护分支策略不可达")
			} else if matchedProtected == nil {
				markResultBool(&result, false)
				result.CurrentValue = fmt.Sprintf("默认分支 %s 未受保护", defaultBranch)
			} else if matchedProtected.IsEmptyRule() {
				markResultBool(&result, false)
				result.CurrentValue = "保护分支未配置可合并角色，请修复"
			} else if matchedProtected.HasPushPermission() {
				markResultBool(&result, false)
				result.CurrentValue = fmt.Sprintf("允许直推绕过 MR: %s", matchedProtected.PushAllowedSummary())
			} else {
				markResultBool(&result, true)
				result.CurrentValue = "强制 MR 审核: true"
			}

		case "stale_unmerged_limit":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 5
			}
			markResultBool(&result, repo.StaleUnmergedCount <= threshold)
			result.CurrentValue = fmt.Sprintf("未合并僵死分支: %d", repo.StaleUnmergedCount)
			result.ExpectedValue = fmt.Sprintf("≤ %d", threshold)

		case "stale_merged_limit":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 10
			}
			markResultBool(&result, repo.StaleMergedCount <= threshold)
			result.CurrentValue = fmt.Sprintf("已合并待清理分支: %d", repo.StaleMergedCount)
			result.ExpectedValue = fmt.Sprintf("≤ %d", threshold)

		case "has_owner":
			markResultBool(&result, repo.OwnerID > 0)
			result.CurrentValue = fmt.Sprintf("OwnerID: %d", repo.OwnerID)
			result.ExpectedValue = "有明确负责人 (OwnerID > 0)"

		case "has_department":
			depID := uint(0)
			if repo.DepartmentID != nil {
				depID = *repo.DepartmentID
			}
			markResultBool(&result, depID > 0)
			result.CurrentValue = fmt.Sprintf("DepartmentID: %d", depID)
			result.ExpectedValue = "已归属部门"

		case "has_subsystem":
			subID := uint(0)
			if repo.SubsystemID != nil {
				subID = *repo.SubsystemID
			}
			markResultBool(&result, subID > 0)
			result.CurrentValue = fmt.Sprintf("SubsystemID: %d", subID)
			result.ExpectedValue = "已归属子系统"

		case "committer_group_required":
			result.ExpectedValue = "所有 Committer 必须来自群组 (domain_group != null)"
			if memErr != nil {
				markResultUnknown(&result, memErr, "远端成员列表不可达")
			} else {
				var committers []codehub.RemoteRepoMember
				var invalidCommitters []string
				groupNames := make(map[string]bool)

				for _, m := range remoteMembers {
					if m.IsCommitter() {
						committers = append(committers, m)
						if m.DomainGroup == nil || strings.TrimSpace(*m.DomainGroup) == "" {
							name := m.Username
							if m.NameCn != "" {
								name = fmt.Sprintf("%s(%s)", m.NameCn, m.Username)
							}
							invalidCommitters = append(invalidCommitters, name)
						} else {
							groupNames[*m.DomainGroup] = true
						}
					}
				}

				if len(committers) == 0 {
					markResultBool(&result, true)
					result.CurrentValue = "未配置独立 Committer 角色"
				} else if len(invalidCommitters) > 0 {
					markResultBool(&result, false)
					result.CurrentValue = fmt.Sprintf("发现 %d 位非群组 Committer: %s", len(invalidCommitters), strings.Join(invalidCommitters, ", "))
				} else {
					markResultBool(&result, true)
					var groupList []string
					for g := range groupNames {
						groupList = append(groupList, g)
					}
					result.CurrentValue = fmt.Sprintf("共 %d 位 Committer，全部归属群组: %s", len(committers), strings.Join(groupList, ", "))
				}
			}

		case "webhook_registered":
			result.ExpectedValue = "Webhook 已注册"
			if whErr != nil {
				markResultUnknown(&result, whErr, "远端 Webhook 状态不可达")
			} else {
				markResultBool(&result, whRegistered)
				result.CurrentValue = fmt.Sprintf("Webhook: %v", whRegistered)
			}

		case "merge_gate_registered":
			result.ExpectedValue = "evaluation_merge_gate=true 且 MR 校验服务激活"
			callbackURL := ""
			if s.cfg != nil {
				callbackURL = strings.TrimRight(strings.TrimSpace(s.cfg.PipelineSystem.MergeGateCallbackURL), "/")
			}
			switch {
			case msErr != nil || remoteMRSetting == nil:
				markResultUnknown(&result, msErr, "远端 MR 设置不可达")
			case vsErr != nil:
				markResultUnknown(&result, vsErr, "远端 mr_verify_services 不可达")
			case callbackURL == "":
				markResultUnknown(&result, errors.New("not_configured: pipeline_system.merge_gate_callback_url"), "Merge Gate 回调地址未配置")
			default:
				evalGate := remoteMRSetting.MergeRequestSetting.EvaluationMergeGate
				hasActiveService := hasActiveMatchingVerifyService(remoteVerifyServices, callbackURL)
				markResultBool(&result, evalGate && hasActiveService)
				result.CurrentValue = fmt.Sprintf("开关: %v, 校验服务激活: %v", evalGate, hasActiveService)
			}

		default:
			totalWeight -= weight
			continue
		}

		if result.Status != models.ComplianceStatusPassed {
			if ex, ok := exemptionMap[rule.CheckKey]; ok {
				exID := ex.ID
				result.Status = models.ComplianceStatusExempted
				result.Passed = true
				result.ExemptionID = &exID
				expDate := ex.ExpiresAt.Format("2006-01-02")
				if strings.TrimSpace(result.CurrentValue) != "" {
					result.CurrentValue = fmt.Sprintf("%s (已豁免至 %s)", result.CurrentValue, expDate)
				} else {
					result.CurrentValue = fmt.Sprintf("已豁免至 %s", expDate)
				}
			}
		}

		if result.Status == models.ComplianceStatusPassed || result.Status == models.ComplianceStatusExempted {
			passedWeight += weight
		}
		results = append(results, result)
	}

	score := 0
	if totalWeight > 0 {
		score = passedWeight * 100 / totalWeight
	}

	passedCount := 0
	failedCount := 0
	unknownCount := 0
	exemptedCount := 0
	for _, r := range results {
		switch r.Status {
		case models.ComplianceStatusPassed:
			passedCount++
		case models.ComplianceStatusExempted:
			exemptedCount++
		case models.ComplianceStatusUnknown:
			unknownCount++
		default:
			failedCount++
		}
	}

	detailsJSON, err := json.Marshal(results)
	if err != nil {
		return nil, false, fmt.Errorf("序列化合规详情失败: %w", err)
	}
	now := time.Now()

	report := &models.RepoComplianceReport{
		ManagedRepositoryID: repo.ID,
		BaselineID:          baseline.ID,
		Score:               score,
		Grade:               calculateGrade(score),
		TotalChecks:         len(results),
		PassedChecks:        passedCount,
		FailedChecks:        failedCount,
		UnknownChecks:       unknownCount,
		ExemptedChecks:      exemptedCount,
		IsLatest:            true,
		SnapshotDate:        now.Format("2006-01-02"),
		Details:             detailsJSON,
		AuditedAt:           now,
		CreatedAt:           now,
	}

	return report, authDeniedErr != nil, nil
}

func markResultBool(res *models.ComplianceCheckResult, passed bool) {
	res.Passed = passed
	if passed {
		res.Status = models.ComplianceStatusPassed
	} else {
		res.Status = models.ComplianceStatusFailed
	}
}

func markResultUnknown(res *models.ComplianceCheckResult, err error, fallbackMsg string) {
	res.Status = models.ComplianceStatusUnknown
	res.Passed = false
	res.CurrentValue = "远端采集失败"
	if err != nil {
		if codehub.IsUnauthorizedCodeHubErr(err) {
			res.ErrorReason = "403 CH.00401008: 平台服务账号缺少该仓权限"
			return
		}
		res.ErrorReason = err.Error()
		return
	}
	res.ErrorReason = fallbackMsg
}

func findProtectedBranchMatch(branches []codehub.RemoteProtectedBranch, defaultBranch string) *codehub.RemoteProtectedBranch {
	var wildcard *codehub.RemoteProtectedBranch
	for i := range branches {
		if branches[i].Name == defaultBranch {
			return &branches[i]
		}
		if branches[i].Name == "*" && wildcard == nil {
			wildcard = &branches[i]
		}
	}
	return wildcard
}

func hasActiveMatchingVerifyService(services []codehub.RemoteVerifyService, callbackURL string) bool {
	target := strings.TrimRight(strings.TrimSpace(callbackURL), "/")
	if target == "" {
		return false
	}
	for _, svc := range services {
		if !svc.Active {
			continue
		}
		vURL := strings.TrimRight(strings.TrimSpace(svc.VerifyURL), "/")
		if vURL == target || strings.Contains(vURL, target) {
			return true
		}
	}
	return false
}

// AuditSingleRepoByIDAuthorized 校验 Owner/Admin 权限后触发单仓合规巡检（优先使用用户本人 OAuth 凭证）
func (s *ComplianceService) AuditSingleRepoByIDAuthorized(ctx context.Context, repoID, userID uint, roles []string) (*models.ManagedRepository, *models.RepoComplianceReport, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	if !s.CanOperateRepoCompliance(userID, roles, repo) {
		return nil, nil, svcerr.NewServiceError(http.StatusForbidden, "仅仓库负责人或平台管理员可执行单仓合规巡检")
	}

	baseline, err := s.ResolveBaselineForRepo(ctx, repo)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusBadRequest, err.Error(), err)
	}
	client, identity := s.resolveIdentity(ctx, userID, repo)
	report, err := s.auditRepoComplianceWithClient(ctx, repo, baseline, client, codehub.IsUserIdentity(identity))
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, err.Error(), err)
	}
	return repo, report, nil
}

// AuditSingleRepoWithClient 使用指定 CodeHub 客户端（如已解析的用户 OAuth 客户端）执行单仓合规巡检；
// client 为 nil 时回落至默认平台服务账号客户端。
func (s *ComplianceService) AuditSingleRepoWithClient(ctx context.Context, repoID uint, client codehub.Client, isUserIdentity bool) (*models.ManagedRepository, *models.RepoComplianceReport, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}

	baseline, err := s.ResolveBaselineForRepo(ctx, repo)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusBadRequest, err.Error(), err)
	}
	if client == nil {
		client = s.codehubClient
		isUserIdentity = false
	}
	report, err := s.auditRepoComplianceWithClient(ctx, repo, baseline, client, isUserIdentity)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, err.Error(), err)
	}
	return repo, report, nil
}

// AuditSingleRepoByID 根据仓库 ID 执行单仓合规巡检
func (s *ComplianceService) AuditSingleRepoByID(ctx context.Context, repoID uint) (*models.ManagedRepository, *models.RepoComplianceReport, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}

	baseline, err := s.ResolveBaselineForRepo(ctx, repo)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusBadRequest, err.Error(), err)
	}

	report, err := s.AuditRepoCompliance(ctx, repo, baseline)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, err.Error(), err)
	}
	return repo, report, nil
}

// AuditAllReposCompliance 对所有活跃仓库执行合规巡检
func (s *ComplianceService) AuditAllReposCompliance(ctx context.Context) (int, int, error) {
	repos, err := s.managedRepo.ListActiveVisible(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("查询被管仓库失败: %w", err)
	}

	successCount := 0
	failCount := 0

	for i := range repos {
		select {
		case <-ctx.Done():
			log.Println("[Compliance] 巡检被取消")
			return successCount, failCount, ctx.Err()
		default:
		}

		repo := &repos[i]
		baseline, resolveErr := s.ResolveBaselineForRepo(ctx, repo)
		if resolveErr != nil {
			log.Printf("[Compliance] 仓库 %s (ID:%d) 无法解析合规基线: %v", repo.Name, repo.ID, resolveErr)
			failCount++
			continue
		}

		if _, auditErr := s.AuditRepoCompliance(ctx, repo, baseline); auditErr != nil {
			log.Printf("[Compliance] 仓库 %s (ID:%d) 合规巡检失败: %v", repo.Name, repo.ID, auditErr)
			failCount++
		} else {
			successCount++
		}
	}

	log.Printf("[Compliance] 合规巡检完成: 成功 %d, 失败 %d", successCount, failCount)
	return successCount, failCount, nil
}
