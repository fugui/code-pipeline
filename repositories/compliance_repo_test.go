package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"

	"gorm.io/datatypes"
)

func TestComplianceRepo_DailySnapshotOverwriteAndHistory(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_repo_snap", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	repo := NewGormComplianceRepository(db)
	ctx := context.Background()

	baseline := models.ComplianceBaseline{
		Name:      "通用合规基线",
		IsDefault: true,
		Rules:     datatypes.JSON(`[]`),
		GroupIDs:  datatypes.JSON(`[]`),
	}
	if err := db.Create(&baseline).Error; err != nil {
		t.Fatalf("failed seeding baseline: %v", err)
	}

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	if err := db.Create(&mg).Error; err != nil {
		t.Fatalf("failed seeding managed group: %v", err)
	}

	repo1 := models.ManagedRepository{
		ID:             101,
		ManagedGroupID: 1,
		Name:           "repo-alpha",
		SSHURL:         "git@example.com:grp/repo-alpha.git",
		IsActive:       true,
	}
	repo2 := models.ManagedRepository{
		ID:             102,
		ManagedGroupID: 1,
		Name:           "repo-beta",
		SSHURL:         "git@example.com:grp/repo-beta.git",
		IsActive:       true,
	}
	if err := db.Create(&repo1).Error; err != nil {
		t.Fatalf("failed seeding repo1: %v", err)
	}
	if err := db.Create(&repo2).Error; err != nil {
		t.Fatalf("failed seeding repo2: %v", err)
	}

	now := time.Now().UTC()
	dayOld := now.AddDate(0, 0, -100)
	dayYesterday := now.AddDate(0, 0, -1)
	dayToday := now

	// 1. 超过 90 天的旧快照（-100天）
	oldReport := &models.RepoComplianceReport{
		ManagedRepositoryID: 101,
		BaselineID:          baseline.ID,
		Score:               40,
		Grade:               "D",
		TotalChecks:         1,
		FailedChecks:        1,
		SnapshotDate:        dayOld.Format("2006-01-02"),
		Details:             datatypes.JSON(`[]`),
		AuditedAt:           dayOld,
		CreatedAt:           dayOld,
	}
	if err := repo.ReplaceRepoReport(ctx, 101, oldReport); err != nil {
		t.Fatalf("ReplaceRepoReport old failed: %v", err)
	}

	// 2. 昨日快照（-1天）
	yesterdayReport := &models.RepoComplianceReport{
		ManagedRepositoryID: 101,
		BaselineID:          baseline.ID,
		Score:               60,
		Grade:               "C",
		TotalChecks:         1,
		FailedChecks:        1,
		SnapshotDate:        dayYesterday.Format("2006-01-02"),
		Details:             datatypes.JSON(`[]`),
		AuditedAt:           dayYesterday,
		CreatedAt:           dayYesterday,
	}
	if err := repo.ReplaceRepoReport(ctx, 101, yesterdayReport); err != nil {
		t.Fatalf("ReplaceRepoReport yesterday failed: %v", err)
	}

	// 3. 今日第一次巡检
	todayFirst := &models.RepoComplianceReport{
		ManagedRepositoryID: 101,
		BaselineID:          baseline.ID,
		Score:               75,
		Grade:               "B",
		TotalChecks:         2,
		PassedChecks:        1,
		FailedChecks:        0,
		UnknownChecks:       1,
		SnapshotDate:        dayToday.Format("2006-01-02"),
		Details:             datatypes.JSON(`[]`),
		AuditedAt:           dayToday.Add(-1 * time.Hour),
		CreatedAt:           dayToday.Add(-1 * time.Hour),
	}
	if err := repo.ReplaceRepoReport(ctx, 101, todayFirst); err != nil {
		t.Fatalf("ReplaceRepoReport today first failed: %v", err)
	}

	// 4. 今日第二次巡检（同日应覆盖更新，不新增重复行）
	todaySecond := &models.RepoComplianceReport{
		ManagedRepositoryID: 101,
		BaselineID:          baseline.ID,
		Score:               95,
		Grade:               "A",
		TotalChecks:         2,
		PassedChecks:        2,
		FailedChecks:        0,
		UnknownChecks:       0,
		SnapshotDate:        dayToday.Format("2006-01-02"),
		Details:             datatypes.JSON(`[]`),
		AuditedAt:           dayToday,
		CreatedAt:           dayToday,
	}
	if err := repo.ReplaceRepoReport(ctx, 101, todaySecond); err != nil {
		t.Fatalf("ReplaceRepoReport today second failed: %v", err)
	}

	// 5. 第二个仓库今日快照
	repo2Today := &models.RepoComplianceReport{
		ManagedRepositoryID: 102,
		BaselineID:          baseline.ID,
		Score:               50,
		Grade:               "C",
		TotalChecks:         1,
		FailedChecks:        1,
		SnapshotDate:        dayToday.Format("2006-01-02"),
		Details:             datatypes.JSON(`[]`),
		AuditedAt:           dayToday,
		CreatedAt:           dayToday,
	}
	if err := repo.ReplaceRepoReport(ctx, 102, repo2Today); err != nil {
		t.Fatalf("ReplaceRepoReport repo2 failed: %v", err)
	}

	// 验证总记录数应为 3（repo1: old + yesterday + today；无重复 today）
	var repo1Count int64
	db.Model(&models.RepoComplianceReport{}).Where("managed_repository_id = ?", 101).Count(&repo1Count)
	if repo1Count != 3 {
		t.Fatalf("expected 3 snapshot rows for repo 101 (old, yesterday, overwritten today), got %d", repo1Count)
	}

	var latestCount int64
	db.Model(&models.RepoComplianceReport{}).Where("managed_repository_id = ? AND is_latest = ?", 101, true).Count(&latestCount)
	if latestCount != 1 {
		t.Fatalf("expected exactly 1 is_latest=true row for repo 101, got %d", latestCount)
	}

	latest, err := repo.FindLatestReportByRepoID(ctx, 101)
	if err != nil {
		t.Fatalf("FindLatestReportByRepoID failed: %v", err)
	}
	if latest.Score != 95 || latest.Grade != "A" {
		t.Fatalf("expected latest score=95 grade=A, got score=%d grade=%s", latest.Score, latest.Grade)
	}

	// 验证大盘聚合统计仅统计 is_latest=true（repo1: 95/A, repo2: 50/C）
	stats, err := repo.GetComplianceDashboardStats(ctx)
	if err != nil {
		t.Fatalf("GetComplianceDashboardStats failed: %v", err)
	}
	if stats.TotalReports != 2 || stats.GradeA != 1 || stats.GradeC != 1 || stats.GradeD != 0 {
		t.Fatalf("dashboard stats polluted by historical snapshots: %+v", stats)
	}

	bottom5, err := repo.ListComplianceBottom5(ctx)
	if err != nil {
		t.Fatalf("ListComplianceBottom5 failed: %v", err)
	}
	if len(bottom5) != 2 || bottom5[0].RepoID != 102 || bottom5[1].RepoID != 101 {
		t.Fatalf("unexpected bottom5 (polluted by history?): %+v", bottom5)
	}

	// 验证近 90 天历史趋势按日期升序，且过滤掉 100 天前快照
	history, err := repo.ListHistoryByRepoID(ctx, 101, 90)
	if err != nil {
		t.Fatalf("ListHistoryByRepoID failed: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("expected 2 history snapshots within 90 days, got %d", len(history))
	}
	if history[0].SnapshotDate != dayYesterday.Format("2006-01-02") || history[1].SnapshotDate != dayToday.Format("2006-01-02") {
		t.Fatalf("unexpected history dates order: %s, %s", history[0].SnapshotDate, history[1].SnapshotDate)
	}
}

func TestComplianceRepo_ListLatestReportsFilteringAndPagination(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_repo_list", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	repo := NewGormComplianceRepository(db)
	ctx := context.Background()

	baseline := models.ComplianceBaseline{Name: "默认基线", IsDefault: true, Rules: datatypes.JSON(`[]`), GroupIDs: datatypes.JSON(`[]`)}
	db.Create(&baseline)
	mg := models.ManagedGroup{ID: 1, Name: "g", Path: "g", FullPath: "g"}
	db.Create(&mg)

	dep1, dep2 := uint(11), uint(12)
	sub1, sub2 := uint(21), uint(22)

	db.Create(&models.ManagedRepository{ID: 201, ManagedGroupID: 1, Name: "r1", SSHURL: "s1", DepartmentID: &dep1, SubsystemID: &sub1, IsActive: true})
	db.Create(&models.ManagedRepository{ID: 202, ManagedGroupID: 1, Name: "r2", SSHURL: "s2", DepartmentID: &dep1, SubsystemID: &sub2, IsActive: true})
	db.Create(&models.ManagedRepository{ID: 203, ManagedGroupID: 1, Name: "r3-hidden", SSHURL: "s3", DepartmentID: &dep1, SubsystemID: &sub1, IsActive: true, IsHidden: true})
	db.Create(&models.ManagedRepository{ID: 204, ManagedGroupID: 1, Name: "r4", SSHURL: "s4", DepartmentID: &dep2, SubsystemID: &sub2, IsActive: true})

	failDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{CheckKey: "disable_merge_by_self", Status: models.ComplianceStatusFailed, Passed: false},
		{CheckKey: "has_owner", Status: models.ComplianceStatusPassed, Passed: true},
	})
	passDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{CheckKey: "disable_merge_by_self", Status: models.ComplianceStatusPassed, Passed: true},
	})

	now := time.Now().UTC()
	// r1 昨日失败，今日改为通过（确保 failed_key 不误匹配昨日快照）
	_ = repo.ReplaceRepoReport(ctx, 201, &models.RepoComplianceReport{
		ManagedRepositoryID: 201, BaselineID: baseline.ID, Score: 40, Grade: "D",
		SnapshotDate: now.AddDate(0, 0, -1).Format("2006-01-02"), Details: datatypes.JSON(failDetails), AuditedAt: now.AddDate(0, 0, -1),
	})
	_ = repo.ReplaceRepoReport(ctx, 201, &models.RepoComplianceReport{
		ManagedRepositoryID: 201, BaselineID: baseline.ID, Score: 95, Grade: "A",
		SnapshotDate: now.Format("2006-01-02"), Details: datatypes.JSON(passDetails), AuditedAt: now,
	})
	_ = repo.ReplaceRepoReport(ctx, 202, &models.RepoComplianceReport{
		ManagedRepositoryID: 202, BaselineID: baseline.ID, Score: 60, Grade: "C",
		SnapshotDate: now.Format("2006-01-02"), Details: datatypes.JSON(failDetails), AuditedAt: now,
	})
	_ = repo.ReplaceRepoReport(ctx, 203, &models.RepoComplianceReport{
		ManagedRepositoryID: 203, BaselineID: baseline.ID, Score: 55, Grade: "C",
		SnapshotDate: now.Format("2006-01-02"), Details: datatypes.JSON(failDetails), AuditedAt: now,
	})
	_ = repo.ReplaceRepoReport(ctx, 204, &models.RepoComplianceReport{
		ManagedRepositoryID: 204, BaselineID: baseline.ID, Score: 65, Grade: "C",
		SnapshotDate: now.Format("2006-01-02"), Details: datatypes.JSON(failDetails), AuditedAt: now,
	})

	// 1. 按 grade=C 筛选，应排除 hidden 仓 r3，返回 r2 和 r4
	items, total, err := repo.ListLatestReports(ctx, ComplianceReportListFilter{Grade: "C", Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("ListLatestReports grade filter failed: %v", err)
	}
	if total != 2 || len(items) != 1 || items[0].ManagedRepositoryID != 202 {
		t.Fatalf("unexpected paginated grade=C result: total=%d len=%d items=%+v", total, len(items), items)
	}

	// 2. 按 failed_key=disable_merge_by_self & department_id=11 & subsystem_id=22 筛选
	items2, total2, err := repo.ListLatestReports(ctx, ComplianceReportListFilter{
		FailedKey:    "disable_merge_by_self",
		DepartmentID: &dep1,
		SubsystemID:  &sub2,
		Page:         1,
		PageSize:     25,
	})
	if err != nil {
		t.Fatalf("ListLatestReports failed_key filter failed: %v", err)
	}
	if total2 != 1 || len(items2) != 1 || items2[0].ManagedRepositoryID != 202 {
		t.Fatalf("unexpected failed_key filtered result: total=%d items=%+v", total2, items2)
	}

	// 3. 验证 r1 不因历史快照命中 failed_key
	items3, total3, err := repo.ListLatestReports(ctx, ComplianceReportListFilter{
		FailedKey:   "disable_merge_by_self",
		SubsystemID: &sub1,
		Page:        1,
		PageSize:    25,
	})
	if err != nil {
		t.Fatalf("ListLatestReports failed_key subsystem filter failed: %v", err)
	}
	if total3 != 0 || len(items3) != 0 {
		t.Fatalf("expected 0 results for r1 (today passed, r3 hidden), got total=%d items=%+v", total3, items3)
	}
}

