package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/utils"

	"code-pipeline/internal/testutil"
	"code-pipeline/services/svcerr"
	"gorm.io/datatypes"
)

type spyBranchAuditor struct {
	mu             sync.Mutex
	events         []string
	onAudit        func()
	onAuditWithCtx func(context.Context)
}

func (s *spyBranchAuditor) AuditAllReposBranches(ctx context.Context) {
	s.mu.Lock()
	s.events = append(s.events, "branch_audit")
	s.mu.Unlock()
	if s.onAudit != nil {
		s.onAudit()
	}
	if s.onAuditWithCtx != nil {
		s.onAuditWithCtx(ctx)
	}
}

func (s *spyBranchAuditor) AuditSingleRepoBranches(_ context.Context, _ uint) error {
	return nil
}

func waitForJobStatus(t *testing.T, sched *ComplianceScheduler, jobID uint, timeout time.Duration, check func(*models.ComplianceAuditJob) bool) *models.ComplianceAuditJob {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		job, err := sched.GetAuditJob(context.Background(), jobID)
		if err == nil && check(job) {
			return job
		}
		time.Sleep(15 * time.Millisecond)
	}
	job, err := sched.GetAuditJob(context.Background(), jobID)
	t.Fatalf("timed out waiting for job %d condition; last=%+v err=%v", jobID, job, err)
	return nil
}

func TestComplianceScheduler_PreventDuplicateEnqueue(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_dup")
	store := repositories.NewStore(db)
	cfg := &models.Config{}
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, nil, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	// 预置一个运行中任务
	existing := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerManual,
		TriggeredBy: 1,
		Status:      models.AuditJobStatusRunning,
		TotalRepos:  3,
	}
	if err := store.Compliance.CreateAuditJob(context.Background(), existing); err != nil {
		t.Fatalf("seed active job failed: %v", err)
	}

	job, alreadyRunning, err := sched.EnqueueAllReposAudit(context.Background(), models.AuditJobTriggerManual, 2)
	if err != nil {
		t.Fatalf("EnqueueAllReposAudit failed: %v", err)
	}
	if !alreadyRunning {
		t.Fatalf("expected alreadyRunning=true when active job exists")
	}
	if job.ID != existing.ID {
		t.Fatalf("expected existing job ID %d, got %d", existing.ID, job.ID)
	}
}

