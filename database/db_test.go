package database

import (
	commonModels "code-common/backend/models"
	"code-common/backend/testdb"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"

	"gorm.io/datatypes"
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
	if len(own) != 20 {
		t.Fatalf("expected 20 own models, got %d", len(own))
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
		reflect.TypeOf(&models.ComplianceAuditJob{}):         "pipeline_compliance_audit_jobs",
		reflect.TypeOf(&models.ComplianceRemediationLog{}):   "pipeline_compliance_remediation_logs",
		reflect.TypeOf(&models.ComplianceExemption{}):        "pipeline_compliance_exemptions",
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

func TestRepoComplianceReport_ExtendedColumnsMigration(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_migrate", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	migrator := db.Migrator()
	for _, col := range []string{"unknown_checks", "exempted_checks", "is_latest", "snapshot_date"} {
		if !migrator.HasColumn(&models.RepoComplianceReport{}, col) {
			t.Fatalf("expected repo_compliance_reports to have column %q", col)
		}
	}

	now := time.Now().Truncate(time.Second)
	legacyDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{
			CheckKey:      "has_owner",
			Dimension:     "ownership",
			Label:         "有明确负责人",
			Severity:      "critical",
			Passed:        true,
			CurrentValue:  "OwnerID: 1",
			ExpectedValue: "有明确负责人 (OwnerID > 0)",
		},
	})
	legacyReport := models.RepoComplianceReport{
		ManagedRepositoryID: 1001,
		BaselineID:          1,
		Score:               100,
		Grade:               "A",
		TotalChecks:         1,
		PassedChecks:        1,
		FailedChecks:        0,
		Details:             datatypes.JSON(legacyDetails),
		AuditedAt:           now,
		CreatedAt:           now,
	}
	if err := db.Create(&legacyReport).Error; err != nil {
		t.Fatalf("failed creating legacy-style compliance report: %v", err)
	}

	var loadedLegacy models.RepoComplianceReport
	if err := db.First(&loadedLegacy, legacyReport.ID).Error; err != nil {
		t.Fatalf("failed loading legacy-style report: %v", err)
	}
	if !loadedLegacy.IsLatest {
		t.Fatalf("expected legacy report default is_latest=true, got false")
	}
	if loadedLegacy.UnknownChecks != 0 || loadedLegacy.ExemptedChecks != 0 {
		t.Fatalf("expected default unknown/exempted checks = 0, got %d/%d", loadedLegacy.UnknownChecks, loadedLegacy.ExemptedChecks)
	}

	exID := uint(42)
	fourStateDetails, _ := json.Marshal([]models.ComplianceCheckResult{
		{
			CheckKey:        "disable_merge_by_self",
			Dimension:       "mr_review_security",
			Label:           "禁止自己合并自己的 MR",
			Severity:        "critical",
			Status:          models.ComplianceStatusUnknown,
			Passed:          false,
			CurrentValue:    "远端采集失败",
			ExpectedValue:   "必须开启禁止自审自合 (true)",
			ErrorReason:     "403 CH.00401008",
			RemediationType: models.RemediationTypeAuto,
			RiskLevel:       models.RiskLevelSafe,
			ExemptionID:     &exID,
		},
	})
	fourStateReport := models.RepoComplianceReport{
		ManagedRepositoryID: 1002,
		BaselineID:          1,
		Score:               0,
		Grade:               "D",
		TotalChecks:         1,
		PassedChecks:        0,
		FailedChecks:        0,
		UnknownChecks:       1,
		ExemptedChecks:      0,
		IsLatest:            true,
		SnapshotDate:        "2026-12-03",
		Details:             datatypes.JSON(fourStateDetails),
		AuditedAt:           now,
		CreatedAt:           now,
	}
	if err := db.Create(&fourStateReport).Error; err != nil {
		t.Fatalf("failed creating four-state compliance report: %v", err)
	}

	var loadedFourState models.RepoComplianceReport
	if err := db.First(&loadedFourState, fourStateReport.ID).Error; err != nil {
		t.Fatalf("failed loading four-state report: %v", err)
	}
	if loadedFourState.UnknownChecks != 1 || loadedFourState.SnapshotDate != "2026-12-03" {
		t.Fatalf("unexpected four-state report fields: %+v", loadedFourState)
	}

	var parsedDetails []models.ComplianceCheckResult
	if err := json.Unmarshal(loadedFourState.Details, &parsedDetails); err != nil || len(parsedDetails) != 1 {
		t.Fatalf("failed unmarshaling details: %v", err)
	}
	item := parsedDetails[0]
	if item.Status != models.ComplianceStatusUnknown || item.Passed || item.ErrorReason != "403 CH.00401008" ||
		item.RemediationType != models.RemediationTypeAuto || item.RiskLevel != models.RiskLevelSafe ||
		item.ExemptionID == nil || *item.ExemptionID != 42 {
		t.Fatalf("unexpected unmarshaled ComplianceCheckResult: %+v", item)
	}
}

