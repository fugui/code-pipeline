package pipeline

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	pipelineclient "code-pipeline/services/clients/pipeline"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

type mockPipelineRepoForSync struct {
	repositories.PipelineRepository
	pipeline       *models.Pipeline
	localSchemes   []models.ExecutionScheme
	createdSchemes []models.ExecutionScheme
	savedSchemes   []models.ExecutionScheme
	deletedIDs     []uint
	updatedFields  map[uint]map[string]interface{}
}

func (m *mockPipelineRepoForSync) FindPipelineByBusinessOrLocalID(_ context.Context, _ string) (*models.Pipeline, error) {
	if m.pipeline == nil {
		return nil, repositories.ErrNotFound
	}
	return m.pipeline, nil
}

func (m *mockPipelineRepoForSync) FindPipelineByID(_ context.Context, _ uint) (*models.Pipeline, error) {
	if m.pipeline == nil {
		return nil, repositories.ErrNotFound
	}
	return m.pipeline, nil
}

func (m *mockPipelineRepoForSync) ListSchemesByPipelineID(_ context.Context, _ uint, _ bool) ([]models.ExecutionScheme, error) {
	return m.localSchemes, nil
}

func (m *mockPipelineRepoForSync) FindSchemeByIDAndPipelineID(_ context.Context, id, _ uint) (*models.ExecutionScheme, error) {
	for i := range m.localSchemes {
		if m.localSchemes[i].ID == id {
			cp := m.localSchemes[i]
			return &cp, nil
		}
	}
	return nil, repositories.ErrNotFound
}

func (m *mockPipelineRepoForSync) FindSchemeByIDPreloaded(_ context.Context, id uint) (*models.ExecutionScheme, error) {
	for i := range m.localSchemes {
		if m.localSchemes[i].ID == id {
			cp := m.localSchemes[i]
			return &cp, nil
		}
	}
	return nil, repositories.ErrNotFound
}

func (m *mockPipelineRepoForSync) CreateSchemeOmitAssoc(_ context.Context, scheme *models.ExecutionScheme) error {
	m.createdSchemes = append(m.createdSchemes, *scheme)
	return nil
}

func (m *mockPipelineRepoForSync) SaveSchemeOmitAssoc(_ context.Context, scheme *models.ExecutionScheme) error {
	m.savedSchemes = append(m.savedSchemes, *scheme)
	return nil
}

func (m *mockPipelineRepoForSync) DeleteSchemesByIDsAndPipeline(_ context.Context, ids []uint, _ uint) error {
	m.deletedIDs = append(m.deletedIDs, ids...)
	return nil
}

func (m *mockPipelineRepoForSync) UpdateSchemeFields(_ context.Context, id uint, updates map[string]interface{}) error {
	if m.updatedFields == nil {
		m.updatedFields = make(map[uint]map[string]interface{})
	}
	m.updatedFields[id] = updates
	return nil
}

type mockCodeRepoForSync struct {
	repositories.CodeRepoRepository
	repos []models.Repository
}

func (m *mockCodeRepoForSync) ListAll(_ context.Context) ([]models.Repository, error) {
	return m.repos, nil
}

func (m *mockCodeRepoForSync) FindByID(_ context.Context, id uint) (*models.Repository, error) {
	for i := range m.repos {
		if m.repos[i].ID == id {
			cp := m.repos[i]
			return &cp, nil
		}
	}
	return nil, repositories.ErrNotFound
}

func (m *mockCodeRepoForSync) UpdateCheckerTask(_ context.Context, _ uint, _, _ string) error {
	return nil
}

type mockPipelineClient struct {
	pipelineclient.Client
	mrBindings        []models.MRBinding
	remoteSchemes     []models.RemoteExecutionScheme
	remotePlans       []models.RemoteExecutionPlan
	fetchErr          error
	createRemoteID    string
	deleteRemoteErr   error
	createBindingID   string
	createPlanID      string
	deletedSchemes    []models.ExecutionScheme
	updatedSchemes    []models.ExecutionScheme
	updatedMRBinding  int
	updateMRBindingFn func(ctx context.Context) error
	createBindingFn   func(ctx context.Context) (string, error)
}