func TestComplianceRepo_AuditJobsAndSnapshotCleanup(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_jobs", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	repo := NewGormComplianceRepository(db)
	ctx := context.Background()

	// 1. 创建 pending 任务并验证 FindActiveAuditJob 命中
	job := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerManual,
		TriggeredBy: 99,
		Status:      models.AuditJobStatusPending,
		TotalRepos:  5,
	}
	if err := repo.CreateAuditJob(ctx, job); err != nil {
		t.Fatalf("CreateAuditJob failed: %v", err)
	}
	if job.ID == 0 {
		t.Fatal("expected generated job ID > 0")
	}

	active, err := repo.FindActiveAuditJob(ctx)
	if err != nil {
		t.Fatalf("FindActiveAuditJob failed: %v", err)
	}
	if active.ID != job.ID || active.Status != models.AuditJobStatusPending {
		t.Fatalf("unexpected active job: %+v", active)
	}

	// 2. 更新为 running 与推进进度
	now := time.Now().UTC()
	if err := repo.UpdateAuditJobFields(ctx, job.ID, map[string]interface{}{
		"status":          models.AuditJobStatusRunning,
		"completed_repos": 3,
		"success_count":   2,
		"fail_count":      1,
		"started_at":      now,
	}); err != nil {
		t.Fatalf("UpdateAuditJobFields running failed: %v", err)
	}

	loaded, err := repo.FindAuditJobByID(ctx, job.ID)
	if err != nil {
		t.Fatalf("FindAuditJobByID failed: %v", err)
	}
	if loaded.Status != models.AuditJobStatusRunning || loaded.CompletedRepos != 3 || loaded.SuccessCount != 2 || loaded.FailCount != 1 {
		t.Fatalf("unexpected running job state: %+v", loaded)
	}

	// 3. 更新为 completed 后 FindActiveAuditJob 返回 ErrNotFound
	if err := repo.UpdateAuditJobFields(ctx, job.ID, map[string]interface{}{
		"status":          models.AuditJobStatusCompleted,
		"completed_repos": 5,
		"finished_at":     now,
	}); err != nil {
		t.Fatalf("UpdateAuditJobFields completed failed: %v", err)
	}
	if _, err := repo.FindActiveAuditJob(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after job completion, got %v", err)
	}

	// 4. 验证 CleanupOldSnapshots(90)：只删超过90天的非最新快照，保留最新快照与90天内快照
	baseline := models.ComplianceBaseline{Name: "b1", IsDefault: true, Rules: datatypes.JSON(`[]`), GroupIDs: datatypes.JSON(`[]`)}
	db.Create(&baseline)

	dayExpired := now.AddDate(0, 0, -95).Format("2006-01-02")
	dayRecent := now.AddDate(0, 0, -10).Format("2006-01-02")

	// 超过 90 天且 is_latest=false -> 应被删除
	expiredNonLatest := models.RepoComplianceReport{
		ManagedRepositoryID: 301, BaselineID: baseline.ID, Score: 50, Grade: "C",
		IsLatest: false, SnapshotDate: dayExpired, Details: datatypes.JSON(`[]`), AuditedAt: now.AddDate(0, 0, -95), CreatedAt: now.AddDate(0, 0, -95),
	}
	db.Create(&expiredNonLatest)
	db.Model(&models.RepoComplianceReport{}).Where("id = ?", expiredNonLatest.ID).Update("is_latest", false)

	// 超过 90 天但 is_latest=true -> 必须保留
	expiredLatest := models.RepoComplianceReport{
		ManagedRepositoryID: 302, BaselineID: baseline.ID, Score: 80, Grade: "B",
		IsLatest: true, SnapshotDate: dayExpired, Details: datatypes.JSON(`[]`), AuditedAt: now.AddDate(0, 0, -95), CreatedAt: now.AddDate(0, 0, -95),
	}
	db.Create(&expiredLatest)

	// 90 天以内且 is_latest=false -> 必须保留
	recentNonLatest := models.RepoComplianceReport{
		ManagedRepositoryID: 301, BaselineID: baseline.ID, Score: 70, Grade: "B",
		IsLatest: false, SnapshotDate: dayRecent, Details: datatypes.JSON(`[]`), AuditedAt: now.AddDate(0, 0, -10), CreatedAt: now.AddDate(0, 0, -10),
	}
	db.Create(&recentNonLatest)
	db.Model(&models.RepoComplianceReport{}).Where("id = ?", recentNonLatest.ID).Update("is_latest", false)

	deletedCount, err := repo.CleanupOldSnapshots(ctx, 90)
	if err != nil {
		t.Fatalf("CleanupOldSnapshots failed: %v", err)
	}
	if deletedCount != 1 {
		t.Fatalf("expected 1 expired non-latest snapshot deleted, got %d", deletedCount)
	}

	var remaining []models.RepoComplianceReport
	db.Order("id ASC").Find(&remaining)
	if len(remaining) != 2 {
		t.Fatalf("expected 2 remaining snapshots, got %d", len(remaining))
	}
	if remaining[0].ID != expiredLatest.ID || remaining[1].ID != recentNonLatest.ID {
		t.Fatalf("unexpected remaining snapshots: %+v", remaining)
	}
}

