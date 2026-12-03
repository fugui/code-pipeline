package services

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/clients/pipeline"

	"gorm.io/datatypes"
)

type mockWebhookPipelineClient struct {
	pipeline.Client
	registered bool
	err        error
}

func (m *mockWebhookPipelineClient) CheckWebhookRegistered(_ context.Context, _ string, _ map[string]string) (bool, error) {
	return m.registered, m.err
}

func TestDefaultComplianceRules(t *testing.T) {
	rules := DefaultComplianceRules()
	if len(rules) != 29 {
		t.Fatalf("Expected 29 default compliance rules, got %d", len(rules))
	}

	dimSet := make(map[string]bool)
	for _, r := range rules {
		dimSet[r.Dimension] = true
		remType, riskLevel := ComplianceRuleMetadata(r.CheckKey)
		if remType == "" || riskLevel == "" {
			t.Errorf("rule %s missing metadata: remediation_type=%q risk_level=%q", r.CheckKey, remType, riskLevel)
		}
	}

	expectedDims := []string{
		"global_config",
		"mr_review_security",
		"quality_gate",
		"traceability",
		"branch_protection",
		"branch_hygiene",
		"ownership",
		"engineering",
	}

	for _, dim := range expectedDims {
		if !dimSet[dim] {
			t.Errorf("Expected dimension %s to be present in default rules", dim)
		}
	}
}

func TestEnsureDefaultBaselineAndGetGlobalBaseline(t *testing.T) {
	db := setupIsolatedTestDB(t, "pipeline_compliance")
	store := repositories.NewStore(db)
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, nil, nil, store.CodeRepos, store.Pipelines, store.Committers, &models.Config{})
	ctx := context.Background()

	baseline, err := svc.GetGlobalBaseline(ctx)
	if err != nil {
		t.Fatalf("GetGlobalBaseline failed: %v", err)
	}
	if baseline == nil || baseline.Name != "通用合规基线" {
		t.Fatalf("Expected baseline name '通用合规基线', got %v", baseline)
	}

	var rules []models.ComplianceRule
	if err := json.Unmarshal(baseline.Rules, &rules); err != nil {
		t.Fatalf("Failed to unmarshal baseline rules: %v", err)
	}
	if len(rules) < 20 {
		t.Errorf("Expected >= 20 rules, got %d", len(rules))
	}

	partialRules := []models.ComplianceRule{
		{Dimension: "global_config", CheckKey: "private_repo_required", Label: "私有代码仓", Severity: "critical", Enabled: true},
	}
	partialJSON, _ := json.Marshal(partialRules)
	db.Model(&models.ComplianceBaseline{}).Where("id = ?", baseline.ID).Update("rules", datatypes.JSON(partialJSON))

	reloaded, err := svc.GetGlobalBaseline(ctx)
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}

	var reloadedRules []models.ComplianceRule
	_ = json.Unmarshal(reloaded.Rules, &reloadedRules)
	if len(reloadedRules) < len(DefaultComplianceRules()) {
		t.Errorf("Expected missing rules to be automatically filled, got %d rules", len(reloadedRules))
	}
}

