package services

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/bench"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/clients/star"
	"code-pipeline/services/svcerr"
)

type mockCodeHubClient struct {
	codehub.Client
	createRepoID       uint
	createBranchCalled int
	protectCalled      int
	registerWebhookErr error
}

func (m *mockCodeHubClient) CreateRemoteRepo(_ context.Context, name, groupPath string, _ uint, _, _ string) (uint, string, string, error) {
	return m.createRepoID, "git@example.com:" + groupPath + "/" + name + ".git", "https://example.com/" + groupPath + "/" + name + ".git", nil
}

func (m *mockCodeHubClient) CreateRemoteBranch(_ context.Context, _, _, _ string) error {
	m.createBranchCalled++
	return nil
}

func (m *mockCodeHubClient) ConfigureBranchProtection(_ context.Context, _, _ string) error {
	m.protectCalled++
	return nil
}

func (m *mockCodeHubClient) RegisterWebhook(_ context.Context, _ string, _ map[string]string) error {
	return m.registerWebhookErr
}

func (m *mockCodeHubClient) UpdateRepoSettings(_ context.Context, _ string, _ map[string]string) error {
	return nil
}

type failingBenchClient struct {
	calls int
}

func (f *failingBenchClient) SyncManagedRepoIDsToBench(_ context.Context, _ []uint, _ string) ([]bench.BenchSyncResult, error) {
	f.calls++
	return nil, errors.New("bench downstream timeout")
}

func (f *failingBenchClient) SyncManagedReposToBench(_ context.Context, _ []models.ManagedRepository, _ string) ([]bench.BenchSyncResult, error) {
	return nil, errors.New("bench downstream timeout")
}

func (f *failingBenchClient) SyncManagedRepoWithArchToBench(_ context.Context, _ uint, _ *bench.BenchArchBindingInput, _ uint) (*bench.BenchSyncResult, error) {
	f.calls++
	return nil, errors.New("bench downstream timeout")
}

func (f *failingBenchClient) DeactivateManagedRepoProjectIDsInBench(_ context.Context, _ []string, _ string, _ string) ([]bench.BenchDeactivateResult, error) {
	return nil, nil
}

func (f *failingBenchClient) SyncUserDepartmentsInBench(_ context.Context, userIDs []uint, _ int) (*bench.BenchUserDeptSyncResponse, error) {
	f.calls++
	return nil, errors.New("bench downstream timeout")
}

type failingCreateSchemeRepo struct {
	repositories.PipelineRepository
	selectedPipeline *models.Pipeline
}

func (r *failingCreateSchemeRepo) FindPipelineByIDWithGroup(_ context.Context, _ uint) (*models.Pipeline, error) {
	return r.selectedPipeline, nil
}

func (r *failingCreateSchemeRepo) SelectLeastLoadedPipelineInGroup(_ context.Context, _ uint) (*models.Pipeline, int64, error) {
	return r.selectedPipeline, 0, nil
}

func (r *failingCreateSchemeRepo) CreateScheme(_ context.Context, _ *models.ExecutionScheme) error {
	return errors.New("db insert constraint error")
}

func TestExecutionSchemeService_RollbackOnDBFailureAndLanguageSubset(t *testing.T) {
	pClient := &mockPipelineClient{createRemoteID: "ext-rb-1"}
	repo := &failingCreateSchemeRepo{
		selectedPipeline: &models.Pipeline{ID: 7, PipelineID: "pipe-7", Name: "P7"},
	}
	cfg := &models.Config{}
	cfg.PipelineSystem.RuleSets = map[string]string{"GO": "r1", "PYTHON": "r2"}
	svc := NewExecutionSchemeService(repo, nil, pClient, NewLanguageService(cfg), cfg)

	repoID := uint(1)
	groupID := uint(2)

	// 1. 既无 pipeline_id 也无 group_id -> 400
	_, err := svc.CreateScheme(context.Background(), ExecutionSchemeInput{
		RepositoryID: &repoID,
		Name:         "s1",
		Branchs:      "master",
		Languages:    "GO",
	}, nil)
	if se, ok := svcerr.AsServiceError(err); !ok || se.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when neither pipeline_id nor group_id provided, got %v", err)
	}

	// 2. 本地 DB Create 失败 -> 必须同步回滚远端对象
	_, err = svc.CreateScheme(context.Background(), ExecutionSchemeInput{
		RepositoryID: &repoID,
		GroupID:      &groupID,
		Name:         "s-rollback",
		Branchs:      "master",
		Languages:    "GO",
	}, nil)
	if se, ok := svcerr.AsServiceError(err); !ok || se.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500 on local DB create failure, got %v", err)
	}
	if len(pClient.deletedSchemes) != 1 || pClient.deletedSchemes[0].ExecutionSchemeID != "ext-rb-1" {
		t.Fatalf("expected synchronous remote rollback of ext-rb-1, got %+v", pClient.deletedSchemes)
	}
}