func TestComplianceRemediationLog_CRUDAndList(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_rem_logs", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	repo := NewGormComplianceRepository(db)
	ctx := context.Background()

	keysJSON, _ := json.Marshal([]string{"disable_merge_by_self"})
	beforeJSON, _ := json.Marshal(map[string]interface{}{"visibility": "private"})
	entry1 := &models.ComplianceRemediationLog{
		ManagedRepositoryID: 501,
		ActionType:          models.RemediationActionApply,
		OperatorID:          10,
		OperatorName:        "alice",
		Status:              models.RemediationStatusRunning,
		SelectedKeys:        datatypes.JSON(keysJSON),
		BeforeSnapshot:      datatypes.JSON(beforeJSON),
		AfterSnapshot:       datatypes.JSON(`{}`),
		ItemResults:         datatypes.JSON(`[]`),
		CreatedAt:           time.Now().Add(-time.Minute),
	}
	if err := repo.CreateRemediationLog(ctx, entry1); err != nil {
		t.Fatalf("CreateRemediationLog failed: %v", err)
	}
	if entry1.ID == 0 {
		t.Fatal("expected generated remediation log ID > 0")
	}

	afterJSON, _ := json.Marshal(map[string]interface{}{"visibility": "private", "disable_merge_by_self": true})
	resultsJSON, _ := json.Marshal([]models.RemediationItemResult{
		{CheckKey: "disable_merge_by_self", Label: "禁止自合", Status: "success", BeforeValue: "false", TargetValue: "true"},
	})
	repID := uint(88)
	now := time.Now().UTC()
	if err := repo.UpdateRemediationLogFields(ctx, entry1.ID, map[string]interface{}{
		"status":          models.RemediationStatusSuccess,
		"after_snapshot":  string(afterJSON),
		"item_results":    string(resultsJSON),
		"report_id_after": repID,
		"finished_at":     now,
	}); err != nil {
		t.Fatalf("UpdateRemediationLogFields failed: %v", err)
	}

	loaded, err := repo.FindRemediationLogByID(ctx, entry1.ID)
	if err != nil {
		t.Fatalf("FindRemediationLogByID failed: %v", err)
	}
	if loaded.Status != models.RemediationStatusSuccess || loaded.ReportIDAfter == nil || *loaded.ReportIDAfter != 88 {
		t.Fatalf("unexpected updated remediation log: %+v", loaded)
	}

	entry2 := &models.ComplianceRemediationLog{
		ManagedRepositoryID: 501,
		ActionType:          models.RemediationActionRollback,
		RollbackFromID:      &entry1.ID,
		OperatorID:          10,
		OperatorName:        "alice",
		Status:              models.RemediationStatusSuccess,
		SelectedKeys:        datatypes.JSON(keysJSON),
		BeforeSnapshot:      datatypes.JSON(afterJSON),
		AfterSnapshot:       datatypes.JSON(beforeJSON),
		ItemResults:         datatypes.JSON(`[]`),
		CreatedAt:           time.Now(),
	}
	if err := repo.CreateRemediationLog(ctx, entry2); err != nil {
		t.Fatalf("CreateRemediationLog entry2 failed: %v", err)
	}

	list, err := repo.ListRemediationLogsByRepoID(ctx, 501, 50)
	if err != nil {
		t.Fatalf("ListRemediationLogsByRepoID failed: %v", err)
	}
	if len(list) != 2 || list[0].ID != entry2.ID || list[1].ID != entry1.ID {
		t.Fatalf("expected newest-first list [entry2, entry1], got %+v", list)
	}

	if _, err := repo.FindRemediationLogByID(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestCompliancePhase3_BaselinesExemptionsAndPreviousSnapshot(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_repo_p3", testutil.PipelineModels()...)
	repo := NewGormComplianceRepository(db)
	ctx := context.Background()

	// 1. ListBaselines 按默认优先 + ID 升序返回
	b1 := &models.ComplianceBaseline{Name: "custom-group-a", IsDefault: false, Rules: datatypes.JSON(`[]`), GroupIDs: datatypes.JSON(`[11,12]`)}
	b2 := &models.ComplianceBaseline{Name: "global-default", IsDefault: true, Rules: datatypes.JSON(`[]`), GroupIDs: datatypes.JSON(`[]`)}
	if err := repo.CreateBaseline(ctx, b1); err != nil {
		t.Fatalf("CreateBaseline b1 failed: %v", err)
	}
	if err := repo.CreateBaseline(ctx, b2); err != nil {
		t.Fatalf("CreateBaseline b2 failed: %v", err)
	}
	baselines, err := repo.ListBaselines(ctx)
	if err != nil {
		t.Fatalf("ListBaselines failed: %v", err)
	}
	if len(baselines) != 2 || baselines[0].ID != b2.ID || baselines[1].ID != b1.ID {
		t.Fatalf("expected default baseline first, got %+v", baselines)
	}

	// 2. ComplianceExemption CRUD 与生效期过滤
	now := time.Now().UTC()
	activeEx := &models.ComplianceExemption{
		ManagedRepositoryID: 701,
		CheckKey:            "disable_merge_by_self",
		Reason:              "紧急发布临时豁免",
		ApplicantID:         1,
		Status:              models.ExemptionStatusApproved,
		ExpiresAt:           now.Add(48 * time.Hour),
	}
	expiredEx := &models.ComplianceExemption{
		ManagedRepositoryID: 701,
		CheckKey:            "require_merge_request",
		Reason:              "已过期豁免",
		ApplicantID:         1,
		Status:              models.ExemptionStatusApproved,
		ExpiresAt:           now.Add(-2 * time.Hour),
	}
	revokedEx := &models.ComplianceExemption{
		ManagedRepositoryID: 701,
		CheckKey:            "branch_protection_main",
		Reason:              "已撤销豁免",
		ApplicantID:         1,
		Status:              models.ExemptionStatusRevoked,
		ExpiresAt:           now.Add(24 * time.Hour),
	}
	for _, ex := range []*models.ComplianceExemption{activeEx, expiredEx, revokedEx} {
		if err := repo.CreateExemption(ctx, ex); err != nil {
			t.Fatalf("CreateExemption failed: %v", err)
		}
	}

	allEx, err := repo.ListExemptionsByRepoID(ctx, 701)
	if err != nil {
		t.Fatalf("ListExemptionsByRepoID failed: %v", err)
	}
	if len(allEx) != 3 {
		t.Fatalf("expected 3 exemptions, got %d", len(allEx))
	}

	activeList, err := repo.ListActiveExemptionsByRepoID(ctx, 701, now)
	if err != nil {
		t.Fatalf("ListActiveExemptionsByRepoID failed: %v", err)
	}
	if len(activeList) != 1 || activeList[0].ID != activeEx.ID {
		t.Fatalf("expected only active exemption %d, got %+v", activeEx.ID, activeList)
	}

	if err := repo.UpdateExemptionFields(ctx, activeEx.ID, map[string]interface{}{"status": models.ExemptionStatusRevoked}); err != nil {
		t.Fatalf("UpdateExemptionFields failed: %v", err)
	}
	loadedEx, err := repo.FindExemptionByID(ctx, activeEx.ID)
	if err != nil || loadedEx.Status != models.ExemptionStatusRevoked {
		t.Fatalf("expected revoked status, got %+v, err=%v", loadedEx, err)
	}
	if _, err := repo.FindExemptionByID(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// 3. FindPreviousSnapshotByRepoID 查询前一日快照
	day1 := now.AddDate(0, 0, -2).Format("2006-01-02")
	day2 := now.AddDate(0, 0, -1).Format("2006-01-02")
	day3 := now.Format("2006-01-02")
	for _, snap := range []struct {
		date  string
		score int
	}{
		{day1, 90},
		{day2, 95},
		{day3, 70},
	} {
		tDay, _ := time.Parse("2006-01-02", snap.date)
		if err := repo.ReplaceRepoReport(ctx, 702, &models.RepoComplianceReport{
			SnapshotDate: snap.date,
			Score:        snap.score,
			Grade:        "A",
			Details:      datatypes.JSON(`[]`),
			AuditedAt:    tDay,
		}); err != nil {
			t.Fatalf("ReplaceRepoReport %s failed: %v", snap.date, err)
		}
	}

	prev, err := repo.FindPreviousSnapshotByRepoID(ctx, 702, day3)
	if err != nil {
		t.Fatalf("FindPreviousSnapshotByRepoID failed: %v", err)
	}
	if prev.SnapshotDate != day2 || prev.Score != 95 {
		t.Fatalf("expected day2 (score 95), got %+v", prev)
	}
	if _, err := repo.FindPreviousSnapshotByRepoID(ctx, 702, day1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound before earliest snapshot, got %v", err)
	}
}

func TestComplianceRepo_CancelActiveAuditJobs(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_cancel_jobs", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	repo := NewGormComplianceRepository(db)
	ctx := context.Background()

	pendingJob := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerManual,
		TriggeredBy: 1,
		Status:      models.AuditJobStatusPending,
		TotalRepos:  3,
	}
	runningJob := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerManual,
		TriggeredBy: 1,
		Status:      models.AuditJobStatusRunning,
		TotalRepos:  10,
	}
	completedJob := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerScheduled,
		TriggeredBy: 0,
		Status:      models.AuditJobStatusCompleted,
		TotalRepos:  5,
	}
	for _, job := range []*models.ComplianceAuditJob{pendingJob, runningJob, completedJob} {
		if err := repo.CreateAuditJob(ctx, job); err != nil {
			t.Fatalf("CreateAuditJob failed: %v", err)
		}
	}

	reason := "服务重启，上次巡检任务已异常中断"
	affected, err := repo.CancelActiveAuditJobs(ctx, reason)
	if err != nil {
		t.Fatalf("CancelActiveAuditJobs failed: %v", err)
	}
	if affected != 2 {
		t.Fatalf("expected 2 affected rows, got %d", affected)
	}

	for _, id := range []uint{pendingJob.ID, runningJob.ID} {
		loaded, findErr := repo.FindAuditJobByID(ctx, id)
		if findErr != nil {
			t.Fatalf("FindAuditJobByID(%d) failed: %v", id, findErr)
		}
		if loaded.Status != models.AuditJobStatusCancelled {
			t.Fatalf("job %d expected status cancelled, got %q", id, loaded.Status)
		}
		if loaded.FinishedAt == nil {
			t.Fatalf("job %d expected FinishedAt to be set", id)
		}
		if loaded.ErrorMessage != reason {
			t.Fatalf("job %d expected error_message %q, got %q", id, reason, loaded.ErrorMessage)
		}
	}

	loadedCompleted, err := repo.FindAuditJobByID(ctx, completedJob.ID)
	if err != nil {
		t.Fatalf("FindAuditJobByID completed failed: %v", err)
	}
	if loadedCompleted.Status != models.AuditJobStatusCompleted {
		t.Fatalf("expected completed job to stay completed, got %q", loadedCompleted.Status)
	}

	if _, err := repo.FindActiveAuditJob(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after CancelActiveAuditJobs, got %v", err)
	}
}