func TestAuditRepoComplianceWithMockServer(t *testing.T) {
	db := setupIsolatedTestDB(t, "pipeline_compliance_mock")
	store := repositories.NewStore(db)

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/projects/101":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"id": 101,
				"name": "test-repo",
				"description": "A demo test repo",
				"visibility": "private",
				"security": "confidential",
				"request_access_enabled": false,
				"main_repository_language": ["Go", "#00ADD8"],
				"statistics": {
					"storage_size": 15.5
				}
			}`))
		case "/projects/101/merge_requests/setting":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"merge_request_setting": {
					"id": 501,
					"project_id": 101,
					"disable_merge_by_self": true,
					"can_force_merge": false,
					"reset_approvals_on_push": true,
					"approval_required_approvers": 2,
					"must_pass_quality_gate": true,
					"mr_codecheck": true,
					"forced_rebuild_pipeline_before_merge": true,
					"must_relate_issue": true,
					"need_all_issues_check_passed": true,
					"delete_source_branch_when_merged": true,
					"evaluation_merge_gate": true
				},
				"only_allow_merge_if_all_discussions_are_resolved": true,
				"only_allow_merge_if_pipeline_succeeds": true
			}`))
		case "/projects/101/protected_branches":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"total": 1,
				"protected_branches": [
					{
						"name": "master",
						"no_one_can_push": true,
						"no_one_can_merge": false,
						"committer_can_merge": true,
						"maintainer_can_merge": true,
						"owner_can_merge": true,
						"push_users": []
					}
				]
			}`))
		case "/projects/101/mr_verify_services":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[
				{
					"id": 12,
					"name": "default",
					"active": true,
					"verify_url": "http://192.168.56.18:8082/api/merge-gate",
					"applied_branches": "master"
				}
			]`))
		case "/projects/101/members/all":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[
				{
					"id": 405,
					"username": "u00000001",
					"name_cn": "用户A",
					"domain_group": "GROUP-A",
					"new_member_roles": [{"access_level": 30, "role_name": "Developer"}]
				},
				{
					"id": 14049,
					"username": "u00000002",
					"name_cn": "用户B",
					"domain_group": "GROUP-B",
					"committer_system_from": true,
					"new_member_roles": [{"access_level": 35, "role_name": "Committer"}]
				}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = mockServer.URL
	cfg.CodeHub.StorageSizeUnit = "mb"
	cfg.PipelineSystem.GetWebhooksURL = mockServer.URL + "/hooks"
	cfg.PipelineSystem.WebhookCallbackURL = "http://192.168.56.18:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://192.168.56.18:8082/api/merge-gate"

	chClient := codehub.NewHTTPClient(cfg.CodeHub, mockServer.Client())
	pClient := &mockWebhookPipelineClient{registered: true}
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, pClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

	depID := uint(1)
	subID := uint(2)
	repo := models.ManagedRepository{
		ID:                 101,
		Name:               "test-repo",
		OwnerID:            10,
		DepartmentID:       &depID,
		SubsystemID:        &subID,
		Language:           "Go",
		Description:        "A demo test repo",
		DefaultBranch:      "master",
		WebhookRegistered:  true,
		BranchCount:        3,
		StaleUnmergedCount: 1,
		StaleMergedCount:   2,
		CreatedAt:          time.Now(),
	}
	db.Create(&repo)

	ctx := context.Background()
	baseline, err := svc.GetGlobalBaseline(ctx)
	if err != nil {
		t.Fatalf("Failed to get baseline: %v", err)
	}

	report, err := svc.AuditRepoCompliance(ctx, &repo, baseline)
	if err != nil {
		t.Fatalf("AuditRepoCompliance returned error: %v", err)
	}

	if report.Score != 100 || report.Grade != "A" || report.UnknownChecks != 0 {
		t.Errorf("Expected 100/A with 0 unknown checks, got score=%d grade=%s unknown=%d", report.Score, report.Grade, report.UnknownChecks)
	}

	var results []models.ComplianceCheckResult
	if err := json.Unmarshal(report.Details, &results); err != nil {
		t.Fatalf("Failed to parse report details: %v", err)
	}

	checkMap := make(map[string]models.ComplianceCheckResult)
	for _, r := range results {
		checkMap[r.CheckKey] = r
		if r.RemediationType == "" || r.RiskLevel == "" {
			t.Errorf("result %s missing remediation_type/risk_level", r.CheckKey)
		}
	}

	for _, key := range []string{
		"disable_merge_by_self",
		"reset_approvals_on_push",
		"pipeline_succeed_required",
		"must_relate_issue",
		"default_branch_protected",
		"force_push_disabled",
		"mr_audit_required",
		"committer_group_required",
		"webhook_registered",
		"merge_gate_registered",
	} {
		if r, ok := checkMap[key]; !ok || !r.Passed || r.Status != models.ComplianceStatusPassed {
			t.Errorf("Expected %s to pass, got %+v", key, r)
		}
	}
}

