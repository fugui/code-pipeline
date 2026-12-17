package governance

import "time"

// 活跃度档位常量
const (
	ActivityTierActive     = "active"
	ActivityTierSemiActive = "semi_active"
	ActivityTierDormant    = "dormant"
	ActivityTierEmpty      = "empty"
	ActivityTierUnknown    = "unknown"
)

// 四象限结论常量
const (
	QuadrantRetain           = "retain"
	QuadrantBindRequired     = "bind_required"
	QuadrantArchiveCandidate = "archive_candidate"
	QuadrantExempt           = "exempt"
	QuadrantPendingRefresh   = "pending_refresh"
)

// QuadrantInput 封装单仓四象限判定所需的最小纯数据输入
type QuadrantInput struct {
	BranchCount    int
	LastCommitTime *time.Time
	CIConnected    bool
	ArchBound      bool
	Tags           string
}

// QuadrantResult 封装单仓四象限判定输出
type QuadrantResult struct {
	ActivityTier    string `json:"activity_tier"`
	ActivityLabel   string `json:"activity_label"`
	Quadrant        string `json:"quadrant"`
	QuadrantLabel   string `json:"quadrant_label"`
	SuggestedAction string `json:"suggested_action"`
	MatchedExempt   string `json:"matched_exempt_tag,omitempty"`
}

// ClassifyActivityTier 根据分支数与最后提交时间判定仓库活跃度档位
func ClassifyActivityTier(branchCount int, lastCommitTime *time.Time, now time.Time) (string, string) {
	if lastCommitTime == nil || lastCommitTime.IsZero() {
		if branchCount <= 0 {
			return ActivityTierEmpty, "空仓（无分支）"
		}
		return ActivityTierUnknown, "未知（待复采）"
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	age := now.Sub(*lastCommitTime)
	switch {
	case age <= 90*24*time.Hour:
		return ActivityTierActive, "活跃（≤3个月）"
	case age <= 365*24*time.Hour:
		return ActivityTierSemiActive, "半活跃（3-12个月）"
	default:
		return ActivityTierDormant, "沉睡（>12个月）"
	}
}

// ClassifyRepoQuadrant 根据活跃度、CI 接入、架构绑定与豁免标签确定性映射四象限结论
func ClassifyRepoQuadrant(input QuadrantInput, exemptTags []string, now time.Time) QuadrantResult {
	tier, tierLabel := ClassifyActivityTier(input.BranchCount, input.LastCommitTime, now)
	res := QuadrantResult{
		ActivityTier:  tier,
		ActivityLabel: tierLabel,
	}

	if matchedTag, ok := MatchExemptTag(input.Tags, exemptTags); ok {
		res.Quadrant = QuadrantExempt
		res.QuadrantLabel = "豁免打标"
		res.SuggestedAction = "保留工具/验证仓，维持基础安全合规"
		res.MatchedExempt = matchedTag
		return res
	}

	if tier == ActivityTierUnknown {
		res.Quadrant = QuadrantPendingRefresh
		res.QuadrantLabel = "待复采"
		res.SuggestedAction = "等待 R0 每日巡检刷新提交时间后再裁决"
		return res
	}

	isRecentlyActive := tier == ActivityTierActive || tier == ActivityTierSemiActive
	if input.ArchBound {
		if isRecentlyActive || input.CIConnected {
			res.Quadrant = QuadrantRetain
			res.QuadrantLabel = "保留"
			res.SuggestedAction = "纳入常态化合规与僵尸分支治理"
			return res
		}
		res.Quadrant = QuadrantArchiveCandidate
		res.QuadrantLabel = "归档候选"
		res.SuggestedAction = "已绑定架构但长期沉睡且无 CI，确认下线后发起 R2 归档审批"
		return res
	}

	if isRecentlyActive || input.CIConnected {
		res.Quadrant = QuadrantBindRequired
		res.QuadrantLabel = "补绑架构"
		res.SuggestedAction = "活跃或已接 CI 但未绑定架构，请发起 arch_bind 审批补绑"
		return res
	}

	res.Quadrant = QuadrantArchiveCandidate
	res.QuadrantLabel = "归档候选"
	res.SuggestedAction = "无主沉睡仓且无 CI，建议发起 R2 归档审批"
	return res
}
