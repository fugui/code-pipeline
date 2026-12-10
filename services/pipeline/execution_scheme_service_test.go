package pipeline

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
	pipelineclient "code-pipeline/services/clients/pipeline"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

type schemeTestPipelineClient struct {
	pipelineclient.Client
	createSchemeFn func(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, headers map[string]string) (string, error)
	deletePlanFn   func(ctx context.Context, planID string, headers map[string]string) error
	createPlanFn   func(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID string, headers map[string]string) (string, error)
	runSchemeFn    func(ctx context.Context, scheme models.ExecutionScheme, headers map[string]string) (string, error)
	operatorID     string
}

func (m *schemeTestPipelineClient) ResolveOperatorIdentifier(_ context.Context) string {
	if m.operatorID != "" {
		return m.operatorID
	}
	return "u000123"
}

func (m *schemeTestPipelineClient) SyncCreateExecutionSchemeRemote(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, headers map[string]string) (string, error) {
	if m.createSchemeFn != nil {
		return m.createSchemeFn(ctx, pipelineBusinessID, scheme, headers)
	}
	return "ext-new", nil
}

func (m *schemeTestPipelineClient) SyncUpdateExecutionSchemeRemote(_ context.Context, _ *models.ExecutionScheme, _ string, _ map[string]string) error {
	return nil
}

func (m *schemeTestPipelineClient) SyncDeleteExecutionPlanRemote(ctx context.Context, planID string, headers map[string]string) error {
	if m.deletePlanFn != nil {
		return m.deletePlanFn(ctx, planID, headers)
	}
	return nil
}

func (m *schemeTestPipelineClient) CreateExecutionPlanStep(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID string, headers map[string]string) (string, error) {
	if m.createPlanFn != nil {
		return m.createPlanFn(ctx, pipelineBusinessID, scheme, schemeID, headers)
	}
	return "plan-recreated", nil
}

func (m *schemeTestPipelineClient) SyncRunExecutionSchemeRemote(ctx context.Context, scheme models.ExecutionScheme, headers map[string]string) (string, error) {
	if m.runSchemeFn != nil {
		return m.runSchemeFn(ctx, scheme, headers)
	}
	return "job-123", nil
}