func TestComplianceScheduler_BoundedConcurrency(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_conc")
	store := repositories.NewStore(db)

	var inFlight int32
	var maxInFlight int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "" && len(r.URL.Path) > 0 {
			// 仅在 /projects/{id} 统计单仓并发度（同一仓内各端点顺序调用）
			if len(r.URL.Path) > 9 && r.URL.Path[:10] == "/projects/" && r.URL.Path[len(r.URL.Path)-2:] != "ng" && r.URL.Path[len(r.URL.Path)-2:] != "es" && r.URL.Path[len(r.URL.Path)-2:] != "ll" {
				cur := atomic.AddInt32(&inFlight, 1)
				for {
					prev := atomic.LoadInt32(&maxInFlight)
					if cur <= prev || atomic.CompareAndSwapInt32(&maxInFlight, prev, cur) {
						break
					}
				}
				time.Sleep(30 * time.Millisecond)
				atomic.AddInt32(&inFlight, -1)
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	for i := uint(1); i <= 6; i++ {
		db.Create(&models.ManagedRepository{
			ID:             100 + i,
			ManagedGroupID: 1,
			Name:           fmt.Sprintf("repo-%d", i),
			SSHURL:         fmt.Sprintf("git@example.com:grp/repo-%d.git", i),
			IsActive:       true,
		})
	}

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.Compliance.AuditConcurrency = 2

	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	job, alreadyRunning, err := sched.EnqueueAllReposAudit(context.Background(), models.AuditJobTriggerManual, 1)
	if err != nil || alreadyRunning {
		t.Fatalf("EnqueueAllReposAudit failed: already=%v err=%v", alreadyRunning, err)
	}

	done := waitForJobStatus(t, sched, job.ID, 5*time.Second, func(j *models.ComplianceAuditJob) bool {
		return j.Status == models.AuditJobStatusCompleted
	})

	if done.TotalRepos != 6 || done.CompletedRepos != 6 || done.SuccessCount != 6 || done.FailCount != 0 {
		t.Fatalf("unexpected job completion counts: %+v", done)
	}
	if maxInFlight > 2 {
		t.Fatalf("expected maxInFlight <= 2, got %d", maxInFlight)
	}
	if maxInFlight < 1 {
		t.Fatalf("expected at least 1 in-flight worker observed, got %d", maxInFlight)
	}
}

func TestComplianceScheduler_RetryWithBackoffOn429And5xx(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_retry")
	store := repositories.NewStore(db)

	var detailCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/projects/101":
			attempt := atomic.AddInt32(&detailCalls, 1)
			if attempt == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"rate limited"}`))
				return
			}
			if attempt == 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":"service unavailable"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"confidential","request_access_enabled":false,"main_repository_language":["Go","#00ADD8"],"statistics":{"storage_size":10}}`))
		case "/projects/101/merge_requests/setting":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":true,"can_force_merge":false,"reset_approvals_on_push":true,"approval_required_approvers":1,"must_pass_quality_gate":true,"mr_codecheck":true,"forced_rebuild_pipeline_before_merge":true,"must_relate_issue":true,"need_all_issues_check_passed":true,"delete_source_branch_when_merged":true,"evaluation_merge_gate":true},"only_allow_merge_if_all_discussions_are_resolved":true,"only_allow_merge_if_pipeline_succeeds":true}`))
		case "/projects/101/protected_branches":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"total":1,"protected_branches":[{"name":"master","no_one_can_push":true,"no_one_can_merge":false,"committer_can_merge":true}]}`))
		case "/projects/101/mr_verify_services":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1,"active":true,"verify_url":"http://192.168.56.18:8082/api/merge-gate"}]`))
		case "/projects/101/members/all":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		case "/projects/101/hooks":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1,"url":"http://192.168.56.18:8082/api/webhook"}]`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	depID, subID := uint(1), uint(2)
	db.Create(&models.ManagedRepository{
		ID: 101, ManagedGroupID: 1, Name: "retry-repo", SSHURL: "s",
		OwnerID: 1, DepartmentID: &depID, SubsystemID: &subID, DefaultBranch: "master", IsActive: true,
	})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.CodeHub.WebhookCallbackURL = "http://192.168.56.18:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://192.168.56.18:8082/api/merge-gate"
	cfg.Compliance.AuditConcurrency = 2

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), server.Client())
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 2)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	job, _, err := sched.EnqueueAllReposAudit(context.Background(), models.AuditJobTriggerManual, 1)
	if err != nil {
		t.Fatalf("EnqueueAllReposAudit failed: %v", err)
	}
	done := waitForJobStatus(t, sched, job.ID, 5*time.Second, func(j *models.ComplianceAuditJob) bool {
		return j.Status == models.AuditJobStatusCompleted
	})
	if done.SuccessCount != 1 {
		t.Fatalf("expected SuccessCount=1, got %+v", done)
	}
	if atomic.LoadInt32(&detailCalls) != 3 {
		t.Fatalf("expected 3 attempts (2 retries on 429/503), got %d", atomic.LoadInt32(&detailCalls))
	}

	report, err := store.Compliance.FindLatestReportByRepoID(context.Background(), 101)
	if err != nil {
		t.Fatalf("FindLatestReportByRepoID failed: %v", err)
	}
	if report.UnknownChecks != 0 {
		t.Fatalf("expected 0 unknown checks after retry recovery, got %d", report.UnknownChecks)
	}
}

func TestComplianceScheduler_ScheduledCycleOrderAndCleanup(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_cycle")
	store := repositories.NewStore(db)

	var orderMu sync.Mutex
	var order []string
	auditor := &spyBranchAuditor{
		onAudit: func() {
			orderMu.Lock()
			order = append(order, "branch_audit")
			orderMu.Unlock()
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/projects/101" {
			orderMu.Lock()
			order = append(order, "compliance_audit")
			orderMu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "r1", SSHURL: "s", IsActive: true})

	baseline := models.ComplianceBaseline{Name: "b", IsDefault: true, Rules: datatypes.JSON(`[]`), GroupIDs: datatypes.JSON(`[]`)}
	db.Create(&baseline)
	expiredAt := time.Now().UTC().AddDate(0, 0, -95)
	oldSnap := models.RepoComplianceReport{
		ManagedRepositoryID: 101, BaselineID: baseline.ID, Score: 50, Grade: "C",
		IsLatest: false, SnapshotDate: expiredAt.Format("2006-01-02"), Details: datatypes.JSON(`[]`), AuditedAt: expiredAt, CreatedAt: expiredAt,
	}
	db.Create(&oldSnap)
	db.Model(&models.RepoComplianceReport{}).Where("id = ?", oldSnap.ID).Update("is_latest", false)

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.Compliance.SnapshotRetentionDays = 90
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, auditor, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	sched.RunScheduledCycle(context.Background())

	if len(order) < 2 || order[0] != "branch_audit" || order[1] != "compliance_audit" {
		t.Fatalf("expected branch_audit before compliance_audit, got order=%v", order)
	}

	var oldCount int64
	db.Model(&models.RepoComplianceReport{}).Where("id = ?", oldSnap.ID).Count(&oldCount)
	if oldCount != 0 {
		t.Fatalf("expected >90d non-latest snapshot to be cleaned up, count=%d", oldCount)
	}

	var jobs []models.ComplianceAuditJob
	db.Find(&jobs)
	if len(jobs) != 1 || jobs[0].TriggerType != models.AuditJobTriggerScheduled || jobs[0].Status != models.AuditJobStatusCompleted {
		t.Fatalf("expected 1 completed scheduled job, got %+v", jobs)
	}
}

func TestComplianceScheduler_GracefulStopOnContextCancel(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_stop")
	store := repositories.NewStore(db)

	startedCh := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case startedCh <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			w.WriteHeader(http.StatusRequestTimeout)
		case <-releaseCh:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer func() {
		close(releaseCh)
		server.Close()
	}()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "slow-repo", SSHURL: "s", IsActive: true})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.Compliance.AuditConcurrency = 1
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	job, _, err := sched.EnqueueAllReposAudit(context.Background(), models.AuditJobTriggerManual, 1)
	if err != nil {
		t.Fatalf("EnqueueAllReposAudit failed: %v", err)
	}

	select {
	case <-startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for worker to start")
	}

	sched.Stop()
	doneCh := make(chan struct{})
	go func() {
		sched.Wait()
		close(doneCh)
	}()

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("scheduler Wait() did not exit promptly after Stop()")
	}

	loaded, err := sched.GetAuditJob(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("GetAuditJob failed: %v", err)
	}
	if loaded.Status != models.AuditJobStatusCancelled {
		t.Fatalf("expected job status=cancelled after Stop(), got %q", loaded.Status)
	}
	// 防止未使用的 json 导入告警
	_ = json.Valid
}

func TestComplianceScheduler_CriticalDriftAlert(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "pipeline_comp_drift")
	store := repositories.NewStore(db)
	ctx := context.Background()

	// 昨日快照：critical 规则 disable_merge_by_self 为 passed；非 critical 规则 has_description 为 passed
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	prevDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{CheckKey: "disable_merge_by_self", Label: "禁止自己合并自己的 MR", Severity: "critical", Status: models.ComplianceStatusPassed, Passed: true},
		{CheckKey: "has_description", Label: "仓库有描述信息", Severity: "suggestion", Status: models.ComplianceStatusPassed, Passed: true},
	})
	currDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{CheckKey: "disable_merge_by_self", Label: "禁止自己合并自己的 MR", Severity: "critical", Status: models.ComplianceStatusFailed, Passed: false},
		{CheckKey: "has_description", Label: "仓库有描述信息", Severity: "suggestion", Status: models.ComplianceStatusFailed, Passed: false},
	})
	drifts := DetectCriticalDrift(
		&models.RepoComplianceReport{Details: prevDetails},
		&models.RepoComplianceReport{Details: currDetails},
	)
	if len(drifts) != 1 || drifts[0].CheckKey != "disable_merge_by_self" {
		t.Fatalf("expected only critical rule drift, got %+v", drifts)
	}

	// 集成测试：定时/全量巡检中当昨日 passed 的 critical 规则变为 failed 时触发 SetDriftHandler
	mg := models.ManagedGroup{ID: 1, Name: "drift-grp", Path: "drift-grp", FullPath: "drift-grp"}
	db.Create(&mg)
	repo := models.ManagedRepository{ID: 301, ManagedGroupID: 1, Name: "drift-repo", DefaultBranch: "master", IsActive: true}
	db.Create(&repo)
	tYesterday, _ := time.Parse("2006-01-02", yesterday)
	if err := store.Compliance.ReplaceRepoReport(ctx, repo.ID, &models.RepoComplianceReport{
		SnapshotDate: yesterday,
		Score:        95,
		Grade:        "A",
		Details:      prevDetails,
		AuditedAt:    tYesterday,
	}); err != nil {
		t.Fatalf("ReplaceRepoReport yesterday failed: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if strings.Contains(r.URL.Path, "mr_setting") || strings.Contains(r.URL.Path, "merge_request") {
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":false}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":301,"description":""}`))
	}))
	defer server.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.Compliance.AuditConcurrency = 1
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0)

	var (
		mu     sync.Mutex
		alerts []ComplianceDriftAlert
	)
	sched.SetDriftHandler(func(_ context.Context, alert ComplianceDriftAlert) {
		mu.Lock()
		alerts = append(alerts, alert)
		mu.Unlock()
	})

	if err := sched.auditSingleRepoWithRetry(ctx, &repo); err != nil {
		t.Fatalf("auditSingleRepoWithRetry failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(alerts) != 1 || alerts[0].RepoID != repo.ID || len(alerts[0].Items) == 0 {
		t.Fatalf("expected 1 critical drift alert for repo %d, got %+v", repo.ID, alerts)
	}
	foundSelfMerge := false
	for _, it := range alerts[0].Items {
		if it.CheckKey == "disable_merge_by_self" {
			foundSelfMerge = true
		}
		if it.CheckKey == "has_description" {
			t.Errorf("suggestion rule should not trigger critical drift alert: %+v", it)
		}
	}
	if !foundSelfMerge {
		t.Fatalf("expected disable_merge_by_self in drift alert items, got %+v", alerts[0].Items)
	}
}

