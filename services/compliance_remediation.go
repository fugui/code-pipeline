package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/utils"

	"code-pipeline/services/svcerr"
	"gorm.io/datatypes"
)

// BaselineInitializer 为审批建仓与保护分支创建提供解耦的合规初始化契约
type BaselineInitializer interface {
	EnsureProtectedBranchTwoStep(ctx context.Context, projectID, branchName string) error
	InitializeSafeBaselineForNewRepo(ctx context.Context, repo *models.ManagedRepository, operatorID uint) (string, error)
}

// RemediationSnapshot 记录代码仓在修复前后的无凭据远端状态快照
type RemediationSnapshot struct {
	CapturedAt           time.Time                      `json:"captured_at"`
	DefaultBranch        string                         `json:"default_branch"`
	EmptyRepo            bool                           `json:"empty_repo"`
	Visibility           string                         `json:"visibility"`
	Security             string                         `json:"security"`
	RequestAccessEnabled bool                           `json:"request_access_enabled"`
	MRSetting            *codehub.RemoteMrSetting       `json:"mr_setting,omitempty"`
	ProtectedBranch      *codehub.RemoteProtectedBranch `json:"protected_branch,omitempty"`
	ProtectedExisted     bool                           `json:"protected_existed"`
	WebhookRegistered    bool                           `json:"webhook_registered"`
	VerifyService        *codehub.RemoteVerifyService   `json:"verify_service,omitempty"`
	VerifyExisted        bool                           `json:"verify_existed"`
}

// RemediationPlanItem 表示一条待修复规则的 Diff 预览与 Pre-flight 预检结果
type RemediationPlanItem struct {
	CheckKey         string `json:"check_key"`
	Dimension        string `json:"dimension"`
	Label            string `json:"label"`
	Severity         string `json:"severity"`
	RemediationType  string `json:"remediation_type"`
	RiskLevel        string `json:"risk_level"`
	DefaultSelected  bool   `json:"default_selected"`
	PreflightPassed  bool   `json:"preflight_passed"`
	PreflightWarning string `json:"preflight_warning,omitempty"`
	BeforeValue      string `json:"before_value"`
	TargetValue      string `json:"target_value"`
}

// RemediationPlan 封装 Dry-Run 修复计划与防漂移摘要哈希
type RemediationPlan struct {
	RepoID             uint                  `json:"repo_id"`
	RepoName           string                `json:"repo_name"`
	BaselineID         uint                  `json:"baseline_id"`
	PlanHash           string                `json:"plan_hash"`
	CanApply           bool                  `json:"can_apply"`
	ServiceAccountHint string                `json:"service_account_hint"`
	Items              []RemediationPlanItem `json:"items"`
}

// ApplyRemediationRequest 定义执行一键合格下发的请求载荷
type ApplyRemediationRequest struct {
	PlanHash            string   `json:"plan_hash"`
	CheckKeys           []string `json:"check_keys"`
	AcknowledgeBlocking bool     `json:"acknowledge_blocking"`
}

// RemediationExecutionResponse 封装修复/回滚执行流水及 Verify 自动复检报告
type RemediationExecutionResponse struct {
	RemediationLog     *models.ComplianceRemediationLog `json:"remediation_log"`
	Log                *models.ComplianceRemediationLog `json:"log,omitempty"`
	Report             *models.RepoComplianceReport     `json:"report,omitempty"`
	ServiceAccountHint string                           `json:"service_account_hint,omitempty"`
}

type remediationPreflightInfo struct {
	hasPipeline      bool
	hasCodeCheck     bool
	activeCommitters int
	hasWebhookCfg    bool
	hasMergeGateCfg  bool
	callbackURL      string
}

// ComplianceRemediationService 实现「Plan -> Apply -> Verify -> Rollback」三段式一键合格引擎
type ComplianceRemediationService struct {
	complianceSvc  *ComplianceService
	complianceRepo repositories.ComplianceRepository
	managedRepo    repositories.ManagedRepoRepository
	codehubClient  codehub.Client
	codeRepoRepo   repositories.CodeRepoRepository
	pipelineRepo   repositories.PipelineRepository
	committerRepo  repositories.CommitterRepository
	cfg            *models.Config
	oauthMgr       *OAuthTokenManager
	repoLocks      sync.Map // key: uint (repoID) -> *sync.Mutex
}

// SetOAuthTokenManager 注入用户 OAuth 凭证管理器（nil 时全部调用回落服务 token）
func (s *ComplianceRemediationService) SetOAuthTokenManager(mgr *OAuthTokenManager) {
	s.oauthMgr = mgr
}

// resolveIdentity 解析本次操作的 CodeHub 调用客户端与审计身份标记。
// 身份优先级：用户 OAuth token（Bearer，移除服务 private-token）→ 服务 token 回落。
func (s *ComplianceRemediationService) resolveIdentity(ctx context.Context, userID uint) (codehub.Client, string) {
	if s.oauthMgr == nil || !s.oauthMgr.Enabled() || userID == 0 {
		return s.codehubClient, "service"
	}
	token, source, err := s.oauthMgr.ResolveAccessToken(ctx, userID)
	if err != nil || strings.TrimSpace(token) == "" {
		reason := "no_token"
		if err != nil && !errors.Is(err, ErrOAuthUnavailable) {
			reason = "resolve_error"
		}
		if err != nil && strings.Contains(err.Error(), "failed to decrypt") {
			reason = "decrypt_error"
		}
		return s.codehubClient, fmt.Sprintf("service(fallback:%s)", reason)
	}
	if provider, ok := s.codehubClient.(codehub.IdentityClientProvider); ok {
		extra := map[string]string{"Authorization": "Bearer " + token}
		if s.cfg == nil || !s.cfg.CodeHubOAuth.KeepServiceToken {
			// 默认移除服务 private-token，确保 CodeHub 侧身份唯一
			extra["private-token"] = ""
		}
		derived := provider.WithExtraHeaders(extra)
		if s.cfg != nil && strings.TrimSpace(s.cfg.CodeHubOAuth.UserAPIBaseURL) != "" {
			if baseProvider, ok := derived.(codehub.IdentityClientProvider); ok {
				derived = baseProvider.WithBaseURL(s.cfg.CodeHubOAuth.UserAPIBaseURL)
			}
		}
		return derived, fmt.Sprintf("user:%d(%s)", userID, source)
	}
	return s.codehubClient, "service(fallback:client_not_supported)"
}

// NewComplianceRemediationService 构造注入合规服务、仓储、CodeHub 客户端与配置的一键合格引擎
func NewComplianceRemediationService(
	complianceSvc *ComplianceService,
	complianceRepo repositories.ComplianceRepository,
	managedRepo repositories.ManagedRepoRepository,
	codehubClient codehub.Client,
	codeRepoRepo repositories.CodeRepoRepository,
	pipelineRepo repositories.PipelineRepository,
	committerRepo repositories.CommitterRepository,
	cfg *models.Config,
) *ComplianceRemediationService {
	return &ComplianceRemediationService{
		complianceSvc:  complianceSvc,
		complianceRepo: complianceRepo,
		managedRepo:    managedRepo,
		codehubClient:  codehubClient,
		codeRepoRepo:   codeRepoRepo,
		pipelineRepo:   pipelineRepo,
		committerRepo:  committerRepo,
		cfg:            cfg,
	}
}

func (s *ComplianceRemediationService) acquireRepoLock(repoID uint) (func(), error) {
	actual, _ := s.repoLocks.LoadOrStore(repoID, &sync.Mutex{})
	mu := actual.(*sync.Mutex)
	if !mu.TryLock() {
		return nil, svcerr.NewServiceError(http.StatusConflict, "该仓库正在执行合规修复或回滚操作，请稍后再试")
	}
	return mu.Unlock, nil
}

func (s *ComplianceRemediationService) serviceAccountHint() string {
	if s.cfg != nil && strings.TrimSpace(s.cfg.CodeHub.ServiceAccountName) != "" {
		return strings.TrimSpace(s.cfg.CodeHub.ServiceAccountName)
	}
	return "平台服务账号"
}

func (s *ComplianceRemediationService) protectRoleLevels() (string, string) {
	pushLevels := ""
	mergeLevels := "35,40,50"
	if s.cfg != nil {
		pushLevels = strings.TrimSpace(s.cfg.CodeHub.ProtectPushLevels)
		if m := strings.TrimSpace(s.cfg.CodeHub.ProtectMergeLevels); m != "" {
			mergeLevels = m
		}
	}
	return pushLevels, mergeLevels
}

func (s *ComplianceRemediationService) defaultBranchForRepo(repo *models.ManagedRepository, snap *RemediationSnapshot) string {
	if snap != nil && strings.TrimSpace(snap.DefaultBranch) != "" {
		return strings.TrimSpace(snap.DefaultBranch)
	}
	if repo != nil && strings.TrimSpace(repo.DefaultBranch) != "" {
		return strings.TrimSpace(repo.DefaultBranch)
	}
	return "master"
}

