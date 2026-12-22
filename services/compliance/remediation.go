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
	"net/http"
	"strings"
	"sync"
	"time"
)

// OAuthTokenResolver 抽象用户 OAuth 凭证解析能力，避免合规修复域直接依赖认证域实现
type OAuthTokenResolver interface {
	Enabled() bool
	ResolveAccessToken(ctx context.Context, userID uint) (token, source string, err error)
	Status(ctx context.Context, userID uint) models.UserOAuthStatus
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
	RepoPath           string                `json:"repo_path,omitempty"`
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

// RemediationService 实现「Plan -> Apply -> Verify -> Rollback」三段式一键合格引擎
type RemediationService struct {
	complianceSvc  *ComplianceService
	complianceRepo repositories.ComplianceRepository
	managedRepo    repositories.ManagedRepoRepository
	codehubClient  codehub.Client
	codeRepoRepo   repositories.CodeRepoRepository
	pipelineRepo   repositories.PipelineRepository
	committerRepo  repositories.CommitterRepository
	cfg            *models.Config
	oauthResolver  OAuthTokenResolver
	repoLocks      sync.Map // key: uint (repoID) -> *sync.Mutex
}

// SetOAuthTokenResolver 注入用户 OAuth 凭证解析器（nil 时全部调用回落服务 token）
func (s *RemediationService) SetOAuthTokenResolver(resolver OAuthTokenResolver) {
	s.oauthResolver = resolver
}

// resolveRepoResourcePath 提取目标代码仓用于 CodeHub 仓库级 OAuth 授权校验的规范路径（如 org/team/repo）。
func (s *RemediationService) resolveRepoResourcePath(ctx context.Context, repo *models.ManagedRepository) string {
	if repo == nil {
		return ""
	}
	for _, rawURL := range []string{repo.HTTPURL, repo.SSHURL} {
		if p := strings.Trim(strings.TrimSpace(utils.ExtractRepoPath(rawURL)), "/"); p != "" && models.IsValidCodeHubOAuthResource(p) {
			return p
		}
	}
	groupPath := strings.Trim(strings.TrimSpace(repo.ManagedGroup.FullPath), "/")
	if groupPath == "" && repo.ManagedGroupID != 0 && s.managedRepo != nil {
		if loaded, err := s.managedRepo.FindByIDPreloaded(ctx, repo.ID); err == nil && loaded != nil {
			groupPath = strings.Trim(strings.TrimSpace(loaded.ManagedGroup.FullPath), "/")
		}
	}
	name := strings.Trim(strings.TrimSpace(repo.Name), "/")
	candidate := name
	if groupPath != "" && name != "" {
		candidate = groupPath + "/" + name
	} else if groupPath != "" {
		candidate = groupPath
	}
	if models.IsValidCodeHubOAuthResource(candidate) {
		return candidate
	}
	return ""
}

// resolveIdentity 解析本次操作的 CodeHub 调用客户端与审计身份标记。
// 身份优先级：用户 OAuth token（Bearer，移除服务 private-token）→ 服务 token 回落。
// 若用户凭证携带仓库级 granted_resources 限制且未覆盖当前仓库，则安全回落服务账号防止错仓 403。
func (s *RemediationService) resolveIdentity(ctx context.Context, userID uint, repo *models.ManagedRepository) (codehub.Client, string) {
	if s.oauthResolver == nil || !s.oauthResolver.Enabled() || userID == 0 {
		return s.codehubClient, "service"
	}
	if repo != nil {
		st := s.oauthResolver.Status(ctx, userID)
		if st.Authorized && len(st.GrantedResources) > 0 {
			repoPath := s.resolveRepoResourcePath(ctx, repo)
			if !models.ContainsCodeHubOAuthResource(st.GrantedResources, repoPath) {
				return s.codehubClient, "service(fallback:resource_mismatch)"
			}
		}
	}
	token, source, err := s.oauthResolver.ResolveAccessToken(ctx, userID)
	if err != nil || strings.TrimSpace(token) == "" {
		reason := "no_token"
		if err != nil && !errors.Is(err, svcerr.ErrOAuthUnavailable) {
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

// NewRemediationService 构造注入合规服务、仓储、CodeHub 客户端与配置的一键合格引擎
func NewRemediationService(
	complianceSvc *ComplianceService,
	complianceRepo repositories.ComplianceRepository,
	managedRepo repositories.ManagedRepoRepository,
	codehubClient codehub.Client,
	codeRepoRepo repositories.CodeRepoRepository,
	pipelineRepo repositories.PipelineRepository,
	committerRepo repositories.CommitterRepository,
	cfg *models.Config,
) *RemediationService {
	return &RemediationService{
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

func (s *RemediationService) acquireRepoLock(repoID uint) (func(), error) {
	actual, _ := s.repoLocks.LoadOrStore(repoID, &sync.Mutex{})
	mu := actual.(*sync.Mutex)
	if !mu.TryLock() {
		return nil, svcerr.NewServiceError(http.StatusConflict, "该仓库正在执行合规修复或回滚操作，请稍后再试")
	}
	return mu.Unlock, nil
}

func (s *RemediationService) serviceAccountHint() string {
	if s.cfg != nil && strings.TrimSpace(s.cfg.CodeHub.ServiceAccountName) != "" {
		return strings.TrimSpace(s.cfg.CodeHub.ServiceAccountName)
	}
	return "平台服务账号"
}

func (s *RemediationService) protectRoleLevels() (string, string) {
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

func (s *RemediationService) defaultBranchForRepo(repo *models.ManagedRepository, snap *RemediationSnapshot) string {
	if snap != nil && strings.TrimSpace(snap.DefaultBranch) != "" {
		return strings.TrimSpace(snap.DefaultBranch)
	}
	if repo != nil && strings.TrimSpace(repo.DefaultBranch) != "" {
		return strings.TrimSpace(repo.DefaultBranch)
	}
	return "master"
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

func (s *RemediationService) fillItemResultError(res *models.RemediationItemResult, identity string, err error) {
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

func (s *RemediationService) formatCodeHubErrMsg(prefix string, err error) string {
	return s.formatCodeHubErrMsgForIdentity(prefix, "", err)
}

func isHTTP401CodeHubErr(err error) bool {
	var apiErr *codehub.CodeHubAPIError
	if errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusUnauthorized {
		return true
	}
	return utils.IsHTTPStatus(err, http.StatusUnauthorized)
}

func (s *RemediationService) formatCodeHubErrMsgForIdentity(prefix, identity string, err error) string {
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

func (s *RemediationService) batchConcurrency() int {
	c := 5
	if s.cfg != nil && s.cfg.Compliance.AuditConcurrency > 0 {
		c = s.cfg.Compliance.AuditConcurrency
	}
	if c > 10 {
		c = 10
	}
	return c
}
