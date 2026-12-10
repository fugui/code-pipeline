package compliance

import (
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

	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/utils"

	"code-pipeline/services/svcerr"
	"gorm.io/datatypes"
)

// DefaultComplianceRules 系统内置的通用合规检查规则集 (6 大维度)
func DefaultComplianceRules() []models.ComplianceRule {
	return []models.ComplianceRule{
		// 代码仓全局配置与安全边界
		{Dimension: "global_config", CheckKey: "private_repo_required", Label: "私有代码仓", Severity: "critical", Enabled: true},
		{Dimension: "global_config", CheckKey: "non_open_source_required", Label: "非开源受控仓", Severity: "critical", Enabled: true},
		{Dimension: "global_config", CheckKey: "request_access_disabled", Label: "禁止随意申请权限", Severity: "important", Enabled: true},
		{Dimension: "global_config", CheckKey: "has_description", Label: "仓库有描述信息", Severity: "suggestion", Enabled: true},
		{Dimension: "global_config", CheckKey: "has_language", Label: "仓库有语言标识", Severity: "suggestion", Enabled: true},
		{Dimension: "global_config", CheckKey: "repo_storage_limit", Label: "仓库容量 ≤ 阈值(MB)", Severity: "suggestion", Enabled: true, Threshold: 2048},

		// MR 评审防线与防绕过红线
		{Dimension: "mr_review_security", CheckKey: "disable_merge_by_self", Label: "禁止自己合并自己的 MR", Severity: "critical", Enabled: true},
		{Dimension: "mr_review_security", CheckKey: "can_force_merge_disabled", Label: "严禁开启特权强制合并", Severity: "critical", Enabled: true},
		{Dimension: "mr_review_security", CheckKey: "reset_approvals_on_push", Label: "新代码推送重置 Approvals", Severity: "important", Enabled: true},
		{Dimension: "mr_review_security", CheckKey: "discussions_resolved_required", Label: "合入前解决所有评审意见", Severity: "important", Enabled: true},
		{Dimension: "mr_review_security", CheckKey: "approval_min_approvers", Label: "法定审核人门槛 ≥ 阈值", Severity: "important", Enabled: true, Threshold: 1},

		// 质量红线与流水线自动化门禁
		{Dimension: "quality_gate", CheckKey: "pipeline_succeed_required", Label: "流水线成功才允许合入", Severity: "critical", Enabled: true},
		{Dimension: "quality_gate", CheckKey: "must_pass_quality_gate", Label: "必须通过质量门禁", Severity: "important", Enabled: true},
		{Dimension: "quality_gate", CheckKey: "mr_codecheck_enabled", Label: "必须开启代码静态检查", Severity: "important", Enabled: true},
		{Dimension: "quality_gate", CheckKey: "forced_rebuild_required", Label: "合并前强制重新触发构建", Severity: "suggestion", Enabled: true},

		// 过程追溯与单据闭环
		{Dimension: "traceability", CheckKey: "must_relate_issue", Label: "MR 必须关联需求/缺陷工作项", Severity: "important", Enabled: true},
		{Dimension: "traceability", CheckKey: "issues_check_passed_required", Label: "关联工作项必须状态校验通过", Severity: "suggestion", Enabled: true},
		{Dimension: "traceability", CheckKey: "auto_delete_source_branch", Label: "合入后自动删除源特性分支", Severity: "suggestion", Enabled: true},

		// 分支保护配置
		{Dimension: "branch_protection", CheckKey: "default_branch_protected", Label: "默认分支已设置保护", Severity: "critical", Enabled: true},
		{Dimension: "branch_protection", CheckKey: "force_push_disabled", Label: "禁止 Force Push", Severity: "critical", Enabled: true},
		{Dimension: "branch_protection", CheckKey: "mr_audit_required", Label: "强制 MR 审核", Severity: "important", Enabled: true},

		// 分支卫生健康
		{Dimension: "branch_hygiene", CheckKey: "stale_unmerged_limit", Label: "僵死未合并分支数 ≤ 阈值", Severity: "important", Enabled: true, Threshold: 5},
		{Dimension: "branch_hygiene", CheckKey: "stale_merged_limit", Label: "已合并待清理分支数 ≤ 阈值", Severity: "suggestion", Enabled: true, Threshold: 10},

		// 架构归属与工程接入
		{Dimension: "ownership", CheckKey: "has_owner", Label: "有明确负责人", Severity: "critical", Enabled: true},
		{Dimension: "ownership", CheckKey: "has_department", Label: "已归属部门", Severity: "important", Enabled: true},
		{Dimension: "ownership", CheckKey: "has_subsystem", Label: "已归属子系统", Severity: "suggestion", Enabled: true},
		{Dimension: "ownership", CheckKey: "committer_group_required", Label: "Committer 必须来自群组受控", Severity: "important", Enabled: true},
		{Dimension: "engineering", CheckKey: "webhook_registered", Label: "Webhook 已注册", Severity: "important", Enabled: true},
		{Dimension: "engineering", CheckKey: "merge_gate_registered", Label: "Merge Gate 已注册", Severity: "important", Enabled: true},
	}
}

