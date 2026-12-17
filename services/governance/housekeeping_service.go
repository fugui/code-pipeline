package governance

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
)

// HousekeepingResult 汇总单次每日治理收尾任务执行统计
type HousekeepingResult struct {
	SnapshotDate       string `json:"snapshot_date"`
	SnapshotsWritten   int    `json:"snapshots_written"`
	SnapshotsCleaned   int64  `json:"snapshots_cleaned"`
	ExemptionsReminded int    `json:"exemptions_reminded"`
	ClaimsResolved     int    `json:"claims_resolved"`
	ClaimsEscalated    int    `json:"claims_escalated"`
	ClaimsCandidate    int    `json:"claims_candidate"`
}

// RunDailyHousekeeping 执行每日定时巡检后的治理闭环：采集每日快照、发送豁免到期提醒、推进分支认领生命周期（M4 注入分支生命周期处理器后联动）
func (s *Service) RunDailyHousekeeping(ctx context.Context) (*HousekeepingResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()
	out := &HousekeepingResult{
		SnapshotDate: now.Format("2006-01-02"),
	}

	written, cleaned, snapErr := s.CaptureDailySnapshots(ctx, now)
	if snapErr != nil {
		log.Printf("[GovernanceHousekeeping] 采集每日治理快照失败: %v", snapErr)
	} else {
		out.SnapshotsWritten = written
		out.SnapshotsCleaned = cleaned
	}

	reminded, remErr := s.RunExemptionExpiryReminders(ctx, now)
	if remErr != nil {
		log.Printf("[GovernanceHousekeeping] 执行豁免到期提醒失败: %v", remErr)
	} else {
		out.ExemptionsReminded = reminded
	}

	resolved, escalated, candidate, claimErr := s.ProcessBranchClaimLifecycle(ctx, now)
	if claimErr != nil {
		log.Printf("[GovernanceHousekeeping] 推进未合并分支认领生命周期失败: %v", claimErr)
	} else {
		out.ClaimsResolved = resolved
		out.ClaimsEscalated = escalated
		out.ClaimsCandidate = candidate
	}

	return out, nil
}

// RunScheduledPostCycle 为 ComplianceScheduler.SetPostCycleHook 提供的无返回值适配函数
func (s *Service) RunScheduledPostCycle(ctx context.Context) {
	res, err := s.RunDailyHousekeeping(ctx)
	if err != nil {
		log.Printf("[GovernanceHousekeeping] 周期收尾执行异常: %v", err)
		return
	}
	log.Printf("[GovernanceHousekeeping] 完成日期=%s 快照=%d 清理旧快照=%d 豁免提醒=%d 认领解决=%d 认领升级=%d 候选取缔=%d",
		res.SnapshotDate, res.SnapshotsWritten, res.SnapshotsCleaned, res.ExemptionsReminded,
		res.ClaimsResolved, res.ClaimsEscalated, res.ClaimsCandidate)
}

