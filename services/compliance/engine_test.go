package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/utils"

	"code-pipeline/internal/testutil"
	"gorm.io/datatypes"
)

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
	db := testutil.SetupIsolatedTestDB(t, "pipeline_compliance")
	store := repositories.NewStore(db)
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, nil, store.CodeRepos, store.Pipelines, store.Committers, &models.Config{})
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
	db := testutil.SetupIsolatedTestDB(t, "pipeline_compliance_mock")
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
		case "/projects/101/hooks":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"id":1,"url":"http://192.168.56.18:8082/api/webhook"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = mockServer.URL
	cfg.CodeHub.StorageSizeUnit = "mb"
	cfg.CodeHub.WebhookCallbackURL = "http://192.168.56.18:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://192.168.56.18:8082/api/merge-gate"

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), mockServer.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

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
	db := testutil.SetupIsolatedTestDB(t, "pipeline_comp_failclosed")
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
	cfg.CodeHub.WebhookCallbackURL = "http://192.168.56.18:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://192.168.56.18:8082/api/merge-gate"

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), mockServer.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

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
			db := testutil.SetupIsolatedTestDB(t, "pipeline_comp_pb")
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
			svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)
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
	db := testutil.SetupIsolatedTestDB(t, "pipeline_comp_mg_wh")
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
		case "/projects/101/hooks":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.CodeHub.WebhookCallbackURL = "http://192.168.56.18:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://192.168.56.18:8082/api/merge-gate"

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), server.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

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
	db := testutil.SetupIsolatedTestDB(t, "pipeline_comp_storage")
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
	svcBytes := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, codehub.NewHTTPClient(cfgBytes.CodeHub, server.Client()), store.CodeRepos, store.Pipelines, store.Committers, cfgBytes)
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
	svcMB := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, codehub.NewHTTPClient(cfgMB.CodeHub, server.Client()), store.CodeRepos, store.Pipelines, store.Committers, cfgMB)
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

func TestResolveBaselineForRepo_GroupPrecedence(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "pipeline_comp_multi_base")
	store := repositories.NewStore(db)
	ctx := context.Background()

	rootGroup := models.ManagedGroup{ID: 10, Name: "root-org", FullPath: "root-org"}
	childGroup := models.ManagedGroup{ID: 20, Name: "child-team", FullPath: "root-org/child-team", ParentID: &rootGroup.ID}
	otherGroup := models.ManagedGroup{ID: 30, Name: "other-team", FullPath: "other-team"}
	db.Create(&rootGroup)
	db.Create(&childGroup)
	db.Create(&otherGroup)

	repoInChild := models.ManagedRepository{ID: 101, ManagedGroupID: childGroup.ID, Name: "svc-child", DefaultBranch: "master"}
	repoInOther := models.ManagedRepository{ID: 102, ManagedGroupID: otherGroup.ID, Name: "svc-other", DefaultBranch: "master"}
	db.Create(&repoInChild)
	db.Create(&repoInOther)

	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, nil, store.CodeRepos, store.Pipelines, store.Committers, &models.Config{})
	defBaseline, err := svc.GetGlobalBaseline(ctx)
	if err != nil {
		t.Fatalf("GetGlobalBaseline failed: %v", err)
	}

	parentBase, err := svc.CreateBaseline(ctx, ComplianceBaselineCreateInput{
		Name:     "root-org-baseline",
		GroupIDs: []uint{rootGroup.ID},
	})
	if err != nil {
		t.Fatalf("CreateBaseline parent failed: %v", err)
	}
	childBase, err := svc.CreateBaseline(ctx, ComplianceBaselineCreateInput{
		Name:     "child-team-baseline",
		GroupIDs: []uint{childGroup.ID},
	})
	if err != nil {
		t.Fatalf("CreateBaseline child failed: %v", err)
	}

	// 子组优先于父组和全局默认
	resolvedChild, err := svc.ResolveBaselineForRepo(ctx, &repoInChild)
	if err != nil {
		t.Fatalf("ResolveBaselineForRepo child failed: %v", err)
	}
	if resolvedChild.ID != childBase.ID {
		t.Fatalf("expected childBase ID=%d, got ID=%d (%s)", childBase.ID, resolvedChild.ID, resolvedChild.Name)
	}

	// 未匹配任何自定义基线的仓回退到全局默认基线
	resolvedOther, err := svc.ResolveBaselineForRepo(ctx, &repoInOther)
	if err != nil {
		t.Fatalf("ResolveBaselineForRepo other failed: %v", err)
	}
	if resolvedOther.ID != defBaseline.ID {
		t.Fatalf("expected default baseline ID=%d, got ID=%d", defBaseline.ID, resolvedOther.ID)
	}

	// 若删除子组基线，应自动继承父组基线
	if _, err := svc.DeleteBaseline(ctx, childBase.ID); err != nil {
		t.Fatalf("DeleteBaseline failed: %v", err)
	}
	resolvedFallbackParent, err := svc.ResolveBaselineForRepo(ctx, &repoInChild)
	if err != nil {
		t.Fatalf("ResolveBaselineForRepo parent fallback failed: %v", err)
	}
	if resolvedFallbackParent.ID != parentBase.ID {
		t.Fatalf("expected parentBase ID=%d, got ID=%d", parentBase.ID, resolvedFallbackParent.ID)
	}
}