// ComplianceBaselineUpdateInput 定义更新全局或指定基线的入参
type ComplianceBaselineUpdateInput struct {
	Name        string
	Description string
	IsDefault   *bool
	Rules       []models.ComplianceRule
	GroupIDs    []uint
}

// ComplianceBaselineCreateInput 定义创建合规基线模板的入参
type ComplianceBaselineCreateInput struct {
	Name        string
	Description string
	IsDefault   bool
	Rules       []models.ComplianceRule
	GroupIDs    []uint
	CreatorID   uint
}

// ManagedDashboardStatsResult 封装管控模块大盘聚合结果
type ManagedDashboardStatsResult struct {
	TotalRepos             int64                               `json:"total_repos"`
	ActiveRepos            int64                               `json:"active_repos"`
	ArchivedRepos          int64                               `json:"archived_repos"`
	HiddenRepos            int64                               `json:"hidden_repos"`
	TotalGroups            int64                               `json:"total_groups"`
	ReposWithOwner         int64                               `json:"repos_with_owner"`
	WebhookRegistered      int64                               `json:"webhook_registered"`
	ReposWithProtection    int64                               `json:"repos_with_protection"`
	PendingApprovals       int64                               `json:"pending_approvals"`
	TotalStaleUnmerged     int64                               `json:"total_stale_unmerged"`
	TotalStaleMerged       int64                               `json:"total_stale_merged"`
	ComplianceTotalReports int64                               `json:"compliance_total_reports"`
	ComplianceAvgScore     float64                             `json:"compliance_avg_score"`
	ComplianceRate         float64                             `json:"compliance_rate"`
	ComplianceGradeA       int64                               `json:"compliance_grade_a"`
	ComplianceGradeB       int64                               `json:"compliance_grade_b"`
	ComplianceGradeC       int64                               `json:"compliance_grade_c"`
	ComplianceGradeD       int64                               `json:"compliance_grade_d"`
	StaleTop5              []repositories.StaleRepoTopItem     `json:"stale_top5"`
	ComplianceBottom5      []repositories.ComplianceBottomItem `json:"compliance_bottom5"`
}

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

// ComplianceRuleMetadata 返回 29 条合规规则对应的可修复类型与风险等级
func ComplianceRuleMetadata(checkKey string) (string, string) {
	switch checkKey {
	case "private_repo_required":
		return models.RemediationTypeAuto, models.RiskLevelBlocking
	case "non_open_source_required", "request_access_disabled",
		"disable_merge_by_self", "can_force_merge_disabled",
		"reset_approvals_on_push", "discussions_resolved_required",
		"auto_delete_source_branch", "default_branch_protected",
		"force_push_disabled", "mr_audit_required",
		"webhook_registered", "merge_gate_registered":
		return models.RemediationTypeAuto, models.RiskLevelSafe
	case "approval_min_approvers", "pipeline_succeed_required",
		"must_pass_quality_gate", "mr_codecheck_enabled",
		"forced_rebuild_required", "must_relate_issue",
		"issues_check_passed_required":
		return models.RemediationTypeAuto, models.RiskLevelBlocking
	case "has_description", "has_language", "stale_merged_limit",
		"has_owner", "has_department", "has_subsystem":
		return models.RemediationTypeGuided, models.RiskLevelSafe
	case "repo_storage_limit", "stale_unmerged_limit", "committer_group_required":
		return models.RemediationTypeManual, models.RiskLevelHighRisk
	default:
		return models.RemediationTypeManual, models.RiskLevelHighRisk
	}
}

