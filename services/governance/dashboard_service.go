package governance

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
)

// LeaderboardRow 描述部门或被管组维度的四项核心治理指标及周环比变化
type LeaderboardRow struct {
	ScopeType             string   `json:"scope_type"` // department | managed_group
	ScopeID               uint     `json:"scope_id"`
	ScopeName             string   `json:"scope_name"`
	SampleRepoURL         string   `json:"sample_repo_url,omitempty"`
	TotalRepos            int      `json:"total_repos"`
	ExemptRepos           int      `json:"exempt_repos"`
	ArchBoundRepos        int      `json:"arch_bound_repos"`
	ArchBindRatePct       float64  `json:"arch_bind_rate_pct"`
	TotalBranches         int      `json:"total_branches"`
	StaleBranches         int      `json:"stale_branches"`
	StaleBranchRatePct    float64  `json:"stale_branch_rate_pct"`
	ComplianceReportCount int      `json:"compliance_report_count"`
	ComplianceAvgScore    float64  `json:"compliance_avg_score"`
	ComplianceABCount     int      `json:"compliance_ab_count"`
	GradeABRatePct        float64  `json:"grade_ab_rate_pct"`
	ArchBindRateDelta     *float64 `json:"arch_bind_rate_delta"`
	StaleRateDelta        *float64 `json:"stale_rate_delta"`
	ComplianceScoreDelta  *float64 `json:"compliance_score_delta"`
	GradeABRateDelta      *float64 `json:"grade_ab_rate_delta"`
	BaselineSnapshotDate  string   `json:"baseline_snapshot_date,omitempty"`
}

// LeaderboardResult 封装排行榜汇总与未归属部门提示
type LeaderboardResult struct {
	GroupBy             string           `json:"group_by"`
	SortBy              string           `json:"sort_by"`
	Order               string           `json:"order"`
	UnassignedDeptRepos int              `json:"unassigned_dept_repos"`
	BaselineDateTarget  string           `json:"baseline_date_target"`
	GeneratedAt         time.Time        `json:"generated_at"`
	Items               []LeaderboardRow `json:"items"`
}

// TrendPoint 描述单日治理趋势点
type TrendPoint struct {
	SnapshotDate       string  `json:"snapshot_date"`
	TotalRepos         int     `json:"total_repos"`
	ArchivedRepos      int     `json:"archived_repos"`
	ArchBindRatePct    float64 `json:"arch_bind_rate_pct"`
	StaleBranchRatePct float64 `json:"stale_branch_rate_pct"`
	ComplianceAvgScore float64 `json:"compliance_avg_score"`
	GradeABRatePct     float64 `json:"grade_ab_rate_pct"`
	ActiveExemptions   int     `json:"active_exemptions"`
}

// GovernanceTrendsResult 封装治理趋势曲线响应
type GovernanceTrendsResult struct {
	ScopeType string       `json:"scope_type"`
	ScopeID   uint         `json:"scope_id"`
	Days      int          `json:"days"`
	Points    []TrendPoint `json:"points"`
}

// GovernanceProgressResult 汇总各专项治理处置进度
type GovernanceProgressResult struct {
	TotalActiveRepos         int   `json:"total_active_repos"`
	ArchivedRepos            int   `json:"archived_repos"`
	ArchiveCandidateRepos    int   `json:"archive_candidate_repos"`
	PendingArchiveApprovals  int   `json:"pending_archive_approvals"`
	BindRequiredRepos        int   `json:"bind_required_repos"`
	PendingArchBindApprovals int   `json:"pending_arch_bind_approvals"`
	ExemptRepos              int   `json:"exempt_repos"`
	PendingRefreshRepos      int   `json:"pending_refresh_repos"`
	TotalRemediations30d     int64 `json:"total_remediations_30d"`
	TotalRemediations7d      int64 `json:"total_remediations_7d"`
	ActiveExemptions         int   `json:"active_exemptions"`
	ExpiringExemptions7d     int   `json:"expiring_exemptions_7d"`
	TotalCleanedBranches     int64 `json:"total_cleaned_branches"`
	TotalStaleMerged         int   `json:"total_stale_merged"`
	TotalStaleUnmerged       int   `json:"total_stale_unmerged"`
	ClaimsUnclaimed          int   `json:"claims_unclaimed"`
	ClaimsClaimed            int   `json:"claims_claimed"`
	ClaimsOverdue            int   `json:"claims_overdue"`
	ClaimsCleanupCandidate   int   `json:"claims_cleanup_candidate"`
	ClaimsResolved           int   `json:"claims_resolved"`
}