func (s *ComplianceRemediationService) captureSnapshot(ctx context.Context, client codehub.Client, identity string, repo *models.ManagedRepository) (*RemediationSnapshot, error) {
	if client == nil {
		return nil, svcerr.NewServiceError(http.StatusServiceUnavailable, "CodeHub 客户端未配置")
	}
	repoStrID := strconv.Itoa(int(repo.ID))
	defaultBranch := repo.DefaultBranch
	if strings.TrimSpace(defaultBranch) == "" {
		defaultBranch = "master"
	}
	callbackURL := ""
	if s.cfg != nil {
		callbackURL = strings.TrimRight(strings.TrimSpace(s.cfg.PipelineSystem.MergeGateCallbackURL), "/")
	}

	var (
		wg           sync.WaitGroup
		remoteDetail *codehub.RemoteRepoDetail
		rdErr        error
		mrSetting    *codehub.RemoteMrSetting
		msErr        error
		protBranches []codehub.RemoteProtectedBranch
		pbErr        error
		verifySvcs   []codehub.RemoteVerifyService
		vsErr        error
		whRegistered bool
		whErr        error
	)

	wg.Add(4)
	go func() {
		defer wg.Done()
		remoteDetail, rdErr = client.GetRemoteRepoDetail(ctx, repoStrID)
	}()
	go func() {
		defer wg.Done()
		mrSetting, msErr = client.GetRemoteMrSetting(ctx, repoStrID)
	}()
	go func() {
		defer wg.Done()
		protBranches, pbErr = client.GetRemoteProtectedBranches(ctx, repoStrID)
	}()
	go func() {
		defer wg.Done()
		verifySvcs, vsErr = client.GetRemoteVerifyServices(ctx, repoStrID)
	}()

	effectiveCH := s.cfg.EffectiveCodeHubConfig()
	hasWebhookCfg := s.codehubClient != nil && s.cfg != nil &&
		(strings.TrimSpace(effectiveCH.BaseURL) != "" || strings.TrimSpace(effectiveCH.GetWebhooksURL) != "") &&
		strings.TrimSpace(effectiveCH.WebhookCallbackURL) != ""
	if hasWebhookCfg {
		wg.Add(1)
		go func() {
			defer wg.Done()
			whRegistered, whErr = client.CheckWebhookRegistered(ctx, repoStrID, nil)
		}()
	}

	wg.Wait()

	if rdErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, s.formatCodeHubErrMsgForIdentity("采集远端仓库详情失败", identity, rdErr), rdErr)
	}
	if msErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, s.formatCodeHubErrMsgForIdentity("采集远端 MR 设置失败", identity, msErr), msErr)
	}
	if pbErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, s.formatCodeHubErrMsgForIdentity("采集远端保护分支失败", identity, pbErr), pbErr)
	}
	if vsErr != nil {
		log.Printf("[Remediation] 采集仓库 %d mr_verify_services 告警: %v", repo.ID, vsErr)
	}
	if whErr != nil {
		log.Printf("[Remediation] 采集仓库 %d Webhook 状态告警: %v", repo.ID, whErr)
		whRegistered = repo.WebhookRegistered
	}

	if strings.TrimSpace(remoteDetail.DefaultBranch) != "" {
		defaultBranch = strings.TrimSpace(remoteDetail.DefaultBranch)
	}
	snap := &RemediationSnapshot{
		CapturedAt:           time.Now().UTC(),
		DefaultBranch:        defaultBranch,
		EmptyRepo:            remoteDetail.EmptyRepo,
		Visibility:           strings.TrimSpace(remoteDetail.Visibility),
		Security:             strings.TrimSpace(remoteDetail.Security),
		RequestAccessEnabled: remoteDetail.RequestAccessEnabled,
		MRSetting:            mrSetting,
		WebhookRegistered:    whRegistered,
	}

	if matchedPB := findProtectedBranchMatch(protBranches, defaultBranch); matchedPB != nil {
		copied := *matchedPB
		snap.ProtectedBranch = &copied
		snap.ProtectedExisted = true
	}

	if len(verifySvcs) > 0 {
		for i := range verifySvcs {
			svcURL := strings.TrimRight(strings.TrimSpace(verifySvcs[i].VerifyURL), "/")
			if callbackURL == "" || svcURL == callbackURL || strings.Contains(svcURL, callbackURL) {
				copied := verifySvcs[i]
				snap.VerifyService = &copied
				snap.VerifyExisted = true
				break
			}
		}
	}

	return snap, nil
}

// ComputePlanHash 对当前远端快照的关键配置态和基线 ID 计算确定性 SHA-256 签名，用于检测 Plan->Apply 期间配置漂移
func ComputePlanHash(snap *RemediationSnapshot, baselineID uint) string {
	if snap == nil {
		return ""
	}
	normalized := *snap
	normalized.CapturedAt = time.Time{}
	payload := struct {
		BaselineID uint                `json:"baseline_id"`
		Snapshot   RemediationSnapshot `json:"snapshot"`
	}{
		BaselineID: baselineID,
		Snapshot:   normalized,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (s *ComplianceRemediationService) collectPreflightInfo(ctx context.Context, repo *models.ManagedRepository) remediationPreflightInfo {
	info := remediationPreflightInfo{}
	if s.cfg != nil {
		effectiveCH := s.cfg.EffectiveCodeHubConfig()
		info.hasWebhookCfg = s.codehubClient != nil && strings.TrimSpace(effectiveCH.WebhookCallbackURL) != ""
		info.callbackURL = strings.TrimRight(strings.TrimSpace(s.cfg.PipelineSystem.MergeGateCallbackURL), "/")
		info.hasMergeGateCfg = info.callbackURL != ""
	}

	if s.codeRepoRepo != nil {
		repoStrID := strconv.Itoa(int(repo.ID))
		if repos, err := s.codeRepoRepo.ListAll(ctx); err == nil {
			for i := range repos {
				cr := &repos[i]
				if strings.TrimSpace(cr.ProjectID) == repoStrID ||
					strings.EqualFold(strings.TrimSpace(cr.Name), strings.TrimSpace(repo.Name)) ||
					(repo.SSHURL != "" && cr.URL == repo.SSHURL) ||
					(repo.HTTPURL != "" && cr.HTTPURL == repo.HTTPURL) {
					if strings.TrimSpace(cr.CodeCheckerTaskID) != "" {
						info.hasCodeCheck = true
					}
					if s.pipelineRepo != nil {
						if schemes, sErr := s.pipelineRepo.ListSchemes(ctx, nil, &cr.ID); sErr == nil {
							for _, sc := range schemes {
								info.hasPipeline = true
								if strings.TrimSpace(sc.CodeCheckerTaskID) != "" {
									info.hasCodeCheck = true
								}
							}
						}
					}
					break
				}
			}
		} else {
			log.Printf("[Remediation] Pre-flight 查询代码仓镜像失败: %v", err)
		}
	}

	if s.committerRepo != nil {
		if accounts, err := s.committerRepo.ListActiveAccounts(ctx); err == nil {
			info.activeCommitters = len(accounts)
		} else {
			log.Printf("[Remediation] Pre-flight 查询活跃 Committer 失败: %v", err)
		}
	}

	return info
}

func (s *ComplianceRemediationService) loadBaselineRules(ctx context.Context, repo *models.ManagedRepository) (*models.ComplianceBaseline, []models.ComplianceRule, error) {
	baseline, err := s.complianceSvc.ResolveBaselineForRepo(ctx, repo)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "获取合规基线失败", err)
	}
	var rules []models.ComplianceRule
	if uErr := json.Unmarshal(baseline.Rules, &rules); uErr != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "解析合规基线规则失败", uErr)
	}
	return baseline, rules, nil
}

// Plan 执行 Dry-Run 合规差异计算与 Pre-flight 预检，生成修复方案与防漂移哈希
func (s *ComplianceRemediationService) Plan(ctx context.Context, repoID, userID uint, roles []string) (*RemediationPlan, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	if !s.complianceSvc.CanOperateRepoCompliance(userID, roles, repo) {
		return nil, svcerr.NewServiceError(http.StatusForbidden, "仅仓库负责人或平台管理员可执行合规修复预览")
	}

	client, identity := s.resolveIdentity(ctx, userID)
	baseline, rules, err := s.loadBaselineRules(ctx, repo)
	if err != nil {
		return nil, err
	}

	snap, err := s.captureSnapshot(ctx, client, identity, repo)
	if err != nil {
		return nil, err
	}

	preflight := s.collectPreflightInfo(ctx, repo)
	items := s.buildPlanItems(repo, rules, snap, preflight)

	canApply := false
	for _, it := range items {
		if it.RemediationType == models.RemediationTypeAuto && it.PreflightPassed {
			canApply = true
			break
		}
	}

	return &RemediationPlan{
		RepoID:             repo.ID,
		RepoName:           repo.Name,
		BaselineID:         baseline.ID,
		PlanHash:           ComputePlanHash(snap, baseline.ID),
		CanApply:           canApply,
		ServiceAccountHint: s.serviceAccountHint(),
		Items:              items,
	}, nil
}