func TestAuditRepoCompliance_ExemptionActiveAndExpired(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "pipeline_comp_exemption")
	store := repositories.NewStore(db)
	ctx := context.Background()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":201,"description":"","disable_merge_by_self":false,"require_merge_request":false}`))
	}))
	defer server.Close()

	repo := models.ManagedRepository{ID: 201, Name: "exempt-repo", DefaultBranch: "master"}
	db.Create(&repo)

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, codehub.NewHTTPClient(cfg.CodeHub, server.Client()), store.CodeRepos, store.Pipelines, store.Committers, cfg)
	baseline, err := svc.GetGlobalBaseline(ctx)
	if err != nil {
		t.Fatalf("GetGlobalBaseline failed: %v", err)
	}

	// 新增有效豁免 (disable_merge_by_self) 与过期豁免 (has_description)
	exActive, err := svc.CreateRepoExemption(ctx, repo.ID, ComplianceExemptionCreateInput{
		CheckKey:    "disable_merge_by_self",
		Reason:      "过渡期允许自合",
		ExpiresAt:   time.Now().UTC().Add(72 * time.Hour),
		ApplicantID: 9,
	})
	if err != nil {
		t.Fatalf("CreateRepoExemption failed: %v", err)
	}
	// 直接插入过期豁免以验证过期不生效
	_ = store.Compliance.CreateExemption(ctx, &models.ComplianceExemption{
		ManagedRepositoryID: repo.ID,
		CheckKey:            "has_description",
		Reason:              "已过期豁免",
		ApplicantID:         9,
		Status:              models.ExemptionStatusApproved,
		ExpiresAt:           time.Now().UTC().Add(-1 * time.Hour),
	})

	rep1, err := svc.AuditRepoCompliance(ctx, &repo, baseline)
	if err != nil {
		t.Fatalf("AuditRepoCompliance failed: %v", err)
	}
	if rep1.ExemptedChecks != 1 {
		t.Fatalf("expected ExemptedChecks=1, got %d", rep1.ExemptedChecks)
	}
	var res1 []models.ComplianceCheckResult
	_ = json.Unmarshal(rep1.Details, &res1)
	for _, r := range res1 {
		if r.CheckKey == "disable_merge_by_self" {
			if r.Status != models.ComplianceStatusExempted || !r.Passed || r.ExemptionID == nil || *r.ExemptionID != exActive.ID {
				t.Errorf("expected exempted status with ID %d, got %+v", exActive.ID, r)
			}
		}
		if r.CheckKey == "has_description" && r.Status != models.ComplianceStatusFailed {
			t.Errorf("expected expired exemption to stay failed, got %+v", r)
		}
	}

	// 撤销豁免后再次巡检，应恢复为 failed
	if _, err := svc.RevokeRepoExemption(ctx, repo.ID, exActive.ID); err != nil {
		t.Fatalf("RevokeRepoExemption failed: %v", err)
	}
	rep2, err := svc.AuditRepoCompliance(ctx, &repo, baseline)
	if err != nil {
		t.Fatalf("AuditRepoCompliance after revoke failed: %v", err)
	}
	if rep2.ExemptedChecks != 0 {
		t.Fatalf("expected ExemptedChecks=0 after revoke, got %d", rep2.ExemptedChecks)
	}
}

