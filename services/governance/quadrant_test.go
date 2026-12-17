package governance

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"

	"gorm.io/datatypes"
)

func TestClassifyRepoQuadrant_TableDriven(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	activeTime := now.Add(-10 * 24 * time.Hour)
	semiTime := now.Add(-180 * 24 * time.Hour)
	dormantTime := now.Add(-400 * 24 * time.Hour)
	exemptTags := []string{"tool", "verify", "工具仓"}

	cases := []struct {
		name         string
		input        QuadrantInput
		wantTier     string
		wantQuadrant string
	}{
		{
			name:         "exempt tag overrides dormant and unbound",
			input:        QuadrantInput{BranchCount: 2, LastCommitTime: &dormantTime, CIConnected: false, ArchBound: false, Tags: "foo, TOOL, bar"},
			wantTier:     ActivityTierDormant,
			wantQuadrant: QuadrantExempt,
		},
		{
			name:         "exempt chinese tag in json array",
			input:        QuadrantInput{BranchCount: 0, LastCommitTime: nil, Tags: `["工具仓"]`},
			wantTier:     ActivityTierEmpty,
			wantQuadrant: QuadrantExempt,
		},
		{
			name:         "unknown last commit with branches -> pending_refresh",
			input:        QuadrantInput{BranchCount: 3, LastCommitTime: nil, CIConnected: true, ArchBound: false},
			wantTier:     ActivityTierUnknown,
			wantQuadrant: QuadrantPendingRefresh,
		},
		{
			name:         "empty repo unbound no ci -> archive_candidate",
			input:        QuadrantInput{BranchCount: 0, LastCommitTime: nil, CIConnected: false, ArchBound: false},
			wantTier:     ActivityTierEmpty,
			wantQuadrant: QuadrantArchiveCandidate,
		},
		{
			name:         "empty repo bound with ci -> retain",
			input:        QuadrantInput{BranchCount: 0, LastCommitTime: nil, CIConnected: true, ArchBound: true},
			wantTier:     ActivityTierEmpty,
			wantQuadrant: QuadrantRetain,
		},
		{
			name:         "bound and active -> retain",
			input:        QuadrantInput{BranchCount: 5, LastCommitTime: &activeTime, CIConnected: false, ArchBound: true},
			wantTier:     ActivityTierActive,
			wantQuadrant: QuadrantRetain,
		},
		{
			name:         "bound and semi_active -> retain",
			input:        QuadrantInput{BranchCount: 2, LastCommitTime: &semiTime, CIConnected: false, ArchBound: true},
			wantTier:     ActivityTierSemiActive,
			wantQuadrant: QuadrantRetain,
		},
		{
			name:         "bound dormant with ci -> retain",
			input:        QuadrantInput{BranchCount: 2, LastCommitTime: &dormantTime, CIConnected: true, ArchBound: true},
			wantTier:     ActivityTierDormant,
			wantQuadrant: QuadrantRetain,
		},
		{
			name:         "bound dormant without ci -> archive_candidate",
			input:        QuadrantInput{BranchCount: 2, LastCommitTime: &dormantTime, CIConnected: false, ArchBound: true},
			wantTier:     ActivityTierDormant,
			wantQuadrant: QuadrantArchiveCandidate,
		},
		{
			name:         "unbound active -> bind_required",
			input:        QuadrantInput{BranchCount: 3, LastCommitTime: &activeTime, CIConnected: false, ArchBound: false},
			wantTier:     ActivityTierActive,
			wantQuadrant: QuadrantBindRequired,
		},
		{
			name:         "unbound semi_active -> bind_required",
			input:        QuadrantInput{BranchCount: 3, LastCommitTime: &semiTime, CIConnected: false, ArchBound: false},
			wantTier:     ActivityTierSemiActive,
			wantQuadrant: QuadrantBindRequired,
		},
		{
			name:         "unbound dormant with ci -> bind_required",
			input:        QuadrantInput{BranchCount: 3, LastCommitTime: &dormantTime, CIConnected: true, ArchBound: false},
			wantTier:     ActivityTierDormant,
			wantQuadrant: QuadrantBindRequired,
		},
		{
			name:         "unbound dormant without ci -> archive_candidate",
			input:        QuadrantInput{BranchCount: 3, LastCommitTime: &dormantTime, CIConnected: false, ArchBound: false},
			wantTier:     ActivityTierDormant,
			wantQuadrant: QuadrantArchiveCandidate,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyRepoQuadrant(tc.input, exemptTags, now)
			if got.ActivityTier != tc.wantTier {
				t.Fatalf("ActivityTier = %q, want %q", got.ActivityTier, tc.wantTier)
			}
			if got.Quadrant != tc.wantQuadrant {
				t.Fatalf("Quadrant = %q, want %q", got.Quadrant, tc.wantQuadrant)
			}
		})
	}
}