func TestComplianceScheduler_EffectiveRepoTimeoutWithRateLimit(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name               string
		rateLimitPerMinute int
		rateLimitPerHour   int
		rateLimitHourBurst int
		concurrency        int
		customTimeout      time.Duration
		want               time.Duration
	}{
		{
			name:               "minute-only 300/min with 10 concurrency keeps pure execution budget",
			rateLimitPerMinute: 300,
			rateLimitPerHour:   -1,
			concurrency:        10,
			want:               defaultAuditRepoTimeout,
		},
		{
			name:               "default dual 300/min + 4800/h does not inflate timeout with queue budget",
			rateLimitPerMinute: 300,
			rateLimitPerHour:   4800,
			concurrency:        10,
			want:               defaultAuditRepoTimeout,
		},
		{
			name:               "low rate limit 60/min does not inflate execution timeout",
			rateLimitPerMinute: 60,
			rateLimitPerHour:   4800,
			concurrency:        5,
			want:               defaultAuditRepoTimeout,
		},
		{
			name:               "disabled with -1 keeps default 20s",
			rateLimitPerMinute: -1,
			rateLimitPerHour:   -1,
			concurrency:        10,
			want:               defaultAuditRepoTimeout,
		},
		{
			name:               "custom WithTiming keeps explicit timeout",
			rateLimitPerMinute: 60,
			rateLimitPerHour:   4800,
			concurrency:        10,
			customTimeout:      3 * time.Second,
			want:               3 * time.Second,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &models.Config{}
			cfg.CodeHub.RateLimitPerMinute = tc.rateLimitPerMinute
			cfg.CodeHub.RateLimitPerHour = tc.rateLimitPerHour
			cfg.CodeHub.RateLimitHourBurst = tc.rateLimitHourBurst
			sched := NewComplianceScheduler(nil, nil, nil, nil, cfg)
			if tc.customTimeout > 0 {
				sched.WithTiming(tc.customTimeout, 0, 0)
			}
			if got := sched.effectiveRepoTimeout(tc.concurrency); got != tc.want {
				t.Fatalf("effectiveRepoTimeout(%d) = %s, want %s", tc.concurrency, got, tc.want)
			}
		})
	}
}