func TestAuditRepoCompliance_FailClosedUnknownOnRemoteError(t *testing.T) {
	db := setupIsolatedTestDB(t, "pipeline_comp_failclosed")
	store := repositories.NewStore(db)

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/projects/101":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code":"CH.00401008","error_msg":"no permission"}`))
		case "/projects/101/merge_requests/setting":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"upstream timeout"}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer mockServer.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = mockServer.URL
	cfg.PipelineSystem.GetWebhooksURL = mockServer.URL + "/hooks"
	cfg.PipelineSystem.WebhookCallbackURL = "http://192.168.56.18:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://192.168.56.18:8082/api/merge-gate"

	chClient := codehub.NewHTTPClient(cfg.CodeHub, mockServer.Client())
	pClient := &mockWebhookPipelineClient{err: errors.New("webhook api 500")}
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, pClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

	repo := models.ManagedRepository{ID: 101, Name: "err-repo", DefaultBranch: "master", OwnerID: 1, WebhookRegistered: true}
	db.Create(&repo)

	baseline, _ := svc.GetGlobalBaseline(context.Background())
	report, err := svc.AuditRepoCompliance(context.Background(), &repo, baseline)
	if err != nil {
		t.Fatalf("AuditRepoCompliance failed: %v", err)
	}
	if report.UnknownChecks == 0 {
		t.Fatalf("expected UnknownChecks > 0 when all remote APIs fail, got 0")
	}

	var results []models.ComplianceCheckResult
	_ = json.Unmarshal(report.Details, &results)
	checkMap := make(map[string]models.ComplianceCheckResult)
	for _, r := range results {
		checkMap[r.CheckKey] = r
	}

	for _, key := range []string{
		"private_repo_required",
		"non_open_source_required",
		"request_access_disabled",
		"repo_storage_limit",
		"disable_merge_by_self",
		"can_force_merge_disabled",
		"pipeline_succeed_required",
		"default_branch_protected",
		"force_push_disabled",
		"mr_audit_required",
		"committer_group_required",
		"webhook_registered",
		"merge_gate_registered",
	} {
		r := checkMap[key]
		if r.Status != models.ComplianceStatusUnknown || r.Passed || r.ErrorReason == "" {
			t.Errorf("expected %s to fail-closed with status=unknown, passed=false, error_reason!='', got %+v", key, r)
		}
	}
}

func TestAuditRepoCompliance_ProtectedBranchTruthTable(t *testing.T) {
	cases := []struct {
		name              string
		protectedBranches string
		wantDefault       string
		wantForcePush     string
		wantMrAudit       string
	}{
		{
			name:              "Unprotected",
			protectedBranches: `{"total":0,"protected_branches":[]}`,
			wantDefault:       models.ComplianceStatusFailed,
			wantForcePush:     models.ComplianceStatusFailed,
			wantMrAudit:       models.ComplianceStatusFailed,
		},
		{
			name:              "Empty rule (no one push & no one merge)",
			protectedBranches: `{"total":1,"protected_branches":[{"name":"master","no_one_can_push":true,"no_one_can_merge":true,"push_users":[],"merge_users":[]}]}`,
			wantDefault:       models.ComplianceStatusPassed,
			wantForcePush:     models.ComplianceStatusPassed,
			wantMrAudit:       models.ComplianceStatusFailed,
		},
		{
			name:              "Allow direct push via push_users",
			protectedBranches: `{"total":1,"protected_branches":[{"name":"master","no_one_can_push":true,"no_one_can_merge":false,"committer_can_merge":true,"push_users":[{"id":1,"username":"alice"}]}]}`,
			wantDefault:       models.ComplianceStatusPassed,
			wantForcePush:     models.ComplianceStatusFailed,
			wantMrAudit:       models.ComplianceStatusFailed,
		},
		{
			name:              "Strict protection",
			protectedBranches: `{"total":1,"protected_branches":[{"name":"master","no_one_can_push":true,"no_one_can_merge":false,"committer_can_merge":true,"push_users":[]}]}`,
			wantDefault:       models.ComplianceStatusPassed,
			wantForcePush:     models.ComplianceStatusPassed,
			wantMrAudit:       models.ComplianceStatusPassed,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			db := setupIsolatedTestDB(t, "pipeline_comp_pb")
			store := repositories.NewStore(db)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/projects/101/protected_branches":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.protectedBranches))
				default:
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{}`))
				}
			}))
			defer server.Close()

			cfg := &models.Config{}
			cfg.CodeHub.BaseURL = server.URL
			chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
			svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, nil, store.CodeRepos, store.Pipelines, store.Committers, cfg)
			repo := models.ManagedRepository{ID: 101, Name: "pb-repo", DefaultBranch: "master"}
			db.Create(&repo)

			baseline, _ := svc.GetGlobalBaseline(context.Background())
			report, err := svc.AuditRepoCompliance(context.Background(), &repo, baseline)
			if err != nil {
				t.Fatalf("AuditRepoCompliance failed: %v", err)
			}
			var results []models.ComplianceCheckResult
			_ = json.Unmarshal(report.Details, &results)
			m := map[string]string{}
			for _, r := range results {
				m[r.CheckKey] = r.Status
			}
			if m["default_branch_protected"] != tc.wantDefault || m["force_push_disabled"] != tc.wantForcePush || m["mr_audit_required"] != tc.wantMrAudit {
				t.Fatalf("got default=%s force=%s mrAudit=%s, want %s/%s/%s",
					m["default_branch_protected"], m["force_push_disabled"], m["mr_audit_required"],
					tc.wantDefault, tc.wantForcePush, tc.wantMrAudit)
			}
		})
	}
}