func (s *ComplianceRemediationService) buildPlanItems(
	repo *models.ManagedRepository,
	rules []models.ComplianceRule,
	snap *RemediationSnapshot,
	pf remediationPreflightInfo,
) []RemediationPlanItem {
	pushLevels, mergeLevels := s.protectRoleLevels()
	pushDesc := "禁止任何人直推 (push=\"\")"
	if pushLevels != "" {
		pushDesc = fmt.Sprintf("push=\"%s\"", pushLevels)
	}
	protectTarget := fmt.Sprintf("%s, merge=\"%s\"", pushDesc, mergeLevels)

	var items []RemediationPlanItem
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		remType, riskLevel := ComplianceRuleMetadata(rule.CheckKey)
		item := RemediationPlanItem{
			CheckKey:        rule.CheckKey,
			Dimension:       rule.Dimension,
			Label:           rule.Label,
			Severity:        rule.Severity,
			RemediationType: remType,
			RiskLevel:       riskLevel,
			PreflightPassed: true,
		}

		failed := false
		switch rule.CheckKey {
		case "private_repo_required":
			if snap.Visibility != "private" && snap.Visibility != "internal" {
				failed = true
				item.BeforeValue = snap.Visibility
				item.TargetValue = "private"
				item.PreflightWarning = "切换为私有仓后，未授权的非成员将立即失去克隆/访问权限，请确认团队成员均已加入项目组"
			}
		case "non_open_source_required":
			if snap.Security == "" || snap.Security == "open_source" {
				failed = true
				item.BeforeValue = snap.Security
				item.TargetValue = "confidential"
			}
		case "request_access_disabled":
			if snap.RequestAccessEnabled {
				failed = true
				item.BeforeValue = "true"
				item.TargetValue = "false"
			}
		case "disable_merge_by_self":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.DisableMergeBySelf {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
			}
		case "can_force_merge_disabled":
			if snap.MRSetting == nil || snap.MRSetting.MergeRequestSetting.CanForceMerge {
				failed = true
				item.BeforeValue = "true"
				item.TargetValue = "false"
			}
		case "reset_approvals_on_push":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.ResetApprovalsOnPush {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
			}
		case "discussions_resolved_required":
			if snap.MRSetting == nil || !snap.MRSetting.OnlyAllowMergeIfAllDiscussionsAreResolved {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
			}
		case "approval_min_approvers":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 1
			}
			cur := 0
			if snap.MRSetting != nil {
				cur = snap.MRSetting.MergeRequestSetting.ApprovalRequiredApprovers
			}
			if cur < threshold {
				failed = true
				item.BeforeValue = strconv.Itoa(cur)
				item.TargetValue = strconv.Itoa(threshold)
				if pf.activeCommitters < threshold {
					item.PreflightPassed = false
					item.PreflightWarning = fmt.Sprintf("平台当前活跃 Committer 为 %d 位，低于门槛 %d，开启后可能导致无人可批准 MR", pf.activeCommitters, threshold)
				} else {
					item.PreflightWarning = fmt.Sprintf("开启后每次 MR 需至少 %d 位法定审核人批准方能合入", threshold)
				}
			}
		case "pipeline_succeed_required":
			if snap.MRSetting == nil || !snap.MRSetting.OnlyAllowMergeIfPipelineSucceeds {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if !pf.hasPipeline {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓库尚未在本平台绑定 CI 流水线执行方案，开启后将导致所有 MR 无法合入"
				} else {
					item.PreflightWarning = "开启后必须等待 MR 流水线执行成功方可合入"
				}
			}
		case "must_pass_quality_gate":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.MustPassQualityGate {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if !pf.hasPipeline {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓库尚未在本平台绑定质量门禁/流水线方案，开启后将阻断 MR 合入"
				} else {
					item.PreflightWarning = "开启后必须通过质量门禁才可合入"
				}
			}
		case "mr_codecheck_enabled":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.MrCodeCheck {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if !pf.hasCodeCheck {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓库尚未关联 CodeCheck 静态检查任务，开启后将阻断 MR 合入"
				} else {
					item.PreflightWarning = "开启后强制校验 MR 代码静态检查通过"
				}
			}
		case "forced_rebuild_required":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.ForcedRebuildPipelineBeforeMerge {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if !pf.hasPipeline {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓库尚未绑定流水线方案，建议先配置流水线再开启强制重跑构建"
				} else {
					item.PreflightWarning = "开启后合入前如构建已过期将强制重跑"
				}
			}
		case "must_relate_issue":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.MustRelateIssue {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				item.PreflightWarning = "开启后所有 MR 必须关联需求/缺陷单据，请确认研发团队已在平台绑定工作项空间"
			}
		case "issues_check_passed_required":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.NeedAllIssuesCheckPassed {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
				if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.MustRelateIssue {
					item.PreflightPassed = false
					item.PreflightWarning = "前置规则「MR 必须关联工作项」尚未开启，建议先开启或同步勾选 must_relate_issue"
				} else {
					item.PreflightWarning = "开启后需关联工作项状态流转核验通过"
				}
			}
		case "auto_delete_source_branch":
			if snap.MRSetting == nil || !snap.MRSetting.MergeRequestSetting.DeleteSourceBranchWhenMerged {
				failed = true
				item.BeforeValue = "false"
				item.TargetValue = "true"
			}
		case "default_branch_protected":
			if !snap.ProtectedExisted {
				failed = true
				item.BeforeValue = fmt.Sprintf("默认分支 %s 未保护", snap.DefaultBranch)
				item.TargetValue = fmt.Sprintf("保护 %s (%s)", snap.DefaultBranch, protectTarget)
				if snap.EmptyRepo {
					item.PreflightPassed = false
					item.PreflightWarning = "该仓为空仓尚无初始化分支，请先初始化代码提交后再设置分支保护"
				}
			}
		case "force_push_disabled":
			if !snap.ProtectedExisted || snap.ProtectedBranch == nil || snap.ProtectedBranch.HasPushPermission() {
				failed = true
				if !snap.ProtectedExisted || snap.ProtectedBranch == nil {
					item.BeforeValue = "未配置保护分支"
				} else {
					item.BeforeValue = fmt.Sprintf("允许直推: %s", snap.ProtectedBranch.PushAllowedSummary())
				}
				item.TargetValue = pushDesc
				if snap.EmptyRepo {
					item.PreflightPassed = false
					item.PreflightWarning = "空仓尚无分支，请先初始化代码后再设置禁止直推/强推"
				}
			}
		case "mr_audit_required":
			if !snap.ProtectedExisted || snap.ProtectedBranch == nil || snap.ProtectedBranch.IsEmptyRule() || snap.ProtectedBranch.HasPushPermission() {
				failed = true
				switch {
				case !snap.ProtectedExisted || snap.ProtectedBranch == nil:
					item.BeforeValue = "未配置保护分支"
				case snap.ProtectedBranch.IsEmptyRule():
					item.BeforeValue = "空规则（无人可推且无人可合并）"
				default:
					item.BeforeValue = fmt.Sprintf("允许直推绕过 MR: %s", snap.ProtectedBranch.PushAllowedSummary())
				}
				item.TargetValue = protectTarget
				if snap.EmptyRepo {
					item.PreflightPassed = false
					item.PreflightWarning = "空仓尚无分支，请先初始化代码后再配置保护分支 MR 审核"
				}
			}
		case "webhook_registered":
			if !snap.WebhookRegistered {
				failed = true
				item.BeforeValue = "未注册"
				item.TargetValue = "注册 CodeHub Webhook"
				if !pf.hasWebhookCfg {
					item.PreflightPassed = false
					item.PreflightWarning = "系统尚未配置 pipeline_system.webhook_callback_url，无法注册 Webhook"
				}
			}
		case "merge_gate_registered":
			evalGate := snap.MRSetting != nil && snap.MRSetting.MergeRequestSetting.EvaluationMergeGate
			if !evalGate || !snap.VerifyExisted || snap.VerifyService == nil || !snap.VerifyService.Active {
				failed = true
				item.BeforeValue = fmt.Sprintf("开关:%v, 服务:%v", evalGate, snap.VerifyExisted && snap.VerifyService != nil && snap.VerifyService.Active)
				item.TargetValue = "注册/激活 mr_verify_services + evaluation_merge_gate=true"
				if !pf.hasMergeGateCfg {
					item.PreflightPassed = false
					item.PreflightWarning = "系统尚未配置 pipeline_system.merge_gate_callback_url，无法启用 Merge Gate"
				}
			}
		case "has_description":
			if strings.TrimSpace(repo.Description) == "" {
				failed = true
				item.BeforeValue = "无描述信息"
				item.TargetValue = "补充仓库描述（引导操作）"
				item.PreflightWarning = "请在仓库管控列表「编辑」窗口完善描述信息"
			}
		case "has_language":
			if strings.TrimSpace(repo.Language) == "" {
				failed = true
				item.BeforeValue = "未标识语言"
				item.TargetValue = "设置开发语言（引导操作）"
				item.PreflightWarning = "请在仓库管控列表「编辑」窗口设置语言标识"
			}
		case "stale_merged_limit":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 10
			}
			if repo.StaleMergedCount > threshold {
				failed = true
				item.BeforeValue = fmt.Sprintf("%d", repo.StaleMergedCount)
				item.TargetValue = fmt.Sprintf("≤ %d（引导清理已合并分支）", threshold)
				item.PreflightWarning = "请进入「分支审计」Tab 二次确认后批量清理已合并分支"
			}
		case "has_owner":
			if repo.OwnerID == 0 {
				failed = true
				item.BeforeValue = "未指派负责人"
				item.TargetValue = "指定 Owner（引导操作）"
				item.PreflightWarning = "请编辑元数据指派明确负责人"
			}
		case "has_department":
			if repo.DepartmentID == nil || *repo.DepartmentID == 0 {
				failed = true
				item.BeforeValue = "未归属部门"
				item.TargetValue = "归属部门（引导操作）"
				item.PreflightWarning = "请编辑元数据归属部门"
			}
		case "has_subsystem":
			if repo.SubsystemID == nil || *repo.SubsystemID == 0 {
				failed = true
				item.BeforeValue = "未归属子系统"
				item.TargetValue = "归属子系统（引导操作）"
				item.PreflightWarning = "请编辑元数据归属子系统"
			}
		case "stale_unmerged_limit":
			threshold := rule.Threshold
			if threshold <= 0 {
				threshold = 5
			}
			if repo.StaleUnmergedCount > threshold {
				failed = true
				item.BeforeValue = fmt.Sprintf("%d", repo.StaleUnmergedCount)
				item.TargetValue = fmt.Sprintf("≤ %d（人工确认清理）", threshold)
				item.PreflightWarning = "未合并分支可能含在研代码，禁止自动删除，请进入「分支审计」Tab 通知作者确认"
			}
		case "repo_storage_limit":
			// 仅做人工指引
		case "committer_group_required":
			// 人工指引
		}

		if !failed {
			continue
		}
		if remType == models.RemediationTypeAuto && riskLevel == models.RiskLevelSafe && item.PreflightPassed {
			item.DefaultSelected = true
		}
		items = append(items, item)
	}
	return items
}

// Apply 校验互斥锁、plan_hash 防漂移与权限后，执行勾选的自动化修复并在完成后自动 Verify 复检
func (s *ComplianceRemediationService) Apply(
	ctx context.Context,
	repoID, operatorID uint,
	operatorName string,
	roles []string,
	req ApplyRemediationRequest,
) (*RemediationExecutionResponse, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	if !s.complianceSvc.CanOperateRepoCompliance(operatorID, roles, repo) {
		return nil, svcerr.NewServiceError(http.StatusForbidden, "仅仓库负责人或平台管理员可执行一键合格修复")
	}

	return s.applyInternal(ctx, repo, operatorID, operatorName, req, models.RemediationActionApply)
}