// EnsureDefaultBaseline 确保系统存在默认合规基线模板，如果不存在则自动创建
func (s *ComplianceService) EnsureDefaultBaseline(ctx context.Context) {
	count, err := s.complianceRepo.CountDefaultBaselines(ctx)
	if err != nil {
		log.Printf("[Compliance] 查询默认合规基线数量失败: %v", err)
		return
	}
	if count > 0 {
		return
	}

	rules := DefaultComplianceRules()
	rulesJSON, err := json.Marshal(rules)
	if err != nil {
		log.Printf("[Compliance] 序列化默认规则失败: %v", err)
		return
	}

	emptyGroupIDs, err := json.Marshal([]uint{})
	if err != nil {
		log.Printf("[Compliance] 序列化默认 GroupIDs 失败: %v", err)
		return
	}
	baseline := models.ComplianceBaseline{
		Name:        "通用合规基线",
		Description: "系统内置的通用合规基线模板，涵盖安全边界、MR评审防线、质量门禁、过程追溯、分支治理与架构归属等 6 大核心维度。",
		IsDefault:   true,
		Rules:       rulesJSON,
		GroupIDs:    emptyGroupIDs,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	if err := s.complianceRepo.CreateBaseline(ctx, &baseline); err != nil {
		log.Printf("[Compliance] 创建默认合规基线失败: %v", err)
	} else {
		log.Printf("[Compliance] 已自动创建默认合规基线模板 (ID: %d)", baseline.ID)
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

func (s *ComplianceService) syncBaselineDefaultRules(ctx context.Context, baseline *models.ComplianceBaseline) {
	if baseline == nil {
		return
	}
	var existingRules []models.ComplianceRule
	if len(baseline.Rules) > 0 {
		if unmarshalErr := json.Unmarshal(baseline.Rules, &existingRules); unmarshalErr != nil {
			log.Printf("[Compliance] 解析已有合规规则失败 (ID=%d): %v", baseline.ID, unmarshalErr)
		}
	}

	existingMap := make(map[string]bool)
	changed := false
	for i := range existingRules {
		existingMap[existingRules[i].CheckKey] = true
		if existingRules[i].CheckKey == "has_description" || existingRules[i].CheckKey == "has_language" {
			if existingRules[i].Dimension != "global_config" {
				existingRules[i].Dimension = "global_config"
				changed = true
			}
		}
	}

	defaultRules := DefaultComplianceRules()
	hasNewRules := false
	for _, defRule := range defaultRules {
		if !existingMap[defRule.CheckKey] {
			existingRules = append(existingRules, defRule)
			hasNewRules = true
		}
	}

	if hasNewRules || changed {
		newRulesJSON, marshalErr := json.Marshal(existingRules)
		if marshalErr == nil {
			baseline.Rules = datatypes.JSON(newRulesJSON)
			if updErr := s.complianceRepo.UpdateBaselineFields(ctx, baseline.ID, map[string]interface{}{
				"rules": datatypes.JSON(newRulesJSON),
			}); updErr != nil {
				log.Printf("[Compliance] 回写补齐后的默认合规规则失败 (ID=%d): %v", baseline.ID, updErr)
			}
		}
	}
}

// GetGlobalBaseline 获取或创建全局统一的合规基线模板，并自动补齐缺失的新默认规则
func (s *ComplianceService) GetGlobalBaseline(ctx context.Context) (*models.ComplianceBaseline, error) {
	s.EnsureDefaultBaseline(ctx)
	baseline, err := s.complianceRepo.FindDefaultBaseline(ctx)
	if err != nil {
		baseline, err = s.complianceRepo.FindFirstBaseline(ctx)
		if err != nil {
			return nil, fmt.Errorf("未找到合规基线模板: %w", err)
		}
	}
	s.syncBaselineDefaultRules(ctx, baseline)
	return baseline, nil
}

// ListBaselines 查询全部合规基线模板（默认基线排首位）
func (s *ComplianceService) ListBaselines(ctx context.Context) ([]models.ComplianceBaseline, error) {
	s.EnsureDefaultBaseline(ctx)
	items, err := s.complianceRepo.ListBaselines(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规基线列表失败", err)
	}
	for i := range items {
		s.syncBaselineDefaultRules(ctx, &items[i])
	}
	return items, nil
}

// GetBaselineByID 根据 ID 查询合规基线模板
func (s *ComplianceService) GetBaselineByID(ctx context.Context, id uint) (*models.ComplianceBaseline, error) {
	baseline, err := s.complianceRepo.FindBaselineByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "合规基线不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规基线失败", err)
	}
	s.syncBaselineDefaultRules(ctx, baseline)
	return baseline, nil
}

// UpdateGlobalBaseline 更新全局合规基线配置并返回变更前后快照
func (s *ComplianceService) UpdateGlobalBaseline(ctx context.Context, input ComplianceBaselineUpdateInput) (*models.ComplianceBaseline, *models.ComplianceBaseline, error) {
	baseline, err := s.GetGlobalBaseline(ctx)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "获取全局合规基线失败", err)
	}
	before := *baseline

	updates := map[string]interface{}{
		"updated_at": time.Now(),
	}
	if input.Name != "" {
		updates["name"] = input.Name
	}
	if input.Description != "" {
		updates["description"] = input.Description
	}
	if len(input.Rules) > 0 {
		rulesJSON, marshalErr := json.Marshal(input.Rules)
		if marshalErr != nil {
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化规则失败", marshalErr)
		}
		updates["rules"] = datatypes.JSON(rulesJSON)
	}

	if err := s.complianceRepo.UpdateBaselineFields(ctx, baseline.ID, updates); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "更新合规基线失败", err)
	}

	updated, err := s.complianceRepo.FindBaselineByID(ctx, baseline.ID)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "重新加载合规基线失败", err)
	}
	return &before, updated, nil
}