func (m *mockPipelineClient) ResolveOperatorIdentifier(_ context.Context) string { return "tester" }
func (m *mockPipelineClient) FetchRemotePipelineInfo(_ context.Context, _ string, _ map[string]string) (*models.Pipeline, error) {
	return nil, m.fetchErr
}
func (m *mockPipelineClient) FetchRemoteExecutionSchemes(_ context.Context, _ string, _ map[string]string) ([]models.RemoteExecutionScheme, error) {
	return m.remoteSchemes, m.fetchErr
}
func (m *mockPipelineClient) FetchRemoteExecutionPlans(_ context.Context, _ string, _ map[string]string) ([]models.RemoteExecutionPlan, error) {
	return m.remotePlans, m.fetchErr
}
func (m *mockPipelineClient) FetchRemoteMRBindings(_ context.Context, _ string, _ map[string]string) ([]models.MRBinding, error) {
	return m.mrBindings, m.fetchErr
}
func (m *mockPipelineClient) SyncUpdateCheckerTaskRemote(_ context.Context, taskID, _, _, _, _ string, _ map[string]string) (string, error) {
	return taskID, nil
}
func (m *mockPipelineClient) QueryCheckerTaskInfo(_ context.Context, _ string, _ map[string]string) ([]models.CheckerTaskInfo, error) {
	return nil, nil
}
func (m *mockPipelineClient) GetCheckerTaskName(_ context.Context, searchName, _ string, _ map[string]string) (string, error) {
	return searchName, nil
}
func (m *mockPipelineClient) CreateMRBindingStep(ctx context.Context, _ string, _ *models.ExecutionScheme, _, _ string, _ map[string]string) (string, error) {
	if m.createBindingFn != nil {
		return m.createBindingFn(ctx)
	}
	return m.createBindingID, nil
}
func (m *mockPipelineClient) SyncUpdateMRBindingRemote(ctx context.Context, _ *models.ExecutionScheme, _ string, _ map[string]string) error {
	m.updatedMRBinding++
	if m.updateMRBindingFn != nil {
		return m.updateMRBindingFn(ctx)
	}
	return nil
}
func (m *mockPipelineClient) SyncDeleteMRBindingRemote(_ context.Context, _ *models.ExecutionScheme, _ map[string]string) error {
	return nil
}
func (m *mockPipelineClient) SyncUpdateExecutionSchemeRemote(_ context.Context, scheme *models.ExecutionScheme, _ string, _ map[string]string) error {
	m.updatedSchemes = append(m.updatedSchemes, *scheme)
	return nil
}
func (m *mockPipelineClient) CreateExecutionPlanStep(_ context.Context, _ string, _ *models.ExecutionScheme, _ string, _ map[string]string) (string, error) {
	return m.createPlanID, nil
}
func (m *mockPipelineClient) SyncDeleteExecutionPlanRemote(_ context.Context, _ string, _ map[string]string) error {
	return nil
}
func (m *mockPipelineClient) SyncDeleteCheckerTaskRemote(_ context.Context, _ string, _ map[string]string) error {
	return nil
}
func (m *mockPipelineClient) SyncCreateExecutionSchemeRemote(_ context.Context, _ string, _ *models.ExecutionScheme, _ map[string]string) (string, error) {
	return m.createRemoteID, nil
}
func (m *mockPipelineClient) SyncDeleteExecutionSchemeRemote(_ context.Context, scheme models.ExecutionScheme, _ map[string]string) error {
	m.deletedSchemes = append(m.deletedSchemes, scheme)
	return m.deleteRemoteErr
}
func (m *mockPipelineClient) SyncRunExecutionSchemeRemote(_ context.Context, _ models.ExecutionScheme, _ map[string]string) (string, error) {
	return "job-1", nil
}
func (m *mockPipelineClient) CheckRepoAuthorized(_ context.Context, _ string, _ map[string]string) (string, error) {
	return "auth-1", nil
}
func (m *mockPipelineClient) GetRepoBranchesRemote(_ context.Context, _, _ string, _ map[string]string) ([]string, error) {
	return []string{"master"}, nil
}