func normalizeDistinctKeys(keys []string) []string {
	seen := make(map[string]bool, len(keys))
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func (s *ComplianceRemediationService) applyInternal(
	ctx context.Context,
	repo *models.ManagedRepository,
	operatorID uint,
	operatorName string,
	req ApplyRemediationRequest,
	actionType string,
) (*RemediationExecutionResponse, error) {
	keys := normalizeDistinctKeys(req.CheckKeys)
	if len(keys) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "请至少勾选一项需要自动修复的规则")
	}

	baseline, rules, err := s.loadBaselineRules(ctx, repo)
	if err != nil {
		return nil, err
	}
	ruleMap := make(map[string]models.ComplianceRule, len(rules))
	for _, r := range rules {
		if r.Enabled {
			ruleMap[r.CheckKey] = r
		}
	}

	hasBlocking := false
	for _, key := range keys {
		if _, ok := ruleMap[key]; !ok {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("规则 %s 不在当前启用基线中", key))
		}
		remType, riskLevel := ComplianceRuleMetadata(key)
		if remType != models.RemediationTypeAuto {
			return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("规则 %s (%s) 不支持自动化下发，请按引导手工处理", key, remType))
		}
		if riskLevel == models.RiskLevelBlocking {
			hasBlocking = true
		}
	}
	if hasBlocking && !req.AcknowledgeBlocking {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "勾选列表包含强门禁阻断类规则，请显式确认 acknowledge_blocking=true")
	}

	unlock, lockErr := s.acquireRepoLock(repo.ID)
	if lockErr != nil {
		return nil, lockErr
	}
	defer unlock()

	client, identity := s.resolveIdentity(ctx, operatorID)
	beforeSnap, err := s.captureSnapshot(ctx, client, identity, repo)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.PlanHash) != "" {
		currentHash := ComputePlanHash(beforeSnap, baseline.ID)
		if strings.TrimSpace(req.PlanHash) != currentHash {
			return nil, svcerr.NewServiceError(http.StatusConflict, "远端仓库配置在预览后发生变化，请重新生成修复计划后再执行")
		}
	}

	// Pre-flight 阻断检查（仅针对手动 Apply；建仓初始化时只下发 safe 项）
	if actionType == models.RemediationActionApply && hasBlocking {
		pf := s.collectPreflightInfo(ctx, repo)
		planItems := s.buildPlanItems(repo, rules, beforeSnap, pf)
		planByKey := make(map[string]RemediationPlanItem, len(planItems))
		for _, it := range planItems {
			planByKey[it.CheckKey] = it
		}
		for _, key := range keys {
			if _, risk := ComplianceRuleMetadata(key); risk == models.RiskLevelBlocking {
				if it, exists := planByKey[key]; exists && !it.PreflightPassed {
					return nil, svcerr.NewServiceError(http.StatusBadRequest, fmt.Sprintf("规则 %s Pre-flight 预检未通过: %s", key, it.PreflightWarning))
				}
			}
		}
	}

	beforeJSON, err := marshalSanitizedJSON(beforeSnap)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化修复前快照失败", err)
	}
	keysJSON, err := json.Marshal(keys)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化修复规则列表失败", err)
	}

	remLog := &models.ComplianceRemediationLog{
		ManagedRepositoryID: repo.ID,
		ActionType:          actionType,
		OperatorID:          operatorID,
		OperatorName:        operatorName,
		Status:              models.RemediationStatusRunning,
		ExecIdentity:        identity,
		SelectedKeys:        datatypes.JSON(keysJSON),
		BeforeSnapshot:      datatypes.JSON(beforeJSON),
		AfterSnapshot:       datatypes.JSON(`{}`),
		ItemResults:         datatypes.JSON(`[]`),
		CreatedAt:           time.Now(),
	}
	if createErr := s.complianceRepo.CreateRemediationLog(ctx, remLog); createErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "记录修复流水失败", createErr)
	}

	itemResults := s.executeApplySteps(ctx, client, identity, repo, ruleMap, keys, beforeSnap)

	afterSnap, capAfterErr := s.captureSnapshot(ctx, client, identity, repo)
	if capAfterErr != nil {
		log.Printf("[Remediation] 采集仓库 %d 修复后快照告警: %v", repo.ID, capAfterErr)
		afterSnap = beforeSnap
	}
	afterJSON, mAfterErr := marshalSanitizedJSON(afterSnap)
	if mAfterErr != nil {
		log.Printf("[Remediation] 序列化修复后快照告警: %v", mAfterErr)
		afterJSON = []byte(`{}`)
	}

	var report *models.RepoComplianceReport
	var reportIDAfter *uint
	if actionType != models.RemediationActionInitOnCreate {
		_, verifiedReport, verifyErr := s.complianceSvc.AuditSingleRepoByID(ctx, repo.ID)
		if verifyErr != nil {
			log.Printf("[Remediation] 仓库 %d 自动 Verify 复检告警: %v", repo.ID, verifyErr)
		} else if verifiedReport != nil {
			report = verifiedReport
			rid := verifiedReport.ID
			reportIDAfter = &rid
		}
	}

	finalStatus := summarizeItemResultsStatus(itemResults)
	itemResultsJSON, mResErr := json.Marshal(itemResults)
	if mResErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化逐项修复结果失败", mResErr)
	}
	finishedAt := time.Now()
	updates := map[string]interface{}{
		"status":          finalStatus,
		"after_snapshot":  string(afterJSON),
		"item_results":    string(itemResultsJSON),
		"report_id_after": reportIDAfter,
		"finished_at":     finishedAt,
	}
	if updErr := s.complianceRepo.UpdateRemediationLogFields(ctx, remLog.ID, updates); updErr != nil {
		log.Printf("[Remediation] 回写修复流水 %d 状态告警: %v", remLog.ID, updErr)
	}
	remLog.Status = finalStatus
	remLog.AfterSnapshot = datatypes.JSON(afterJSON)
	remLog.ItemResults = datatypes.JSON(itemResultsJSON)
	remLog.ReportIDAfter = reportIDAfter
	remLog.FinishedAt = &finishedAt

	return &RemediationExecutionResponse{
		RemediationLog:     remLog,
		Log:                remLog,
		Report:             report,
		ServiceAccountHint: s.serviceAccountHint(),
	}, nil
}

func (s *ComplianceRemediationService) executeApplySteps(
	ctx context.Context,
	client codehub.Client,
	identity string,
	repo *models.ManagedRepository,
	ruleMap map[string]models.ComplianceRule,
	keys []string,
	before *RemediationSnapshot,
) []models.RemediationItemResult {
	repoStrID := strconv.Itoa(int(repo.ID))
	keySet := make(map[string]bool, len(keys))
	for _, k := range keys {
		keySet[k] = true
	}
	resultsByKey := make(map[string]models.RemediationItemResult, len(keys))

	// A 组：项目基础安全与权限开关 PUT /projects/{id}
	if keySet["private_repo_required"] || keySet["non_open_source_required"] || keySet["request_access_disabled"] {
		var secPayload codehub.RepoSecurityUpdatePayload
		needPair := keySet["private_repo_required"] || keySet["non_open_source_required"]
		if needPair {
			vis := before.Visibility
			if keySet["private_repo_required"] || (vis != "private" && vis != "internal") {
				vis = "private"
			}
			sec := before.Security
			if keySet["non_open_source_required"] || (sec != "confidential" && sec != "open_source") {
				sec = "confidential"
			}
			secPayload.Visibility = vis
			secPayload.Security = sec
		}
		if keySet["request_access_disabled"] {
			disableReq := false
			secPayload.RequestAccessEnabled = &disableReq
		}

		err := client.UpdateRemoteRepoSecurity(ctx, repoStrID, secPayload)
		for _, k := range []string{"private_repo_required", "non_open_source_required", "request_access_disabled"} {
			if !keySet[k] {
				continue
			}
			r := models.RemediationItemResult{
				CheckKey: k,
				Label:    ruleMap[k].Label,
			}
			switch k {
			case "private_repo_required":
				r.BeforeValue = before.Visibility
				r.TargetValue = secPayload.Visibility
			case "non_open_source_required":
				r.BeforeValue = before.Security
				r.TargetValue = secPayload.Security
			case "request_access_disabled":
				r.BeforeValue = strconv.FormatBool(before.RequestAccessEnabled)
				r.TargetValue = "false"
			}
			s.fillItemResultError(&r, identity, err)
			resultsByKey[k] = r
		}
	}

	// B 组：MR 与质量/追溯设置 PUT /projects/{id}/merge_requests/setting（局部更新）
	mrPatch := make(map[string]interface{})
	mrKeys := []string{
		"disable_merge_by_self",
		"can_force_merge_disabled",
		"reset_approvals_on_push",
		"discussions_resolved_required",
		"approval_min_approvers",
		"pipeline_succeed_required",
		"must_pass_quality_gate",
		"mr_codecheck_enabled",
		"forced_rebuild_required",
		"must_relate_issue",
		"issues_check_passed_required",
		"auto_delete_source_branch",
	}
	var selectedMRKeys []string
	for _, k := range mrKeys {
		if !keySet[k] {
			continue
		}
		selectedMRKeys = append(selectedMRKeys, k)
		rule := ruleMap[k]
		fieldName, targetVal := mrPatchSpecForRule(k, rule)
		mrPatch[fieldName] = targetVal
	}
	if len(selectedMRKeys) > 0 {
		mrErr := client.UpdateRemoteMrSetting(ctx, repoStrID, mrPatch)
		for _, k := range selectedMRKeys {
			rule := ruleMap[k]
			_, targetVal := mrPatchSpecForRule(k, rule)
			r := models.RemediationItemResult{
				CheckKey:    k,
				Label:       rule.Label,
				BeforeValue: currentMRFieldString(before.MRSetting, k),
				TargetValue: fmt.Sprint(targetVal),
			}
			s.fillItemResultError(&r, identity, mrErr)
			resultsByKey[k] = r
		}
	}

	// C 组：保护分支规则（两步建规或原地更新）
	var selectedProtKeys []string
	for _, k := range []string{"default_branch_protected", "force_push_disabled", "mr_audit_required"} {
		if keySet[k] {
			selectedProtKeys = append(selectedProtKeys, k)
		}
	}
	if len(selectedProtKeys) > 0 {
		defaultBranch := s.defaultBranchForRepo(repo, before)
		pushLevels, mergeLevels := s.protectRoleLevels()
		var protErr error
		if before.EmptyRepo {
			protErr = fmt.Errorf("该仓为空仓尚无分支 %s，请先初始化代码提交", defaultBranch)
		} else {
			if !before.ProtectedExisted {
				createErr := client.CreateEmptyProtectedBranch(ctx, repoStrID, defaultBranch)
				if createErr != nil && !codehub.IsProtectedBranchExistsErr(createErr) {
					protErr = createErr
				}
			}
			if protErr == nil {
				emptyUser := ""
				updateInput := codehub.UpdateProtectedBranchInput{
					Name:             defaultBranch,
					PushAccessLevels: &pushLevels,
					PushUser:         &emptyUser,
				}
				if keySet["default_branch_protected"] || keySet["mr_audit_required"] || !before.ProtectedExisted {
					updateInput.MergeAccessLevels = &mergeLevels
				}
				protErr = client.UpdateProtectedBranch(ctx, repoStrID, updateInput)
			}
		}
		for _, k := range selectedProtKeys {
			r := models.RemediationItemResult{
				CheckKey:    k,
				Label:       ruleMap[k].Label,
				BeforeValue: fmt.Sprintf("protected=%v", before.ProtectedExisted),
				TargetValue: fmt.Sprintf("%s (push=%q, merge=%q)", defaultBranch, pushLevels, mergeLevels),
			}
			s.fillItemResultError(&r, identity, protErr)
			resultsByKey[k] = r
		}
	}

	// D 组：Webhook 注册
	if keySet["webhook_registered"] {
		r := models.RemediationItemResult{
			CheckKey:    "webhook_registered",
			Label:       ruleMap["webhook_registered"].Label,
			BeforeValue: strconv.FormatBool(before.WebhookRegistered),
			TargetValue: "true",
		}
		var whErr error
		if before.WebhookRegistered {
			r.Status = "success"
		} else if client == nil {
			whErr = errors.New("codehub client not configured")
		} else {
			whErr = client.RegisterWebhook(ctx, repoStrID, nil)
			if whErr == nil {
				if updErr := s.managedRepo.UpdateFields(ctx, repo.ID, map[string]interface{}{
					"webhook_registered": true,
				}); updErr != nil {
					log.Printf("[Remediation] 回写仓库 %d WebhookRegistered=true 告警: %v", repo.ID, updErr)
				}
			}
		}
		if r.Status == "" {
			s.fillItemResultError(&r, identity, whErr)
		}
		resultsByKey["webhook_registered"] = r
	}

	// E 组：Merge Gate（注册/激活 mr_verify_services + 开启 evaluation_merge_gate）
	if keySet["merge_gate_registered"] {
		r := models.RemediationItemResult{
			CheckKey:    "merge_gate_registered",
			Label:       ruleMap["merge_gate_registered"].Label,
			BeforeValue: fmt.Sprintf("existed=%v", before.VerifyExisted),
			TargetValue: "evaluation_merge_gate=true & verify_service active",
		}
		mgErr := s.remediateMergeGate(ctx, client, repo, before)
		s.fillItemResultError(&r, identity, mgErr)
		resultsByKey["merge_gate_registered"] = r
	}

	ordered := make([]models.RemediationItemResult, 0, len(keys))
	for _, k := range keys {
		if r, ok := resultsByKey[k]; ok {
			ordered = append(ordered, r)
		}
	}
	return ordered
}