// CreateBaseline 创建合规基线模板
func (s *ComplianceService) CreateBaseline(ctx context.Context, input ComplianceBaselineCreateInput) (*models.ComplianceBaseline, error) {
	rules := input.Rules
	if len(rules) == 0 {
		rules = DefaultComplianceRules()
	}
	rulesJSON, err := json.Marshal(rules)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化规则失败", err)
	}

	groupIDs := input.GroupIDs
	if groupIDs == nil {
		groupIDs = []uint{}
	}
	groupIDsJSON, err := json.Marshal(groupIDs)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化 GroupIDs 失败", err)
	}

	if input.IsDefault {
		if err := s.complianceRepo.ClearDefaultBaselines(ctx, 0); err != nil {
			log.Printf("[Compliance] 取消其他默认基线失败: %v", err)
		}
	}

	now := time.Now()
	baseline := models.ComplianceBaseline{
		Name:        input.Name,
		Description: input.Description,
		IsDefault:   input.IsDefault,
		Rules:       rulesJSON,
		GroupIDs:    groupIDsJSON,
		CreatorID:   input.CreatorID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.complianceRepo.CreateBaseline(ctx, &baseline); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "创建合规基线失败", err)
	}
	return &baseline, nil
}

// UpdateBaseline 更新指定 ID 合规基线模板
func (s *ComplianceService) UpdateBaseline(ctx context.Context, id uint, input ComplianceBaselineUpdateInput) (*models.ComplianceBaseline, *models.ComplianceBaseline, error) {
	existing, err := s.complianceRepo.FindBaselineByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "合规基线不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规基线失败", err)
	}
	before := *existing

	updates := map[string]interface{}{
		"updated_at": time.Now(),
	}
	if input.Name != "" {
		updates["name"] = input.Name
	}
	if input.Description != "" {
		updates["description"] = input.Description
	}
	if input.IsDefault != nil {
		if *input.IsDefault {
			if clearErr := s.complianceRepo.ClearDefaultBaselines(ctx, id); clearErr != nil {
				log.Printf("[Compliance] 取消其他默认基线失败: %v", clearErr)
			}
		}
		updates["is_default"] = *input.IsDefault
	}
	if len(input.Rules) > 0 {
		rulesJSON, marshalErr := json.Marshal(input.Rules)
		if marshalErr != nil {
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化规则失败", marshalErr)
		}
		updates["rules"] = rulesJSON
	}
	if input.GroupIDs != nil {
		groupIDsJSON, marshalErr := json.Marshal(input.GroupIDs)
		if marshalErr != nil {
			return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "序列化 GroupIDs 失败", marshalErr)
		}
		updates["group_ids"] = groupIDsJSON
	}

	if err := s.complianceRepo.UpdateBaselineFields(ctx, id, updates); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "更新合规基线失败", err)
	}
	updated, err := s.complianceRepo.FindBaselineByID(ctx, id)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "重新加载合规基线失败", err)
	}
	return &before, updated, nil
}