func TestManagedApprovalService_BenchSyncFailureIsolationAndProtectedBranch(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "services_approval_isolation")
	store := repositories.NewStore(db)

	dept := models.Department{Name: "基础研发部"}
	db.Create(&dept)
	prod := models.Subsystem{Identifier: "SVC_PROD", NameCn: "服务产品", NameEn: "SvcProd", Type: "product"}
	db.Create(&prod)
	sub := models.Subsystem{Identifier: "SVC_SUB", NameCn: "服务子系统", NameEn: "SvcSub", Type: "subsystem", ParentID: &prod.ID}
	db.Create(&sub)
	mod := models.Subsystem{Identifier: "SVC_MOD", NameCn: "服务模块", NameEn: "SvcMod", Type: "module", ParentID: &sub.ID}
	db.Create(&mod)

	user := models.User{Username: "u1", Email: "u1@example.com", Name: "U1", IsActive: true}
	reviewer := models.User{Username: "rev1", Email: "rev1@example.com", Name: "Reviewer1", IsActive: true}
	db.Create(&user)
	db.Create(&reviewer)
	db.Create(&models.ApprovalReviewer{
		UserID:       reviewer.ID,
		ApprovalType: "all",
		ScopeType:    "global",
		ScopeID:      0,
		IsActive:     true,
	})
	grp := models.ManagedGroup{ID: 50, Name: "grp", Path: "grp", FullPath: "org/grp"}
	db.Create(&grp)

	ch := &mockCodeHubClient{createRepoID: 5001}
	bench := &failingBenchClient{}
	svc := NewManagedApprovalService(store.Approvals, store.ApprovalReviewers, store.Users, store.ManagedGroups, store.ManagedRepos, ch, bench)

	// 1. CreateApproval 强制 sync_to_bench=true 且强制绑定架构元素
	approval, err := svc.CreateApproval(context.Background(), user.ID, CreateApprovalInput{
		Type:           "repo_create",
		ManagedGroupID: grp.ID,
		RepoName:       "new-svc",
		DepartmentID:   &dept.ID,
		ArchBindMode:   "existing",
		ArchBindings:   []models.ApprovalArchBindingItem{{ElementID: mod.ID}},
	})
	if err != nil {
		t.Fatalf("CreateApproval failed: %v", err)
	}
	if !approval.SyncToBench {
		t.Fatal("expected CreateApproval default sync_to_bench=true")
	}

	// 2. 审批通过时即便 Bench 同步失败，仍应隔离错误并记录 partial_failed 供后续补偿重试
	_, approved, err := svc.Approve(context.Background(), approval.ID, reviewer.ID, "ok", nil, "")
	if err != nil {
		t.Fatalf("Approve should succeed with partial_failed when bench sync fails, got %v", err)
	}
	if approved.Status != "approved" || approved.ProvisionStatus != "partial_failed" || approved.RepoID == nil || *approved.RepoID != 5001 {
		t.Fatalf("unexpected approved record: %+v", approved)
	}
	if bench.calls != 1 {
		t.Fatalf("expected 1 bench sync attempt, got %d", bench.calls)
	}

	// 3. 保护分支审批自动落库保护规则
	repoID := uint(5001)
	brApp, err := svc.CreateApproval(context.Background(), user.ID, CreateApprovalInput{
		Type:         "protected_branch",
		RepoID:       &repoID,
		TargetBranch: "release/v1",
		BaseBranch:   "master",
	})
	if err != nil {
		t.Fatalf("CreateApproval protected_branch failed: %v", err)
	}
	if _, _, err := svc.Approve(context.Background(), brApp.ID, reviewer.ID, "lgtm", nil, ""); err != nil {
		t.Fatalf("Approve protected_branch failed: %v", err)
	}
	if ch.createBranchCalled != 1 || ch.protectCalled != 1 {
		t.Fatalf("expected remote branch + protection configured, got create=%d protect=%d", ch.createBranchCalled, ch.protectCalled)
	}
	rules, err := store.ManagedRepos.ListProtectedBranchRules(context.Background(), repoID)
	if err != nil || len(rules) != 1 || rules[0].BranchPattern != "release/v1" {
		t.Fatalf("expected protected branch rule persisted, got %+v (err=%v)", rules, err)
	}
}