func (s *ComplianceRemediationService) remediateMergeGate(ctx context.Context, client codehub.Client, repo *models.ManagedRepository, before *RemediationSnapshot) error {
	callbackURL := ""
	if s.cfg != nil {
		callbackURL = strings.TrimRight(strings.TrimSpace(s.cfg.PipelineSystem.MergeGateCallbackURL), "/")
	}
	if callbackURL == "" {
		return errors.New("pipeline_system.merge_gate_callback_url 未配置，无法启用 Merge Gate")
	}

	repoStrID := strconv.Itoa(int(repo.ID))
	defaultBranch := s.defaultBranchForRepo(repo, before)

	if before.VerifyExisted && before.VerifyService != nil && before.VerifyService.ID > 0 {
		mergedBranches := mergeAppliedBranches(before.VerifyService.AppliedBranches, defaultBranch)
		name := strings.TrimSpace(before.VerifyService.Name)
		if name == "" {
			name = "default"
		}
		_, err := client.UpdateRemoteVerifyService(ctx, repoStrID, before.VerifyService.ID, codehub.VerifyServicePayload{
			Name:            name,
			Active:          true,
			VerifyURL:       callbackURL,
			AppliedBranches: mergedBranches,
			AuthUser:        before.VerifyService.AuthUser,
			PrivateKey:      "",
		})
		if err != nil {
			return err
		}
	} else {
		_, err := client.CreateRemoteVerifyService(ctx, repoStrID, codehub.VerifyServicePayload{
			Name:            "default",
			Active:          true,
			VerifyURL:       callbackURL,
			AppliedBranches: defaultBranch,
			AuthUser:        "",
			PrivateKey:      "",
		})
		if err != nil {
			return err
		}
	}

	return client.UpdateRemoteMrSetting(ctx, repoStrID, map[string]interface{}{
		"evaluation_merge_gate": true,
	})
}

func mergeAppliedBranches(existing, target string) string {
	seen := make(map[string]bool)
	var parts []string
	for _, raw := range strings.Split(existing, ",") {
		b := strings.TrimSpace(raw)
		if b != "" && !seen[b] {
			seen[b] = true
			parts = append(parts, b)
		}
	}
	target = strings.TrimSpace(target)
	if target != "" && !seen[target] {
		parts = append(parts, target)
	}
	return strings.Join(parts, ",")
}

func (s *ComplianceRemediationService) fillItemResultError(res *models.RemediationItemResult, identity string, err error) {
	if err == nil {
		res.Status = "success"
		return
	}
	res.Status = "failed"
	var apiErr *codehub.CodeHubAPIError
	if errors.As(err, &apiErr) {
		res.ErrorCode = strings.TrimSpace(apiErr.Code)
	}
	res.ErrorReason = s.formatCodeHubErrMsgForIdentity("", identity, err)
}

func (s *ComplianceRemediationService) formatCodeHubErrMsg(prefix string, err error) string {
	return s.formatCodeHubErrMsgForIdentity(prefix, "", err)
}

func isHTTP401CodeHubErr(err error) bool {
	var apiErr *codehub.CodeHubAPIError
	if errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusUnauthorized {
		return true
	}
	return utils.IsHTTPStatus(err, http.StatusUnauthorized)
}

func (s *ComplianceRemediationService) formatCodeHubErrMsgForIdentity(prefix, identity string, err error) string {
	hint := s.serviceAccountHint()
	isUserIdentity := strings.HasPrefix(identity, "user:")
	var detail string
	switch {
	case isUserIdentity && isHTTP401CodeHubErr(err):
		detail = "401: 当前授权的 CodeHub 凭证已失效或被撤销，请重新授权本人身份后再试"
	case codehub.IsUnauthorizedCodeHubErr(err):
		if isUserIdentity {
			detail = "403 CH.00401008: 当前授权的本人 CodeHub 账号缺少该仓写权限，请确认本人具备目标代码仓 Maintainer/Owner 权限，或解除授权后改由平台服务账号执行"
		} else {
			detail = fmt.Sprintf("403 CH.00401008: 平台服务账号缺少该仓写权限，请联系管理员将服务账号 %s 加入目标代码仓或组写权限", hint)
		}
	case codehub.IsVerifyServiceProbeErr(err):
		detail = "422 CH.00405174: CodeHub 启用 Merge Gate 回调 /verify 探活失败，请运维核查 pipeline_system.merge_gate_callback_url 可达性及 /api/merge-gate/verify 状态"
	case codehub.IsVerifyServiceInvalidURLErr(err):
		detail = "422 CH.00408040: Merge Gate verify_url 非法或内网不可达，请检查回调 URL 配置"
	case codehub.IsCodeHubErrorCode(err, codehub.ErrCodeInvalidParam):
		detail = fmt.Sprintf("400 CH.00401999: 远端参数校验失败 (%v)", err)
	case codehub.IsProtectedBranchExistsErr(err):
		detail = "409 CH.00404001: 保护分支规则已存在"
	default:
		detail = err.Error()
	}
	if prefix != "" {
		return prefix + ": " + detail
	}
	return detail
}

