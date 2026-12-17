package governance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/utils"

	"gorm.io/datatypes"
)

type spyCleanupAuditor struct {
	mu      sync.Mutex
	repoIDs []uint
}

func (a *spyCleanupAuditor) AuditSingleRepoBranches(_ context.Context, repoID uint) error {
	a.mu.Lock()
	a.repoIDs = append(a.repoIDs, repoID)
	a.mu.Unlock()
	return nil
}

func TestIsProtectedBranchForCleanup_TableDriven(t *testing.T) {
	extra := []string{"prod/*", "staging"}
	cases := []struct {
		name        string
		branch      string
		defBranch   string
		isProtected bool
		wantBlock   bool
		wantReason  string
	}{
		{name: "protected flag blocks", branch: "feat/old", defBranch: "master", isProtected: true, wantBlock: true, wantReason: "protected"},
		{name: "default branch trunk blocks", branch: "trunk", defBranch: "trunk", isProtected: false, wantBlock: true, wantReason: "default_branch"},
		{name: "master blocks", branch: "master", defBranch: "main", isProtected: false, wantBlock: true, wantReason: "whitelist"},
		{name: "main blocks", branch: "main", defBranch: "master", isProtected: false, wantBlock: true, wantReason: "whitelist"},
		{name: "develop blocks", branch: "develop", defBranch: "master", isProtected: false, wantBlock: true, wantReason: "whitelist"},
		{name: "release wildcard blocks", branch: "release/v1.2", defBranch: "master", isProtected: false, wantBlock: true, wantReason: "whitelist"},
		{name: "hotfix nested blocks", branch: "hotfix/2026/fix", defBranch: "master", isProtected: false, wantBlock: true, wantReason: "whitelist"},
		{name: "extra whitelist blocks", branch: "prod/us-east", defBranch: "master", isProtected: false, wantBlock: true, wantReason: "whitelist"},
		{name: "merged feature allowed", branch: "feature/JIRA-123", defBranch: "master", isProtected: false, wantBlock: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			blocked, reason := IsProtectedBranchForCleanup(tc.branch, tc.defBranch, tc.isProtected, extra)
			if blocked != tc.wantBlock || reason != tc.wantReason {
				t.Fatalf("got (%v, %q), want (%v, %q)", blocked, reason, tc.wantBlock, tc.wantReason)
			}
		})
	}
}