func TestAuditRepoCompliance_OnDemandCallsAnd429ShortCircuit(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_ondemand_429")
	store := repositories.NewStore(db)
	ctx := context.Background()

	var (
		mu       sync.Mutex
		hitPaths []string
	)
	var return429OnDetail bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hitPaths = append(hitPaths, r.URL.Path)
		is429 := return429OnDetail
		mu.Unlock()

		if is429 && r.URL.Path == "/projects/101" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limit"}`))
			return
		}
		switch r.URL.Path {
		case "/projects/101":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"confidential","request_access_enabled":false,"statistics":{"storage_size":10}}`))
		case "/projects/101/merge_requests/setting":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":true}}`))
		case "/projects/101/protected_branches":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"total":1,"protected_branches":[{"name":"master","no_one_can_push":true,"no_one_can_merge":false,"committer_can_merge":true}]}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	repo := models.ManagedRepository{
		ID: 101, ManagedGroupID: 1, Name: "ondemand-repo", SSHURL: "s",
		Description: "已有描述", Language: "Go", DefaultBranch: "master", IsActive: true,
	}
	db.Create(&repo)

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.CodeHub.WebhookCallbackURL = "http://pipeline.local:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://pipeline.local:8082/api/merge-gate"

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), server.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

	// 场景 1：仅启用 private_repo_required + disable_merge_by_self + default_branch_protected
	// 不应触发 /members/all、/mr_verify_services、/hooks 等未启用项接口
	rulesOnlyThree := []models.ComplianceRule{
		{Dimension: "global_config", CheckKey: "private_repo_required", Label: "私有仓", Severity: "critical", Enabled: true},
		{Dimension: "mr_review_security", CheckKey: "disable_merge_by_self", Label: "禁止自合", Severity: "critical", Enabled: true},
		{Dimension: "branch_protection", CheckKey: "default_branch_protected", Label: "保护分支", Severity: "critical", Enabled: true},
		{Dimension: "ownership", CheckKey: "committer_group_required", Label: "群组Committer", Severity: "important", Enabled: false},
		{Dimension: "engineering", CheckKey: "webhook_registered", Label: "Webhook", Severity: "important", Enabled: false},
		{Dimension: "engineering", CheckKey: "merge_gate_registered", Label: "Merge Gate", Severity: "important", Enabled: false},
	}
	rulesJSON, _ := json.Marshal(rulesOnlyThree)
	baseline := &models.ComplianceBaseline{Name: "subset", Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)}
	db.Create(baseline)

	rep, err := svc.AuditRepoCompliance(ctx, &repo, baseline)
	if err != nil {
		t.Fatalf("AuditRepoCompliance on-demand failed: %v", err)
	}
	if rep.PassedChecks != 3 || rep.UnknownChecks != 0 {
		t.Fatalf("expected 3 passed and 0 unknown, got passed=%d unknown=%d", rep.PassedChecks, rep.UnknownChecks)
	}
	mu.Lock()
	gotPaths := append([]string(nil), hitPaths...)
	hitPaths = nil
	return429OnDetail = true
	mu.Unlock()
	if len(gotPaths) != 3 {
		t.Fatalf("expected exactly 3 on-demand HTTP calls, got %d: %v", len(gotPaths), gotPaths)
	}

	// 场景 2：首个接口返回 429 时，短路跳过后续 MR / 保护分支等调用，且全部记为 unknown
	rep429, err := svc.AuditRepoCompliance(ctx, &repo, baseline)
	if err != nil {
		t.Fatalf("AuditRepoCompliance 429 short-circuit failed: %v", err)
	}
	if rep429.UnknownChecks != 3 {
		t.Fatalf("expected all 3 checks marked unknown on 429 short-circuit, got %d", rep429.UnknownChecks)
	}
	mu.Lock()
	got429Paths := append([]string(nil), hitPaths...)
	mu.Unlock()
	if len(got429Paths) != 1 || got429Paths[0] != "/projects/101" {
		t.Fatalf("expected short-circuit after first 429 (/projects/101), got %v", got429Paths)
	}
}

