package compliance

import (
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gorm.io/datatypes"
	"log"
	"net/http"
	"time"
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