func TestPipelineSyncService_CalculateDiff_FourQuadrants(t *testing.T) {
	repo1 := models.Repository{ID: 10, Name: "svc-a", URL: "https://git.example.com/org/svc-a.git"}
	repo2 := models.Repository{ID: 20, Name: "svc-b", URL: "https://git.example.com/org/svc-b.git"}

	pRepo := &mockPipelineRepoForSync{
		pipeline: &models.Pipeline{ID: 1, PipelineID: "pipe-code-1", Name: "主构建流水线"},
		localSchemes: []models.ExecutionScheme{
			// 1. 与远端完全一致 -> Unchanged
			{
				ID: 101, LocalPipelineID: 1, RepositoryID: 10, Repository: &repo1,
				Name: "unchanged-scheme", ExecutionSchemeID: "ext-unchanged",
				Branch: "master", MRTrigger: true, MRBindingID: "mr-1", MRBindingName: "unchanged-scheme",
				DailyBuild: true, ExecutionPlanID: "plan-1", ExecutionPlanName: "daily-1",
			},
			// 2. 分支与计划与远端不同 -> Update
			{
				ID: 102, LocalPipelineID: 1, RepositoryID: 20, Repository: &repo2,
				Name: "updated-scheme", ExecutionSchemeID: "ext-updated",
				Branch: "develop", MRTrigger: false, DailyBuild: false,
			},
			// 3. 远端已删除 -> Delete
			{
				ID: 103, LocalPipelineID: 1, RepositoryID: 20, Repository: &repo2,
				Name: "local-only-scheme", ExecutionSchemeID: "ext-gone",
				Branch: "release", MRTrigger: true, DailyBuild: false,
			},
		},
	}
	cRepo := &mockCodeRepoForSync{repos: []models.Repository{repo1, repo2}}
	pClient := &mockPipelineClient{
		remoteSchemes: []models.RemoteExecutionScheme{
			{ID: "ext-unchanged", Name: "unchanged-scheme"},
			{ID: "ext-updated", Name: "updated-scheme"},
			{ID: "ext-new", Name: "remote-only-scheme", CustomParameter: `{"buildParameters":[{"name":"repository","value":"https://git.example.com/org/svc-a.git"},{"name":"branch","value":"main"}]}`},
		},
		mrBindings: []models.MRBinding{
			{ID: "mr-1", SchemeID: "ext-unchanged", SchemeName: "unchanged-scheme", Branches: "master", CodeURL: "https://git.example.com/org/svc-a.git"},
			{ID: "mr-2", SchemeID: "ext-updated", SchemeName: "updated-scheme", Branches: "master", CodeURL: "https://git.example.com/org/svc-b.git"},
		},
		remotePlans: []models.RemoteExecutionPlan{
			{ID: "plan-1", PfkSchemeID: "ext-unchanged", ScheduleName: "daily-1"},
			{ID: "plan-2", PfkSchemeID: "ext-updated", ScheduleName: "daily-2"},
		},
	}

	svc := NewPipelineSyncService(pRepo, cRepo, nil, pClient)
	diff, err := svc.CalculateDiff(context.Background(), "pipe-code-1", nil)
	if err != nil {
		t.Fatalf("CalculateDiff failed: %v", err)
	}

	if diff.Summary.AddCount != 1 || diff.Summary.UpdateCount != 1 || diff.Summary.DeleteCount != 1 || diff.Summary.UnchangedCount != 1 {
		t.Fatalf("unexpected diff summary: %+v", diff.Summary)
	}
	if diff.DiffDetails.AddList[0].RemoteSchemeID != "ext-new" || diff.DiffDetails.AddList[0].RepositoryID != 10 {
		t.Fatalf("unexpected add item: %+v", diff.DiffDetails.AddList[0])
	}
	if len(diff.DiffDetails.UpdateList[0].Changes) < 3 {
		t.Fatalf("expected branch + mr_binding + execution_plan changes, got %+v", diff.DiffDetails.UpdateList[0].Changes)
	}
	if diff.DiffDetails.DeleteList[0].LocalID != 103 {
		t.Fatalf("unexpected delete item: %+v", diff.DiffDetails.DeleteList[0])
	}
	if diff.DiffDetails.UnchangedList[0].LocalID != 101 {
		t.Fatalf("unexpected unchanged item: %+v", diff.DiffDetails.UnchangedList[0])
	}
}