func TestBranchCleanup_DryRunJobRetryAndRestore(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_branch_cleanup")
	store := repositories.NewStore(db)
	ctx := context.Background()

	grp := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "org/grp"}
	db.Create(&grp)
	db.Create(&models.ManagedRepository{ID: 401, ManagedGroupID: 1, Name: "app-a", DefaultBranch: "main", IsActive: true})

	oldTime := time.Now().UTC().Add(-20 * 24 * time.Hour)
	recentTime := time.Now().UTC().Add(-2 * 24 * time.Hour)
	monitors := []models.ManagedBranchMonitor{
		{ManagedRepositoryID: 401, BranchName: "feat/ok", LastCommitHash: "sha-ok", LastCommitTime: oldTime, LastAuthor: "u1", IsMerged: true, IsProtected: false, Status: "merged_stale"},
		{ManagedRepositoryID: 401, BranchName: "feat/flaky", LastCommitHash: "sha-flaky", LastCommitTime: oldTime, LastAuthor: "u2", IsMerged: true, IsProtected: false, Status: "merged_stale"},
		{ManagedRepositoryID: 401, BranchName: "feat/protected", LastCommitHash: "sha-p", LastCommitTime: oldTime, IsMerged: true, IsProtected: true, Status: "merged_stale"},
		{ManagedRepositoryID: 401, BranchName: "release/1.0", LastCommitHash: "sha-rel", LastCommitTime: oldTime, IsMerged: true, IsProtected: false, Status: "merged_stale"},
		{ManagedRepositoryID: 401, BranchName: "feat/recent", LastCommitHash: "sha-rec", LastCommitTime: recentTime, IsMerged: true, IsProtected: false, Status: "merged_stale"},
		{ManagedRepositoryID: 401, BranchName: "feat/unmerged", LastCommitHash: "sha-un", LastCommitTime: oldTime, IsMerged: false, IsProtected: false, Status: "unmerged_stale"},
	}
	for _, m := range monitors {
		if err := db.Create(&m).Error; err != nil {
			t.Fatalf("seed branch monitor failed: %v", err)
		}
	}

	var mu sync.Mutex
	failFlaky := true
	deletedBranches := []string{}
	restoredRefs := map[string]string{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/repository/branches/"):
			if strings.Contains(r.URL.Path, "flaky") && failFlaky {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"temp error"}`))
				return
			}
			deletedBranches = append(deletedBranches, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/branches"):
			restoredRefs[r.URL.Path] = "created"
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	cfg := &models.Config{
		CodeHub: models.CodeHubConfig{
			BaseURL:            server.URL,
			CreateBranchBody:   `{"branch_name":"{BRANCH_NAME}","ref":"{SOURCE_REF}"}`,
			RateLimitPerMinute: -1,
			RateLimitPerHour:   -1,
		},
		Governance: models.GovernanceConfig{
			BranchCleanupConcurrency: 2,
		},
	}
	ch := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	ch.SetRateLimiter(utils.NewRateLimiter(utils.RateLimiterOptions{PerMinute: -1, PerHour: -1}))
	auditor := &spyCleanupAuditor{}

	svc := NewService(store.Governance, store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, store.Approvals, ch, auditor, cfg, server.Client())
	svc.StartBackground(ctx)
	t.Cleanup(func() {
		svc.Stop()
		svc.Wait()
	})

	// 1. Dry-Run 精确只选中 feat/ok 与 feat/flaky
	dry, err := svc.DryRunBranchCleanup(ctx, BranchCleanupFilter{MinStaleDays: 7})
	if err != nil {
		t.Fatalf("DryRunBranchCleanup failed: %v", err)
	}
	if dry.TotalBranches != 2 || dry.ExcludedProtectedCount != 1 || dry.ExcludedWhitelistCount != 1 || dry.ExcludedRecentCount != 1 {
		t.Fatalf("unexpected dry run result: %+v", dry)
	}

	// 2. 未确认禁止启动
	if _, err := svc.CreateAndStartBranchCleanupJob(ctx, 1, "admin", CreateBranchCleanupJobInput{}); err == nil {
		t.Fatalf("expected error when confirm_execute=false")
	}

	// 3. 启动任务 -> 1 成功 1 失败 -> partial_failed
	job, err := svc.CreateAndStartBranchCleanupJob(ctx, 1, "admin", CreateBranchCleanupJobInput{
		BranchCleanupFilter: BranchCleanupFilter{MinStaleDays: 7},
		ConfirmExecute:      true,
	})
	if err != nil {
		t.Fatalf("CreateAndStartBranchCleanupJob failed: %v", err)
	}

	waitCleanupTerminal := func(id uint) *BranchCleanupJobDetail {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			det, gErr := svc.GetBranchCleanupJobDetail(ctx, id)
			if gErr == nil && det.Job.Status != models.BranchCleanupJobPending && det.Job.Status != models.BranchCleanupJobRunning {
				return det
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for cleanup job %d", id)
		return nil
	}

	det1 := waitCleanupTerminal(job.ID)
	if det1.Job.Status != models.BranchCleanupJobPartialFailed || det1.Job.SuccessCount != 1 || det1.Job.FailCount != 1 {
		t.Fatalf("expected partial_failed (1 ok, 1 fail), got %+v", det1.Job)
	}

	// 4. 修复远端后 Retry -> completed
	mu.Lock()
	failFlaky = false
	mu.Unlock()
	if _, err := svc.RetryBranchCleanupJob(ctx, job.ID); err != nil {
		t.Fatalf("RetryBranchCleanupJob failed: %v", err)
	}
	det2 := waitCleanupTerminal(job.ID)
	if det2.Job.Status != models.BranchCleanupJobCompleted || det2.Job.SuccessCount != 2 || det2.Job.FailCount != 0 {
		t.Fatalf("expected completed (2 ok), got %+v", det2.Job)
	}

	// 5. 按 commit_hash 恢复其中一条分支
	var targetItemID uint
	for _, it := range det2.Items {
		if it.BranchName == "feat/ok" {
			targetItemID = it.ID
			break
		}
	}
	restored, err := svc.RestoreCleanupBranchItem(ctx, targetItemID, 9)
	if err != nil {
		t.Fatalf("RestoreCleanupBranchItem failed: %v", err)
	}
	if restored.Status != models.BranchCleanupItemRestored || restored.RestoredAt == nil {
		t.Fatalf("expected restored item, got %+v", restored)
	}
}

func TestBranchClaims_NotifyClaimEscalationAndCandidate(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_branch_claims")
	store := repositories.NewStore(db)
	ctx := context.Background()

	leader := models.User{Username: "dept_leader", Email: "leader@example.com", Name: "DeptLeader", IsActive: true, Roles: datatypes.JSON(`["user"]`)}
	db.Create(&leader)
	leaderID := leader.ID
	dept := models.Department{ID: 10, Name: "平台部", LeaderID: &leaderID}
	db.Create(&dept)

	dev := models.User{Username: "alice", Email: "alice@example.com", Name: "Alice", IsActive: true, Roles: datatypes.JSON(`["user"]`), DepartmentID: &dept.ID}
	owner := models.User{Username: "repo_owner", Email: "owner@example.com", Name: "RepoOwner", IsActive: true, Roles: datatypes.JSON(`["user"]`), DepartmentID: &dept.ID}
	db.Create(&dev)
	db.Create(&owner)

	grp := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "org/grp"}
	db.Create(&grp)
	deptID := dept.ID
	db.Create(&models.ManagedRepository{ID: 601, ManagedGroupID: 1, Name: "core-api", OwnerID: owner.ID, DepartmentID: &deptID, IsActive: true})

	now := time.Now().UTC()
	stale40d := now.Add(-40 * 24 * time.Hour)
	stale400d := now.Add(-400 * 24 * time.Hour)

	db.Create(&models.ManagedBranchMonitor{
		ManagedRepositoryID: 601, BranchName: "feat/wip-alice", LastCommitHash: "h-a",
		LastCommitTime: stale40d, LastAuthor: "Alice", LastAuthorEmail: "alice@example.com", Status: "unmerged_stale",
	})
	db.Create(&models.ManagedBranchMonitor{
		ManagedRepositoryID: 601, BranchName: "feat/ancient", LastCommitHash: "h-old",
		LastCommitTime: stale400d, LastAuthor: "Ghost", LastAuthorEmail: "ghost@unknown.com", Status: "unmerged_stale",
	})

	svc := NewService(store.Governance, store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, store.Approvals, nil, nil, &models.Config{}, http.DefaultClient)

	// 1. 通知建单：匹配到 alice 邮箱并生成站内信
	msg, err := svc.NotifyBranchOwnerForRepo(ctx, 601, "feat/wip-alice", "Alice")
	if err != nil {
		t.Fatalf("NotifyBranchOwnerForRepo failed: %v", err)
	}
	if !strings.Contains(msg, "站内认领通知") {
		t.Fatalf("unexpected notify message: %s", msg)
	}
	claim, err := store.Governance.FindBranchClaimByRepoBranch(ctx, 601, "feat/wip-alice")
	if err != nil || claim.NotifiedUserID == nil || *claim.NotifiedUserID != dev.ID {
		t.Fatalf("expected claim notified to alice (%d), got %+v err=%v", dev.ID, claim, err)
	}

	// 2. 认领分支（设定昨日到期，模拟超期）
	yesterday := now.Add(-24 * time.Hour).Format("2006-01-02")
	_, claimed, err := svc.ClaimBranch(ctx, dev.ID, ClaimBranchInput{
		ClaimToken:       claim.ClaimToken,
		ExpectedAction:   "merge",
		ExpectedDeadline: yesterday,
		Reason:           "待评审合入",
	})
	if err != nil || claimed.Status != models.BranchClaimClaimed {
		t.Fatalf("ClaimBranch failed: %+v err=%v", claimed, err)
	}
	// 清空 last_notified_at 以验证超期一级升级
	db.Model(&models.BranchClaim{}).Where("id = ?", claimed.ID).Update("last_notified_at", nil)

	// 3. 每日巡检推进生命周期：Level 1 升级 + feat/ancient 自动进入 cleanup_candidate
	resolved1, escalated1, cand1, err := svc.ProcessBranchClaimLifecycle(ctx, now)
	if err != nil {
		t.Fatalf("ProcessBranchClaimLifecycle failed: %v", err)
	}
	if resolved1 != 0 || escalated1 != 1 || cand1 != 1 {
		t.Fatalf("unexpected lifecycle counts: resolved=%d escalated=%d cand=%d", resolved1, escalated1, cand1)
	}

	// 冷却期内重跑不再升级
	_, escalatedCooldown, _, _ := svc.ProcessBranchClaimLifecycle(ctx, now.Add(2*time.Hour))
	if escalatedCooldown != 0 {
		t.Fatalf("expected 0 escalations within cooldown, got %d", escalatedCooldown)
	}

	// 冷却期后重跑升级到 Level 2（通知部门负责人 leader）
	_, escalated2, _, _ := svc.ProcessBranchClaimLifecycle(ctx, now.Add(80*time.Hour))
	if escalated2 != 1 {
		t.Fatalf("expected 1 level-2 escalation after cooldown, got %d", escalated2)
	}
	var leaderNotif int64
	db.Model(&models.Notification{}).Where("recipient_id = ? AND category = ?", leader.ID, models.NotificationCategoryBranchOverdue).Count(&leaderNotif)
	if leaderNotif != 1 {
		t.Fatalf("expected 1 escalation notification for dept leader, got %d", leaderNotif)
	}

	// 4. 分支从监控表移除后，自动置为 resolved
	db.Where("managed_repository_id = ? AND branch_name = ?", 601, "feat/wip-alice").Delete(&models.ManagedBranchMonitor{})
	resolvedAfter, _, _, _ := svc.ProcessBranchClaimLifecycle(ctx, now.Add(81*time.Hour))
	if resolvedAfter != 1 {
		t.Fatalf("expected 1 resolved after branch removed, got %d", resolvedAfter)
	}
}