func TestComplianceScheduler_StartRecoversInterruptedJobs(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_recover")
	store := repositories.NewStore(db)
	ctx := context.Background()

	pendingJob := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerManual,
		TriggeredBy: 1,
		Status:      models.AuditJobStatusPending,
		TotalRepos:  2,
	}
	runningJob := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerManual,
		TriggeredBy: 1,
		Status:      models.AuditJobStatusRunning,
		TotalRepos:  5,
	}
	completedJob := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerScheduled,
		TriggeredBy: 0,
		Status:      models.AuditJobStatusCompleted,
		TotalRepos:  3,
	}
	for _, job := range []*models.ComplianceAuditJob{pendingJob, runningJob, completedJob} {
		if err := store.Compliance.CreateAuditJob(ctx, job); err != nil {
			t.Fatalf("seed audit job failed: %v", err)
		}
	}

	cfg := &models.Config{}
	cfg.Compliance.SchedulerEnabled = false
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, nil, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	sched.Start(ctx)

	for _, id := range []uint{pendingJob.ID, runningJob.ID} {
		loaded, err := sched.GetAuditJob(ctx, id)
		if err != nil {
			t.Fatalf("GetAuditJob(%d) failed: %v", id, err)
		}
		if loaded.Status != models.AuditJobStatusCancelled {
			t.Fatalf("job %d expected status cancelled after Start(), got %q", id, loaded.Status)
		}
		if loaded.FinishedAt == nil {
			t.Fatalf("job %d expected FinishedAt after Start()", id)
		}
		if loaded.ErrorMessage != interruptedAuditJobReason {
			t.Fatalf("job %d expected error_message %q, got %q", id, interruptedAuditJobReason, loaded.ErrorMessage)
		}
	}

	loadedCompleted, err := sched.GetAuditJob(ctx, completedJob.ID)
	if err != nil {
		t.Fatalf("GetAuditJob completed failed: %v", err)
	}
	if loadedCompleted.Status != models.AuditJobStatusCompleted {
		t.Fatalf("completed job expected to remain completed, got %q", loadedCompleted.Status)
	}

	active, err := sched.GetActiveAuditJob(ctx)
	if err != nil {
		t.Fatalf("GetActiveAuditJob failed: %v", err)
	}
	if active != nil {
		t.Fatalf("expected no active job after Start() recovery, got %+v", active)
	}

	newJob, alreadyRunning, err := sched.EnqueueAllReposAudit(ctx, models.AuditJobTriggerManual, 9)
	if err != nil {
		t.Fatalf("EnqueueAllReposAudit after recovery failed: %v", err)
	}
	if alreadyRunning {
		t.Fatalf("expected alreadyRunning=false after startup recovery, got true (job=%d)", newJob.ID)
	}
	if newJob.ID == runningJob.ID || newJob.ID == pendingJob.ID {
		t.Fatalf("expected brand new job ID, got %d", newJob.ID)
	}

	waitForJobStatus(t, sched, newJob.ID, 5*time.Second, func(j *models.ComplianceAuditJob) bool {
		return j.Status == models.AuditJobStatusCompleted
	})
}

