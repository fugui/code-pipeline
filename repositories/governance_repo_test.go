package repositories

import (
	"context"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"

	"gorm.io/datatypes"
)

func TestGormGovernanceRepository_SnapshotsAndCleanup(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_repo_snap")
	repo := NewGormGovernanceRepository(db)
	ctx := context.Background()

	today := time.Now().UTC().Format("2006-01-02")
	oldDate := time.Now().UTC().AddDate(0, 0, -200).Format("2006-01-02")

	if err := repo.UpsertDailySnapshot(ctx, &models.GovernanceDailySnapshot{
		SnapshotDate:       oldDate,
		ScopeType:          models.GovernanceScopeGlobal,
		ScopeID:            0,
		ScopeName:          "全局",
		TotalRepos:         10,
		ComplianceAvgScore: 50,
	}); err != nil {
		t.Fatalf("upsert old snap failed: %v", err)
	}

	if err := repo.UpsertDailySnapshot(ctx, &models.GovernanceDailySnapshot{
		SnapshotDate:          today,
		ScopeType:             models.GovernanceScopeDepartment,
		ScopeID:               101,
		ScopeName:             "研发一部",
		TotalRepos:            20,
		ArchBoundRepos:        10,
		ComplianceReportCount: 15,
		ComplianceAvgScore:    72.5,
		ComplianceABCount:     9,
	}); err != nil {
		t.Fatalf("upsert dept snap failed: %v", err)
	}
	// 同日覆盖更新
	if err := repo.UpsertDailySnapshot(ctx, &models.GovernanceDailySnapshot{
		SnapshotDate:          today,
		ScopeType:             models.GovernanceScopeDepartment,
		ScopeID:               101,
		ScopeName:             "研发一部",
		TotalRepos:            22,
		ArchBoundRepos:        12,
		ComplianceReportCount: 20,
		ComplianceAvgScore:    81.0,
		ComplianceABCount:     16,
	}); err != nil {
		t.Fatalf("upsert update dept snap failed: %v", err)
	}

	snaps, err := repo.ListDailySnapshots(ctx, models.GovernanceScopeDepartment, 101, "")
	if err != nil || len(snaps) != 1 || snaps[0].TotalRepos != 22 || snaps[0].ComplianceAvgScore != 81.0 {
		t.Fatalf("unexpected snaps: %+v err=%v", snaps, err)
	}

	latestMap, err := repo.FindLatestSnapshotOnOrBefore(ctx, models.GovernanceScopeDepartment, today)
	if err != nil || latestMap[101].ArchBoundRepos != 12 {
		t.Fatalf("unexpected FindLatestSnapshotOnOrBefore: %+v err=%v", latestMap, err)
	}

	deleted, err := repo.CleanupOldDailySnapshots(ctx, 180)
	if err != nil || deleted != 1 {
		t.Fatalf("expected 1 old snapshot cleaned up, got %d err=%v", deleted, err)
	}
}