// DeleteBaseline 删除非默认合规基线模板
func (s *ComplianceService) DeleteBaseline(ctx context.Context, id uint) (*models.ComplianceBaseline, error) {
	baseline, err := s.complianceRepo.FindBaselineByID(ctx, id)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "合规基线不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规基线失败", err)
	}
	if baseline.IsDefault {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "不允许删除默认合规基线模板")
	}
	if err := s.complianceRepo.DeleteBaseline(ctx, id); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "删除合规基线失败", err)
	}
	return baseline, nil
}

// ResolveBaselineForRepo 按代码组祖先链由近及远匹配基线模板，未命中则回退到全局默认基线
func (s *ComplianceService) ResolveBaselineForRepo(ctx context.Context, repo *models.ManagedRepository) (*models.ComplianceBaseline, error) {
	s.EnsureDefaultBaseline(ctx)
	if repo != nil && repo.ManagedGroupID > 0 && s.groupRepo != nil {
		baselines, bErr := s.complianceRepo.ListBaselines(ctx)
		if bErr == nil && len(baselines) > 0 {
			groups, gErr := s.groupRepo.ListAllOrdered(ctx)
			if gErr == nil {
				groupByID := make(map[uint]models.ManagedGroup, len(groups))
				for _, g := range groups {
					groupByID[g.ID] = g
				}
				chain := buildGroupAncestorChain(groupByID, repo.ManagedGroupID)
				for _, gid := range chain {
					for i := range baselines {
						if baselines[i].IsDefault {
							continue
						}
						if baselineBindsGroup(&baselines[i], gid) {
							s.syncBaselineDefaultRules(ctx, &baselines[i])
							return &baselines[i], nil
						}
					}
				}
			}
		}
	}
	return s.GetGlobalBaseline(ctx)
}

func buildGroupAncestorChain(groupByID map[uint]models.ManagedGroup, startGroupID uint) []uint {
	chain := make([]uint, 0, 8)
	visited := make(map[uint]bool, 8)
	curr := startGroupID
	for curr > 0 && len(chain) < 32 {
		if visited[curr] {
			break
		}
		visited[curr] = true
		chain = append(chain, curr)
		g, ok := groupByID[curr]
		if !ok || g.ParentID == nil || *g.ParentID == 0 {
			break
		}
		curr = *g.ParentID
	}
	return chain
}

func baselineBindsGroup(baseline *models.ComplianceBaseline, groupID uint) bool {
	if baseline == nil || len(baseline.GroupIDs) == 0 || groupID == 0 {
		return false
	}
	var ids []uint
	if err := json.Unmarshal(baseline.GroupIDs, &ids); err != nil {
		return false
	}
	for _, id := range ids {
		if id == groupID {
			return true
		}
	}
	return false
}