func TestAuditRepoCompliance_MergeGateDualCheckAndWebhookSync(t *testing.T) {
	db := setupIsolatedTestDB(t, "pipeline_comp_mg_wh")
	store := repositories.NewStore(db)

	evalGate := true
	verifySvcJSON := `[{"id":1,"name":"default","active":false,"verify_url":"http://192.168.56.18:8082/api/merge-gate"}]`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/projects/101/merge_requests/setting":
			w.WriteHeader(http.StatusOK)
			if evalGate {
				_, _ = w.Write([]byte(`{"merge_request_setting":{"evaluation_merge_gate":true}}`))
			} else {
				_, _ = w.Write([]byte(`{"merge_request_setting":{"evaluation_merge_gate":false}}`))
			}
		case "/projects/101/mr_verify_services":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(verifySvcJSON))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.PipelineSystem.GetWebhooksURL = server.URL + "/hooks"
	cfg.PipelineSystem.WebhookCallbackURL = "http://192.168.56.18:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://192.168.56.18:8082/api/merge-gate"

	chClient := codehub.NewHTTPClient(cfg.CodeHub, server.Client())
	pClient := &mockWebhookPipelineClient{registered: false}
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, pClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

	// 本地错误缓存 WebhookRegistered=true，远端实际为 false，巡检应修正为 false
	repo := models.ManagedRepository{ID: 101, Name: "mg-repo", DefaultBranch: "master", WebhookRegistered: true}
	db.Create(&repo)
	baseline, _ := svc.GetGlobalBaseline(context.Background())

	// 1. evaluation_merge_gate=true 但 mr_verify_services active=false -> failed
	report1, err := svc.AuditRepoCompliance(context.Background(), &repo, baseline)
	if err != nil {
		t.Fatalf("audit 1 failed: %v", err)
	}
	var res1 []models.ComplianceCheckResult
	_ = json.Unmarshal(report1.Details, &res1)
	for _, r := range res1 {
		if r.CheckKey == "merge_gate_registered" && r.Status != models.ComplianceStatusFailed {
			t.Errorf("expected merge_gate_registered=failed when service inactive, got %+v", r)
		}
		if r.CheckKey == "webhook_registered" && r.Status != models.ComplianceStatusFailed {
			t.Errorf("expected webhook_registered=failed when remote returns false, got %+v", r)
		}
	}

	var refreshed models.ManagedRepository
	db.First(&refreshed, 101)
	if refreshed.WebhookRegistered {
		t.Fatalf("expected local WebhookRegistered cache synced to false")
	}

	// 2. evaluation_merge_gate=true 且 mr_verify_services 匹配且 active=true -> passed
	verifySvcJSON = `[{"id":1,"name":"default","active":true,"verify_url":"http://192.168.56.18:8082/api/merge-gate/"}]`
	report2, err := svc.AuditRepoCompliance(context.Background(), &refreshed, baseline)
	if err != nil {
		t.Fatalf("audit 2 failed: %v", err)
	}
	var res2 []models.ComplianceCheckResult
	_ = json.Unmarshal(report2.Details, &res2)
	for _, r := range res2 {
		if r.CheckKey == "merge_gate_registered" && r.Status != models.ComplianceStatusPassed {
			t.Errorf("expected merge_gate_registered=passed when both gate and service active, got %+v", r)
		}
	}

	// 3. evaluation_merge_gate=false 但 service active=true -> failed
	evalGate = false
	report3, err := svc.AuditRepoCompliance(context.Background(), &refreshed, baseline)
	if err != nil {
		t.Fatalf("audit 3 failed: %v", err)
	}
	var res3 []models.ComplianceCheckResult
	_ = json.Unmarshal(report3.Details, &res3)
	for _, r := range res3 {
		if r.CheckKey == "merge_gate_registered" && r.Status != models.ComplianceStatusFailed {
			t.Errorf("expected merge_gate_registered=failed when evaluation_merge_gate=false, got %+v", r)
		}
	}
}