func TestComplianceScheduler_CancelRunningAuditJobAndReEnqueue(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_manual_cancel")
	store := repositories.NewStore(db)
	ctx := context.Background()

	startedCh := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case startedCh <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			w.WriteHeader(http.StatusRequestTimeout)
		case <-releaseCh:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer func() {
		close(releaseCh)
		server.Close()
	}()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	db.Create(&models.ManagedRepository{ID: 201, ManagedGroupID: 1, Name: "cancel-repo", SSHURL: "s", IsActive: true})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.Compliance.AuditConcurrency = 1
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	job, alreadyRunning, err := sched.EnqueueAllReposAudit(ctx, models.AuditJobTriggerManual, 1)
	if err != nil || alreadyRunning {
		t.Fatalf("EnqueueAllReposAudit failed: already=%v err=%v", alreadyRunning, err)
	}

	select {
	case <-startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for worker to start")
	}

	cancelled, err := sched.CancelAuditJob(ctx, job.ID, "")
	if err != nil {
		t.Fatalf("CancelAuditJob failed: %v", err)
	}
	if cancelled.Status != models.AuditJobStatusCancelled {
		t.Fatalf("expected status cancelled, got %q", cancelled.Status)
	}
	if cancelled.ErrorMessage != manualCancelAuditReason {
		t.Fatalf("expected error_message %q, got %q", manualCancelAuditReason, cancelled.ErrorMessage)
	}

	// 幂等重复取消应直接成功返回
	cancelledAgain, err := sched.CancelAuditJob(ctx, job.ID, "")
	if err != nil {
		t.Fatalf("idempotent CancelAuditJob failed: %v", err)
	}
	if cancelledAgain.Status != models.AuditJobStatusCancelled {
		t.Fatalf("expected idempotent status cancelled, got %q", cancelledAgain.Status)
	}

	active, err := sched.GetActiveAuditJob(ctx)
	if err != nil {
		t.Fatalf("GetActiveAuditJob failed: %v", err)
	}
	if active != nil {
		t.Fatalf("expected nil active job after cancel, got %+v", active)
	}

	// 已完成任务不可取消 -> 409
	completedJob := &models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerManual,
		TriggeredBy: 1,
		Status:      models.AuditJobStatusCompleted,
	}
	if err := store.Compliance.CreateAuditJob(ctx, completedJob); err != nil {
		t.Fatalf("seed completed job failed: %v", err)
	}
	_, err = sched.CancelAuditJob(ctx, completedJob.ID, "")
	if se, ok := svcerr.AsServiceError(err); !ok || se.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 svcerr.ServiceError for completed job, got %v", err)
	}

	// 允许再次触发新任务（等待旧任务协程彻底退出后验证最终状态和错误原因也保持一致）
	newJob, alreadyRunning, err := sched.EnqueueAllReposAudit(ctx, models.AuditJobTriggerManual, 2)
	if err != nil || alreadyRunning {
		t.Fatalf("re-enqueue after cancel failed: already=%v err=%v", alreadyRunning, err)
	}
	if newJob.ID == job.ID {
		t.Fatalf("expected new job ID after cancel, got same %d", newJob.ID)
	}

	// 验证原任务最终持久化状态依然是 cancelled 且保留手动取消原因
	finalOld, err := sched.GetAuditJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetAuditJob old failed: %v", err)
	}
	if finalOld.Status != models.AuditJobStatusCancelled || finalOld.ErrorMessage != manualCancelAuditReason {
		t.Fatalf("unexpected persisted state for cancelled job: %+v", finalOld)
	}
}