// Rollback 基于指定修复流水记录中的 before_snapshot 精准还原本次修改过的字段并触发 Verify 复检
func (s *ComplianceRemediationService) Rollback(
	ctx context.Context,
	repoID, logID, operatorID uint,
	operatorName string,
	roles []string,
) (*RemediationExecutionResponse, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	if !s.complianceSvc.CanOperateRepoCompliance(operatorID, roles, repo) {
		return nil, svcerr.NewServiceError(http.StatusForbidden, "仅仓库负责人或平台管理员可执行合规配置回滚")
	}

	origLog, err := s.complianceRepo.FindRemediationLogByID(ctx, logID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "修复流水记录不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询修复流水失败", err)
	}
	if origLog.ManagedRepositoryID != repoID {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "修复流水不属于当前仓库")
	}
	if origLog.Status == models.RemediationStatusRunning {
		return nil, svcerr.NewServiceError(http.StatusConflict, "该修复流水尚在执行中，请稍后再试")
	}

	var selectedKeys []string
	if len(origLog.SelectedKeys) > 0 {
		if uErr := json.Unmarshal(origLog.SelectedKeys, &selectedKeys); uErr != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "解析原修复勾选规则失败", uErr)
		}
	}
	selectedKeys = normalizeDistinctKeys(selectedKeys)
	if len(selectedKeys) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "该流水未记录可回滚的字段集合")
	}

	var beforeSnap, afterSnap RemediationSnapshot
	if len(origLog.BeforeSnapshot) > 0 {
		if uErr := json.Unmarshal(origLog.BeforeSnapshot, &beforeSnap); uErr != nil {
			return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "解析修改前快照失败", uErr)
		}
	}
	if len(origLog.AfterSnapshot) > 0 {
		if uErr := json.Unmarshal(origLog.AfterSnapshot, &afterSnap); uErr != nil {
			log.Printf("[Remediation] 解析原修改后快照告警: %v", uErr)
		}
	}

	unlock, lockErr := s.acquireRepoLock(repoID)
	if lockErr != nil {
		return nil, lockErr
	}
	defer unlock()

	client, identity := s.resolveIdentity(ctx, operatorID)
	currentBeforeRollback, err := s.captureSnapshot(ctx, client, identity, repo)
	if err != nil {
		return nil, err
	}
	curJSON, err := marshalSanitizedJSON(currentBeforeRollback)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化回滚前状态失败", err)
	}

	origIDCopy := origLog.ID
	rbLog := &models.ComplianceRemediationLog{
		ManagedRepositoryID: repoID,
		ActionType:          models.RemediationActionRollback,
		RollbackFromID:      &origIDCopy,
		OperatorID:          operatorID,
		OperatorName:        operatorName,
		Status:              models.RemediationStatusRunning,
		ExecIdentity:        identity,
		SelectedKeys:        origLog.SelectedKeys,
		BeforeSnapshot:      datatypes.JSON(curJSON),
		AfterSnapshot:       datatypes.JSON(`{}`),
		ItemResults:         datatypes.JSON(`[]`),
		CreatedAt:           time.Now(),
	}
	if createErr := s.complianceRepo.CreateRemediationLog(ctx, rbLog); createErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "创建回滚流水失败", createErr)
	}

	_, rules, err := s.loadBaselineRules(ctx, repo)
	if err != nil {
		return nil, err
	}
	ruleMap := make(map[string]models.ComplianceRule, len(rules))
	for _, r := range rules {
		ruleMap[r.CheckKey] = r
	}

	itemResults := s.executeRollbackSteps(ctx, client, identity, repo, ruleMap, selectedKeys, &beforeSnap, &afterSnap)

	afterRB, capErr := s.captureSnapshot(ctx, client, identity, repo)
	if capErr != nil {
		log.Printf("[Remediation] 采集仓库 %d 回滚后快照告警: %v", repoID, capErr)
		afterRB = currentBeforeRollback
	}
	afterRBJSON, mErr := marshalSanitizedJSON(afterRB)
	if mErr != nil {
		log.Printf("[Remediation] 序列化回滚后快照告警: %v", mErr)
		afterRBJSON = []byte(`{}`)
	}

	var report *models.RepoComplianceReport
	var reportIDAfter *uint
	_, verifiedReport, verifyErr := s.complianceSvc.AuditSingleRepoByID(ctx, repoID)
	if verifyErr != nil {
		log.Printf("[Remediation] 仓库 %d 回滚后 Verify 复检告警: %v", repoID, verifyErr)
	} else if verifiedReport != nil {
		report = verifiedReport
		rid := verifiedReport.ID
		reportIDAfter = &rid
	}

	finalStatus := summarizeItemResultsStatus(itemResults)
	itemResultsJSON, mResErr := json.Marshal(itemResults)
	if mResErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化回滚逐项结果失败", mResErr)
	}
	finishedAt := time.Now()
	if updErr := s.complianceRepo.UpdateRemediationLogFields(ctx, rbLog.ID, map[string]interface{}{
		"status":          finalStatus,
		"after_snapshot":  string(afterRBJSON),
		"item_results":    string(itemResultsJSON),
		"report_id_after": reportIDAfter,
		"finished_at":     finishedAt,
	}); updErr != nil {
		log.Printf("[Remediation] 回写回滚流水 %d 告警: %v", rbLog.ID, updErr)
	}
	rbLog.Status = finalStatus
	rbLog.AfterSnapshot = datatypes.JSON(afterRBJSON)
	rbLog.ItemResults = datatypes.JSON(itemResultsJSON)
	rbLog.ReportIDAfter = reportIDAfter
	rbLog.FinishedAt = &finishedAt

	return &RemediationExecutionResponse{
		RemediationLog:     rbLog,
		Log:                rbLog,
		Report:             report,
		ServiceAccountHint: s.serviceAccountHint(),
	}, nil
}

func (s *ComplianceRemediationService) executeRollbackSteps(
	ctx context.Context,
	client codehub.Client,
	identity string,
	repo *models.ManagedRepository,
	ruleMap map[string]models.ComplianceRule,
	keys []string,
	origBefore *RemediationSnapshot,
	origAfter *RemediationSnapshot,
) []models.RemediationItemResult {
	repoStrID := strconv.Itoa(int(repo.ID))
	keySet := make(map[string]bool, len(keys))
	for _, k := range keys {
		keySet[k] = true
	}
	resultsByKey := make(map[string]models.RemediationItemResult, len(keys))

	// A 组安全属性精准还原
	if keySet["private_repo_required"] || keySet["non_open_source_required"] || keySet["request_access_disabled"] {
		var payload codehub.RepoSecurityUpdatePayload
		canRestorePair := false
		if keySet["private_repo_required"] || keySet["non_open_source_required"] {
			if (origBefore.Visibility == "private" || origBefore.Visibility == "internal") &&
				(origBefore.Security == "confidential" || origBefore.Security == "open_source") {
				payload.Visibility = origBefore.Visibility
				payload.Security = origBefore.Security
				canRestorePair = true
			}
		}
		if keySet["request_access_disabled"] {
			reqVal := origBefore.RequestAccessEnabled
			payload.RequestAccessEnabled = &reqVal
		}

		var secErr error
		if canRestorePair || payload.RequestAccessEnabled != nil {
			secErr = client.UpdateRemoteRepoSecurity(ctx, repoStrID, payload)
		}
		for _, k := range []string{"private_repo_required", "non_open_source_required", "request_access_disabled"} {
			if !keySet[k] {
				continue
			}
			r := models.RemediationItemResult{CheckKey: k, Label: ruleMap[k].Label}
			switch k {
			case "private_repo_required":
				r.TargetValue = origBefore.Visibility
				if !canRestorePair {
					r.Status = "skipped"
					r.ErrorReason = "原远端 visibility 枚举不在允许直接写回范围"
				}
			case "non_open_source_required":
				r.TargetValue = origBefore.Security
				if !canRestorePair {
					r.Status = "skipped"
					r.ErrorReason = "原远端 security 枚举不在允许直接写回范围"
				}
			case "request_access_disabled":
				r.TargetValue = strconv.FormatBool(origBefore.RequestAccessEnabled)
			}
			if r.Status == "" {
				s.fillItemResultError(&r, identity, secErr)
			}
			resultsByKey[k] = r
		}
	}

	// B 组 MR 设置：严格只还原 origBefore 中对应的 selected_keys 字段
	mrKeys := []string{
		"disable_merge_by_self",
		"can_force_merge_disabled",
		"reset_approvals_on_push",
		"discussions_resolved_required",
		"approval_min_approvers",
		"pipeline_succeed_required",
		"must_pass_quality_gate",
		"mr_codecheck_enabled",
		"forced_rebuild_required",
		"must_relate_issue",
		"issues_check_passed_required",
		"auto_delete_source_branch",
	}
	rollbackPatch := make(map[string]interface{})
	var selectedMRKeys []string
	for _, k := range mrKeys {
		if !keySet[k] {
			continue
		}
		selectedMRKeys = append(selectedMRKeys, k)
		if origBefore.MRSetting != nil {
			fieldName, origVal := mrOriginalSpecForRule(k, origBefore.MRSetting)
			rollbackPatch[fieldName] = origVal
		}
	}
	if len(selectedMRKeys) > 0 {
		var mrErr error
		if len(rollbackPatch) > 0 {
			mrErr = client.UpdateRemoteMrSetting(ctx, repoStrID, rollbackPatch)
		}
		for _, k := range selectedMRKeys {
			r := models.RemediationItemResult{
				CheckKey:    k,
				Label:       ruleMap[k].Label,
				TargetValue: currentMRFieldString(origBefore.MRSetting, k),
			}
			if origBefore.MRSetting == nil {
				r.Status = "skipped"
				r.ErrorReason = "原快照缺少 MR 设置信息"
			} else {
				s.fillItemResultError(&r, identity, mrErr)
			}
			resultsByKey[k] = r
		}
	}

	// C 组保护分支：仅还原修复前已存在的保护规则权限，绝不删除新建的保护分支
	var selectedProtKeys []string
	for _, k := range []string{"default_branch_protected", "force_push_disabled", "mr_audit_required"} {
		if keySet[k] {
			selectedProtKeys = append(selectedProtKeys, k)
		}
	}
	if len(selectedProtKeys) > 0 {
		if !origBefore.ProtectedExisted || origBefore.ProtectedBranch == nil {
			for _, k := range selectedProtKeys {
				resultsByKey[k] = models.RemediationItemResult{
					CheckKey:    k,
					Label:       ruleMap[k].Label,
					Status:      "skipped",
					TargetValue: "保持保护分支（安全策略不自动移除保护规则）",
				}
			}
		} else {
			defaultBranch := origBefore.DefaultBranch
			if strings.TrimSpace(defaultBranch) == "" {
				defaultBranch = s.defaultBranchForRepo(repo, origBefore)
			}
			origPush, origMerge, origPushUsers, origMergeUsers := extractLevelsAndUsersFromProtected(origBefore.ProtectedBranch)
			pbErr := client.UpdateProtectedBranch(ctx, repoStrID, codehub.UpdateProtectedBranchInput{
				Name:              defaultBranch,
				PushAccessLevels:  &origPush,
				MergeAccessLevels: &origMerge,
				PushUser:          &origPushUsers,
				MergeUser:         &origMergeUsers,
			})
			for _, k := range selectedProtKeys {
				r := models.RemediationItemResult{
					CheckKey:    k,
					Label:       ruleMap[k].Label,
					TargetValue: fmt.Sprintf("%s (push=%q, merge=%q)", defaultBranch, origPush, origMerge),
				}
				s.fillItemResultError(&r, identity, pbErr)
				resultsByKey[k] = r
			}
		}
	}

	// D 组 Webhook：安全原则不自动删除 Webhook
	if keySet["webhook_registered"] {
		resultsByKey["webhook_registered"] = models.RemediationItemResult{
			CheckKey:    "webhook_registered",
			Label:       ruleMap["webhook_registered"].Label,
			Status:      "skipped",
			TargetValue: "不自动删除已注册 Webhook",
		}
	}

	// E 组 Merge Gate 回滚
	if keySet["merge_gate_registered"] {
		r := models.RemediationItemResult{
			CheckKey: "merge_gate_registered",
			Label:    ruleMap["merge_gate_registered"].Label,
		}
		mgErr := s.rollbackMergeGate(ctx, client, repoStrID, origBefore, origAfter)
		s.fillItemResultError(&r, identity, mgErr)
		resultsByKey["merge_gate_registered"] = r
	}

	ordered := make([]models.RemediationItemResult, 0, len(keys))
	for _, k := range keys {
		if r, ok := resultsByKey[k]; ok {
			ordered = append(ordered, r)
		}
	}
	return ordered
}

