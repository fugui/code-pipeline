package governance

import (
	"context"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
)

func TestFirstNonEmptyRepoURL(t *testing.T) {
	if got := firstNonEmptyRepoURL(" https://git.example.com/a/b ", "git@git.example.com:a/b.git"); got != "https://git.example.com/a/b" {
		t.Fatalf("expected HTTPURL preferred, got %q", got)
	}
	if got := firstNonEmptyRepoURL("  ", "git@git.example.com:a/b.git"); got != "git@git.example.com:a/b.git" {
		t.Fatalf("expected SSHURL fallback, got %q", got)
	}
	if got := firstNonEmptyRepoURL("", ""); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
}

func TestGovernanceAndDashboardRepoURLEnrichment(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_repo_url_enrichment")
	store := repositories.NewStore(db)
	ctx := context.Background()

	grp := models.ManagedGroup{ID: 1, Name: "infra", Path: "infra", FullPath: "org/infra"}
	if err := db.Create(&grp).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	now := time.Now().UTC()
	staleTime := now.AddDate(0, 0, -120)

	repoHTTP := models.ManagedRepository{
		ID: 801, ManagedGroupID: 1, Name: "alpha",
		HTTPURL:            "https://git.example.com/org/infra/alpha.git",
		SSHURL:             "git@git.example.com:org/infra/alpha.git",
		DefaultBranch:      "master",
		BranchCount:        3,
		StaleUnmergedCount: 2,
		StaleMergedCount:   1,
		LastCommitTime:     &now,
		IsActive:           true,
	}
	repoSSH := models.ManagedRepository{
		ID: 802, ManagedGroupID: 1, Name: "beta",
		SSHURL:             "git@git.example.com:org/infra/beta.git",
		DefaultBranch:      "master",
		BranchCount:        2,
		StaleUnmergedCount: 1,
		LastCommitTime:     &now,
		IsActive:           true,
	}
	if err := db.Create(&repoHTTP).Error; err != nil {
		t.Fatalf("seed repoHTTP: %v", err)
	}
	if err := db.Create(&repoSSH).Error; err != nil {
		t.Fatalf("seed repoSSH: %v", err)
	}

	if err := db.Create(&models.ManagedBranchMonitor{
		ManagedRepositoryID: 801,
		BranchName:          "feature/old-merged",
		LastCommitHash:      "abcdef123456",
		LastCommitTime:      staleTime,
		IsMerged:            true,
		IsProtected:         false,
		Status:              "merged_stale",
	}).Error; err != nil {
		t.Fatalf("seed branch monitor: %v", err)
	}

	job := models.BranchCleanupJob{Status: models.BranchCleanupJobCompleted, TotalBranches: 1}
	if err := db.Create(&job).Error; err != nil {
		t.Fatalf("seed cleanup job: %v", err)
	}
	if err := db.Create(&models.BranchCleanupItem{
		JobID:               job.ID,
		ManagedRepositoryID: 802,
		RepoName:            "beta",
		BranchName:          "feature/done",
		Status:              models.BranchCleanupItemDeleted,
		LastCommitTime:      staleTime,
	}).Error; err != nil {
		t.Fatalf("seed cleanup item: %v", err)
	}
	if err := db.Create(&models.BranchClaim{
		ManagedRepositoryID: 801,
		RepoName:            "alpha",
		BranchName:          "feature/unmerged",
		ClaimToken:          "tok-801",
		LastCommitTime:      staleTime,
		Status:              models.BranchClaimUnclaimed,
	}).Error; err != nil {
		t.Fatalf("seed branch claim: %v", err)
	}
	if err := db.Create(&models.ExecutionReport{
		TaskID:    "t-fail-1",
		RepoName:  "alpha",
		RepoURL:   "https://git.example.com/org/infra/alpha.git",
		Status:    "failed",
		CreatedAt: now,
	}).Error; err != nil {
		t.Fatalf("seed execution report: %v", err)
	}

	svc := NewService(store.Governance, store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, store.Approvals, nil, nil, &models.Config{}, nil)

	// 1. 四象限评估返回 HTTPURL 与 SSHURL
	evalRes, err := svc.EvaluateQuadrants(ctx, QuadrantFilter{})
	if err != nil {
		t.Fatalf("EvaluateQuadrants: %v", err)
	}
	byID := make(map[uint]QuadrantRepoItem, len(evalRes.Items))
	for _, it := range evalRes.Items {
		byID[it.RepoID] = it
	}
	if byID[801].HTTPURL != repoHTTP.HTTPURL || byID[801].SSHURL != repoHTTP.SSHURL {
		t.Fatalf("expected URLs on quadrant item 801, got %+v", byID[801])
	}
	if byID[802].SSHURL != repoSSH.SSHURL {
		t.Fatalf("expected SSHURL on quadrant item 802, got %+v", byID[802])
	}

	// 2. 排行榜 managed_group 返回 SampleRepoURL
	lb, err := svc.GetLeaderboard(ctx, "managed_group", "total_repos", "desc")
	if err != nil {
		t.Fatalf("GetLeaderboard: %v", err)
	}
	if len(lb.Items) != 1 || lb.Items[0].SampleRepoURL == "" {
		t.Fatalf("expected managed_group leaderboard SampleRepoURL populated, got %+v", lb.Items)
	}

	// 3. DryRunBranchCleanup 返回 RepoURL
	dry, err := svc.DryRunBranchCleanup(ctx, BranchCleanupFilter{MinStaleDays: 30})
	if err != nil {
		t.Fatalf("DryRunBranchCleanup: %v", err)
	}
	if len(dry.Candidates) != 1 || dry.Candidates[0].RepoURL != repoHTTP.HTTPURL {
		t.Fatalf("expected cleanup candidate RepoURL=%q, got %+v", repoHTTP.HTTPURL, dry.Candidates)
	}

	// 4. GetBranchCleanupJobDetail 回填 RepoURL（HTTP 缺失回退 SSH）
	detail, err := svc.GetBranchCleanupJobDetail(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetBranchCleanupJobDetail: %v", err)
	}
	if len(detail.Items) != 1 || detail.Items[0].RepoURL != repoSSH.SSHURL {
		t.Fatalf("expected cleanup item RepoURL=%q, got %+v", repoSSH.SSHURL, detail.Items)
	}

	// 5. ListBranchClaims 回填 RepoURL
	claims, err := svc.ListBranchClaims(ctx, BranchClaimListInput{})
	if err != nil {
		t.Fatalf("ListBranchClaims: %v", err)
	}
	if len(claims) != 1 || claims[0].RepoURL != repoHTTP.HTTPURL {
		t.Fatalf("expected branch claim RepoURL=%q, got %+v", repoHTTP.HTTPURL, claims)
	}

	// 6. ListStaleTop5 SQL 返回 http_url / ssh_url
	top5, err := store.ManagedRepos.ListStaleTop5(ctx)
	if err != nil {
		t.Fatalf("ListStaleTop5: %v", err)
	}
	if len(top5) < 2 || top5[0].HTTPURL != repoHTTP.HTTPURL || top5[1].SSHURL != repoSSH.SSHURL {
		t.Fatalf("expected stale top5 URLs populated, got %+v", top5)
	}

	// 7. GetExecutionDashboardData SQL 返回 TopFailedRepos.RepoURL
	dash, err := store.MrExec.GetExecutionDashboardData(ctx)
	if err != nil {
		t.Fatalf("GetExecutionDashboardData: %v", err)
	}
	if len(dash.TopFailedRepos) != 1 || dash.TopFailedRepos[0].RepoURL != repoHTTP.HTTPURL {
		t.Fatalf("expected TopFailedRepos RepoURL=%q, got %+v", repoHTTP.HTTPURL, dash.TopFailedRepos)
	}
}