func TestPipelineSyncService_ConfirmSyncAndSingleItem(t *testing.T) {
	pRepo := &mockPipelineRepoForSync{
		pipeline: &models.Pipeline{ID: 1, PipelineID: "pipe-1", Name: "P1"},
		localSchemes: []models.ExecutionScheme{
			{ID: 10, LocalPipelineID: 1, Name: "s1", ExecutionSchemeID: "ext-1", Branch: "master", MRTrigger: true},
		},
	}
	pClient := &mockPipelineClient{
		createRemoteID:  "ext-created",
		createBindingID: "mr-new",
		createPlanID:    "plan-new",
	}
	svc := NewPipelineSyncService(pRepo, &mockCodeRepoForSync{}, nil, pClient)

	// 1. ConfirmSync 批量应用增删改
	err := svc.ConfirmSync(context.Background(), ConfirmSyncRequest{
		PipelineID:     1,
		AddSchemes:     []models.ExecutionScheme{{Name: "add-1"}},
		UpdateSchemes:  []models.ExecutionScheme{{ID: 10, Name: "upd-1"}},
		DeleteLocalIDs: []uint{99},
	})
	if err != nil {
		t.Fatalf("ConfirmSync failed: %v", err)
	}
	if len(pRepo.createdSchemes) != 1 || len(pRepo.savedSchemes) != 1 || len(pRepo.deletedIDs) != 1 {
		t.Fatalf("ConfirmSync did not apply all mutations: created=%d saved=%d deleted=%d",
			len(pRepo.createdSchemes), len(pRepo.savedSchemes), len(pRepo.deletedIDs))
	}

	// 2. SyncSingleItem pull_to_local 更新 mr_binding
	msg, err := svc.SyncSingleItem(context.Background(), SyncSingleItemRequest{
		PipelineID: 1,
		Direction:  "pull_to_local",
		Category:   "mr_binding",
		LocalID:    10,
		SchemeData: models.ExecutionScheme{MRTrigger: true, MRBindingID: "mr-pulled", Branch: "release"},
	}, nil)
	if err != nil || msg == "" {
		t.Fatalf("pull_to_local failed: msg=%q err=%v", msg, err)
	}

	// 3. SyncSingleItem push_to_remote 创建 MR 绑定
	msg, err = svc.SyncSingleItem(context.Background(), SyncSingleItemRequest{
		PipelineID:     1,
		Direction:      "push_to_remote",
		Category:       "mr_binding",
		LocalID:        10,
		RemoteSchemeID: "ext-1",
	}, nil)
	if err != nil || msg == "" {
		t.Fatalf("push_to_remote mr_binding failed: msg=%q err=%v", msg, err)
	}
	if pRepo.updatedFields[10]["mr_binding_id"] != "mr-new" {
		t.Fatalf("expected mr_binding_id written back, got %+v", pRepo.updatedFields[10])
	}

	// 4. 非法方向返回 400
	if _, err := svc.SyncSingleItem(context.Background(), SyncSingleItemRequest{
		PipelineID: 1,
		Direction:  "invalid_dir",
	}, nil); err == nil {
		t.Fatal("expected error for invalid direction")
	}

	// 5. SSO 过期错误透传（保留 %w 包装链）
	pClient.deleteRemoteErr = utils.ErrSSOExpired
	_, err = svc.SyncSingleItem(context.Background(), SyncSingleItemRequest{
		PipelineID: 1,
		Direction:  "push_to_remote",
		Action:     "delete_remote",
	}, nil)
	if !errors.Is(err, utils.ErrSSOExpired) {
		t.Fatalf("expected ErrSSOExpired to be preserved in error chain, got %v", err)
	}
}