// CaptureDailySnapshots 基于 R1 评估结果与最新合规报告，采集 global / department / managed_group 三维度每日治理快照
func (s *Service) CaptureDailySnapshots(ctx context.Context, now time.Time) (int, int64, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	snapshotDate := now.UTC().Format("2006-01-02")

	evalRes, err := s.EvaluateQuadrants(ctx, QuadrantFilter{})
	if err != nil {
		return 0, 0, err
	}
	allRepos, err := s.managedRepo.List(ctx, repositories.ManagedRepoListFilter{
		IncludeArchived: true,
		IncludeHidden:   false,
	})
	if err != nil {
		return 0, 0, err
	}
	reports, err := s.govRepo.ListAllLatestComplianceReports(ctx)
	if err != nil {
		return 0, 0, err
	}
	reportByRepoID := make(map[uint]models.RepoComplianceReport, len(reports))
	for _, r := range reports {
		reportByRepoID[r.ManagedRepositoryID] = r
	}

	exemptions, err := s.govRepo.ListApprovedExemptions(ctx)
	if err != nil {
		return 0, 0, err
	}
	activeExByRepoID := make(map[uint]int)
	for _, ex := range exemptions {
		if ex.ExpiresAt.After(now) {
			activeExByRepoID[ex.ManagedRepositoryID]++
		}
	}

	archivedByDept := make(map[uint]int)
	archivedByGroup := make(map[uint]int)
	archivedGlobal := 0
	for _, mr := range allRepos {
		if mr.IsArchived {
			archivedGlobal++
			deptID := uint(0)
			if mr.DepartmentID != nil {
				deptID = *mr.DepartmentID
			}
			archivedByDept[deptID]++
			archivedByGroup[mr.ManagedGroupID]++
		}
	}

	type acc struct {
		scopeType string
		scopeID   uint
		scopeName string
		snap      models.GovernanceDailySnapshot
		scoreSum  float64
	}
	buckets := make(map[string]*acc)
	ensureBucket := func(scopeType string, scopeID uint, scopeName string) *acc {
		key := fmt.Sprintf("%s:%d", scopeType, scopeID)
		if b, ok := buckets[key]; ok {
			return b
		}
		b := &acc{
			scopeType: scopeType,
			scopeID:   scopeID,
			scopeName: scopeName,
			snap: models.GovernanceDailySnapshot{
				SnapshotDate: snapshotDate,
				ScopeType:    scopeType,
				ScopeID:      scopeID,
				ScopeName:    scopeName,
			},
		}
		buckets[key] = b
		return b
	}

	globalAcc := ensureBucket(models.GovernanceScopeGlobal, 0, "全域")
	for _, it := range evalRes.Items {
		deptID := uint(0)
		if it.DepartmentID != nil {
			deptID = *it.DepartmentID
		}
		deptAcc := ensureBucket(models.GovernanceScopeDepartment, deptID, it.DepartmentName)
		grpAcc := ensureBucket(models.GovernanceScopeManagedGroup, it.ManagedGroupID, it.GroupPath)

		rep, hasRep := reportByRepoID[it.RepoID]
		exCount := activeExByRepoID[it.RepoID]

		for _, target := range []*acc{globalAcc, deptAcc, grpAcc} {
			target.snap.TotalRepos++
			target.snap.ActiveRepos++
			if it.ArchBound {
				target.snap.ArchBoundRepos++
			}
			if it.CIConnected {
				target.snap.CIConnectedRepos++
			}
			switch it.Quadrant {
			case QuadrantExempt:
				target.snap.ExemptRepos++
			case QuadrantArchiveCandidate:
				target.snap.ArchiveCandidateRepos++
			case QuadrantBindRequired:
				target.snap.BindRequiredRepos++
			case QuadrantPendingRefresh:
				target.snap.PendingRefreshRepos++
			}
			target.snap.TotalBranches += it.BranchCount
			target.snap.StaleUnmergedBranches += it.StaleUnmergedCount
			target.snap.StaleMergedBranches += it.StaleMergedCount
			target.snap.ActiveExemptions += exCount
			if hasRep {
				target.snap.ComplianceReportCount++
				target.scoreSum += float64(rep.Score)
				if rep.Grade == "A" || rep.Grade == "B" {
					target.snap.ComplianceABCount++
				}
			}
		}
	}

	written := 0
	for _, b := range buckets {
		switch b.scopeType {
		case models.GovernanceScopeGlobal:
			b.snap.ArchivedRepos = archivedGlobal
		case models.GovernanceScopeDepartment:
			b.snap.ArchivedRepos = archivedByDept[b.scopeID]
		case models.GovernanceScopeManagedGroup:
			b.snap.ArchivedRepos = archivedByGroup[b.scopeID]
		}
		if b.snap.ComplianceReportCount > 0 {
			b.snap.ComplianceAvgScore = math.Round((b.scoreSum/float64(b.snap.ComplianceReportCount))*100) / 100
		}
		if err := s.govRepo.UpsertDailySnapshot(ctx, &b.snap); err != nil {
			return written, 0, err
		}
		written++
	}

	cleaned, cleanErr := s.govRepo.CleanupOldDailySnapshots(ctx, s.effectiveDailySnapshotRetentionDays())
	if cleanErr != nil {
		return written, 0, cleanErr
	}
	return written, cleaned, nil
}