// AuditRepoCompliance 对单个仓库执行 Fail-Closed 四态合规检查并生成按日快照报告
func (s *ComplianceService) AuditRepoCompliance(ctx context.Context, repo *models.ManagedRepository, baseline *models.ComplianceBaseline) (*models.RepoComplianceReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, ctx.Err()
	}
	var rules []models.ComplianceRule
	if err := json.Unmarshal(baseline.Rules, &rules); err != nil {
		return nil, fmt.Errorf("解析合规规则失败: %w", err)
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

	hasCodeHubBase := s.codehubClient != nil && (s.cfg == nil || strings.TrimSpace(s.cfg.CodeHub.BaseURL) != "")
	hasMembersCfg := s.codehubClient != nil && (s.cfg == nil || strings.TrimSpace(s.cfg.CodeHub.BaseURL) != "" || strings.TrimSpace(s.cfg.CodeHub.GetMembersURL) != "")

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
	if utils.RateLimitPriorityFromContext(ctx) == utils.RateLimitPriorityBackground {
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
				remoteDetail, rdErr = s.codehubClient.GetRemoteRepoDetail(ctx, repoStrID)
				recordShortCircuitErr(rdErr)
			}
		}
		if needMRSetting {
			if scErr := shortCircuitErr(); scErr != nil {
				msErr = scErr
			} else {
				remoteMRSetting, msErr = s.codehubClient.GetRemoteMrSetting(ctx, repoStrID)
				recordShortCircuitErr(msErr)
			}
		}
		if needProtectedBranches {
			if scErr := shortCircuitErr(); scErr != nil {
				pbErr = scErr
			} else {
				remoteProtectedBranches, pbErr = s.codehubClient.GetRemoteProtectedBranches(ctx, repoStrID)
				recordShortCircuitErr(pbErr)
			}
		}
		if needVerifyServices {
			if scErr := shortCircuitErr(); scErr != nil {
				vsErr = scErr
			} else {
				remoteVerifyServices, vsErr = s.codehubClient.GetRemoteVerifyServices(ctx, repoStrID)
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
				remoteMembers, memErr = s.codehubClient.GetRemoteRepoMembers(ctx, repoStrID)
				recordShortCircuitErr(memErr)
			}
		} else {
			memErr = errors.New("not_configured: codehub members endpoint")
		}
	}

	effectiveCH := s.cfg.EffectiveCodeHubConfig()
	hasWebhookCfg := s.codehubClient != nil && s.cfg != nil &&
		(strings.TrimSpace(effectiveCH.BaseURL) != "" || strings.TrimSpace(effectiveCH.GetWebhooksURL) != "") &&
		strings.TrimSpace(effectiveCH.WebhookCallbackURL) != ""
	if needWebhook {
		if hasWebhookCfg {
			if scErr := shortCircuitErr(); scErr != nil {
				whErr = scErr
			} else {
				whRegistered, whErr = s.codehubClient.CheckWebhookRegistered(ctx, repoStrID, nil)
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

	if freshAuthDenied && authDeniedErr != nil {
		s.setAuthDeniedCache(repo.ID, authDeniedErr)
	} else if madeRemoteCall && anyRemoteSucceeded && authDeniedErr == nil {
		s.ClearAuthDeniedCache(repo.ID)
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, ctx.Err()
	}

	dbCtx, dbCancel := newComplianceDBContext(ctx)
	defer dbCancel()

	matchedProtected := findProtectedBranchMatch(remoteProtectedBranches, defaultBranch)

	exemptionMap := make(map[string]models.ComplianceExemption)
	activeExemptions, exErr := s.complianceRepo.ListActiveExemptionsByRepoID(dbCtx, repo.ID, time.Now().UTC())
	if exErr != nil {
		log.Printf("[Compliance] 查询仓库 %d 有效豁免失败: %v", repo.ID, exErr)
		return nil, fmt.Errorf("%w (repo=%d): %w", ErrComplianceExemptionLookupFailed, repo.ID, exErr)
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
		return nil, fmt.Errorf("序列化合规详情失败: %w", err)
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

	if err := s.complianceRepo.ReplaceRepoReport(dbCtx, repo.ID, report); err != nil {
		return nil, fmt.Errorf("保存合规报告失败: %w", err)
	}

	return report, nil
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

// CanOperateRepoCompliance 判断操作者是否有权执行单仓巡检、修复计划/下发与回滚（Owner + Admin）
func (s *ComplianceService) CanOperateRepoCompliance(userID uint, roles []string, repo *models.ManagedRepository) bool {
	for _, r := range roles {
		if r == commonAuth.RoleSuperAdmin || r == commonAuth.RolePipelineAdmin {
			return true
		}
	}
	return repo != nil && userID > 0 && repo.OwnerID > 0 && repo.OwnerID == userID
}

// ComplianceExemptionCreateInput 定义新增单仓规则豁免入参
type ComplianceExemptionCreateInput struct {
	CheckKey    string
	Reason      string
	ExpiresAt   time.Time
	ApplicantID uint
	ApproverID  *uint
}

func isKnownComplianceCheckKey(checkKey string) bool {
	for _, r := range DefaultComplianceRules() {
		if r.CheckKey == checkKey {
			return true
		}
	}
	return false
}

// ListRepoExemptions 查询单仓的全部规则豁免记录
func (s *ComplianceService) ListRepoExemptions(ctx context.Context, repoID uint) ([]models.ComplianceExemption, error) {
	if _, err := s.managedRepo.FindByID(ctx, repoID); err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	items, err := s.complianceRepo.ListExemptionsByRepoID(ctx, repoID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规豁免失败", err)
	}
	return items, nil
}

// CreateRepoExemption 新增/审批单仓规则豁免，并自动触发单仓合规复检刷新状态
func (s *ComplianceService) CreateRepoExemption(ctx context.Context, repoID uint, input ComplianceExemptionCreateInput) (*models.ComplianceExemption, error) {
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	checkKey := strings.TrimSpace(input.CheckKey)
	if !isKnownComplianceCheckKey(checkKey) {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "无效的合规检查项 check_key")
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "豁免原因不能为空")
	}
	if !input.ExpiresAt.After(time.Now().UTC()) {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "豁免失效时间必须晚于当前时间")
	}

	approverID := input.ApproverID
	if approverID == nil && input.ApplicantID > 0 {
		uid := input.ApplicantID
		approverID = &uid
	}
	entry := &models.ComplianceExemption{
		ManagedRepositoryID: repo.ID,
		CheckKey:            checkKey,
		Reason:              reason,
		ApplicantID:         input.ApplicantID,
		ApproverID:          approverID,
		Status:              models.ExemptionStatusApproved,
		ExpiresAt:           input.ExpiresAt.UTC(),
	}
	if err := s.complianceRepo.CreateExemption(ctx, entry); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "创建合规豁免失败", err)
	}
	return entry, nil
}