func TestExecutionSchemeService_UpdateScheme_DailyBuildTimeClearsDirtyIDAndSurfacesSSO(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "svc_scheme_plan_opt")
	store := repositories.NewStore(db)
	ctx := context.Background()

	p := models.Pipeline{PipelineID: "pipe-biz-1", Name: "P1", OwnerID: "owner-1", Status: "active"}
	if err := db.Create(&p).Error; err != nil {
		t.Fatalf("create pipeline: %v", err)
	}
	repo := models.Repository{Name: "repo-1", HTTPURL: "https://example.com/org/repo-1.git"}
	if err := db.Create(&repo).Error; err != nil {
		t.Fatalf("create repo: %v", err)
	}

	t.Run("clears DB execution_plan_id immediately after old plan delete even if recreate fails", func(t *testing.T) {
		scheme := models.ExecutionScheme{
			LocalPipelineID:   p.ID,
			RepositoryID:      repo.ID,
			Name:              "scheme-time-change",
			Branch:            "master",
			Languages:         "GO",
			ExecutionSchemeID: "ext-s-1",
			DailyBuild:        true,
			DailyBuildTime:    "01:00",
			ExecutionPlanID:   "old-plan-id-1",
			ExecutionPlanName: "scheme-time-change",
		}
		if err := db.Create(&scheme).Error; err != nil {
			t.Fatalf("create scheme: %v", err)
		}

		deletedOld := false
		client := &schemeTestPipelineClient{
			deletePlanFn: func(_ context.Context, planID string, _ map[string]string) error {
				if planID != "old-plan-id-1" {
					t.Errorf("expected delete old-plan-id-1, got %q", planID)
				}
				deletedOld = true
				return nil
			},
			createPlanFn: func(_ context.Context, _ string, _ *models.ExecutionScheme, _ string, _ map[string]string) (string, error) {
				// 校验删除成功后、新建执行前 DB 已经清空旧计划 ID
				var mid models.ExecutionScheme
				if err := db.First(&mid, scheme.ID).Error; err != nil {
					t.Fatalf("query mid scheme: %v", err)
				}
				if mid.ExecutionPlanID != "" || mid.ExecutionPlanName != "" {
					t.Errorf("expected DB execution_plan_id/name cleared before recreate, got id=%q name=%q", mid.ExecutionPlanID, mid.ExecutionPlanName)
				}
				return "", errors.New("remote create timeout")
			},
		}

		dailyTrue := true
		svc := NewExecutionSchemeService(store.Pipelines, store.CodeRepos, client, nil, &models.Config{})
		_, updated, err := svc.UpdateScheme(ctx, scheme.ID, ExecutionSchemeInput{
			RepositoryID:   &repo.ID,
			Name:           scheme.Name,
			Branchs:        scheme.Branch,
			Languages:      scheme.Languages,
			DailyBuild:     &dailyTrue,
			DailyBuildTime: "02:30",
		}, nil)
		if err != nil {
			t.Fatalf("UpdateScheme returned unexpected error: %v", err)
		}
		if !deletedOld {
			t.Fatal("expected old plan delete to be called")
		}
		if updated.ExecutionPlanID != "" || updated.ExecutionPlanName != "" {
			t.Fatalf("expected returned scheme plan fields cleared, got id=%q name=%q", updated.ExecutionPlanID, updated.ExecutionPlanName)
		}

		var persisted models.ExecutionScheme
		if err := db.First(&persisted, scheme.ID).Error; err != nil {
			t.Fatalf("reload persisted scheme: %v", err)
		}
		if persisted.ExecutionPlanID != "" || persisted.ExecutionPlanName != "" {
			t.Fatalf("expected DB execution_plan_id/name cleared after failed recreate, got id=%q name=%q", persisted.ExecutionPlanID, persisted.ExecutionPlanName)
		}
	})

	t.Run("surfaces ErrSSOExpired instead of swallowing as Warning", func(t *testing.T) {
		scheme := models.ExecutionScheme{
			LocalPipelineID:   p.ID,
			RepositoryID:      repo.ID,
			Name:              "scheme-sso-expired",
			Branch:            "master",
			Languages:         "GO",
			ExecutionSchemeID: "ext-s-2",
			DailyBuild:        true,
			DailyBuildTime:    "01:00",
			ExecutionPlanID:   "old-plan-id-2",
			ExecutionPlanName: "scheme-sso-expired",
		}
		if err := db.Create(&scheme).Error; err != nil {
			t.Fatalf("create scheme: %v", err)
		}

		client := &schemeTestPipelineClient{
			deletePlanFn: func(_ context.Context, _ string, _ map[string]string) error {
				return utils.ErrSSOExpired
			},
		}
		dailyFalse := false
		svc := NewExecutionSchemeService(store.Pipelines, store.CodeRepos, client, nil, &models.Config{})
		_, _, err := svc.UpdateScheme(ctx, scheme.ID, ExecutionSchemeInput{
			RepositoryID: &repo.ID,
			Name:         scheme.Name,
			Branchs:      scheme.Branch,
			Languages:    scheme.Languages,
			DailyBuild:   &dailyFalse,
		}, nil)
		if !errors.Is(err, utils.ErrSSOExpired) {
			t.Fatalf("expected ErrSSOExpired to surface, got %v", err)
		}
		if se, ok := svcerr.AsServiceError(err); !ok || se.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 svcerr.ServiceError wrapping ErrSSOExpired, got %v", err)
		}
	})
}