func TestComplianceScheduler_ScheduledCycleSharesRepoDetailCache(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_detail_cache")
	store := repositories.NewStore(db)

	var detailCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/projects/101":
			atomic.AddInt32(&detailCalls, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"confidential","branch_count":1,"statistics":{"storage_size":10}}`))
		case "/projects/101/repository/branches":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "r1", SSHURL: "s", IsActive: true})

	rules := DefaultComplianceRules()
	for i := range rules {
		rules[i].Enabled = rules[i].CheckKey == "private_repo_required"
	}
	rulesJSON, _ := json.Marshal(rules)
	db.Create(&models.ComplianceBaseline{Name: "b", IsDefault: true, Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	branchAuditor := &spyBranchAuditor{
		onAuditWithCtx: func(ctx context.Context) {
			_, _ = chClient.GetRemoteProjectBranchCount(ctx, "101")
		},
	}
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, branchAuditor, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	sched.RunScheduledCycle(context.Background())

	// 分支审计调用一次 GetRemoteProjectBranchCount，随后的合规巡检应命中同周期 GetRemoteRepoDetail 缓存
	if got := atomic.LoadInt32(&detailCalls); got != 1 {
		t.Fatalf("expected /projects/101 to be requested once via cycle cache, got %d", got)
	}
}

func TestComplianceScheduler_429CooldownRecoveryWithoutTimeout(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_429_cooldown")
	store := repositories.NewStore(db)

	var detailCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/projects/101" {
			if atomic.AddInt32(&detailCalls, 1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"rate limit"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"confidential","statistics":{"storage_size":10}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "cooldown-repo", SSHURL: "s", IsActive: true})

	rules := DefaultComplianceRules()
	for i := range rules {
		rules[i].Enabled = rules[i].CheckKey == "private_repo_required"
	}
	rulesJSON, _ := json.Marshal(rules)
	db.Create(&models.ComplianceBaseline{Name: "b", IsDefault: true, Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL

	lim := utils.NewRateLimiter(utils.RateLimiterOptions{
		PerMinute:       6000,
		DefaultCooldown: 300 * time.Millisecond,
		MaxCooldown:     500 * time.Millisecond,
	})
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	chClient.SetRateLimiter(lim)
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	// 单仓超时 200ms < 300ms 冷却，验证 WaitCooldown 在开启单仓 attemptCtx 前等待，不误触发 timeout
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(200*time.Millisecond, 5*time.Millisecond, 1)
	sched.SetRateLimiter(lim)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	repo := models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "cooldown-repo", SSHURL: "s", IsActive: true}
	if err := sched.auditSingleRepoWithRetry(context.Background(), &repo); err != nil {
		t.Fatalf("auditSingleRepoWithRetry with cooldown failed: %v", err)
	}
	if got := atomic.LoadInt32(&detailCalls); got != 2 {
		t.Fatalf("expected 2 calls (1st 429 + 2nd success after cooldown), got %d", got)
	}
	report, err := store.Compliance.FindLatestReportByRepoID(context.Background(), 101)
	if err != nil {
		t.Fatalf("FindLatestReportByRepoID failed: %v", err)
	}
	if report.UnknownChecks != 0 || report.PassedChecks != 1 {
		t.Fatalf("expected passed=1 unknown=0 after cooldown recovery, got passed=%d unknown=%d", report.PassedChecks, report.UnknownChecks)
	}
}

type flakyExemptionComplianceRepo struct {
	repositories.ComplianceRepository
	calls int32
}

func (r *flakyExemptionComplianceRepo) ListActiveExemptionsByRepoID(ctx context.Context, repoID uint, now time.Time) ([]models.ComplianceExemption, error) {
	if atomic.AddInt32(&r.calls, 1) == 1 {
		return nil, errors.New("temporary db error")
	}
	return r.ComplianceRepository.ListActiveExemptionsByRepoID(ctx, repoID, now)
}

func TestComplianceScheduler_RetriesOnExemptionLookupError(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_exemption_retry")
	store := repositories.NewStore(db)
	ctx := context.Background()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	repo := models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "ex-retry-repo", SSHURL: "s", IsActive: true}
	db.Create(&repo)

	rules := DefaultComplianceRules()
	for i := range rules {
		if rules[i].CheckKey == "has_owner" {
			rules[i].Severity = "critical"
			rules[i].Enabled = true
		} else {
			rules[i].Enabled = false
		}
	}
	rulesJSON, _ := json.Marshal(rules)
	db.Create(&models.ComplianceBaseline{Name: "b", IsDefault: true, Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)})

	flakyRepo := &flakyExemptionComplianceRepo{ComplianceRepository: store.Compliance}
	compSvc := NewComplianceService(flakyRepo, store.ManagedRepos, store.ManagedGroups, store.Approvals, nil, store.CodeRepos, store.Pipelines, store.Committers, &models.Config{})
	if _, err := compSvc.CreateRepoExemption(ctx, repo.ID, ComplianceExemptionCreateInput{
		CheckKey:    "has_owner",
		Reason:      "过渡豁免",
		ExpiresAt:   time.Now().UTC().Add(24 * time.Hour),
		ApplicantID: 1,
	}); err != nil {
		t.Fatalf("CreateRepoExemption failed: %v", err)
	}

	sched := NewComplianceScheduler(flakyRepo, store.ManagedRepos, compSvc, &spyBranchAuditor{}, &models.Config{}).
		WithTiming(5*time.Second, 5*time.Millisecond, 1)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	if err := sched.auditSingleRepoWithRetry(ctx, &repo); err != nil {
		t.Fatalf("expected retry to recover from transient exemption lookup error, got %v", err)
	}
	if got := atomic.LoadInt32(&flakyRepo.calls); got != 2 {
		t.Fatalf("expected 2 exemption lookup calls (1 fail + 1 retry), got %d", got)
	}
	report, err := store.Compliance.FindLatestReportByRepoID(ctx, repo.ID)
	if err != nil {
		t.Fatalf("FindLatestReportByRepoID failed: %v", err)
	}
	if report.ExemptedChecks != 1 || report.Score != 100 {
		t.Fatalf("expected exempted=1 score=100 after retry, got exempted=%d score=%d", report.ExemptedChecks, report.Score)
	}
}

func TestComplianceScheduler_QueueWaitDoesNotTriggerRepoTimeout(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_queue_no_timeout")
	store := repositories.NewStore(db)
	ctx := context.Background()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"confidential","statistics":{"storage_size":10}}`))
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "queue-repo", SSHURL: "s", IsActive: true})

	rules := DefaultComplianceRules()
	for i := range rules {
		rules[i].Enabled = rules[i].CheckKey == "private_repo_required"
	}
	rulesJSON, _ := json.Marshal(rules)
	db.Create(&models.ComplianceBaseline{Name: "b", IsDefault: true, Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	// 每 100ms 产生 1 个令牌，Burst=1
	lim := utils.NewRateLimiter(utils.RateLimiterOptions{
		PerMinute:   600,
		MinuteBurst: 1,
	})
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	chClient.SetRateLimiter(lim)
	// 先消耗初始突发令牌，迫使后续仓库请求排队 ~100ms
	if err := lim.Wait(ctx); err != nil {
		t.Fatalf("warmup Wait failed: %v", err)
	}

	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	// 单仓纯执行超时仅 60ms < 排队等待 100ms
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(60*time.Millisecond, 5*time.Millisecond, 0)
	sched.SetRateLimiter(lim)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	repo := models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "queue-repo", SSHURL: "s", IsActive: true}
	if err := sched.auditSingleRepoWithRetry(ctx, &repo); err != nil {
		t.Fatalf("expected auditSingleRepoWithRetry to succeed despite queue wait > exec budget, got %v", err)
	}
	report, err := store.Compliance.FindLatestReportByRepoID(ctx, 101)
	if err != nil {
		t.Fatalf("FindLatestReportByRepoID failed: %v", err)
	}
	if report.PassedChecks != 1 || report.UnknownChecks != 0 {
		t.Fatalf("expected passed=1 unknown=0, got passed=%d unknown=%d", report.PassedChecks, report.UnknownChecks)
	}
}