func (s *ComplianceRemediationService) rollbackMergeGate(ctx context.Context, client codehub.Client, projectID string, origBefore, origAfter *RemediationSnapshot) error {
	if origBefore.MRSetting != nil {
		if err := client.UpdateRemoteMrSetting(ctx, projectID, map[string]interface{}{
			"evaluation_merge_gate": origBefore.MRSetting.MergeRequestSetting.EvaluationMergeGate,
		}); err != nil {
			return err
		}
	}
	if !origBefore.VerifyExisted {
		if origAfter != nil && origAfter.VerifyService != nil && origAfter.VerifyService.ID > 0 {
			return client.DeleteRemoteVerifyService(ctx, projectID, origAfter.VerifyService.ID)
		}
		return nil
	}
	if origBefore.VerifyService != nil && origBefore.VerifyService.ID > 0 {
		_, err := client.UpdateRemoteVerifyService(ctx, projectID, origBefore.VerifyService.ID, codehub.VerifyServicePayload{
			Name:            origBefore.VerifyService.Name,
			Active:          origBefore.VerifyService.Active,
			VerifyURL:       origBefore.VerifyService.VerifyURL,
			AppliedBranches: origBefore.VerifyService.AppliedBranches,
			AuthUser:        origBefore.VerifyService.AuthUser,
			PrivateKey:      "",
		})
		return err
	}
	return nil
}

// ListLogs 查询指定仓库的修复与回滚历史流水
func (s *ComplianceRemediationService) ListLogs(ctx context.Context, repoID uint, limit int) ([]models.ComplianceRemediationLog, error) {
	if _, err := s.managedRepo.FindByID(ctx, repoID); err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	logs, err := s.complianceRepo.ListRemediationLogsByRepoID(ctx, repoID, limit)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询修复流水失败", err)
	}
	return logs, nil
}

// EnsureProtectedBranchTwoStep 执行「POST /protected_branches + PUT /repository/branches/protect」两步建规，消除全员无权空规则缺陷
func (s *ComplianceRemediationService) EnsureProtectedBranchTwoStep(ctx context.Context, projectID, branchName string) error {
	branchName = strings.TrimSpace(branchName)
	if branchName == "" {
		branchName = "master"
	}
	if err := s.codehubClient.CreateEmptyProtectedBranch(ctx, projectID, branchName); err != nil && !codehub.IsProtectedBranchExistsErr(err) {
		return err
	}
	pushLevels, mergeLevels := s.protectRoleLevels()
	emptyUser := ""
	return s.codehubClient.UpdateProtectedBranch(ctx, projectID, codehub.UpdateProtectedBranchInput{
		Name:              branchName,
		PushAccessLevels:  &pushLevels,
		MergeAccessLevels: &mergeLevels,
		PushUser:          &emptyUser,
	})
}

// InitializeSafeBaselineForNewRepo 为审批新建的代码仓自动初始化全局基线中的 safe 低风险自动项
func (s *ComplianceRemediationService) InitializeSafeBaselineForNewRepo(ctx context.Context, repo *models.ManagedRepository, operatorID uint) (string, error) {
	if repo == nil {
		return "completed", nil
	}
	_, rules, err := s.loadBaselineRules(ctx, repo)
	if err != nil {
		return "partial_failed", err
	}

	client, identity := s.resolveIdentity(ctx, operatorID)
	snap, snapErr := s.captureSnapshot(ctx, client, identity, repo)
	if snapErr != nil {
		return "partial_failed", snapErr
	}

	var initKeys []string
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		remType, riskLevel := ComplianceRuleMetadata(r.CheckKey)
		if remType != models.RemediationTypeAuto || riskLevel != models.RiskLevelSafe {
			continue
		}
		if r.CheckKey == "webhook_registered" && repo.WebhookRegistered {
			continue
		}
		if r.CheckKey == "merge_gate_registered" && (s.cfg == nil || strings.TrimSpace(s.cfg.PipelineSystem.MergeGateCallbackURL) == "") {
			continue
		}
		if snap.EmptyRepo && (r.CheckKey == "default_branch_protected" || r.CheckKey == "force_push_disabled" || r.CheckKey == "mr_audit_required") {
			continue
		}
		initKeys = append(initKeys, r.CheckKey)
	}
	if len(initKeys) == 0 {
		return "completed", nil
	}

	resp, applyErr := s.applyInternal(ctx, repo, operatorID, "system-init", ApplyRemediationRequest{
		CheckKeys: initKeys,
	}, models.RemediationActionInitOnCreate)
	if applyErr != nil {
		return "partial_failed", applyErr
	}
	if resp.Log != nil && resp.Log.Status != models.RemediationStatusSuccess {
		return "partial_failed", fmt.Errorf("建仓默认合规初始化部分失败 (status=%s)", resp.Log.Status)
	}
	return "completed", nil
}

func marshalSanitizedJSON(v interface{}) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic interface{}
	if uErr := json.Unmarshal(raw, &generic); uErr != nil {
		return raw, nil
	}
	scrubSensitiveMapKeys(generic)
	return json.Marshal(generic)
}

func scrubSensitiveMapKeys(v interface{}) {
	switch node := v.(type) {
	case map[string]interface{}:
		delete(node, "token")
		delete(node, "private_key")
		for _, child := range node {
			scrubSensitiveMapKeys(child)
		}
	case []interface{}:
		for _, elem := range node {
			scrubSensitiveMapKeys(elem)
		}
	}
}

func mrPatchSpecForRule(checkKey string, rule models.ComplianceRule) (string, interface{}) {
	switch checkKey {
	case "disable_merge_by_self":
		return "disable_merge_by_self", true
	case "can_force_merge_disabled":
		return "can_force_merge", false
	case "reset_approvals_on_push":
		return "reset_approvals_on_push", true
	case "discussions_resolved_required":
		return "only_allow_merge_if_all_discussions_are_resolved", true
	case "approval_min_approvers":
		th := rule.Threshold
		if th <= 0 {
			th = 1
		}
		return "approval_required_approvers", th
	case "pipeline_succeed_required":
		return "only_allow_merge_if_pipeline_succeeds", true
	case "must_pass_quality_gate":
		return "must_pass_quality_gate", true
	case "mr_codecheck_enabled":
		return "mr_codecheck", true
	case "forced_rebuild_required":
		return "forced_rebuild_pipeline_before_merge", true
	case "must_relate_issue":
		return "must_relate_issue", true
	case "issues_check_passed_required":
		return "need_all_issues_check_passed", true
	case "auto_delete_source_branch":
		return "delete_source_branch_when_merged", true
	default:
		return checkKey, true
	}
}

func mrOriginalSpecForRule(checkKey string, setting *codehub.RemoteMrSetting) (string, interface{}) {
	if setting == nil {
		return checkKey, nil
	}
	switch checkKey {
	case "disable_merge_by_self":
		return "disable_merge_by_self", setting.MergeRequestSetting.DisableMergeBySelf
	case "can_force_merge_disabled":
		return "can_force_merge", setting.MergeRequestSetting.CanForceMerge
	case "reset_approvals_on_push":
		return "reset_approvals_on_push", setting.MergeRequestSetting.ResetApprovalsOnPush
	case "discussions_resolved_required":
		return "only_allow_merge_if_all_discussions_are_resolved", setting.OnlyAllowMergeIfAllDiscussionsAreResolved
	case "approval_min_approvers":
		return "approval_required_approvers", setting.MergeRequestSetting.ApprovalRequiredApprovers
	case "pipeline_succeed_required":
		return "only_allow_merge_if_pipeline_succeeds", setting.OnlyAllowMergeIfPipelineSucceeds
	case "must_pass_quality_gate":
		return "must_pass_quality_gate", setting.MergeRequestSetting.MustPassQualityGate
	case "mr_codecheck_enabled":
		return "mr_codecheck", setting.MergeRequestSetting.MrCodeCheck
	case "forced_rebuild_required":
		return "forced_rebuild_pipeline_before_merge", setting.MergeRequestSetting.ForcedRebuildPipelineBeforeMerge
	case "must_relate_issue":
		return "must_relate_issue", setting.MergeRequestSetting.MustRelateIssue
	case "issues_check_passed_required":
		return "need_all_issues_check_passed", setting.MergeRequestSetting.NeedAllIssuesCheckPassed
	case "auto_delete_source_branch":
		return "delete_source_branch_when_merged", setting.MergeRequestSetting.DeleteSourceBranchWhenMerged
	default:
		return checkKey, nil
	}
}

func currentMRFieldString(setting *codehub.RemoteMrSetting, checkKey string) string {
	if setting == nil {
		return ""
	}
	_, val := mrOriginalSpecForRule(checkKey, setting)
	return fmt.Sprint(val)
}

func extractLevelsAndUsersFromProtected(pb *codehub.RemoteProtectedBranch) (string, string, string, string) {
	var pushLevels []string
	if pb.DevelopersCanPush {
		pushLevels = append(pushLevels, "30")
	}
	if pb.CommitterCanPush {
		pushLevels = append(pushLevels, "35")
	}
	if pb.MaintainerCanPush || pb.MasterCanPush {
		pushLevels = append(pushLevels, "40")
	}
	if pb.OwnerCanPush {
		pushLevels = append(pushLevels, "50")
	}

	var mergeLevels []string
	if pb.DevelopersCanMerge {
		mergeLevels = append(mergeLevels, "30")
	}
	if pb.CommitterCanMerge {
		mergeLevels = append(mergeLevels, "35")
	}
	if pb.MaintainerCanMerge || pb.MasterCanMerge {
		mergeLevels = append(mergeLevels, "40")
	}
	if pb.OwnerCanMerge {
		mergeLevels = append(mergeLevels, "50")
	}

	var pushUsers []string
	for _, u := range pb.PushUsers {
		if u.Username != "" {
			pushUsers = append(pushUsers, u.Username)
		}
	}
	var mergeUsers []string
	for _, u := range pb.MergeUsers {
		if u.Username != "" {
			mergeUsers = append(mergeUsers, u.Username)
		}
	}
	return strings.Join(pushLevels, ","), strings.Join(mergeLevels, ","), strings.Join(pushUsers, ","), strings.Join(mergeUsers, ",")
}