func TestExecutionSchemeService_ContextWithoutCancelAndRunAuditHeaders(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "svc_scheme_ctx_audit")
	store := repositories.NewStore(db)

	p := models.Pipeline{PipelineID: "pipe-biz-2", Name: "P2", OwnerID: "real-owner-id", Status: "active"}
	if err := db.Create(&p).Error; err != nil {
		t.Fatalf("create pipeline: %v", err)
	}
	repo := models.Repository{Name: "repo-2", HTTPURL: "https://example.com/org/repo-2.git"}
	if err := db.Create(&repo).Error; err != nil {
		t.Fatalf("create repo: %v", err)
	}

	t.Run("CreateScheme isolates remote sync and DB persist from caller ctx cancellation", func(t *testing.T) {
		outerCtx, cancel := context.WithCancel(context.Background())
		var remoteCtxErr error
		client := &schemeTestPipelineClient{
			createSchemeFn: func(ctx context.Context, _ string, _ *models.ExecutionScheme, _ map[string]string) (string, error) {
				cancel()
				remoteCtxErr = ctx.Err()
				return "ext-created-isolated", nil
			},
		}
		svc := NewExecutionSchemeService(store.Pipelines, store.CodeRepos, client, nil, &models.Config{})
		created, err := svc.CreateScheme(outerCtx, ExecutionSchemeInput{
			PipelineID:   &p.ID,
			RepositoryID: &repo.ID,
			Name:         "scheme-without-cancel",
			Branchs:      "master",
			Languages:    "GO",
		}, nil)
		if err != nil {
			t.Fatalf("expected CreateScheme to succeed despite outer ctx cancel, got %v", err)
		}
		if remoteCtxErr != nil {
			t.Fatalf("expected remote sync ctx to ignore caller cancel, got %v", remoteCtxErr)
		}
		if created.ExecutionSchemeID != "ext-created-isolated" {
			t.Fatalf("unexpected ExecutionSchemeID: %q", created.ExecutionSchemeID)
		}
	})

	t.Run("RunScheme strips spoofed x-user-name and x-user-owner and injects server values", func(t *testing.T) {
		scheme := models.ExecutionScheme{
			LocalPipelineID:   p.ID,
			RepositoryID:      repo.ID,
			Name:              "scheme-run-audit",
			Branch:            "master",
			Languages:         "GO",
			ExecutionSchemeID: "ext-run-1",
		}
		if err := db.Create(&scheme).Error; err != nil {
			t.Fatalf("create scheme: %v", err)
		}

		var gotHeaders map[string]string
		client := &schemeTestPipelineClient{
			operatorID: "u009999",
			runSchemeFn: func(_ context.Context, _ models.ExecutionScheme, headers map[string]string) (string, error) {
				gotHeaders = headers
				return "job-777", nil
			},
		}
		svc := NewExecutionSchemeService(store.Pipelines, store.CodeRepos, client, nil, &models.Config{})
		_, jobID, err := svc.RunScheme(context.Background(), scheme.ID, map[string]string{
			"X-User-Name":  "spoofed-attacker",
			"X-User-Owner": "spoofed-owner",
			"Cookie":       "sess=1",
		})
		if err != nil || jobID != "job-777" {
			t.Fatalf("RunScheme failed: jobID=%q err=%v", jobID, err)
		}
		if gotHeaders["x-user-name"] != "u009999" || gotHeaders["x-user-owner"] != "real-owner-id" {
			t.Fatalf("expected server-injected audit headers, got %v", gotHeaders)
		}
		if _, leaked := gotHeaders["X-User-Name"]; leaked {
			t.Fatalf("expected spoofed X-User-Name stripped, got %v", gotHeaders)
		}
		if _, leaked := gotHeaders["X-User-Owner"]; leaked {
			t.Fatalf("expected spoofed X-User-Owner stripped, got %v", gotHeaders)
		}
	})

	t.Run("UpdateScheme preserves remote ExecutionSchemeName when local Name is unchanged", func(t *testing.T) {
		scheme := models.ExecutionScheme{
			LocalPipelineID:     p.ID,
			RepositoryID:        repo.ID,
			Name:                "DC_DCDAA_1b_bugfix",
			ExecutionSchemeID:   "ext-s-suffix",
			ExecutionSchemeName: "DC_DCDAA_1b_bugfix_a3f9",
			Branch:              "master",
			Languages:           "GO",
		}
		if err := db.Create(&scheme).Error; err != nil {
			t.Fatalf("create scheme: %v", err)
		}

		svc := NewExecutionSchemeService(store.Pipelines, store.CodeRepos, &schemeTestPipelineClient{}, nil, &models.Config{})
		_, updated, err := svc.UpdateScheme(context.Background(), scheme.ID, ExecutionSchemeInput{
			RepositoryID:     &repo.ID,
			Name:             "DC_DCDAA_1b_bugfix",
			Branchs:          "master",
			Languages:        "GO",
			CustomAttributes: `{"buildParameters":[{"name":"K","value":"V"}]}`,
		}, nil)
		if err != nil {
			t.Fatalf("UpdateScheme failed: %v", err)
		}
		if updated.ExecutionSchemeName != "DC_DCDAA_1b_bugfix_a3f9" {
			t.Fatalf("expected ExecutionSchemeName preserved as 'DC_DCDAA_1b_bugfix_a3f9', got %q", updated.ExecutionSchemeName)
		}
		var persisted models.ExecutionScheme
		if err := db.First(&persisted, scheme.ID).Error; err != nil {
			t.Fatalf("reload scheme: %v", err)
		}
		if persisted.ExecutionSchemeName != "DC_DCDAA_1b_bugfix_a3f9" {
			t.Fatalf("expected DB ExecutionSchemeName preserved, got %q", persisted.ExecutionSchemeName)
		}
	})
}