func TestEvaluateQuadrants_SSOTLinkageAndCSVExport(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_eval_quadrants")
	store := repositories.NewStore(db)
	ctx := context.Background()

	dept := models.Department{ID: 10, Name: "平台研发部"}
	db.Create(&dept)
	owner := models.User{Username: "alice", Email: "alice@example.com", Name: "Alice", IsActive: true, Roles: datatypes.JSON(`["user"]`)}
	db.Create(&owner)
	grp := models.ManagedGroup{ID: 1, Name: "infra", Path: "infra", FullPath: "tech/infra"}
	db.Create(&grp)

	now := time.Now().UTC()
	recent := now.Add(-15 * 24 * time.Hour)
	old := now.Add(-420 * 24 * time.Hour)

	deptID := dept.ID
	// 注意：m1.SubsystemID 为空，但真实架构绑定在 architecture_elements.repo_id，检验 SSOT 不误读 subsystem_id
	m1 := models.ManagedRepository{
		ID: 101, ManagedGroupID: 1, Name: "core-svc", SSHURL: "git@git.example.com:tech/infra/core-svc.git",
		OwnerID: owner.ID, DepartmentID: &deptID, BranchCount: 5, LastCommitTime: &recent, IsActive: true,
	}
	// m2 通过 URL 规范化路径兜底关联到 bench repo 2002，且有 ExecutionScheme（无架构绑定） -> bind_required
	m2 := models.ManagedRepository{
		ID: 102, ManagedGroupID: 1, Name: "legacy-ci", HTTPURL: "https://git.example.com/tech/infra/legacy-ci.git",
		OwnerID: owner.ID, DepartmentID: &deptID, BranchCount: 3, LastCommitTime: &old, IsActive: true,
	}
	// m3 无分支无提交无绑定 -> archive_candidate
	m3 := models.ManagedRepository{
		ID: 103, ManagedGroupID: 1, Name: "dead-repo", OwnerID: owner.ID, BranchCount: 0, LastCommitTime: nil, IsActive: true,
	}
	// m4 有分支但提交时间为空 -> pending_refresh
	m4 := models.ManagedRepository{
		ID: 104, ManagedGroupID: 1, Name: "unknown-repo", OwnerID: owner.ID, BranchCount: 4, LastCommitTime: nil, IsActive: true,
	}
	// m5 工具仓标签 -> exempt
	m5 := models.ManagedRepository{
		ID: 105, ManagedGroupID: 1, Name: "cli-tool", OwnerID: owner.ID, Tags: "CodeShield, tool", BranchCount: 2, LastCommitTime: &old, IsActive: true,
	}
	for _, r := range []models.ManagedRepository{m1, m2, m3, m4, m5} {
		if err := db.Create(&r).Error; err != nil {
			t.Fatalf("create repo %d failed: %v", r.ID, err)
		}
	}

	// CodeBench 镜像仓 & 执行方案 & 架构元素
	br1 := models.Repository{ID: 2001, Name: "core-svc", ProjectID: "101", URL: "git@git.example.com:tech/infra/core-svc.git"}
	br2 := models.Repository{ID: 2002, Name: "legacy-ci", ProjectID: "", URL: "ssh://git@git.example.com/tech/infra/legacy-ci.git"}
	db.Create(&br1)
	db.Create(&br2)

	db.Create(&models.ExecutionScheme{Name: "s1", RepositoryID: br2.ID, Branch: "master", LocalPipelineID: 1})
	br1ID := br1.ID
	db.Create(&models.Subsystem{ID: 5001, Identifier: "mod-core", NameCn: "核心模块", Type: "module", RepoID: &br1ID})

	db.Create(&models.ManagedBranchMonitor{ManagedRepositoryID: 101, BranchName: "master", LastCommitTime: recent, Status: "active", UpdatedAt: recent})

	svc := NewService(store.Governance, store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, store.Approvals, nil, nil, &models.Config{}, http.DefaultClient)

	res, err := svc.EvaluateQuadrants(ctx, QuadrantFilter{})
	if err != nil {
		t.Fatalf("EvaluateQuadrants failed: %v", err)
	}
	if res.Summary.Total != 5 || res.Summary.Retain != 1 || res.Summary.BindRequired != 1 ||
		res.Summary.ArchiveCandidate != 1 || res.Summary.PendingRefresh != 1 || res.Summary.Exempt != 1 {
		t.Fatalf("unexpected summary: %+v", res.Summary)
	}
	if res.DataCutoffAt == nil {
		t.Fatalf("expected non-nil DataCutoffAt")
	}

	byID := map[uint]QuadrantRepoItem{}
	for _, it := range res.Items {
		byID[it.RepoID] = it
	}
	if !byID[101].ArchBound || byID[101].Quadrant != QuadrantRetain {
		t.Fatalf("expected repo 101 arch_bound & retain, got %+v", byID[101])
	}
	if !byID[102].CIConnected || byID[102].CISchemeCount != 1 || byID[102].Quadrant != QuadrantBindRequired {
		t.Fatalf("expected repo 102 ci_connected via URL fallback & bind_required, got %+v", byID[102])
	}

	csvData, err := svc.ExportQuadrantsCSV(ctx, QuadrantFilter{Quadrant: QuadrantBindRequired})
	if err != nil {
		t.Fatalf("ExportQuadrantsCSV failed: %v", err)
	}
	csvStr := string(csvData)
	if !strings.Contains(csvStr, "分支数据截止时间:") || !strings.Contains(csvStr, "legacy-ci") || strings.Contains(csvStr, "dead-repo") {
		t.Fatalf("unexpected CSV content:\n%s", csvStr)
	}
}