func TestCommitterService_CacheRefreshLifecycle(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "services_committer_cache")
	store := repositories.NewStore(db)
	cache := NewCommitterCache()
	svc := NewCommitterService(store.Committers, store.Users, store.ManagedRepos, nil, nil, cache)
	ctx := context.Background()

	// Create 刷新缓存
	cm, err := svc.CreateCommitter(ctx, CreateCommitterInput{Account: "c001", Role: "Committer"}, 1)
	if err != nil {
		t.Fatalf("CreateCommitter failed: %v", err)
	}
	if !cache.IsActive("c001") {
		t.Fatal("expected c001 active in cache after create")
	}

	// Dismiss 刷新缓存 -> 立即失效
	if _, _, err := svc.DismissCommitter(ctx, cm.ID, 1); err != nil {
		t.Fatalf("DismissCommitter failed: %v", err)
	}
	if cache.IsActive("c001") {
		t.Fatal("expected c001 inactive in cache after dismiss")
	}

	// Reactivate 刷新缓存 -> 重新生效
	if _, _, err := svc.ReactivateCommitter(ctx, cm.ID, 1); err != nil {
		t.Fatalf("ReactivateCommitter failed: %v", err)
	}
	if !cache.IsActive("c001") {
		t.Fatal("expected c001 active in cache after reactivate")
	}

	// Delete 刷新缓存 -> 移除
	if _, err := svc.DeleteCommitter(ctx, cm.ID); err != nil {
		t.Fatalf("DeleteCommitter failed: %v", err)
	}
	if cache.IsActive("c001") {
		t.Fatal("expected c001 removed from cache after delete")
	}
}

func TestManagedApprovalService_WebhookFailureDoesNotHardcodeTrue(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "services_approval_webhook_fail")
	store := repositories.NewStore(db)

	dept := models.Department{Name: "基础研发部"}
	db.Create(&dept)
	prod := models.Subsystem{Identifier: "WH_PROD", NameCn: "P", NameEn: "P", Type: "product"}
	db.Create(&prod)
	sub := models.Subsystem{Identifier: "WH_SUB", NameCn: "S", NameEn: "S", Type: "subsystem", ParentID: &prod.ID}
	db.Create(&sub)
	mod := models.Subsystem{Identifier: "WH_MOD", NameCn: "M", NameEn: "M", Type: "module", ParentID: &sub.ID}
	db.Create(&mod)

	user := models.User{Username: "u_wh", Email: "u_wh@example.com", Name: "UWH", IsActive: true}
	reviewer := models.User{Username: "rev_wh", Email: "rev_wh@example.com", Name: "RevWH", IsActive: true}
	db.Create(&user)
	db.Create(&reviewer)
	db.Create(&models.ApprovalReviewer{UserID: reviewer.ID, ApprovalType: "all", ScopeType: "global", IsActive: true})
	grp := models.ManagedGroup{ID: 60, Name: "grp", Path: "grp", FullPath: "org/grp"}
	db.Create(&grp)

	ch := &mockCodeHubClient{createRepoID: 6001, registerWebhookErr: errors.New("webhook registration 500")}
	bench := &failingBenchClient{}
	svc := NewManagedApprovalService(store.Approvals, store.ApprovalReviewers, store.Users, store.ManagedGroups, store.ManagedRepos, ch, bench)

	approval, err := svc.CreateApproval(context.Background(), user.ID, CreateApprovalInput{
		Type:           "repo_create",
		ManagedGroupID: grp.ID,
		RepoName:       "wh-fail-svc",
		DepartmentID:   &dept.ID,
		ArchBindMode:   "existing",
		ArchBindings:   []models.ApprovalArchBindingItem{{ElementID: mod.ID}},
	})
	if err != nil {
		t.Fatalf("CreateApproval failed: %v", err)
	}
	if _, _, err := svc.Approve(context.Background(), approval.ID, reviewer.ID, "ok", nil, ""); err != nil {
		t.Fatalf("Approve failed: %v", err)
	}

	repo, err := store.ManagedRepos.FindByID(context.Background(), 6001)
	if err != nil {
		t.Fatalf("FindByID failed: %v", err)
	}
	if repo.WebhookRegistered {
		t.Fatalf("expected WebhookRegistered=false when RegisterWebhook fails, got true")
	}
}

