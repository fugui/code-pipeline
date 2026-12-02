package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"

	"gorm.io/datatypes"
)

func TestDefaultComplianceRules(t *testing.T) {
	rules := DefaultComplianceRules()
	if len(rules) < 20 {
		t.Fatalf("Expected at least 20 default compliance rules, got %d", len(rules))
	}

	dimSet := make(map[string]bool)
	for _, r := range rules {
		dimSet[r.Dimension] = true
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
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, nil, &models.Config{})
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
		if r.URL.Path == "/projects/101" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{
				"id": 101,
				"name": "test-repo",
				"description": "A demo test repo",
				"visibility": "private",
				"security": "inner_source",
				"request_access_enabled": false,
				"main_repository_language": "Go",
				"statistics": {
					"storage_size": 15.5
				}
			}`))
			return
		}
		if r.URL.Path == "/projects/101/merge_requests/settings" {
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
					"delete_source_branch_when_merged": true
				},
				"only_allow_merge_if_all_discussions_are_resolved": true,
				"only_allow_merge_if_pipeline_succeeds": true
			}`))
			return
		}
		if r.URL.Path == "/projects/101/members" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[
				{
					"id": 405,
					"username": "u00000001",
					"name_cn": "用户A",
					"domain_group": "GROUP-A",
					"new_member_roles": [
						{
							"access_level": 30,
							"role_name": "Developer"
						}
					]
				},
				{
					"id": 14049,
					"username": "u00000002",
					"name_cn": "用户B",
					"domain_group": "GROUP-B",
					"committer_system_from": true,
					"new_member_roles": [
						{
							"access_level": 40,
							"role_name": "Committer"
						}
					]
				}
			]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer mockServer.Close()

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = mockServer.URL
	chClient := codehub.NewHTTPClient(cfg.CodeHub, mockServer.Client())
	svc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, chClient, cfg)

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

	db.Create(&models.ManagedProtectedBranchRule{
		ManagedRepositoryID: 101,
		BranchPattern:       "master",
		AllowForcePush:      false,
		RequireMrAudit:      true,
	})

	ctx := context.Background()
	baseline, err := svc.GetGlobalBaseline(ctx)
	if err != nil {
		t.Fatalf("Failed to get baseline: %v", err)
	}

	report, err := svc.AuditRepoCompliance(ctx, &repo, baseline)
	if err != nil {
		t.Fatalf("AuditRepoCompliance returned error: %v", err)
	}

	if report.Score < 90 {
		t.Errorf("Expected high compliance score (>= 90), got %d (Grade: %s)", report.Score, report.Grade)
	}

	var results []models.ComplianceCheckResult
	if err := json.Unmarshal(report.Details, &results); err != nil {
		t.Fatalf("Failed to parse report details: %v", err)
	}

	checkMap := make(map[string]models.ComplianceCheckResult)
	for _, r := range results {
		checkMap[r.CheckKey] = r
	}

	for _, key := range []string{
		"disable_merge_by_self",
		"reset_approvals_on_push",
		"pipeline_succeed_required",
		"must_relate_issue",
		"committer_group_required",
		"merge_gate_registered",
	} {
		if r, ok := checkMap[key]; !ok || !r.Passed {
			t.Errorf("Expected %s to pass, got %+v", key, r)
		}
	}
}
