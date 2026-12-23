package compliance

import (
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/svcerr"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
)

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

// GetRemoteProtectionStatus 从远程 Git API 查询仓库保护分支状态并更新本地缓存（优先使用上下文中的用户 OAuth 凭证）
func (s *ComplianceService) GetRemoteProtectionStatus(ctx context.Context, repoID uint) error {
	client := s.codehubClient
	if userID := codehub.OAuthUserIDFromContext(ctx); userID > 0 && s.oauthResolver != nil && s.oauthResolver.Enabled() {
		if s.managedRepo != nil {
			if repo, findErr := s.managedRepo.FindByID(ctx, repoID); findErr == nil && repo != nil {
				client, _ = s.resolveIdentity(ctx, userID, repo)
			}
		}
	}
	if client == nil {
		return errors.New("codehub client is not initialized")
	}
	repoStrID := strconv.Itoa(int(repoID))

	branchCount, err := client.GetRemoteProjectBranchCount(ctx, repoStrID)
	if err != nil {
		return fmt.Errorf("获取远程分支总数失败: %w", err)
	}

	branches, err := client.GetRemoteBranchesDetail(ctx, repoStrID, branchCount)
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