type mockStarClient struct {
	items []star.StarCommitterData
}

func (m *mockStarClient) QueryCommitterList(_ context.Context, _, _ int, _ map[string]string) (*star.StarQueryResponse, error) {
	return &star.StarQueryResponse{}, nil
}

func (m *mockStarClient) FetchAllCommitters(_ context.Context, _ map[string]string) ([]star.StarCommitterData, error) {
	return m.items, nil
}

type mockDeptSyncBenchClient struct {
	bench.BenchSyncClient
	gotUserIDs    []uint
	gotStaleHours int
	resp          *bench.BenchUserDeptSyncResponse
	err           error
}

func (m *mockDeptSyncBenchClient) SyncUserDepartmentsInBench(_ context.Context, userIDs []uint, staleAfterHours int) (*bench.BenchUserDeptSyncResponse, error) {
	m.gotUserIDs = append([]uint(nil), userIDs...)
	m.gotStaleHours = staleAfterHours
	return m.resp, m.err
}

func TestCommitterService_SyncFromStarWithDepartmentSync(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "services_committer_star_dept")
	store := repositories.NewStore(db)
	ctx := context.Background()

	existingUser := models.User{
		EmployeeID: "00010001",
		Name:       "Alice",
		Email:      "alice@example.com",
		Username:   "alice@example.com",
		IsActive:   true,
	}
	if err := db.Create(&existingUser).Error; err != nil {
		t.Fatalf("create existing user: %v", err)
	}
	// 预先存在且已绑定 UserID 的 Committer
	preLinked := models.ManagedCommitter{
		UserID:  &existingUser.ID,
		Account: "a00010001",
		Status:  "active",
		Role:    "Committer",
	}
	if err := db.Create(&preLinked).Error; err != nil {
		t.Fatalf("create preLinked committer: %v", err)
	}

	star := &mockStarClient{
		items: []star.StarCommitterData{
			{ID: 1, Name: "Alice", Account: "a00010001", Role: "Committer", Type: "软件开发", Status: "normal"},
			{ID: 2, Name: "Bob", Account: "b00020002", Role: "Committer", Type: "测试开发", Status: "normal"},
			// 同一用户再次出现以验证去重
			{ID: 3, Name: "AliceDup", Account: "a00010001", Role: "Committer", Type: "软件开发", Status: "normal"},
		},
	}

	// 1. 正常联动 code-bench 部门同步
	bench := &mockDeptSyncBenchClient{
		resp: &bench.BenchUserDeptSyncResponse{
			Enabled: true,
			Total:   2,
			Synced:  1,
			Skipped: 1,
			Failed:  0,
		},
	}
	svc := NewCommitterService(store.Committers, store.Users, store.ManagedRepos, star, bench, NewCommitterCache())
	res, err := svc.SyncFromStar(ctx, nil, 1)
	if err != nil {
		t.Fatalf("SyncFromStar failed: %v", err)
	}
	if res.AutoCreatedUsers != 1 || res.New != 1 {
		t.Fatalf("unexpected star sync counts: %+v", res)
	}
	if len(bench.gotUserIDs) != 2 || bench.gotStaleHours != 24 {
		t.Fatalf("expected 2 deduplicated userIDs with staleHours=24, got ids=%v stale=%d", bench.gotUserIDs, bench.gotStaleHours)
	}
	if !res.DeptSyncEnabled || res.DeptSynced != 1 || res.DeptSkipped != 1 || res.DeptFailed != 0 {
		t.Fatalf("unexpected dept sync summary on star.SyncResult: %+v", res)
	}

	// 2. code-bench 调用失败时主同步不失败，并记录 DeptFailed
	failBench := &mockDeptSyncBenchClient{
		err: errors.New("bench unreachable"),
	}
	svcFail := NewCommitterService(store.Committers, store.Users, store.ManagedRepos, star, failBench, NewCommitterCache())
	resFail, err := svcFail.SyncFromStar(ctx, nil, 1)
	if err != nil {
		t.Fatalf("expected SyncFromStar to tolerate bench failure, got error: %v", err)
	}
	if resFail.DeptSyncEnabled || resFail.DeptFailed != 2 {
		t.Fatalf("expected DeptSyncEnabled=false and DeptFailed=2 on bench error, got %+v", resFail)
	}
}