func TestComplianceScheduler_SlowRemoteTriggersExecBudgetTimeout(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_slow_exec_timeout")
	store := repositories.NewStore(db)
	ctx := context.Background()

	var detailCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/projects/101" {
			if atomic.AddInt32(&detailCalls, 1) == 1 {
				select {
				case <-r.Context().Done():
					w.WriteHeader(http.StatusRequestTimeout)
					return
				case <-time.After(300 * time.Millisecond):
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"confidential","statistics":{"storage_size":10}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "slow-exec-repo", SSHURL: "s", IsActive: true})

	rules := DefaultComplianceRules()
	for i := range rules {
		rules[i].Enabled = rules[i].CheckKey == "private_repo_required"
	}
	rulesJSON, _ := json.Marshal(rules)
	db.Create(&models.ComplianceBaseline{Name: "b", IsDefault: true, Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	// 第 1 次 300ms 触发 60ms 执行预算超时并重试，第 2 次快速成功
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(60*time.Millisecond, 5*time.Millisecond, 1)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	repo := models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "slow-exec-repo", SSHURL: "s", IsActive: true}
	if err := sched.auditSingleRepoWithRetry(ctx, &repo); err != nil {
		t.Fatalf("expected retry to succeed after slow remote timeout, got %v", err)
	}
	if got := atomic.LoadInt32(&detailCalls); got != 2 {
		t.Fatalf("expected 2 detail calls (1 timeout + 1 retry), got %d", got)
	}
	report, err := store.Compliance.FindLatestReportByRepoID(ctx, 101)
	if err != nil {
		t.Fatalf("FindLatestReportByRepoID failed: %v", err)
	}
	if report.PassedChecks != 1 || report.UnknownChecks != 0 {
		t.Fatalf("expected passed=1 unknown=0 after retry, got passed=%d unknown=%d", report.PassedChecks, report.UnknownChecks)
	}
}

type spyProgressUpdateComplianceRepo struct {
	repositories.ComplianceRepository
	updateCalls int32
}

func (r *spyProgressUpdateComplianceRepo) UpdateAuditJobFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	atomic.AddInt32(&r.updateCalls, 1)
	return r.ComplianceRepository.UpdateAuditJobFields(ctx, id, updates)
}