// WeeklyReportResult 封装自动化周报结构化内容与 Markdown 文本
type WeeklyReportResult struct {
	ReportDate  string                   `json:"report_date"`
	GeneratedAt time.Time                `json:"generated_at"`
	Progress    GovernanceProgressResult `json:"progress"`
	Leaderboard LeaderboardResult        `json:"leaderboard"`
	Markdown    string                   `json:"markdown"`
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func pct(num, den int) float64 {
	if den <= 0 {
		return 0
	}
	return round2(float64(num) * 100.0 / float64(den))
}

// archBindRatePct 计算排除豁免仓后的架构绑定率，避免公共/工具仓拉低业务部门绑定率指标。
func archBindRatePct(archBound, total, exempt int) float64 {
	den := total - exempt
	if den <= 0 {
		return 0
	}
	num := archBound
	if num > den {
		num = den
	}
	return pct(num, den)
}

// GetLeaderboard 按部门或被管组聚合四指标（严格复用 R1 EvaluateQuadrants + 合规报告 SSOT），并计算 7 天周环比
func (s *Service) GetLeaderboard(ctx context.Context, groupBy, sortBy, order string) (*LeaderboardResult, error) {
	if groupBy != models.GovernanceScopeManagedGroup {
		groupBy = models.GovernanceScopeDepartment
	}
	if sortBy == "" {
		sortBy = "compliance_avg_score"
	}
	if order != "asc" {
		order = "desc"
	}

	evalRes, err := s.EvaluateQuadrants(ctx, QuadrantFilter{})
	if err != nil {
		return nil, err
	}
	reports, err := s.govRepo.ListAllLatestComplianceReports(ctx)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询最新合规报告失败", err)
	}
	reportByRepoID := make(map[uint]models.RepoComplianceReport, len(reports))
	for _, r := range reports {
		reportByRepoID[r.ManagedRepositoryID] = r
	}

	type acc struct {
		row      LeaderboardRow
		scoreSum float64
	}
	buckets := make(map[uint]*acc)
	unassignedCount := 0

	for _, it := range evalRes.Items {
		var scopeID uint
		var scopeName string
		if groupBy == models.GovernanceScopeManagedGroup {
			scopeID = it.ManagedGroupID
			scopeName = it.GroupPath
			if strings.TrimSpace(scopeName) == "" {
				scopeName = fmt.Sprintf("Group#%d", scopeID)
			}
		} else {
			if it.DepartmentID != nil && *it.DepartmentID > 0 {
				scopeID = *it.DepartmentID
				scopeName = it.DepartmentName
			} else {
				scopeID = 0
				scopeName = "未归属部门"
				unassignedCount++
			}
		}

		b, exists := buckets[scopeID]
		if !exists {
			b = &acc{
				row: LeaderboardRow{
					ScopeType: groupBy,
					ScopeID:   scopeID,
					ScopeName: scopeName,
				},
			}
			buckets[scopeID] = b
		}
		if groupBy == models.GovernanceScopeManagedGroup && b.row.SampleRepoURL == "" {
			b.row.SampleRepoURL = firstNonEmptyRepoURL(it.HTTPURL, it.SSHURL)
		}
		b.row.TotalRepos++
		if it.Quadrant == QuadrantExempt {
			b.row.ExemptRepos++
		}
		if it.ArchBound {
			b.row.ArchBoundRepos++
		}
		b.row.TotalBranches += it.BranchCount
		b.row.StaleBranches += it.StaleUnmergedCount + it.StaleMergedCount
		if rep, ok := reportByRepoID[it.RepoID]; ok {
			b.row.ComplianceReportCount++
			b.scoreSum += float64(rep.Score)
			if rep.Grade == "A" || rep.Grade == "B" {
				b.row.ComplianceABCount++
			}
		}
	}

	baselineTarget := time.Now().UTC().AddDate(0, 0, -7).Format("2006-01-02")
	prevSnaps, err := s.govRepo.FindLatestSnapshotOnOrBefore(ctx, groupBy, baselineTarget)
	if err != nil {
		prevSnaps = map[uint]models.GovernanceDailySnapshot{}
	}

	rows := make([]LeaderboardRow, 0, len(buckets))
	for _, b := range buckets {
		r := b.row
		r.ArchBindRatePct = archBindRatePct(r.ArchBoundRepos, r.TotalRepos, r.ExemptRepos)
		r.StaleBranchRatePct = pct(r.StaleBranches, r.TotalBranches)
		if r.ComplianceReportCount > 0 {
			r.ComplianceAvgScore = round2(b.scoreSum / float64(r.ComplianceReportCount))
		}
		r.GradeABRatePct = pct(r.ComplianceABCount, r.ComplianceReportCount)

		if prev, ok := prevSnaps[r.ScopeID]; ok {
			r.BaselineSnapshotDate = prev.SnapshotDate
			dBind := round2(r.ArchBindRatePct - archBindRatePct(prev.ArchBoundRepos, prev.TotalRepos, prev.ExemptRepos))
			dStale := round2(r.StaleBranchRatePct - pct(prev.StaleUnmergedBranches+prev.StaleMergedBranches, prev.TotalBranches))
			dScore := round2(r.ComplianceAvgScore - prev.ComplianceAvgScore)
			dAB := round2(r.GradeABRatePct - pct(prev.ComplianceABCount, prev.ComplianceReportCount))
			r.ArchBindRateDelta = &dBind
			r.StaleRateDelta = &dStale
			r.ComplianceScoreDelta = &dScore
			r.GradeABRateDelta = &dAB
		}
		rows = append(rows, r)
	}

	sort.Slice(rows, func(i, j int) bool {
		var cmp float64
		switch sortBy {
		case "arch_bind_rate":
			cmp = rows[i].ArchBindRatePct - rows[j].ArchBindRatePct
		case "stale_rate":
			cmp = rows[i].StaleBranchRatePct - rows[j].StaleBranchRatePct
		case "grade_ab_rate":
			cmp = rows[i].GradeABRatePct - rows[j].GradeABRatePct
		case "total_repos":
			cmp = float64(rows[i].TotalRepos - rows[j].TotalRepos)
		default:
			cmp = rows[i].ComplianceAvgScore - rows[j].ComplianceAvgScore
		}
		if cmp == 0 {
			return rows[i].ScopeName < rows[j].ScopeName
		}
		if order == "asc" {
			return cmp < 0
		}
		return cmp > 0
	})

	return &LeaderboardResult{
		GroupBy:             groupBy,
		SortBy:              sortBy,
		Order:               order,
		UnassignedDeptRepos: unassignedCount,
		BaselineDateTarget:  baselineTarget,
		GeneratedAt:         evalRes.GeneratedAt,
		Items:               rows,
	}, nil
}