func TestAuditRepoCompliance_DBPersistsWhenRemoteContextExpires(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_db_independent_ctx")
	store := repositories.NewStore(db)
	ctx := context.Background()

	var hitCount int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hitCount, 1)
		select {
		case <-r.Context().Done():
			w.WriteHeader(http.StatusRequestTimeout)
		case <-time.After(300 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	repo := models.ManagedRepository{
		ID: 101, ManagedGroupID: 1, Name: "timeout-repo", SSHURL: "s",
		DefaultBranch: "master", IsActive: true,
	}
	db.Create(&repo)

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), server.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

	// 预先创建一条有效豁免，确保远端超时后 DB 豁免查询仍使用独立 ctx 正常生效
	if _, err := svc.CreateRepoExemption(ctx, repo.ID, ComplianceExemptionCreateInput{
		CheckKey:    "private_repo_required",
		Reason:      "豁免生效验证",
		ExpiresAt:   time.Now().UTC().Add(24 * time.Hour),
		ApplicantID: 1,
	}); err != nil {
		t.Fatalf("CreateRepoExemption failed: %v", err)
	}

	rules := []models.ComplianceRule{
		{Dimension: "global_config", CheckKey: "private_repo_required", Label: "私有仓", Severity: "critical", Enabled: true},
		{Dimension: "mr_review_security", CheckKey: "disable_merge_by_self", Label: "禁止自合", Severity: "critical", Enabled: true},
	}
	rulesJSON, _ := json.Marshal(rules)
	baseline := &models.ComplianceBaseline{Name: "timeout-baseline", Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)}
	db.Create(baseline)

	shortCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	defer cancel()

	report, err := svc.AuditRepoCompliance(shortCtx, &repo, baseline)
	if err != nil {
		t.Fatalf("expected DB persistence to succeed despite expired remote ctx, got error: %v", err)
	}
	if report.ExemptedChecks != 1 || report.UnknownChecks != 1 {
		t.Fatalf("expected ExemptedChecks=1, UnknownChecks=1, got exempted=%d unknown=%d", report.ExemptedChecks, report.UnknownChecks)
	}
	if got := atomic.LoadInt32(&hitCount); got != 1 {
		t.Fatalf("expected second remote call to short-circuit after deadline exceeded, got %d HTTP hits", got)
	}

	persisted, err := store.Compliance.FindLatestReportByRepoID(ctx, repo.ID)
	if err != nil {
		t.Fatalf("expected persisted report in DB, got err=%v", err)
	}
	if persisted.ID != report.ID {
		t.Fatalf("expected persisted report ID %d, got %d", report.ID, persisted.ID)
	}
}

func TestAuditRepoCompliance_AbortsWithoutOverwritingOnContextCanceled(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_abort_on_cancel")
	store := repositories.NewStore(db)
	ctx := context.Background()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	repo := models.ManagedRepository{
		ID: 101, ManagedGroupID: 1, Name: "cancel-repo", SSHURL: "s",
		DefaultBranch: "master", IsActive: true,
	}
	db.Create(&repo)

	rules := []models.ComplianceRule{
		{Dimension: "global_config", CheckKey: "private_repo_required", Label: "私有仓", Severity: "critical", Enabled: true},
	}
	rulesJSON, _ := json.Marshal(rules)
	baseline := &models.ComplianceBaseline{Name: "b", Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)}
	db.Create(baseline)

	// 预置历史有效报告
	prevDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{CheckKey: "private_repo_required", Status: models.ComplianceStatusPassed, Passed: true},
	})
	if err := store.Compliance.ReplaceRepoReport(ctx, repo.ID, &models.RepoComplianceReport{
		BaselineID:   baseline.ID,
		Score:        100,
		Grade:        "A",
		TotalChecks:  1,
		PassedChecks: 1,
		IsLatest:     true,
		SnapshotDate: time.Now().Format("2006-01-02"),
		Details:      prevDetails,
		AuditedAt:    time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("seed previous report failed: %v", err)
	}

	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		w.WriteHeader(http.StatusRequestTimeout)
	}))
	defer server.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), server.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg)

	cancelCtx, cancel := context.WithCancel(ctx)
	go func() {
		<-started
		cancel()
	}()

	_, err := svc.AuditRepoCompliance(cancelCtx, &repo, baseline)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled error, got %v", err)
	}

	latest, err := store.Compliance.FindLatestReportByRepoID(ctx, repo.ID)
	if err != nil {
		t.Fatalf("FindLatestReportByRepoID failed: %v", err)
	}
	if latest.Score != 100 || latest.PassedChecks != 1 {
		t.Fatalf("expected historical report preserved untouched, got score=%d passed=%d", latest.Score, latest.PassedChecks)
	}
}

type failingExemptionComplianceRepo struct {
	repositories.ComplianceRepository
	exemptionErr error
	replaceCalls int32
}

func (r *failingExemptionComplianceRepo) ListActiveExemptionsByRepoID(_ context.Context, _ uint, _ time.Time) ([]models.ComplianceExemption, error) {
	return nil, r.exemptionErr
}

func (r *failingExemptionComplianceRepo) ReplaceRepoReport(ctx context.Context, repoID uint, report *models.RepoComplianceReport) error {
	atomic.AddInt32(&r.replaceCalls, 1)
	return r.ComplianceRepository.ReplaceRepoReport(ctx, repoID, report)
}

