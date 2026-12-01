package services

import (
	"fmt"
	"sort"
	"strings"

	"code-pipeline/models"
)

// SupportedLanguagesResponse 可用编程语言候选项（下发至前端）
type SupportedLanguagesResponse struct {
	// Langs 可选语言列表（按名称字典序排序）
	Langs []string `json:"langs"`
	// RawMapping 原始 rule_sets 配置（语言 -> ruleSet ID），供前端展示或调试
	RawMapping map[string]string `json:"raw_mapping"`
}

// GetSupportedLanguages 从 pipeline_system.rule_sets 配置派生可用语言候选集。
// 作为唯一事实来源（Single Source of Truth）：前端复选框列表、远程 ruleSet 映射均由此驱动，
// 从根源上消除“前端硬编码语言集”与“后端 rule_sets 配置”之间的不一致。
func GetSupportedLanguages() (SupportedLanguagesResponse, error) {
	ruleSets := models.AppConfig.PipelineSystem.RuleSets
	if len(ruleSets) == 0 {
		return SupportedLanguagesResponse{}, fmt.Errorf("pipeline_system.rule_sets is not configured")
	}

	keys := make([]string, 0, len(ruleSets))
	for k := range ruleSets {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	return SupportedLanguagesResponse{
		Langs:      keys,
		RawMapping: ruleSets,
	}, nil
}

// ValidateLanguageSubset 校验 newLangs 是否为 currentLangs 的超集（只增不减）。
// 比较时忽略大小写与首尾空格（历史数据可能存 "Python"，配置键为 "PYTHON"）。
// currentLangs 为空视为首次配置，允许任意集合。
// 返回被移除的语言列表（保留原始大小写，用于错误提示）。
func ValidateLanguageSubset(currentLangs, newLangs string) []string {
	current := splitAndTrim(currentLangs)
	next := splitAndTrim(newLangs)

	if len(current) == 0 {
		return nil
	}

	// newLangs 为空 → 全部被移除
	if len(next) == 0 {
		return current
	}

	nextSet := make(map[string]struct{}, len(next))
	for _, l := range next {
		nextSet[strings.ToUpper(l)] = struct{}{}
	}

	var removed []string
	for _, l := range current {
		if _, ok := nextSet[strings.ToUpper(l)]; !ok {
			removed = append(removed, l)
		}
	}
	return removed
}

// splitAndTrim 将逗号分隔字符串切分为去空格、去空项的语言列表，并按字典序排序。
func splitAndTrim(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		t := strings.TrimSpace(part)
		if t != "" {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

// CanonicalLanguages 将语言列表归一化为大写、去空、去重、排序后的逗号字符串，
// 用于忽略顺序/大小写/空白差异的等价性比较。
func CanonicalLanguages(s string) string {
	seen := make(map[string]struct{})
	var out []string
	for _, part := range strings.Split(s, ",") {
		t := strings.ToUpper(strings.TrimSpace(part))
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}