type ctxCheckingPipelineRepo struct {
	*mockPipelineRepoForSync
	lastUpdateCtxErr error
}

func (r *ctxCheckingPipelineRepo) UpdateSchemeFields(ctx context.Context, id uint, updates map[string]interface{}) error {
	r.lastUpdateCtxErr = ctx.Err()
	if r.lastUpdateCtxErr != nil {
		return r.lastUpdateCtxErr
	}
	return r.mockPipelineRepoForSync.UpdateSchemeFields(ctx, id, updates)
}

func TestPipelineSyncService_PushToRemoteTimeoutAndDBPersistIsolation(t *testing.T) {
	t.Run("remote timeout maps to 504 svcerr.ServiceError", func(t *testing.T) {
		pRepo := &mockPipelineRepoForSync{
			pipeline: &models.Pipeline{ID: 1, PipelineID: "pipe-1", Name: "P1"},
			localSchemes: []models.ExecutionScheme{
				{ID: 10, LocalPipelineID: 1, Name: "s1", ExecutionSchemeID: "ext-1", Branch: "master", MRTrigger: true, MRBindingID: "mr-1"},
			},
		}
		pClient := &mockPipelineClient{
			updateMRBindingFn: func(_ context.Context) error {
				return context.DeadlineExceeded
			},
		}
		svc := NewPipelineSyncService(pRepo, &mockCodeRepoForSync{}, nil, pClient)
		_, err := svc.SyncSingleItem(context.Background(), SyncSingleItemRequest{
			PipelineID:     1,
			Direction:      "push_to_remote",
			Category:       "mr_binding",
			LocalID:        10,
			RemoteSchemeID: "ext-1",
		}, nil)
		se, ok := svcerr.AsServiceError(err)
		if !ok || se.StatusCode != http.StatusGatewayTimeout {
			t.Fatalf("expected 504 svcerr.ServiceError on remote timeout, got err=%v", err)
		}
	})

	t.Run("DB write-back uses independent ctx when outer ctx expires after remote success", func(t *testing.T) {
		baseRepo := &mockPipelineRepoForSync{
			pipeline: &models.Pipeline{ID: 1, PipelineID: "pipe-1", Name: "P1"},
			localSchemes: []models.ExecutionScheme{
				{ID: 10, LocalPipelineID: 1, Name: "s1", ExecutionSchemeID: "ext-1", Branch: "master", MRTrigger: true},
			},
		}
		pRepo := &ctxCheckingPipelineRepo{mockPipelineRepoForSync: baseRepo}

		ctx, cancel := context.WithCancel(context.Background())
		pClient := &mockPipelineClient{
			createBindingFn: func(_ context.Context) (string, error) {
				// 模拟远端请求已成功，同时外层 ctx 紧接着过期/取消
				cancel()
				return "mr-created-after-cancel", nil
			},
		}
		svc := NewPipelineSyncService(pRepo, &mockCodeRepoForSync{}, nil, pClient)
		msg, err := svc.SyncSingleItem(ctx, SyncSingleItemRequest{
			PipelineID:     1,
			Direction:      "push_to_remote",
			Category:       "mr_binding",
			LocalID:        10,
			RemoteSchemeID: "ext-1",
		}, nil)
		if err != nil || msg == "" {
			t.Fatalf("expected SyncSingleItem to succeed, got msg=%q err=%v", msg, err)
		}
		if pRepo.lastUpdateCtxErr != nil {
			t.Fatalf("expected independent DB ctx without cancel, got err=%v", pRepo.lastUpdateCtxErr)
		}
		if baseRepo.updatedFields[10]["mr_binding_id"] != "mr-created-after-cancel" {
			t.Fatalf("expected mr_binding_id persisted despite outer cancel, got %+v", baseRepo.updatedFields[10])
		}
		_ = time.Second
	})
}
