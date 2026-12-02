package database

import (
	commonModels "code-common/backend/models"
	"reflect"
	"testing"

	"code-pipeline/models"
)

func TestOwnModels_ExcludesSharedTablesAndReusesDepartment(t *testing.T) {
	if reflect.TypeOf(models.Department{}) != reflect.TypeOf(commonModels.Department{}) {
		t.Fatalf("models.Department must alias commonModels.Department")
	}

	own := OwnModels()
	if len(own) == 0 {
		t.Fatal("OwnModels returned empty slice")
	}
	forbidden := map[reflect.Type]string{
		reflect.TypeOf(&models.User{}):        "User",
		reflect.TypeOf(&models.Department{}):  "Department",
		reflect.TypeOf(&models.Repository{}):  "Repository",
		reflect.TypeOf(&models.SysAuditLog{}): "SysAuditLog",
	}
	for _, m := range own {
		if name, bad := forbidden[reflect.TypeOf(m)]; bad {
			t.Fatalf("OwnModels must not include shared model %s", name)
		}
	}
}

func TestOwnModels_ExplicitTableNames(t *testing.T) {
	type tabler interface {
		TableName() string
	}

	own := OwnModels()
	if len(own) != 17 {
		t.Fatalf("expected 17 own models, got %d", len(own))
	}

	expected := map[reflect.Type]string{
		reflect.TypeOf(&models.PipelineGroup{}):              "pipeline_groups",
		reflect.TypeOf(&models.Pipeline{}):                   "pipelines",
		reflect.TypeOf(&models.ExecutionScheme{}):            "execution_schemes",
		reflect.TypeOf(&models.MrEvent{}):                    "mr_events",
		reflect.TypeOf(&models.ManagedGroup{}):               "managed_groups",
		reflect.TypeOf(&models.ManagedRepository{}):          "managed_repositories",
		reflect.TypeOf(&models.ManagedMemberAccess{}):        "managed_member_accesses",
		reflect.TypeOf(&models.ManagedBranchMonitor{}):       "managed_branch_monitors",
		reflect.TypeOf(&models.ExecutionReport{}):            "execution_reports",
		reflect.TypeOf(&models.ManagedRepoApproval{}):        "managed_repo_approvals",
		reflect.TypeOf(&models.ManagedBatchBranchLog{}):      "managed_batch_branch_logs",
		reflect.TypeOf(&models.ManagedProtectedBranchRule{}): "managed_protected_branch_rules",
		reflect.TypeOf(&models.ComplianceBaseline{}):         "compliance_baselines",
		reflect.TypeOf(&models.RepoComplianceReport{}):       "repo_compliance_reports",
		reflect.TypeOf(&models.ManagedCommitter{}):           "managed_committers",
		reflect.TypeOf(&models.MergeGateLog{}):               "merge_gate_logs",
		reflect.TypeOf(&models.ApprovalReviewer{}):           "pipeline_approval_reviewers",
	}

	seen := make(map[string]bool, len(expected))
	for _, m := range own {
		tbl, ok := m.(tabler)
		if !ok {
			t.Fatalf("model %T must explicitly implement TableName() string", m)
		}
		want, exists := expected[reflect.TypeOf(m)]
		if !exists {
			t.Fatalf("unexpected own model type %T", m)
		}
		got := tbl.TableName()
		if got != want {
			t.Fatalf("model %T TableName() = %q, want %q", m, got, want)
		}
		seen[got] = true
	}

	if len(seen) != len(expected) {
		t.Fatalf("expected %d unique table names, got %d", len(expected), len(seen))
	}

	if got := (models.Subsystem{}).TableName(); got != "architecture_elements" {
		t.Fatalf("Subsystem TableName() = %q, want %q", got, "architecture_elements")
	}

	var repo interface{} = models.Repository{}
	repoTabler, ok := repo.(tabler)
	if !ok {
		t.Fatalf("models.Repository must explicitly implement TableName() string")
	}
	if got := repoTabler.TableName(); got != "repositories" {
		t.Fatalf("Repository TableName() = %q, want %q", got, "repositories")
	}
}