// GetGovernanceTrends 读取按日固化的治理汇总快照并返回趋势序列（上限 90 天）
func (s *Service) GetGovernanceTrends(ctx context.Context, scopeType string, scopeID uint, days int) (*GovernanceTrendsResult, error) {
	if scopeType != models.GovernanceScopeDepartment && scopeType != models.GovernanceScopeManagedGroup {
		scopeType = models.GovernanceScopeGlobal
		scopeID = 0
	}
	if days <= 0 {
		days = 30
	}
	if days > 90 {
		days = 90
	}
	sinceDate := time.Now().UTC().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	snaps, err := s.govRepo.ListDailySnapshots(ctx, scopeType, scopeID, sinceDate)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询治理趋势快照失败", err)
	}
	points := make([]TrendPoint, 0, len(snaps))
	for _, sp := range snaps {
		points = append(points, TrendPoint{
			SnapshotDate:       sp.SnapshotDate,
			TotalRepos:         sp.TotalRepos,
			ArchivedRepos:      sp.ArchivedRepos,
			ArchBindRatePct:    archBindRatePct(sp.ArchBoundRepos, sp.TotalRepos, sp.ExemptRepos),
			StaleBranchRatePct: pct(sp.StaleUnmergedBranches+sp.StaleMergedBranches, sp.TotalBranches),
			ComplianceAvgScore: round2(sp.ComplianceAvgScore),
			GradeABRatePct:     pct(sp.ComplianceABCount, sp.ComplianceReportCount),
			ActiveExemptions:   sp.ActiveExemptions,
		})
	}
	return &GovernanceTrendsResult{
		ScopeType: scopeType,
		ScopeID:   scopeID,
		Days:      days,
		Points:    points,
	}, nil
}