func summarizeItemResultsStatus(items []models.RemediationItemResult) string {
	if len(items) == 0 {
		return models.RemediationStatusSuccess
	}
	hasFail := false
	hasSuccess := false
	for _, it := range items {
		switch it.Status {
		case "failed":
			hasFail = true
		case "success":
			hasSuccess = true
		}
	}
	if hasFail && hasSuccess {
		return models.RemediationStatusPartialFailed
	}
	if hasFail {
		return models.RemediationStatusFailed
	}
	return models.RemediationStatusSuccess
}

// BatchRemediationPlanRequest 批量「一键合格」Dry-Run 预览请求
type BatchRemediationPlanRequest struct {
	RepoIDs []uint `json:"repo_ids" binding:"required"`
}

// BatchRemediationPlanRepoItem 批量预览汇总中的单仓结果
type BatchRemediationPlanRepoItem struct {
	RepoID       uint     `json:"repo_id"`
	RepoName     string   `json:"repo_name"`
	Status       string   `json:"status"` // ready | failed
	CanApply     bool     `json:"can_apply"`
	SafeKeys     []string `json:"safe_keys"`
	BlockingKeys []string `json:"blocking_keys"`
	ManualKeys   []string `json:"manual_keys"`
	Error        string   `json:"error,omitempty"`
}

// BatchRemediationPlanResponse 批量「一键合格」Dry-Run 影响评估汇总响应
type BatchRemediationPlanResponse struct {
	TotalRepos         int                            `json:"total_repos"`
	ReadyRepos         int                            `json:"ready_repos"`
	FailedRepos        int                            `json:"failed_repos"`
	TotalSafeItems     int                            `json:"total_safe_items"`
	TotalBlockingItems int                            `json:"total_blocking_items"`
	Items              []BatchRemediationPlanRepoItem `json:"items"`
}

// BatchRemediationApplyRequest 批量「一键合格」下发请求
type BatchRemediationApplyRequest struct {
	RepoIDs             []uint   `json:"repo_ids" binding:"required"`
	CheckKeys           []string `json:"check_keys"`
	AcknowledgeBlocking bool     `json:"acknowledge_blocking"`
}

// BatchRemediationApplyRepoResult 批量下发中的单仓执行结果
type BatchRemediationApplyRepoResult struct {
	RepoID     uint   `json:"repo_id"`
	RepoName   string `json:"repo_name"`
	Status     string `json:"status"` // success | partial_failed | failed | skipped
	LogID      uint   `json:"log_id,omitempty"`
	ScoreAfter *int   `json:"score_after,omitempty"`
	GradeAfter string `json:"grade_after,omitempty"`
	Error      string `json:"error,omitempty"`
}

// BatchRemediationApplyResponse 批量「一键合格」执行汇总响应
type BatchRemediationApplyResponse struct {
	TotalRepos         int                               `json:"total_repos"`
	SucceededRepos     int                               `json:"succeeded_repos"`
	PartialFailedRepos int                               `json:"partial_failed_repos"`
	FailedRepos        int                               `json:"failed_repos"`
	SkippedRepos       int                               `json:"skipped_repos"`
	Results            []BatchRemediationApplyRepoResult `json:"results"`
}

func normalizeDistinctRepoIDs(ids []uint) []uint {
	seen := make(map[uint]bool, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (s *ComplianceRemediationService) batchConcurrency() int {
	c := 5
	if s.cfg != nil && s.cfg.Compliance.AuditConcurrency > 0 {
		c = s.cfg.Compliance.AuditConcurrency
	}
	if c > 10 {
		c = 10
	}
	return c
}

// BatchPlan 并发生成多个仓库的「一键合格」Dry-Run Diff 影响评估汇总（仅信号量限流，不写远端）
func (s *ComplianceRemediationService) BatchPlan(
	ctx context.Context,
	userID uint,
	roles []string,
	req BatchRemediationPlanRequest,
) (*BatchRemediationPlanResponse, error) {
	repoIDs := normalizeDistinctRepoIDs(req.RepoIDs)
	if len(repoIDs) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "请至少选择一个代码仓")
	}
	if len(repoIDs) > 200 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "单次批量预览最多支持 200 个代码仓")
	}

	items := make([]BatchRemediationPlanRepoItem, len(repoIDs))
	sem := make(chan struct{}, s.batchConcurrency())
	var wg sync.WaitGroup

	for idx, rID := range repoIDs {
		wg.Add(1)
		go func(i int, repoID uint) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			plan, err := s.Plan(ctx, repoID, userID, roles)
			if err != nil {
				repoName := ""
				if r, rErr := s.managedRepo.FindByID(ctx, repoID); rErr == nil && r != nil {
					repoName = r.Name
				}
				items[i] = BatchRemediationPlanRepoItem{
					RepoID:   repoID,
					RepoName: repoName,
					Status:   "failed",
					Error:    err.Error(),
				}
				return
			}

			safeKeys := make([]string, 0)
			blockingKeys := make([]string, 0)
			manualKeys := make([]string, 0)
			for _, p := range plan.Items {
				if p.RemediationType == models.RemediationTypeAuto && p.RiskLevel == models.RiskLevelSafe {
					safeKeys = append(safeKeys, p.CheckKey)
				} else if p.RemediationType == models.RemediationTypeAuto && p.RiskLevel == models.RiskLevelBlocking {
					blockingKeys = append(blockingKeys, p.CheckKey)
				} else {
					manualKeys = append(manualKeys, p.CheckKey)
				}
			}
			items[i] = BatchRemediationPlanRepoItem{
				RepoID:       repoID,
				RepoName:     plan.RepoName,
				Status:       "ready",
				CanApply:     plan.CanApply,
				SafeKeys:     safeKeys,
				BlockingKeys: blockingKeys,
				ManualKeys:   manualKeys,
			}
		}(idx, rID)
	}
	wg.Wait()

	resp := &BatchRemediationPlanResponse{
		TotalRepos: len(items),
		Items:      items,
	}
	for _, it := range items {
		if it.Status == "ready" {
			resp.ReadyRepos++
			resp.TotalSafeItems += len(it.SafeKeys)
			resp.TotalBlockingItems += len(it.BlockingKeys)
		} else {
			resp.FailedRepos++
		}
	}
	return resp, nil
}

// BatchApply 使用信号量限流并发执行多仓「一键合格」（未指定 CheckKeys 时默认仅自动执行 safe 项）
func (s *ComplianceRemediationService) BatchApply(
	ctx context.Context,
	operatorID uint,
	operatorName string,
	roles []string,
	req BatchRemediationApplyRequest,
) (*BatchRemediationApplyResponse, error) {
	repoIDs := normalizeDistinctRepoIDs(req.RepoIDs)
	if len(repoIDs) == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "请至少选择一个代码仓")
	}
	if len(repoIDs) > 200 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "单次批量修复最多支持 200 个代码仓")
	}

	explicitKeys := normalizeDistinctKeys(req.CheckKeys)
	results := make([]BatchRemediationApplyRepoResult, len(repoIDs))
	sem := make(chan struct{}, s.batchConcurrency())
	var wg sync.WaitGroup

	for idx, rID := range repoIDs {
		wg.Add(1)
		go func(i int, repoID uint) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			repo, err := s.managedRepo.FindByID(ctx, repoID)
			if err != nil {
				results[i] = BatchRemediationApplyRepoResult{
					RepoID: repoID,
					Status: "failed",
					Error:  err.Error(),
				}
				return
			}
			if !s.complianceSvc.CanOperateRepoCompliance(operatorID, roles, repo) {
				results[i] = BatchRemediationApplyRepoResult{
					RepoID:   repoID,
					RepoName: repo.Name,
					Status:   "failed",
					Error:    "无权操作该仓库合规修复",
				}
				return
			}

			var keysToApply []string
			if len(explicitKeys) > 0 {
				keysToApply = explicitKeys
			} else {
				plan, pErr := s.Plan(ctx, repoID, operatorID, roles)
				if pErr != nil {
					results[i] = BatchRemediationApplyRepoResult{
						RepoID:   repoID,
						RepoName: repo.Name,
						Status:   "failed",
						Error:    pErr.Error(),
					}
					return
				}
				for _, it := range plan.Items {
					if it.RemediationType == models.RemediationTypeAuto && it.RiskLevel == models.RiskLevelSafe && it.PreflightPassed {
						keysToApply = append(keysToApply, it.CheckKey)
					}
				}
			}
			if len(keysToApply) == 0 {
				results[i] = BatchRemediationApplyRepoResult{
					RepoID:   repoID,
					RepoName: repo.Name,
					Status:   "skipped",
				}
				return
			}

			execResp, applyErr := s.applyInternal(ctx, repo, operatorID, operatorName, ApplyRemediationRequest{
				CheckKeys:           keysToApply,
				AcknowledgeBlocking: req.AcknowledgeBlocking,
			}, models.RemediationActionApply)
			if applyErr != nil {
				results[i] = BatchRemediationApplyRepoResult{
					RepoID:   repoID,
					RepoName: repo.Name,
					Status:   "failed",
					Error:    applyErr.Error(),
				}
				return
			}

			out := BatchRemediationApplyRepoResult{
				RepoID:   repoID,
				RepoName: repo.Name,
				Status:   models.RemediationStatusSuccess,
			}
			if execResp.Log != nil {
				out.LogID = execResp.Log.ID
				out.Status = execResp.Log.Status
			}
			if execResp.Report != nil {
				score := execResp.Report.Score
				out.ScoreAfter = &score
				out.GradeAfter = execResp.Report.Grade
			}
			results[i] = out
		}(idx, rID)
	}
	wg.Wait()

	resp := &BatchRemediationApplyResponse{
		TotalRepos: len(results),
		Results:    results,
	}
	for _, r := range results {
		switch r.Status {
		case models.RemediationStatusSuccess:
			resp.SucceededRepos++
		case models.RemediationStatusPartialFailed:
			resp.PartialFailedRepos++
		case "skipped":
			resp.SkippedRepos++
		default:
			resp.FailedRepos++
		}
	}
	return resp, nil
}