func TestAuditRepoCompliance_ExemptionLookupFailureFailClosed(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_exemption_failclosed")
	store := repositories.NewStore(db)
	ctx := context.Background()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	repo := models.ManagedRepository{
		ID: 101, ManagedGroupID: 1, Name: "ex-err-repo", SSHURL: "s",
		DefaultBranch: "master", IsActive: true,
	}
	db.Create(&repo)

	rules := []models.ComplianceRule{
		{Dimension: "global_config", CheckKey: "has_owner", Label: "有负责人", Severity: "critical", Enabled: true},
	}
	rulesJSON, _ := json.Marshal(rules)
	baseline := &models.ComplianceBaseline{Name: "b", Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)}
	db.Create(baseline)

	// 预置历史报告，确保豁免查询失败时不会用失真分数覆盖历史报告
	prevDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{CheckKey: "has_owner", Status: models.ComplianceStatusExempted, Passed: true},
	})
	if err := store.Compliance.ReplaceRepoReport(ctx, repo.ID, &models.RepoComplianceReport{
		BaselineID:     baseline.ID,
		Score:          100,
		Grade:          "A",
		TotalChecks:    1,
		ExemptedChecks: 1,
		IsLatest:       true,
		SnapshotDate:   time.Now().Format("2006-01-02"),
		Details:        prevDetails,
		AuditedAt:      time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("seed previous report failed: %v", err)
	}

	wrappedRepo := &failingExemptionComplianceRepo{
		ComplianceRepository: store.Compliance,
		exemptionErr:         errors.New("db connection refused"),
	}
	svc := NewComplianceService(wrappedRepo, store.ManagedRepos, store.ManagedGroups, store.Approvals, nil, store.CodeRepos, store.Pipelines, store.Committers, &models.Config{})

	report, err := svc.AuditRepoCompliance(ctx, &repo, baseline)
	if !errors.Is(err, ErrComplianceExemptionLookupFailed) {
		t.Fatalf("expected ErrComplianceExemptionLookupFailed, got err=%v report=%+v", err, report)
	}
	if atomic.LoadInt32(&wrappedRepo.replaceCalls) != 0 {
		t.Fatalf("expected ReplaceRepoReport not called on exemption lookup failure, got %d", atomic.LoadInt32(&wrappedRepo.replaceCalls))
	}

	latest, err := store.Compliance.FindLatestReportByRepoID(ctx, repo.ID)
	if err != nil {
		t.Fatalf("FindLatestReportByRepoID failed: %v", err)
	}
	if latest.Score != 100 || latest.ExemptedChecks != 1 {
		t.Fatalf("expected historical report preserved untouched, got score=%d exempted=%d", latest.Score, latest.ExemptedChecks)
	}
}