// RunExemptionExpiryReminders 检查即将到期的合规豁免并向仓库 Owner、申请人、审批人发送幂等提醒
func (s *Service) RunExemptionExpiryReminders(ctx context.Context, now time.Time) (int, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	remindDays := append([]int(nil), s.effectiveExemptionRemindDays()...)
	sort.Ints(remindDays) // 从小到大排序（例如 3, 7），优先匹配最紧迫档期

	exemptions, err := s.govRepo.ListApprovedExemptions(ctx)
	if err != nil {
		return 0, err
	}
	if len(exemptions) == 0 {
		return 0, nil
	}

	// 记录每个 (repoID, checkKey) 最晚有效到期时间：若同规则已有更晚的续期/新豁免，旧记录不再提醒
	latestByRepoKey := make(map[string]time.Time)
	for _, ex := range exemptions {
		if !ex.ExpiresAt.After(now) {
			continue
		}
		k := fmt.Sprintf("%d:%s", ex.ManagedRepositoryID, ex.CheckKey)
		if prev, ok := latestByRepoKey[k]; !ok || ex.ExpiresAt.After(prev) {
			latestByRepoKey[k] = ex.ExpiresAt
		}
	}

	sentCount := 0
	for _, ex := range exemptions {
		if !ex.ExpiresAt.After(now) {
			continue
		}
		k := fmt.Sprintf("%d:%s", ex.ManagedRepositoryID, ex.CheckKey)
		if latest, ok := latestByRepoKey[k]; ok && ex.ExpiresAt.Before(latest) {
			continue
		}

		daysLeft := int(math.Ceil(ex.ExpiresAt.Sub(now).Hours() / 24.0))
		matchedTier := 0
		for _, tier := range remindDays {
			if tier > 0 && daysLeft <= tier {
				matchedTier = tier
				break
			}
		}
		if matchedTier == 0 {
			continue
		}

		repo, repoErr := s.managedRepo.FindByID(ctx, ex.ManagedRepositoryID)
		if repoErr != nil || repo == nil || repo.IsArchived {
			continue
		}

		recipients := make([]uint, 0, 3)
		seen := make(map[uint]bool, 3)
		addRecipient := func(uid uint) {
			if uid > 0 && !seen[uid] {
				seen[uid] = true
				recipients = append(recipients, uid)
			}
		}
		addRecipient(repo.OwnerID)
		addRecipient(ex.ApplicantID)
		if ex.ApproverID != nil {
			addRecipient(*ex.ApproverID)
		}

		severity := models.NotificationSeverityWarning
		if matchedTier <= 3 {
			severity = models.NotificationSeverityCritical
		}
		expDateStr := ex.ExpiresAt.Local().Format("2006-01-02")
		expKey := ex.ExpiresAt.UTC().Format("20060102")

		for _, uid := range recipients {
			dedupeKey := fmt.Sprintf("exemption_expiring:%d:%s:d%d:u%d", ex.ID, expKey, matchedTier, uid)
			_, created, sendErr := s.SendNotification(ctx, SendNotificationInput{
				RecipientID:  uid,
				Category:     models.NotificationCategoryExemptionExpiring,
				Severity:     severity,
				Title:        fmt.Sprintf("合规豁免将在 %d 天内到期：%s", daysLeft, repo.Name),
				Content:      fmt.Sprintf("仓库「%s」的规则 [%s] 豁免将于 %s 到期（剩余约 %d 天）。到期后合规巡检将自动恢复校验并可能判为不合规，请及时整改或联系管理员续期。", strings.TrimSpace(repo.Name), ex.CheckKey, expDateStr, daysLeft),
				LinkPath:     fmt.Sprintf("/managed-repos/compliance?repo_id=%d&exemption_id=%d", repo.ID, ex.ID),
				ResourceType: "compliance_exemption",
				ResourceID:   fmt.Sprintf("%d", ex.ID),
				DedupeKey:    dedupeKey,
			})
			if sendErr != nil {
				log.Printf("[ExemptionReminder] 发送通知失败 (exemption=%d, user=%d): %v", ex.ID, uid, sendErr)
				continue
			}
			if created {
				sentCount++
			}
		}
	}

	return sentCount, nil
}