// GetGovernanceProgress 聚合各治理专项的当前处置进度
func (s *Service) GetGovernanceProgress(ctx context.Context) (*GovernanceProgressResult, error) {
	evalRes, err := s.EvaluateQuadrants(ctx, QuadrantFilter{})
	if err != nil {
		return nil, err
	}
	allRepos, err := s.managedRepo.List(ctx, repositories.ManagedRepoListFilter{
		IncludeArchived: true,
		IncludeHidden:   false,
	})
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询被管仓库统计失败", err)
	}

	out := &GovernanceProgressResult{
		TotalActiveRepos:      evalRes.Summary.Total,
		ArchiveCandidateRepos: evalRes.Summary.ArchiveCandidate,
		BindRequiredRepos:     evalRes.Summary.BindRequired,
		ExemptRepos:           evalRes.Summary.Exempt,
		PendingRefreshRepos:   evalRes.Summary.PendingRefresh,
	}
	for _, mr := range allRepos {
		if mr.IsArchived {
			out.ArchivedRepos++
		}
	}
	for _, it := range evalRes.Items {
		out.TotalStaleMerged += it.StaleMergedCount
		out.TotalStaleUnmerged += it.StaleUnmergedCount
	}

	if s.approvalRepo != nil {
		if activeApps, appErr := s.approvalRepo.ListActiveByTypes(ctx, []string{"archive", "arch_bind"}); appErr == nil {
			for _, app := range activeApps {
				switch app.Type {
				case "archive":
					out.PendingArchiveApprovals++
				case "arch_bind":
					out.PendingArchBindApprovals++
				}
			}
		}
	}

	now := time.Now().UTC()
	if rem30, err := s.govRepo.CountRemediationLogsSince(ctx, now.AddDate(0, 0, -30)); err == nil {
		out.TotalRemediations30d = rem30
	}
	if rem7, err := s.govRepo.CountRemediationLogsSince(ctx, now.AddDate(0, 0, -7)); err == nil {
		out.TotalRemediations7d = rem7
	}
	if exList, err := s.govRepo.ListApprovedExemptions(ctx); err == nil {
		in7d := now.Add(7 * 24 * time.Hour)
		for _, ex := range exList {
			if ex.ExpiresAt.After(now) {
				out.ActiveExemptions++
				if !ex.ExpiresAt.After(in7d) {
					out.ExpiringExemptions7d++
				}
			}
		}
	}
	if cleaned, err := s.govRepo.SumCleanedBranches(ctx); err == nil {
		out.TotalCleanedBranches = cleaned
	}
	if claims, err := s.govRepo.ListBranchClaims(ctx, repositories.BranchClaimFilter{}); err == nil {
		for _, c := range claims {
			switch c.Status {
			case models.BranchClaimUnclaimed:
				out.ClaimsUnclaimed++
			case models.BranchClaimClaimed:
				out.ClaimsClaimed++
			case models.BranchClaimOverdue:
				out.ClaimsOverdue++
			case models.BranchClaimCleanupCandidate:
				out.ClaimsCleanupCandidate++
			case models.BranchClaimResolved:
				out.ClaimsResolved++
			}
		}
	}

	return out, nil
}

func formatDelta(delta *float64, suffix string) string {
	if delta == nil {
		return "—"
	}
	if *delta > 0 {
		return fmt.Sprintf("+%.2f%s", *delta, suffix)
	}
	return fmt.Sprintf("%.2f%s", *delta, suffix)
}