func TestGormGovernanceRepository_NotificationsIdempotencyAndReadIsolation(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_repo_notif")
	repo := NewGormGovernanceRepository(db)
	ctx := context.Background()

	dk := "exemption:10:20261224:d7:u1"
	n1 := &models.Notification{
		RecipientID: 1,
		Category:    models.NotificationCategoryExemptionExpiring,
		Severity:    models.NotificationSeverityWarning,
		Title:       "豁免即将到期",
		Content:     "仓库 A 豁免将于 7 天后到期",
		DedupeKey:   &dk,
	}
	created, err := repo.CreateNotification(ctx, n1)
	if err != nil || !created || n1.ID == 0 {
		t.Fatalf("expected created=true, got %v id=%d err=%v", created, n1.ID, err)
	}

	// 相同 DedupeKey 不应重复落库
	nDup := &models.Notification{
		RecipientID: 1,
		Category:    models.NotificationCategoryExemptionExpiring,
		Title:       "重复提醒",
		Content:     "不应写入",
		DedupeKey:   &dk,
	}
	createdDup, err := repo.CreateNotification(ctx, nDup)
	if err != nil || createdDup {
		t.Fatalf("expected duplicate dedupe_key ignored, got created=%v err=%v", createdDup, err)
	}

	// 无 DedupeKey 允许连续创建
	n2 := &models.Notification{
		RecipientID: 1,
		Category:    models.NotificationCategoryBranchClaim,
		Title:       "分支待认领",
		Content:     "请认领 feature/x",
	}
	created2, err := repo.CreateNotification(ctx, n2)
	if err != nil || !created2 {
		t.Fatalf("expected created2=true, got %v err=%v", created2, err)
	}

	unread, err := repo.CountUnreadNotifications(ctx, 1)
	if err != nil || unread != 2 {
		t.Fatalf("expected 2 unread, got %d err=%v", unread, err)
	}

	// 跨用户标已读必须隔离拒绝
	if _, err := repo.MarkNotificationRead(ctx, 999, n1.ID, time.Now()); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound for wrong recipient, got %v", err)
	}

	if _, err := repo.MarkNotificationRead(ctx, 1, n1.ID, time.Now()); err != nil {
		t.Fatalf("MarkNotificationRead failed: %v", err)
	}
	items, total, err := repo.ListNotifications(ctx, NotificationFilter{RecipientID: 1, UnreadOnly: true, Page: 1, PageSize: 25})
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != n2.ID {
		t.Fatalf("unexpected unread list: %+v total=%d err=%v", items, total, err)
	}

	updatedCount, err := repo.MarkAllNotificationsRead(ctx, 1, time.Now())
	if err != nil || updatedCount != 1 {
		t.Fatalf("expected 1 updated on MarkAllNotificationsRead, got %d err=%v", updatedCount, err)
	}
}

func TestGormGovernanceRepository_CleanupJobsAndBranchClaims(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_repo_jobs_claims")
	repo := NewGormGovernanceRepository(db)
	ctx := context.Background()

	job := &models.BranchCleanupJob{
		OperatorID:     1,
		OperatorName:   "admin",
		Status:         models.BranchCleanupJobRunning,
		FilterSnapshot: datatypes.JSON(`{"min_stale_days":7}`),
		TotalBranches:  2,
	}
	items := []models.BranchCleanupItem{
		{ManagedRepositoryID: 10, RepoName: "r1", BranchName: "feat/a", CommitHash: "abc1", LastCommitTime: time.Now().Add(-10 * 24 * time.Hour), Status: models.BranchCleanupItemDeleted},
		{ManagedRepositoryID: 10, RepoName: "r1", BranchName: "feat/b", CommitHash: "abc2", LastCommitTime: time.Now().Add(-12 * 24 * time.Hour), Status: models.BranchCleanupItemPending},
	}
	if err := repo.CreateCleanupJob(ctx, job, items); err != nil {
		t.Fatalf("CreateCleanupJob failed: %v", err)
	}
	sum, err := repo.SumCleanedBranches(ctx)
	if err != nil || sum != 1 {
		t.Fatalf("expected SumCleanedBranches=1, got %d err=%v", sum, err)
	}
	cancelled, err := repo.CancelActiveCleanupJobs(ctx, "server shutdown")
	if err != nil || cancelled != 1 {
		t.Fatalf("expected 1 cancelled job, got %d err=%v", cancelled, err)
	}

	claim := &models.BranchClaim{
		ManagedRepositoryID: 10,
		RepoName:            "r1",
		BranchName:          "feat/unmerged-1",
		ClaimToken:          "tok-1",
		LastCommitHash:      "deadbeef",
		LastCommitTime:      time.Now().Add(-40 * 24 * time.Hour),
		LastAuthor:          "alice",
		LastAuthorEmail:     "alice@example.com",
		Status:              models.BranchClaimUnclaimed,
	}
	created, err := repo.UpsertBranchClaim(ctx, claim)
	if err != nil || !created {
		t.Fatalf("expected claim created, got %v err=%v", created, err)
	}
	gotByTok, err := repo.FindBranchClaimByToken(ctx, "tok-1")
	if err != nil || gotByTok.BranchName != "feat/unmerged-1" {
		t.Fatalf("unexpected FindBranchClaimByToken: %+v err=%v", gotByTok, err)
	}
}