// RevokeRepoExemption 撤销单仓指定规则豁免
func (s *ComplianceService) RevokeRepoExemption(ctx context.Context, repoID, exemptionID uint) (*models.ComplianceExemption, error) {
	entry, err := s.complianceRepo.FindExemptionByID(ctx, exemptionID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "合规豁免记录不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规豁免失败", err)
	}
	if entry.ManagedRepositoryID != repoID {
		return nil, svcerr.NewServiceError(http.StatusNotFound, "该豁免记录不属于当前仓库")
	}
	if entry.Status == models.ExemptionStatusRevoked {
		return entry, nil
	}
	if err := s.complianceRepo.UpdateExemptionFields(ctx, entry.ID, map[string]interface{}{
		"status":     models.ExemptionStatusRevoked,
		"updated_at": time.Now().UTC(),
	}); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "撤销合规豁免失败", err)
	}
	updated, err := s.complianceRepo.FindExemptionByID(ctx, entry.ID)
	if err != nil {
		return entry, nil
	}
	return updated, nil
}

// AuditSingleRepoByIDAuthorized 校验 Owner/Admin 权限后触发单仓合规巡检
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
	report, err := s.AuditRepoCompliance(ctx, repo, baseline)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, err.Error(), err)
	}
	return repo, report, nil
}

// ListLatestReports 分页查询全域最新合规台账
func (s *ComplianceService) ListLatestReports(ctx context.Context, filter repositories.ComplianceReportListFilter) ([]models.RepoComplianceReport, int64, error) {
	items, total, err := s.complianceRepo.ListLatestReports(ctx, filter)
	if err != nil {
		return nil, 0, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规台账失败", err)
	}
	return items, total, nil
}