func TestAuditRepoCompliance_StorageUnitMBAndBytes(t *testing.T) {
	db := setupIsolatedTestDB(t, "pipeline_comp_storage")
	store := repositories.NewStore(db)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/projects/101" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":101,"statistics":{"storage_size":104857600}}`)) // 100 MB if bytes, >2048 if mb
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	repo := models.ManagedRepository{ID: 101, Name: "storage-repo", DefaultBranch: "master"}
	db.Create(&repo)

	cfgBytes := &models.Config{}
	cfgBytes.CodeHub.BaseURL = server.URL
	cfgBytes.CodeHub.StorageSizeUnit = "bytes"
	svcBytes := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, codehub.NewHTTPClient(cfgBytes.CodeHub, server.Client()), nil, store.CodeRepos, store.Pipelines, store.Committers, cfgBytes)
	baseline, _ := svcBytes.GetGlobalBaseline(context.Background())

	repBytes, err := svcBytes.AuditRepoCompliance(context.Background(), &repo, baseline)
	if err != nil {
		t.Fatalf("audit bytes failed: %v", err)
	}
	var resBytes []models.ComplianceCheckResult
	_ = json.Unmarshal(repBytes.Details, &resBytes)
	for _, r := range resBytes {
		if r.CheckKey == "repo_storage_limit" && (!r.Passed || r.CurrentValue != "仓库总容量: 100.00 MB") {
			t.Errorf("expected 100.00 MB passed in bytes mode, got %+v", r)
		}
	}

	cfgMB := &models.Config{}
	cfgMB.CodeHub.BaseURL = server.URL
	cfgMB.CodeHub.StorageSizeUnit = "mb"
	svcMB := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, codehub.NewHTTPClient(cfgMB.CodeHub, server.Client()), nil, store.CodeRepos, store.Pipelines, store.Committers, cfgMB)
	repMB, err := svcMB.AuditRepoCompliance(context.Background(), &repo, baseline)
	if err != nil {
		t.Fatalf("audit mb failed: %v", err)
	}
	var resMB []models.ComplianceCheckResult
	_ = json.Unmarshal(repMB.Details, &resMB)
	for _, r := range resMB {
		if r.CheckKey == "repo_storage_limit" && r.Passed {
			t.Errorf("expected repo_storage_limit to fail when 104857600 MB > 2048 MB, got %+v", r)
		}
	}
}