// BuildWeeklyReport 生成结构化代码仓治理周报与 Markdown 汇总稿
func (s *Service) BuildWeeklyReport(ctx context.Context) (*WeeklyReportResult, error) {
	progress, err := s.GetGovernanceProgress(ctx)
	if err != nil {
		return nil, err
	}
	lb, err := s.GetLeaderboard(ctx, models.GovernanceScopeDepartment, "compliance_avg_score", "desc")
	if err != nil {
		return nil, err
	}

	now := time.Now().Local()
	reportDate := now.Format("2006-01-02")

	var md strings.Builder
	md.WriteString(fmt.Sprintf("# 代码仓治理专项周报（%s）\n\n", reportDate))
	md.WriteString(fmt.Sprintf("> 生成时间：%s | 数据口径：R1 四象限评估 + 最新合规巡检报告（SSOT）\n\n", now.Format("2006-01-02 15:04:05")))

	md.WriteString("## 一、专项治理总览\n\n")
	md.WriteString(fmt.Sprintf("- 纳管活跃代码仓：**%d**（其中已软归档 **%d**、工具/验证豁免 **%d**、待补绑架构 **%d**、归档候选 **%d**、待复采 **%d**）\n",
		progress.TotalActiveRepos, progress.ArchivedRepos, progress.ExemptRepos, progress.BindRequiredRepos, progress.ArchiveCandidateRepos, progress.PendingRefreshRepos))
	md.WriteString(fmt.Sprintf("- 在途审批：归档审批 **%d** 单、架构补绑 **%d** 单\n", progress.PendingArchiveApprovals, progress.PendingArchBindApprovals))
	md.WriteString(fmt.Sprintf("- 僵尸分支存量：已合并待清理 **%d** 条、未合并僵死 **%d** 条；累计批量清理 **%d** 条\n",
		progress.TotalStaleMerged, progress.TotalStaleUnmerged, progress.TotalCleanedBranches))
	md.WriteString(fmt.Sprintf("- 未合并分支认领：待认领 **%d**、已认领 **%d**、已超期 **%d**、删除候选 **%d**、已解决 **%d**\n",
		progress.ClaimsUnclaimed, progress.ClaimsClaimed, progress.ClaimsOverdue, progress.ClaimsCleanupCandidate, progress.ClaimsResolved))
	md.WriteString(fmt.Sprintf("- 合规整改：近 7 天一键合格 **%d** 次（近 30 天 **%d** 次）；有效豁免 **%d** 项（7 天内到期 **%d** 项）\n\n",
		progress.TotalRemediations7d, progress.TotalRemediations30d, progress.ActiveExemptions, progress.ExpiringExemptions7d))

	md.WriteString("## 二、部门维度治理排行榜（含 7 天周环比）\n\n")
	md.WriteString("| 部门 | 活跃仓数 | 豁免仓数 | 架构绑定率(不含豁免) | 周环比 | 僵尸分支占比 | 周环比 | 合规平均分 | 周环比 | B级以上占比 | 周环比 |\n")
	md.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, row := range lb.Items {
		md.WriteString(fmt.Sprintf("| %s | %d | %d | %.2f%% | %s | %.2f%% | %s | %.2f | %s | %.2f%% | %s |\n",
			row.ScopeName,
			row.TotalRepos,
			row.ExemptRepos,
			row.ArchBindRatePct, formatDelta(row.ArchBindRateDelta, "%"),
			row.StaleBranchRatePct, formatDelta(row.StaleRateDelta, "%"),
			row.ComplianceAvgScore, formatDelta(row.ComplianceScoreDelta, ""),
			row.GradeABRatePct, formatDelta(row.GradeABRateDelta, "%"),
		))
	}
	if lb.UnassignedDeptRepos > 0 {
		md.WriteString(fmt.Sprintf("\n> 提示：当前仍有 **%d** 个仓库未归属具体部门，请各团队尽快在大盘补齐部门元数据。\n", lb.UnassignedDeptRepos))
	}

	return &WeeklyReportResult{
		ReportDate:  reportDate,
		GeneratedAt: now,
		Progress:    *progress,
		Leaderboard: *lb,
		Markdown:    md.String(),
	}, nil
}

// ExportWeeklyReportCSV 导出部门排行榜与周环比 CSV
func (s *Service) ExportWeeklyReportCSV(ctx context.Context) ([]byte, error) {
	rep, err := s.BuildWeeklyReport(ctx)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{
		fmt.Sprintf("# 周报日期: %s | 生成时间: %s", rep.ReportDate, rep.GeneratedAt.Format("2006-01-02 15:04:05")),
	}); err != nil {
		return nil, err
	}
	if err := w.Write([]string{
		"部门", "活跃仓数", "豁免仓数", "已绑定架构仓数", "架构绑定率(不含豁免,%)", "绑定率周环比(%)",
		"分支总数", "僵尸分支数", "僵尸分支占比(%)", "僵尸占比周环比(%)",
		"已巡检仓数", "合规平均分", "平均分周环比", "B级以上仓数", "B级以上占比(%)", "B级占比周环比(%)", "基线快照日期",
	}); err != nil {
		return nil, err
	}
	for _, row := range rep.Leaderboard.Items {
		if err := w.Write([]string{
			row.ScopeName,
			strconv.Itoa(row.TotalRepos),
			strconv.Itoa(row.ExemptRepos),
			strconv.Itoa(row.ArchBoundRepos),
			fmt.Sprintf("%.2f", row.ArchBindRatePct),
			formatDelta(row.ArchBindRateDelta, ""),
			strconv.Itoa(row.TotalBranches),
			strconv.Itoa(row.StaleBranches),
			fmt.Sprintf("%.2f", row.StaleBranchRatePct),
			formatDelta(row.StaleRateDelta, ""),
			strconv.Itoa(row.ComplianceReportCount),
			fmt.Sprintf("%.2f", row.ComplianceAvgScore),
			formatDelta(row.ComplianceScoreDelta, ""),
			strconv.Itoa(row.ComplianceABCount),
			fmt.Sprintf("%.2f", row.GradeABRatePct),
			formatDelta(row.GradeABRateDelta, ""),
			row.BaselineSnapshotDate,
		}); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "生成周报 CSV 失败", err)
	}
	return buf.Bytes(), nil
}