func TestAuditRepoCompliance_403ShortCircuitAndNegativeCache(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_403_neg_cache")
	store := repositories.NewStore(db)
	ctx := context.Background()

	var (
		mu         sync.Mutex
		hitPaths   []string
		allowGrant atomic.Bool
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hitPaths = append(hitPaths, r.URL.Path)
		mu.Unlock()

		if !allowGrant.Load() {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code":"CH.00401008","error_msg":"no permission"}`))
			return
		}
		switch r.URL.Path {
		case "/projects/101":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":101,"visibility":"private","security":"confidential","request_access_enabled":false,"statistics":{"storage_size":10}}`))
		case "/projects/101/merge_requests/setting":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":true}}`))
		case "/projects/101/protected_branches":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"total":1,"protected_branches":[{"name":"master","no_one_can_push":true,"no_one_can_merge":false,"committer_can_merge":true}]}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	db.Create(&mg)
	repo := models.ManagedRepository{
		ID: 101, ManagedGroupID: 1, Name: "forbidden-repo", SSHURL: "s",
		DefaultBranch: "master", IsActive: true,
	}
	db.Create(&repo)

	rules := []models.ComplianceRule{
		{Dimension: "global_config", CheckKey: "private_repo_required", Label: "私有仓", Severity: "critical", Enabled: true},
		{Dimension: "mr_review_security", CheckKey: "disable_merge_by_self", Label: "禁止自合", Severity: "critical", Enabled: true},
		{Dimension: "branch_protection", CheckKey: "default_branch_protected", Label: "保护分支", Severity: "critical", Enabled: true},
		{Dimension: "ownership", CheckKey: "committer_group_required", Label: "群组Committer", Severity: "important", Enabled: true},
		{Dimension: "engineering", CheckKey: "webhook_registered", Label: "Webhook", Severity: "important", Enabled: true},
		{Dimension: "engineering", CheckKey: "merge_gate_registered", Label: "Merge Gate", Severity: "important", Enabled: true},
	}
	rulesJSON, _ := json.Marshal(rules)
	baseline := &models.ComplianceBaseline{Name: "all-remote", Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)}
	db.Create(baseline)

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = server.URL
	cfg.CodeHub.WebhookCallbackURL = "http://pipeline.local:8082/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "http://pipeline.local:8082/api/merge-gate"

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), server.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg).
		WithAuthDeniedCacheTTL(time.Minute)

	bgCtx := utils.WithRateLimitPriority(ctx, utils.RateLimitPriorityBackground)
	// 1. 首次后台巡检遇到 403 CH.00401008：立即早停，仅发出 1 次 HTTP 请求并写入负缓存
	rep1, err := svc.AuditRepoCompliance(bgCtx, &repo, baseline)
	if err != nil {
		t.Fatalf("first AuditRepoCompliance failed: %v", err)
	}
	if rep1.UnknownChecks != len(rules) {
		t.Fatalf("expected all %d checks unknown on 403 short-circuit, got %d", len(rules), rep1.UnknownChecks)
	}
	mu.Lock()
	firstHits := len(hitPaths)
	hitPaths = nil
	mu.Unlock()
	if firstHits != 1 {
		t.Fatalf("expected exact 1 HTTP request before 403 short-circuit, got %d", firstHits)
	}

	// 2. 再次后台巡检命中负缓存：0 次 HTTP 请求
	rep2, err := svc.AuditRepoCompliance(bgCtx, &repo, baseline)
	if err != nil {
		t.Fatalf("cached AuditRepoCompliance failed: %v", err)
	}
	if rep2.UnknownChecks != len(rules) {
		t.Fatalf("expected all %d checks unknown on negative cache hit, got %d", len(rules), rep2.UnknownChecks)
	}
	mu.Lock()
	secondHits := len(hitPaths)
	hitPaths = nil
	mu.Unlock()
	if secondHits != 0 {
		t.Fatalf("expected 0 HTTP requests on negative cache hit, got %d", secondHits)
	}

	// 3. 授权恢复后，以交互式单仓复检（默认 Interactive 优先级）绕过负缓存并清除缓存
	allowGrant.Store(true)
	rep3, err := svc.AuditRepoCompliance(ctx, &repo, baseline)
	if err != nil {
		t.Fatalf("interactive AuditRepoCompliance failed: %v", err)
	}
	if rep3.UnknownChecks != 0 {
		t.Fatalf("expected 0 unknown checks after interactive recheck, got %d", rep3.UnknownChecks)
	}

	// 4. 负缓存已被清除，后续后台巡检正常打远端而不是命中旧负缓存
	mu.Lock()
	hitPaths = nil
	mu.Unlock()
	rep4, err := svc.AuditRepoCompliance(bgCtx, &repo, baseline)
	if err != nil {
		t.Fatalf("background AuditRepoCompliance after cache clear failed: %v", err)
	}
	if rep4.UnknownChecks != 0 {
		t.Fatalf("expected 0 unknown checks after cache cleared, got %d", rep4.UnknownChecks)
	}
	mu.Lock()
	fourthHits := len(hitPaths)
	mu.Unlock()
	if fourthHits == 0 {
		t.Fatalf("expected remote requests after negative cache cleared, got 0")
	}
}