// GetRepoComplianceHistory 查询单仓近 days 天按日合规趋势快照
func (s *ComplianceService) GetRepoComplianceHistory(ctx context.Context, repoID uint, days int) ([]models.RepoComplianceReport, error) {
	if _, err := s.managedRepo.FindByID(ctx, repoID); err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "仓库不存在")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库失败", err)
	}
	history, err := s.complianceRepo.ListHistoryByRepoID(ctx, repoID, days)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规历史趋势失败", err)
	}
	return history, nil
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

// GetRepoComplianceReport 获取单仓最新合规报告
func (s *ComplianceService) GetRepoComplianceReport(ctx context.Context, repoID uint) (*models.RepoComplianceReport, error) {
	report, err := s.complianceRepo.FindLatestReportByRepoID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "该仓库尚无合规报告，请先执行巡检")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规报告失败", err)
	}
	return report, nil
}

// GetManagedDashboardStats 获取管控模块全局 Dashboard 统计数据
func (s *ComplianceService) GetManagedDashboardStats(ctx context.Context) (*ManagedDashboardStatsResult, error) {
	repoCounts, err := s.managedRepo.CountDashboardRepoStats(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询仓库统计失败", err)
	}
	pendingApprovals, err := s.approvalRepo.CountPending(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询待审批数量失败", err)
	}
	compCounts, err := s.complianceRepo.GetComplianceDashboardStats(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询合规统计失败", err)
	}
	staleTop5, err := s.managedRepo.ListStaleTop5(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询僵死分支排行失败", err)
	}
	complianceBottom5, err := s.complianceRepo.ListComplianceBottom5(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询低分合规排行失败", err)
	}
	totalGroups, err := s.groupRepo.CountVisibleGroups(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询被管组统计失败", err)
	}

	complianceRate := float64(0)
	if compCounts.TotalReports > 0 {
		complianceRate = float64(compCounts.GradeA+compCounts.GradeB) * 100 / float64(compCounts.TotalReports)
	}

	return &ManagedDashboardStatsResult{
		TotalRepos:             repoCounts.TotalRepos,
		ActiveRepos:            repoCounts.ActiveRepos,
		ArchivedRepos:          repoCounts.ArchivedRepos,
		HiddenRepos:            repoCounts.HiddenRepos,
		TotalGroups:            totalGroups,
		ReposWithOwner:         repoCounts.ReposWithOwner,
		WebhookRegistered:      repoCounts.WebhookRegistered,
		ReposWithProtection:    repoCounts.ReposWithProtection,
		PendingApprovals:       pendingApprovals,
		TotalStaleUnmerged:     repoCounts.TotalStaleUnmerged,
		TotalStaleMerged:       repoCounts.TotalStaleMerged,
		ComplianceTotalReports: compCounts.TotalReports,
		ComplianceAvgScore:     compCounts.AvgScore,
		ComplianceRate:         complianceRate,
		ComplianceGradeA:       compCounts.GradeA,
		ComplianceGradeB:       compCounts.GradeB,
		ComplianceGradeC:       compCounts.GradeC,
		ComplianceGradeD:       compCounts.GradeD,
		StaleTop5:              staleTop5,
		ComplianceBottom5:      complianceBottom5,
	}, nil
}

// GetRemoteProtectionStatus 从远程 Git API 查询仓库保护分支状态并更新本地缓存
func (s *ComplianceService) GetRemoteProtectionStatus(ctx context.Context, repoID uint) error {
	if s.codehubClient == nil {
		return errors.New("codehub client is not initialized")
	}
	repoStrID := strconv.Itoa(int(repoID))

	branchCount, err := s.codehubClient.GetRemoteProjectBranchCount(ctx, repoStrID)
	if err != nil {
		return fmt.Errorf("获取远程分支总数失败: %w", err)
	}

	branches, err := s.codehubClient.GetRemoteBranchesDetail(ctx, repoStrID, branchCount)
	if err != nil {
		return fmt.Errorf("获取远程分支详情失败: %w", err)
	}

	for _, br := range branches {
		if updErr := s.managedRepo.UpdateBranchMonitorProtected(ctx, repoID, br.Name, br.IsProtected); updErr != nil {
			log.Printf("[Compliance] 更新分支 %s 保护状态失败 (repo=%d): %v", br.Name, repoID, updErr)
		}
	}
	return nil
}