func TestComplianceScheduler_BatchedProgressFlushReducesDBWrites(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_batched_progress")
	store := repositories.NewStore(db)
	ctx := context.Background()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":1,"visibility":"private","security":"confidential","statistics":{"storage_size":10}}`))
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	const repoCount = 25
	for i := uint(1); i <= repoCount; i++ {
		db.Create(&models.ManagedRepository{
			ID: 1000 + i, ManagedGroupID: 1, Name: fmt.Sprintf("batch-repo-%d", i), SSHURL: "s", IsActive: true,
		})
	}

	rules := DefaultComplianceRules()
	for i := range rules {
		rules[i].Enabled = rules[i].CheckKey == "private_repo_required"
	}
	rulesJSON, _ := json.Marshal(rules)
	db.Create(&models.ComplianceBaseline{Name: "b", IsDefault: true, Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.Compliance.AuditConcurrency = 5
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())

	spyRepo := &spyProgressUpdateComplianceRepo{ComplianceRepository: store.Compliance}
	compSvc := NewComplianceService(spyRepo, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(spyRepo, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0).
		WithProgressFlush(10*time.Second, 10)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	job, alreadyRunning, err := sched.EnqueueAllReposAudit(ctx, models.AuditJobTriggerManual, 1)
	if err != nil || alreadyRunning {
		t.Fatalf("EnqueueAllReposAudit failed: already=%v err=%v", alreadyRunning, err)
	}

	done := waitForJobStatus(t, sched, job.ID, 5*time.Second, func(j *models.ComplianceAuditJob) bool {
		return j.Status == models.AuditJobStatusCompleted
	})

	if done.TotalRepos != repoCount || done.CompletedRepos != repoCount || done.SuccessCount != repoCount || done.FailCount != 0 {
		t.Fatalf("unexpected final job counts: %+v", done)
	}
	// running + total_repos + 最多2次batch flush + 最终态回写 <= 6（远小于逐仓写库 28 次）
	if got := atomic.LoadInt32(&spyRepo.updateCalls); got > 6 {
		t.Fatalf("expected batched progress updates <= 6 for %d repos, got %d", repoCount, got)
	}
}

func TestComplianceScheduler_AuthDeniedCircuitBreakerWhenAllReposFail(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_403_breaker")
	store := repositories.NewStore(db)
	ctx := context.Background()

	var httpCalls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&httpCalls, 1)
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error_code":"CH.00401008","error_msg":"no permission"}`))
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	const repoCount = 6
	for i := uint(1); i <= repoCount; i++ {
		db.Create(&models.ManagedRepository{
			ID: 2000 + i, ManagedGroupID: 1, Name: fmt.Sprintf("deny-repo-%d", i), SSHURL: "s", IsActive: true,
		})
	}

	rules := DefaultComplianceRules()
	for i := range rules {
		rules[i].Enabled = rules[i].CheckKey == "private_repo_required" || rules[i].CheckKey == "disable_merge_by_self"
	}
	rulesJSON, _ := json.Marshal(rules)
	db.Create(&models.ComplianceBaseline{Name: "b", IsDefault: true, Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.Compliance.AuditConcurrency = 1
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0).
		WithAuthDeniedCircuitThreshold(3)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	job, _, err := sched.EnqueueAllReposAudit(ctx, models.AuditJobTriggerManual, 1)
	if err != nil {
		t.Fatalf("EnqueueAllReposAudit failed: %v", err)
	}

	done := waitForJobStatus(t, sched, job.ID, 5*time.Second, func(j *models.ComplianceAuditJob) bool {
		return j.Status == models.AuditJobStatusFailed || j.Status == models.AuditJobStatusCompleted
	})

	if done.Status != models.AuditJobStatusFailed {
		t.Fatalf("expected job status failed on auth-denied circuit trip, got %q", done.Status)
	}
	if !strings.Contains(done.ErrorMessage, "熔断") {
		t.Fatalf("expected circuit breaker message, got %q", done.ErrorMessage)
	}
	if done.CompletedRepos != 3 {
		t.Fatalf("expected circuit trip after 3 denied repos, got completed=%d", done.CompletedRepos)
	}
	if got := atomic.LoadInt32(&httpCalls); got != 3 {
		t.Fatalf("expected 3 HTTP calls (1 per repo before trip), got %d", got)
	}
}

func TestComplianceScheduler_AuthDeniedWarningContinuesWhenHealthyReposExist(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_403_warn_continue")
	store := repositories.NewStore(db)
	ctx := context.Background()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 仓库 3001 和 3005 正常；3002/3003/3004 连续返回 403
		if strings.Contains(r.URL.Path, "/projects/3002") ||
			strings.Contains(r.URL.Path, "/projects/3003") ||
			strings.Contains(r.URL.Path, "/projects/3004") {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code":"CH.00401008","error_msg":"no permission"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":1,"visibility":"private","security":"confidential","statistics":{"storage_size":10}}`))
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	const repoCount = 5
	for i := uint(1); i <= repoCount; i++ {
		db.Create(&models.ManagedRepository{
			ID: 3000 + i, ManagedGroupID: 1, Name: fmt.Sprintf("mixed-repo-%d", i), SSHURL: "s", IsActive: true,
		})
	}

	rules := DefaultComplianceRules()
	for i := range rules {
		rules[i].Enabled = rules[i].CheckKey == "private_repo_required"
	}
	rulesJSON, _ := json.Marshal(rules)
	db.Create(&models.ComplianceBaseline{Name: "b", IsDefault: true, Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)})

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.Compliance.AuditConcurrency = 1
	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, &spyBranchAuditor{}, cfg).
		WithTiming(5*time.Second, 5*time.Millisecond, 0).
		WithAuthDeniedCircuitThreshold(3)
	t.Cleanup(func() {
		sched.Stop()
		sched.Wait()
	})

	job, _, err := sched.EnqueueAllReposAudit(ctx, models.AuditJobTriggerManual, 1)
	if err != nil {
		t.Fatalf("EnqueueAllReposAudit failed: %v", err)
	}

	done := waitForJobStatus(t, sched, job.ID, 5*time.Second, func(j *models.ComplianceAuditJob) bool {
		return j.Status == models.AuditJobStatusCompleted || j.Status == models.AuditJobStatusFailed
	})

	if done.Status != models.AuditJobStatusCompleted {
		t.Fatalf("expected job to complete when healthy repos exist, got status=%q err=%q", done.Status, done.ErrorMessage)
	}
	if done.CompletedRepos != repoCount || done.SuccessCount != repoCount {
		t.Fatalf("expected all %d repos audited, got completed=%d success=%d", repoCount, done.CompletedRepos, done.SuccessCount)
	}
}

func TestComplianceScheduler_CycleLockerAndPostCycleHook(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_sched_lock_hook")
	store := repositories.NewStore(db)
	cfg := &models.Config{}
	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, nil, store.CodeRepos, store.Pipelines, store.Committers, cfg)

	auditor := &spyBranchAuditor{}
	sched := NewComplianceScheduler(store.Compliance, store.ManagedRepos, compSvc, auditor, cfg)

	var hookCalls int32
	var lockReleased int32
	sched.SetPostCycleHook(func(context.Context) {
		atomic.AddInt32(&hookCalls, 1)
	})

	// 1. 锁未获取到时必须跳过整轮周期（不触发 branchAuditor、不创建 job、不触发 postCycleHook）
	sched.SetCycleLocker(func(context.Context) (func(), bool, error) {
		return nil, false, nil
	})
	sched.RunScheduledCycle(context.Background())

	if len(auditor.events) != 0 {
		t.Fatalf("expected 0 branch_audit events when lock not acquired, got %v", auditor.events)
	}
	if atomic.LoadInt32(&hookCalls) != 0 {
		t.Fatalf("expected 0 postCycleHook calls when lock not acquired")
	}

	// 2. 获取到锁后执行完整周期并释放锁且触发 postCycleHook
	sched.SetCycleLocker(func(context.Context) (func(), bool, error) {
		return func() { atomic.AddInt32(&lockReleased, 1) }, true, nil
	})
	sched.RunScheduledCycle(context.Background())

	if len(auditor.events) != 1 {
		t.Fatalf("expected 1 branch_audit event when lock acquired, got %v", auditor.events)
	}
	if atomic.LoadInt32(&hookCalls) != 1 {
		t.Fatalf("expected 1 postCycleHook call, got %d", hookCalls)
	}
	if atomic.LoadInt32(&lockReleased) != 1 {
		t.Fatalf("expected cycle lock released once, got %d", lockReleased)
	}
}
