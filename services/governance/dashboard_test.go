package governance

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
)

func TestDashboard_LeaderboardTrendsProgressAndWeeklyReportSSOT(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_dashboard_ssot")
	store := repositories.NewStore(db)
	ctx := context.Background()

	deptA := models.Department{ID: 11, Name: "基础平台部"}
	db.Create(&deptA)
	grp := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "org/grp"}
	db.Create(&grp)

	now := time.Now().UTC()
	deptAID := deptA.ID

	// 仓1（归属 deptA，已绑定架构，score=92 Grade A，10分支中2僵死）
	db.Create(&models.ManagedRepository{
		ID: 701, ManagedGroupID: 1, Name: "svc-one", DepartmentID: &deptAID,
		SSHURL:      "git@git.example.com:org/grp/svc-one.git",
		BranchCount: 10, StaleUnmergedCount: 1, StaleMergedCount: 1, LastCommitTime: &now, IsActive: true,
	})
	// 仓3（归属 deptA，命中“公共, 文档”豁免标签，未绑架构，不应拉低 deptA 的架构绑定率）
	db.Create(&models.ManagedRepository{
		ID: 703, ManagedGroupID: 1, Name: "common-docs", DepartmentID: &deptAID,
		Tags:        "公共, 文档",
		BranchCount: 2, LastCommitTime: &now, IsActive: true,
	})
	br1 := models.Repository{ID: 3001, Name: "svc-one", ProjectID: "701", URL: "git@git.example.com:org/grp/svc-one.git"}
	db.Create(&br1)
	br1ID := br1.ID
	db.Create(&models.Subsystem{ID: 6001, Identifier: "mod-1", NameCn: "模块一", Type: "module", RepoID: &br1ID})
	db.Create(&models.RepoComplianceReport{
		ManagedRepositoryID: 701, BaselineID: 1, Score: 92, Grade: "A", IsLatest: true,
		SnapshotDate: now.Format("2006-01-02"), AuditedAt: now,
	})

	// 仓2（无部门，未绑定架构，score=60 Grade C，4分支中2僵死）
	db.Create(&models.ManagedRepository{
		ID: 702, ManagedGroupID: 1, Name: "orphan-svc",
		BranchCount: 4, StaleUnmergedCount: 2, StaleMergedCount: 0, LastCommitTime: &now, IsActive: true,
	})
	db.Create(&models.RepoComplianceReport{
		ManagedRepositoryID: 702, BaselineID: 1, Score: 60, Grade: "C", IsLatest: true,
		SnapshotDate: now.Format("2006-01-02"), AuditedAt: now,
	})

	// 写入 8 天前 deptA 快照用于核验周环比（绑定率 50% -> 100%, delta=+50）
	prevDate := now.AddDate(0, 0, -8).Format("2006-01-02")
	db.Create(&models.GovernanceDailySnapshot{
		SnapshotDate: prevDate, ScopeType: models.GovernanceScopeDepartment, ScopeID: deptA.ID, ScopeName: "基础平台部",
		TotalRepos: 2, ArchBoundRepos: 1, TotalBranches: 10, StaleUnmergedBranches: 2, StaleMergedBranches: 2,
		ComplianceReportCount: 2, ComplianceAvgScore: 80.0, ComplianceABCount: 1,
	})
	db.Create(&models.GovernanceDailySnapshot{
		SnapshotDate: now.Format("2006-01-02"), ScopeType: models.GovernanceScopeGlobal, ScopeID: 0, ScopeName: "全域",
		TotalRepos: 2, ArchBoundRepos: 1, TotalBranches: 14, StaleUnmergedBranches: 3, StaleMergedBranches: 1,
		ComplianceReportCount: 2, ComplianceAvgScore: 76.0, ComplianceABCount: 1,
	})

	svc := NewService(store.Governance, store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, store.Approvals, nil, nil, &models.Config{}, http.DefaultClient)

	lb, err := svc.GetLeaderboard(ctx, models.GovernanceScopeDepartment, "compliance_avg_score", "desc")
	if err != nil {
		t.Fatalf("GetLeaderboard failed: %v", err)
	}
	if lb.UnassignedDeptRepos != 1 || len(lb.Items) != 2 {
		t.Fatalf("expected UnassignedDeptRepos=1 and 2 rows, got %+v", lb)
	}

	first := lb.Items[0]
	if first.ScopeID != deptA.ID || first.TotalRepos != 2 || first.ExemptRepos != 1 || first.ArchBindRatePct != 100 || first.ComplianceAvgScore != 92 || first.GradeABRatePct != 100 {
		t.Fatalf("unexpected deptA metrics: %+v", first)
	}
	if first.StaleBranches != 2 || first.TotalBranches != 12 || first.StaleBranchRatePct != 16.67 {
		t.Fatalf("unexpected deptA stale branch metrics: %+v", first)
	}
	if first.ArchBindRateDelta == nil || *first.ArchBindRateDelta != 50 || first.ComplianceScoreDelta == nil || *first.ComplianceScoreDelta != 12 {
		t.Fatalf("unexpected deptA deltas: %+v", first)
	}

	second := lb.Items[1]
	if second.ScopeID != 0 || second.ScopeName != "未归属部门" || second.ArchBindRateDelta != nil {
		t.Fatalf("unexpected unassigned bucket (should have nil delta): %+v", second)
	}

	// 验证趋势曲线同样从分母中扣除豁免仓（1 / (2 - 1) = 100%）
	db.Model(&models.GovernanceDailySnapshot{}).
		Where("scope_type = ? AND scope_id = ?", models.GovernanceScopeGlobal, 0).
		Update("exempt_repos", 1)
	trends, err := svc.GetGovernanceTrends(ctx, models.GovernanceScopeGlobal, 0, 30)
	if err != nil || len(trends.Points) != 1 || trends.Points[0].ComplianceAvgScore != 76.0 || trends.Points[0].ArchBindRatePct != 100 {
		t.Fatalf("unexpected trends: %+v err=%v", trends, err)
	}

	prog, err := svc.GetGovernanceProgress(ctx)
	if err != nil {
		t.Fatalf("GetGovernanceProgress failed: %v", err)
	}
	if prog.TotalActiveRepos != 3 || prog.ExemptRepos != 1 || prog.BindRequiredRepos != 1 || prog.TotalStaleUnmerged != 3 || prog.TotalStaleMerged != 1 {
		t.Fatalf("unexpected progress: %+v", prog)
	}

	rep, err := svc.BuildWeeklyReport(ctx)
	if err != nil {
		t.Fatalf("BuildWeeklyReport failed: %v", err)
	}
	if !strings.Contains(rep.Markdown, "基础平台部") || !strings.Contains(rep.Markdown, "未归属部门") || !strings.Contains(rep.Markdown, "豁免仓数") {
		t.Fatalf("unexpected weekly markdown:\n%s", rep.Markdown)
	}

	csvBytes, err := svc.ExportWeeklyReportCSV(ctx)
	if err != nil {
		t.Fatalf("ExportWeeklyReportCSV failed: %v", err)
	}
	if !strings.Contains(string(csvBytes), "基础平台部") || !strings.Contains(string(csvBytes), "+50.00") || !strings.Contains(string(csvBytes), "豁免仓数") {
		t.Fatalf("unexpected weekly CSV:\n%s", string(csvBytes))
	}
}