func TestLoadConfig_ComplianceAndCodeHubDefaults(t *testing.T) {
	oldCfg := models.AppConfig
	t.Cleanup(func() { models.AppConfig = oldCfg })
	models.AppConfig = models.Config{}

	exampleData, err := os.ReadFile("../config.yaml.example")
	if err != nil {
		t.Fatalf("failed to read config.yaml.example: %v", err)
	}
	tmpPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(tmpPath, exampleData, 0600); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}

	if err := models.LoadConfig(tmpPath); err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if models.AppConfig.CodeHub.StorageSizeUnit != "mb" {
		t.Errorf("expected CodeHub.StorageSizeUnit='mb', got %q", models.AppConfig.CodeHub.StorageSizeUnit)
	}
	if models.AppConfig.CodeHub.ProtectPushLevels != "" {
		t.Errorf("expected CodeHub.ProtectPushLevels='', got %q", models.AppConfig.CodeHub.ProtectPushLevels)
	}
	if models.AppConfig.CodeHub.ProtectMergeLevels != "35,40,50" {
		t.Errorf("expected CodeHub.ProtectMergeLevels='35,40,50', got %q", models.AppConfig.CodeHub.ProtectMergeLevels)
	}
	if models.AppConfig.CodeHub.RateLimitPerMinute != 300 {
		t.Errorf("expected CodeHub.RateLimitPerMinute=300, got %d", models.AppConfig.CodeHub.RateLimitPerMinute)
	}
	if models.AppConfig.CodeHub.RateLimitPerHour != 4800 {
		t.Errorf("expected CodeHub.RateLimitPerHour=4800, got %d", models.AppConfig.CodeHub.RateLimitPerHour)
	}
	if models.AppConfig.CodeHub.RateLimitHourBurst != 0 {
		t.Errorf("expected CodeHub.RateLimitHourBurst=0, got %d", models.AppConfig.CodeHub.RateLimitHourBurst)
	}
	if models.AppConfig.Compliance.AuditConcurrency != 10 {
		t.Errorf("expected Compliance.AuditConcurrency=10, got %d", models.AppConfig.Compliance.AuditConcurrency)
	}
	if models.AppConfig.Compliance.SnapshotRetentionDays != 90 {
		t.Errorf("expected Compliance.SnapshotRetentionDays=90, got %d", models.AppConfig.Compliance.SnapshotRetentionDays)
	}
	if models.AppConfig.Compliance.ScheduleTime != "02:00" {
		t.Errorf("expected Compliance.ScheduleTime='02:00', got %q", models.AppConfig.Compliance.ScheduleTime)
	}

	// 验证未显式配置 rate_limit_per_minute 时自动应用默认值 300，显式配置 120 与 -1 时按配置生效
	cases := []struct {
		name        string
		replacement string
		want        int
	}{
		{name: "omitted defaults to 300", replacement: "", want: 300},
		{name: "explicit 120", replacement: "  rate_limit_per_minute: 120", want: 120},
		{name: "explicit -1 disables rate limit", replacement: "  rate_limit_per_minute: -1", want: -1},
	}
	const targetLine = "  rate_limit_per_minute: 300                                           # CodeHub 远端接口全局调用速率上限（次/分钟，默认 300，约为单用户 600 次/分钟配额的一半；设 -1 可关闭限流）"
	if !strings.Contains(string(exampleData), targetLine) {
		t.Fatalf("config.yaml.example missing expected rate_limit_per_minute line")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			models.AppConfig = models.Config{}
			yamlContent := strings.Replace(string(exampleData), targetLine, tc.replacement, 1)
			casePath := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(casePath, []byte(yamlContent), 0600); err != nil {
				t.Fatalf("failed to write temp config: %v", err)
			}
			if err := models.LoadConfig(casePath); err != nil {
				t.Fatalf("LoadConfig failed: %v", err)
			}
			if models.AppConfig.CodeHub.RateLimitPerMinute != tc.want {
				t.Errorf("expected RateLimitPerMinute=%d, got %d", tc.want, models.AppConfig.CodeHub.RateLimitPerMinute)
			}
		})
	}

	// 验证 rate_limit_per_hour 与 rate_limit_hour_burst 缺省、自定义与 -1 关闭
	const targetHourLine = "  rate_limit_per_hour: 4800                                            # CodeHub 远端接口全局每小时严格上限（次/小时，默认 4800，约为单用户 6000 次/小时配额的 80%；设 -1 可关闭小时限流）"
	const targetBurstLine = "  rate_limit_hour_burst: 0                                             # 小时令牌桶突发额度（0 表示自动计算，默认 min(每分钟限额*2, 每小时限额/8)，耗尽后自动平滑降至稳态速率）"
	if !strings.Contains(string(exampleData), targetHourLine) || !strings.Contains(string(exampleData), targetBurstLine) {
		t.Fatalf("config.yaml.example missing expected rate_limit_per_hour / rate_limit_hour_burst lines")
	}
	hourCases := []struct {
		name      string
		hourRep   string
		burstRep  string
		wantHour  int
		wantBurst int
	}{
		{name: "omitted defaults to 4800 and 0", hourRep: "", burstRep: "", wantHour: 4800, wantBurst: 0},
		{name: "explicit 3600 and burst 400", hourRep: "  rate_limit_per_hour: 3600", burstRep: "  rate_limit_hour_burst: 400", wantHour: 3600, wantBurst: 400},
		{name: "explicit -1 disables hour limit", hourRep: "  rate_limit_per_hour: -1", burstRep: "  rate_limit_hour_burst: 0", wantHour: -1, wantBurst: 0},
	}
	for _, tc := range hourCases {
		t.Run("hour_"+tc.name, func(t *testing.T) {
			models.AppConfig = models.Config{}
			yamlContent := strings.Replace(string(exampleData), targetHourLine, tc.hourRep, 1)
			yamlContent = strings.Replace(yamlContent, targetBurstLine, tc.burstRep, 1)
			casePath := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(casePath, []byte(yamlContent), 0600); err != nil {
				t.Fatalf("failed to write temp config: %v", err)
			}
			if err := models.LoadConfig(casePath); err != nil {
				t.Fatalf("LoadConfig failed: %v", err)
			}
			if models.AppConfig.CodeHub.RateLimitPerHour != tc.wantHour || models.AppConfig.CodeHub.RateLimitHourBurst != tc.wantBurst {
				t.Errorf("expected hour=%d burst=%d, got hour=%d burst=%d",
					tc.wantHour, tc.wantBurst, models.AppConfig.CodeHub.RateLimitPerHour, models.AppConfig.CodeHub.RateLimitHourBurst)
			}
		})
	}

	// 验证 GetMRsURL 由 CodeHub.BaseURL 自动派生，且老 pipeline_system.* Webhook 配置向 CodeHub.* 兼容回落
	if models.AppConfig.CodeHub.GetMRsURL != "http://192.168.56.18:9080/api/v1/projects/{REPO_ID}/merge_requests" {
		t.Errorf("expected derived CodeHub.GetMRsURL, got %q", models.AppConfig.CodeHub.GetMRsURL)
	}
	if models.AppConfig.CodeHub.WebhookCallbackURL != "http://192.168.56.18:8082/api/webhook" {
		t.Errorf("expected CodeHub.WebhookCallbackURL populated, got %q", models.AppConfig.CodeHub.WebhookCallbackURL)
	}
	legacyCfg := models.Config{
		CodeHub: models.CodeHubConfig{
			BaseURL: "https://repo-api.example.com/api/v4",
		},
		PipelineSystem: models.PipelineSystemConfig{
			GetWebhooksURL:         "https://legacy.example.com/hooks",
			CreateWebhookURL:       "https://legacy.example.com/hooks",
			CreateWebhookBody:      `{"url":"{WEBHOOK_URL}"}`,
			WebhookCallbackURL:     "http://legacy.local/api/webhook",
			UpdateRepoSettingsURL:  "https://legacy.example.com/settings",
			UpdateRepoSettingsBody: `{"enabled":true}`,
		},
	}
	eff := legacyCfg.EffectiveCodeHubConfig()
	if eff.GetWebhooksURL != "https://legacy.example.com/hooks" ||
		eff.WebhookCallbackURL != "http://legacy.local/api/webhook" ||
		eff.UpdateRepoSettingsBody != `{"enabled":true}` {
		t.Fatalf("expected EffectiveCodeHubConfig fallback from PipelineSystem, got %+v", eff)
	}
}