func TestAuditSingleRepoByIDAuthorized_PrefersUserOAuthAndIsolatesNegCache(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_user_oauth_audit")
	store := repositories.NewStore(db)
	ctx := context.Background()

	var (
		mu           sync.Mutex
		svcHits      int
		userAuths    []string
		userPrivs    []string
		userForce403 atomic.Bool
	)
	svcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		svcHits++
		mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error_code":"CH.00401008","error_msg":"service no perm"}`))
	}))
	defer svcSrv.Close()

	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		userAuths = append(userAuths, r.Header.Get("Authorization"))
		userPrivs = append(userPrivs, r.Header.Get("private-token"))
		mu.Unlock()
		if userForce403.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"expired"}`))
			return
		}
		switch r.URL.Path {
		case "/projects/202":
			_, _ = w.Write([]byte(`{"id":202,"visibility":"private","security":"confidential","request_access_enabled":false}`))
		case "/projects/202/merge_requests/setting":
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":true}}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer userSrv.Close()

	mg := models.ManagedGroup{ID: 1, Name: "CMC", Path: "CMC", FullPath: "CMC"}
	db.Create(&mg)
	repo := models.ManagedRepository{
		ID: 202, ManagedGroupID: 1, Name: "user-oauth-repo", OwnerID: 10,
		DefaultBranch: "master", IsActive: true,
	}
	db.Create(&repo)

	rules := []models.ComplianceRule{
		{Dimension: "global_config", CheckKey: "private_repo_required", Label: "私有仓", Severity: "critical", Enabled: true},
		{Dimension: "mr_review_security", CheckKey: "disable_merge_by_self", Label: "禁止自合", Severity: "critical", Enabled: true},
	}
	rulesJSON, _ := json.Marshal(rules)
	baseline := &models.ComplianceBaseline{Name: "user-oauth-base", Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)}
	db.Create(baseline)

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = svcSrv.URL
	cfg.CodeHub.Headers = map[string]string{"private-token": "svc-token"}
	cfg.CodeHubOAuth.Enabled = true
	cfg.CodeHubOAuth.UserAPIBaseURL = userSrv.URL

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), svcSrv.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg).
		WithAuthDeniedCacheTTL(time.Minute)

	resolver := &fakeOAuthTokenResolver{
		enabled:          true,
		tokens:           map[uint]string{10: "usr-audit-tok"},
		errs:             map[uint]error{},
		grantedResources: map[uint][]string{10: {"CMC/user-oauth-repo"}},
	}
	svc.SetOAuthTokenResolver(resolver)

	// 1. 先让公共账号触发 403 写入负缓存
	bgCtx := utils.WithRateLimitPriority(ctx, utils.RateLimitPriorityBackground)
	repBg, err := svc.AuditRepoCompliance(bgCtx, &repo, baseline)
	if err != nil {
		t.Fatalf("bg audit failed: %v", err)
	}
	if repBg.UnknownChecks != 2 {
		t.Fatalf("expected 2 unknown for service account, got %d", repBg.UnknownChecks)
	}
	mu.Lock()
	svcHits = 0
	mu.Unlock()

	// 2. 用户已授权当前仓：走用户 Bearer 且不剥离公共账号负缓存（成功）
	_, repUser, err := svc.AuditSingleRepoByIDAuthorized(ctx, 202, 10, []string{"user"})
	if err != nil {
		t.Fatalf("user authorized audit failed: %v", err)
	}
	if repUser.UnknownChecks != 0 || repUser.PassedChecks != 2 {
		t.Fatalf("expected 2 passed 0 unknown with user token, got passed=%d unknown=%d", repUser.PassedChecks, repUser.UnknownChecks)
	}
	mu.Lock()
	if len(userAuths) == 0 || userAuths[0] != "Bearer usr-audit-tok" || userPrivs[0] != "" {
		mu.Unlock()
		t.Fatalf("expected Bearer without private-token, auth=%v priv=%v", userAuths, userPrivs)
	}
	if svcHits != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 service hits when user oauth covered repo, got %d", svcHits)
	}
	mu.Unlock()

	// 3. 验证公共账号负缓存未被用户成功清除：再次后台巡检仍为 0 次 service HTTP 请求
	_, err = svc.AuditRepoCompliance(bgCtx, &repo, baseline)
	if err != nil {
		t.Fatalf("second bg audit failed: %v", err)
	}
	mu.Lock()
	if svcHits != 0 {
		mu.Unlock()
		t.Fatalf("expected service negative cache intact (0 hits), got %d", svcHits)
	}
	mu.Unlock()

	// 4. 用户仅授权其他仓时回落服务账号
	resolver.grantedResources[10] = []string{"CMC/other-repo"}
	_, repMismatch, err := svc.AuditSingleRepoByIDAuthorized(ctx, 202, 10, []string{"user"})
	if err != nil {
		t.Fatalf("mismatch audit failed: %v", err)
	}
	if repMismatch.UnknownChecks != 2 {
		t.Fatalf("expected 2 unknown on service fallback, got %d", repMismatch.UnknownChecks)
	}
	mu.Lock()
	if svcHits == 0 {
		mu.Unlock()
		t.Fatalf("expected service hits on resource mismatch fallback")
	}
	mu.Unlock()
}

type fakeDelegatedOAuthResolver struct {
	fakeOAuthTokenResolver
	candidates []codehub.DelegatedTokenCandidate
}

func (f *fakeDelegatedOAuthResolver) ResolveDelegatedTokensForRepo(_ context.Context, _ string, _ uint) []codehub.DelegatedTokenCandidate {
	return f.candidates
}

func TestAuditRepoCompliance_BackgroundDelegatedFallbackPreservesNegCache(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "comp_bg_delegated_fallback")
	store := repositories.NewStore(db)
	ctx := context.Background()

	var (
		mu      sync.Mutex
		svcHits int
		userSeq []string
	)
	svcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		svcHits++
		mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error_code":"CH.00401008","error_msg":"svc forbidden"}`))
	}))
	defer svcSrv.Close()

	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		userSeq = append(userSeq, auth)
		mu.Unlock()
		if auth == "Bearer owner-expired" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code":"CH.00401008","error_msg":"owner revoked"}`))
			return
		}
		switch r.URL.Path {
		case "/projects/303":
			_, _ = w.Write([]byte(`{"id":303,"visibility":"private","security":"confidential","request_access_enabled":false}`))
		case "/projects/303/merge_requests/setting":
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":true}}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer userSrv.Close()

	mg := models.ManagedGroup{ID: 1, Name: "CMC", Path: "CMC", FullPath: "CMC"}
	db.Create(&mg)
	repo := models.ManagedRepository{
		ID: 303, ManagedGroupID: 1, Name: "delegated-repo", OwnerID: 10,
		DefaultBranch: "master", IsActive: true,
	}
	db.Create(&repo)

	rules := []models.ComplianceRule{
		{Dimension: "global_config", CheckKey: "private_repo_required", Label: "私有仓", Severity: "critical", Enabled: true},
		{Dimension: "mr_review_security", CheckKey: "disable_merge_by_self", Label: "禁止自合", Severity: "critical", Enabled: true},
	}
	rulesJSON, _ := json.Marshal(rules)
	baseline := &models.ComplianceBaseline{Name: "delegated-base", Rules: rulesJSON, GroupIDs: datatypes.JSON(`[]`)}
	db.Create(baseline)

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = svcSrv.URL
	cfg.CodeHub.Headers = map[string]string{"private-token": "svc-token"}
	cfg.CodeHubOAuth.Enabled = true
	cfg.CodeHubOAuth.UserAPIBaseURL = userSrv.URL

	chClient := codehub.NewHTTPClient(cfg.EffectiveCodeHubConfig(), svcSrv.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, store.CodeRepos, store.Pipelines, store.Committers, cfg).
		WithAuthDeniedCacheTTL(time.Minute)

	svc.SetOAuthTokenResolver(&fakeDelegatedOAuthResolver{
		fakeOAuthTokenResolver: fakeOAuthTokenResolver{enabled: true},
		candidates: []codehub.DelegatedTokenCandidate{
			{UserID: 10, TokenID: 1, Token: "owner-expired", Source: "cache"},
			{UserID: 20, TokenID: 2, Token: "member-valid", Source: "cache"},
		},
	})

	bgCtx := utils.WithRateLimitPriority(ctx, utils.RateLimitPriorityBackground)
	// 第 1 次：服务账号 403 -> Owner 403 -> 顺延 member-valid 成功
	rep1, err := svc.AuditRepoCompliance(bgCtx, &repo, baseline)
	if err != nil {
		t.Fatalf("AuditRepoCompliance #1 failed: %v", err)
	}
	if rep1.UnknownChecks != 0 || rep1.PassedChecks != 2 {
		t.Fatalf("expected 2 passed 0 unknown via delegated fallback, got passed=%d unknown=%d", rep1.PassedChecks, rep1.UnknownChecks)
	}
	mu.Lock()
	firstSvcHits := svcHits
	svcHits = 0
	mu.Unlock()
	if firstSvcHits != 1 {
		t.Fatalf("expected 1 service hit on first attempt, got %d", firstSvcHits)
	}

	// 第 2 次：公共账号负缓存未被委托成功清除，应跳过公共账号直接用委托授权成功（0 次 service 请求）
	rep2, err := svc.AuditRepoCompliance(bgCtx, &repo, baseline)
	if err != nil {
		t.Fatalf("AuditRepoCompliance #2 failed: %v", err)
	}
	if rep2.UnknownChecks != 0 || rep2.PassedChecks != 2 {
		t.Fatalf("expected 2 passed on second delegated run, got passed=%d unknown=%d", rep2.PassedChecks, rep2.UnknownChecks)
	}
	mu.Lock()
	secondSvcHits := svcHits
	mu.Unlock()
	if secondSvcHits != 0 {
		t.Fatalf("expected 0 service hits when negative cache intact, got %d", secondSvcHits)
	}
}
