package database

import (
	commonModels "code-common/backend/models"
	"code-common/backend/testdb"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/utils"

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
	if len(own) != 26 {
		t.Fatalf("expected 26 own models, got %d", len(own))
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
		reflect.TypeOf(&models.UserOAuthToken{}):             "pipeline_user_oauth_tokens",
		reflect.TypeOf(&models.GovernanceDailySnapshot{}):    "pipeline_governance_daily_snapshots",
		reflect.TypeOf(&models.Notification{}):               "pipeline_notifications",
		reflect.TypeOf(&models.BranchCleanupJob{}):           "pipeline_branch_cleanup_jobs",
		reflect.TypeOf(&models.BranchCleanupItem{}):          "pipeline_branch_cleanup_items",
		reflect.TypeOf(&models.BranchClaim{}):                "pipeline_branch_claims",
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

func TestGormOAuthTokenRepository_CRUDAndExpiring(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_oauth_repo", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	repo := repositories.NewGormOAuthTokenRepository(db)
	ctx := t.Context()

	now := time.Now().Truncate(time.Second)
	rec := &models.UserOAuthToken{
		UserID:          101,
		Provider:        models.OAuthProviderCodeHub,
		AccessTokenEnc:  "enc-a1",
		RefreshTokenEnc: "enc-r1",
		TokenType:       "Bearer",
		ExpiresAt:       now.Add(2 * time.Hour),
		Status:          models.OAuthTokenStatusActive,
		LastRefreshedAt: &now,
	}
	if err := repo.Upsert(ctx, rec); err != nil {
		t.Fatalf("Upsert create failed: %v", err)
	}

	got, err := repo.FindByUser(ctx, 101, models.OAuthProviderCodeHub)
	if err != nil {
		t.Fatalf("FindByUser failed: %v", err)
	}
	if got.AccessTokenEnc != "enc-a1" || got.Status != models.OAuthTokenStatusActive {
		t.Fatalf("unexpected record: %+v", got)
	}

	// Upsert 覆盖同一用户
	rec2 := &models.UserOAuthToken{
		UserID:          101,
		Provider:        models.OAuthProviderCodeHub,
		AccessTokenEnc:  "enc-a2",
		RefreshTokenEnc: "enc-r2",
		TokenType:       "Bearer",
		ExpiresAt:       now.Add(1 * time.Hour),
		Status:          models.OAuthTokenStatusActive,
	}
	if err := repo.Upsert(ctx, rec2); err != nil {
		t.Fatalf("Upsert update failed: %v", err)
	}
	got2, err := repo.FindByUser(ctx, 101, models.OAuthProviderCodeHub)
	if err != nil || got2.AccessTokenEnc != "enc-a2" {
		t.Fatalf("expected updated AccessTokenEnc='enc-a2', got %+v err=%v", got2, err)
	}

	// ListExpiring 仅返回过期窗口内 active 记录
	expiring, err := repo.ListExpiring(ctx, now.Add(3*time.Hour))
	if err != nil || len(expiring) != 1 || expiring[0].UserID != 101 {
		t.Fatalf("expected 1 expiring record for user 101, got %+v err=%v", expiring, err)
	}

	// UpdateRefreshed
	newExp := now.Add(24 * time.Hour)
	if err := repo.UpdateRefreshed(ctx, got2.ID, "enc-a3", "enc-r3", newExp, now); err != nil {
		t.Fatalf("UpdateRefreshed failed: %v", err)
	}
	expiringAfter, err := repo.ListExpiring(ctx, now.Add(3*time.Hour))
	if err != nil || len(expiringAfter) != 0 {
		t.Fatalf("expected 0 expiring after refresh, got %+v err=%v", expiringAfter, err)
	}

	// UpdateStatus -> invalid 不再出现在 ListExpiring
	if err := repo.UpdateStatus(ctx, got2.ID, models.OAuthTokenStatusInvalid, "bad refresh"); err != nil {
		t.Fatalf("UpdateStatus failed: %v", err)
	}
	got3, err := repo.FindByUser(ctx, 101, models.OAuthProviderCodeHub)
	if err != nil || got3.Status != models.OAuthTokenStatusInvalid || got3.LastRefreshError != "bad refresh" {
		t.Fatalf("unexpected status after UpdateStatus: %+v err=%v", got3, err)
	}

	// Delete
	if err := repo.Delete(ctx, 101, models.OAuthProviderCodeHub); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, err := repo.FindByUser(ctx, 101, models.OAuthProviderCodeHub); err != repositories.ErrNotFound {
		t.Fatalf("expected ErrNotFound after Delete, got %v", err)
	}

	// 多仓并行存储：同用户分别授权 repo-a 和 repo-b，互不覆盖
	recA := &models.UserOAuthToken{
		UserID: 202, Provider: models.OAuthProviderCodeHub,
		AccessTokenEnc: "enc-a", RefreshTokenEnc: "enc-ra", TokenType: "Bearer",
		ExpiresAt: now.Add(24 * time.Hour), GrantedResources: "CMC/repo-a", Status: models.OAuthTokenStatusActive,
	}
	recB := &models.UserOAuthToken{
		UserID: 202, Provider: models.OAuthProviderCodeHub,
		AccessTokenEnc: "enc-b", RefreshTokenEnc: "enc-rb", TokenType: "Bearer",
		ExpiresAt: now.Add(24 * time.Hour), GrantedResources: "CMC/repo-b", Status: models.OAuthTokenStatusActive,
	}
	if err := repo.Upsert(ctx, recA); err != nil {
		t.Fatalf("Upsert repo-a failed: %v", err)
	}
	if err := repo.Upsert(ctx, recB); err != nil {
		t.Fatalf("Upsert repo-b failed: %v", err)
	}
	listed, err := repo.ListByUser(ctx, 202, models.OAuthProviderCodeHub)
	if err != nil || len(listed) != 2 {
		t.Fatalf("expected 2 records for user 202, got %+v err=%v", listed, err)
	}
	byID, err := repo.FindByID(ctx, listed[0].ID)
	if err != nil || byID.ID != listed[0].ID {
		t.Fatalf("FindByID failed: %+v err=%v", byID, err)
	}
	actives, err := repo.ListActiveByProvider(ctx, models.OAuthProviderCodeHub)
	if err != nil || len(actives) != 2 {
		t.Fatalf("expected 2 active records, got %+v err=%v", actives, err)
	}
	if err := repo.DeleteByResource(ctx, 202, models.OAuthProviderCodeHub, "CMC/repo-a"); err != nil {
		t.Fatalf("DeleteByResource failed: %v", err)
	}
	afterDel, err := repo.ListByUser(ctx, 202, models.OAuthProviderCodeHub)
	if err != nil || len(afterDel) != 1 || afterDel[0].ResourceKey != "CMC/repo-b" {
		t.Fatalf("expected only CMC/repo-b remaining, got %+v err=%v", afterDel, err)
	}
}

func TestLoadConfig_CodeHubOAuthValidationAndEffective(t *testing.T) {
	oldCfg := models.AppConfig
	t.Cleanup(func() { models.AppConfig = oldCfg })

	exampleData, err := os.ReadFile("../config.yaml.example")
	if err != nil {
		t.Fatalf("failed to read config.yaml.example: %v", err)
	}
	validKey, err := utils.GenerateAESKeyBase64()
	if err != nil {
		t.Fatalf("GenerateAESKeyBase64: %v", err)
	}

	makeCfg := func(oauthBlock string) string {
		base := strings.Split(string(exampleData), "\ncodehub_oauth:")[0]
		return base + "\n" + oauthBlock
	}

	// 1. 启用但缺字段 -> fail-fast
	t.Run("missing required fields", func(t *testing.T) {
		models.AppConfig = models.Config{}
		p := filepath.Join(t.TempDir(), "config.yaml")
		_ = os.WriteFile(p, []byte(makeCfg("codehub_oauth:\n  enabled: true\n  client_id: cid\n")), 0600)
		if err := models.LoadConfig(p); err == nil || !strings.Contains(err.Error(), "missing required fields") {
			t.Fatalf("expected missing required fields error, got %v", err)
		}
	})

	// 2. 非法 enc_key -> fail-fast
	t.Run("bad enc_key", func(t *testing.T) {
		models.AppConfig = models.Config{}
		p := filepath.Join(t.TempDir(), "config.yaml")
		yamlStr := makeCfg(`codehub_oauth:
  enabled: true
  client_id: "cid"
  client_secret: "sec"
  authorize_url: "https://codehub.example.com/oauth/authorize"
  token_url: "https://codehub.example.com"
  redirect_url: "http://127.0.0.1:8082/api/codehub/oauth/callback"
  enc_key: "too-short"
`)
		_ = os.WriteFile(p, []byte(yamlStr), 0600)
		if err := models.LoadConfig(p); err == nil || !strings.Contains(err.Error(), "enc_key") {
			t.Fatalf("expected enc_key error, got %v", err)
		}
	})

	// 3. 非法 URL -> fail-fast
	t.Run("invalid url", func(t *testing.T) {
		models.AppConfig = models.Config{}
		p := filepath.Join(t.TempDir(), "config.yaml")
		yamlStr := makeCfg(fmt.Sprintf(`codehub_oauth:
  enabled: true
  client_id: "cid"
  client_secret: "sec"
  authorize_url: "ftp://codehub.example.com/oauth/authorize"
  token_url: "https://codehub.example.com"
  redirect_url: "http://127.0.0.1:8082/api/codehub/oauth/callback"
  enc_key: %q
`, validKey))
		_ = os.WriteFile(p, []byte(yamlStr), 0600)
		if err := models.LoadConfig(p); err == nil || !strings.Contains(err.Error(), "authorize_url") {
			t.Fatalf("expected authorize_url error, got %v", err)
		}
	})

	// 4. 合法配置 + UserAPIBaseURL 回落至 CodeHub.BaseURL
	t.Run("valid and effective fallback", func(t *testing.T) {
		models.AppConfig = models.Config{}
		p := filepath.Join(t.TempDir(), "config.yaml")
		yamlStr := makeCfg(fmt.Sprintf(`codehub_oauth:
  enabled: true
  client_id: "cid"
  client_secret: "sec"
  authorize_url: "https://codehub.example.com/oauth/authorize"
  token_url: "https://codehub.example.com"
  redirect_url: "http://127.0.0.1:8082/api/codehub/oauth/callback"
  enc_key: %q
  token_headers:
    X-Apig-AppCode: "app-code-1"
`, validKey))
		_ = os.WriteFile(p, []byte(yamlStr), 0600)
		if err := models.LoadConfig(p); err != nil {
			t.Fatalf("LoadConfig failed: %v", err)
		}
		eff := models.AppConfig.EffectiveCodeHubOAuthConfig()
		if eff.UserAPIBaseURL != models.AppConfig.EffectiveCodeHubConfig().BaseURL {
			t.Fatalf("expected UserAPIBaseURL fallback to %q, got %q", models.AppConfig.EffectiveCodeHubConfig().BaseURL, eff.UserAPIBaseURL)
		}
		if eff.TokenHeaders["X-Apig-AppCode"] != "app-code-1" {
			t.Fatalf("expected TokenHeaders copied, got %+v", eff.TokenHeaders)
		}
		if eff.ResourceType != models.DefaultCodeHubOAuthResourceType {
			t.Fatalf("expected default ResourceType=%q, got %q", models.DefaultCodeHubOAuthResourceType, eff.ResourceType)
		}
	})

	// 5. 非法 resource_type / resources 条目 / 超长 resources -> fail-fast
	t.Run("invalid resource_type", func(t *testing.T) {
		models.AppConfig = models.Config{}
		p := filepath.Join(t.TempDir(), "config.yaml")
		yamlStr := makeCfg(fmt.Sprintf(`codehub_oauth:
  enabled: true
  client_id: "cid"
  client_secret: "sec"
  authorize_url: "https://codehub.example.com/oauth/authorize"
  token_url: "https://codehub.example.com"
  redirect_url: "http://127.0.0.1:8082/api/codehub/oauth/callback"
  enc_key: %q
  resource_type: "bad type!"
`, validKey))
		_ = os.WriteFile(p, []byte(yamlStr), 0600)
		if err := models.LoadConfig(p); err == nil || !strings.Contains(err.Error(), "resource_type") {
			t.Fatalf("expected resource_type error, got %v", err)
		}
	})

	t.Run("invalid resources item", func(t *testing.T) {
		for _, bad := range []string{"bad,repo", "../escape", "/leading/slash"} {
			models.AppConfig = models.Config{}
			p := filepath.Join(t.TempDir(), "config.yaml")
			yamlStr := makeCfg(fmt.Sprintf(`codehub_oauth:
  enabled: true
  client_id: "cid"
  client_secret: "sec"
  authorize_url: "https://codehub.example.com/oauth/authorize"
  token_url: "https://codehub.example.com"
  redirect_url: "http://127.0.0.1:8082/api/codehub/oauth/callback"
  enc_key: %q
  resources:
    - %q
`, validKey, bad))
			_ = os.WriteFile(p, []byte(yamlStr), 0600)
			if err := models.LoadConfig(p); err == nil || !strings.Contains(err.Error(), "codehub_oauth.resources[0]") {
				t.Fatalf("expected resources[0] error for %q, got %v", bad, err)
			}
		}
	})

	t.Run("oversized resources", func(t *testing.T) {
		models.AppConfig = models.Config{}
		p := filepath.Join(t.TempDir(), "config.yaml")
		var items strings.Builder
		for i := 0; i < 25; i++ {
			items.WriteString(fmt.Sprintf("    - \"org/group-%02d/%s\"\n", i, strings.Repeat("a", 90)))
		}
		yamlStr := makeCfg(fmt.Sprintf(`codehub_oauth:
  enabled: true
  client_id: "cid"
  client_secret: "sec"
  authorize_url: "https://codehub.example.com/oauth/authorize"
  token_url: "https://codehub.example.com"
  redirect_url: "http://127.0.0.1:8082/api/codehub/oauth/callback"
  enc_key: %q
  resources:
%s`, validKey, items.String()))
		_ = os.WriteFile(p, []byte(yamlStr), 0600)
		if err := models.LoadConfig(p); err == nil || !strings.Contains(err.Error(), "total length exceeds") {
			t.Fatalf("expected oversized resources error, got %v", err)
		}
	})

	// 6. 合法 resources 与默认 resource_type + EffectiveCodeHubOAuthConfig 深拷贝切片
	t.Run("valid resources and deep copy", func(t *testing.T) {
		models.AppConfig = models.Config{}
		p := filepath.Join(t.TempDir(), "config.yaml")
		yamlStr := makeCfg(fmt.Sprintf(`codehub_oauth:
  enabled: true
  client_id: "cid"
  client_secret: "sec"
  authorize_url: "https://codehub.example.com/oauth/authorize"
  token_url: "https://codehub.example.com"
  redirect_url: "http://127.0.0.1:8082/api/codehub/oauth/callback"
  enc_key: %q
  resource_type: ""
  resources:
    - "CMC/demo1"
    - "GRP/demo2"
`, validKey))
		_ = os.WriteFile(p, []byte(yamlStr), 0600)
		if err := models.LoadConfig(p); err != nil {
			t.Fatalf("LoadConfig failed: %v", err)
		}
		eff := models.AppConfig.EffectiveCodeHubOAuthConfig()
		if eff.ResourceType != models.DefaultCodeHubOAuthResourceType {
			t.Fatalf("expected ResourceType=%q, got %q", models.DefaultCodeHubOAuthResourceType, eff.ResourceType)
		}
		if len(eff.Resources) != 2 || eff.Resources[0] != "CMC/demo1" || eff.Resources[1] != "GRP/demo2" {
			t.Fatalf("unexpected eff.Resources: %+v", eff.Resources)
		}
		eff.Resources[0] = "MUTATED"
		if models.AppConfig.CodeHubOAuth.Resources[0] != "CMC/demo1" {
			t.Fatalf("mutating EffectiveCodeHubOAuthConfig.Resources leaked into AppConfig")
		}
	})
}

func TestServerConfig_ShouldAutoMigrateAndPipelineHTTPTimeout(t *testing.T) {
	var nilCfg models.ServerConfig
	if !nilCfg.ShouldAutoMigrate() {
		t.Fatalf("expected nil AutoMigrate to default to true")
	}
	f := false
	falseCfg := models.ServerConfig{AutoMigrate: &f}
	if falseCfg.ShouldAutoMigrate() {
		t.Fatalf("expected AutoMigrate=false to return false")
	}
	tr := true
	trueCfg := models.ServerConfig{AutoMigrate: &tr}
	if !trueCfg.ShouldAutoMigrate() {
		t.Fatalf("expected AutoMigrate=true to return true")
	}

	var pCfg models.PipelineSystemConfig
	if got := pCfg.EffectiveHTTPTimeout(); got != models.DefaultPipelineSystemHTTPTimeout {
		t.Fatalf("expected default pipeline http timeout %s, got %s", models.DefaultPipelineSystemHTTPTimeout, got)
	}
	pCfg.HTTPTimeout = 90 * time.Second
	if got := pCfg.EffectiveHTTPTimeout(); got != 90*time.Second {
		t.Fatalf("expected custom pipeline http timeout 90s, got %s", got)
	}
}

func TestAPIGConfig_BaseURLDerivationTimeoutAndOverrides(t *testing.T) {
	t.Run("default timeout and base_url route derivation", func(t *testing.T) {
		apig := models.APIGConfig{
			BaseURL: "https://api-codeartsx.example.com/",
		}
		if got := apig.EffectiveTimeout(); got != models.DefaultAPIGTimeout {
			t.Fatalf("expected default APIG timeout %s, got %s", models.DefaultAPIGTimeout, got)
		}
		if got := apig.EffectiveBaseURL(); got != "https://api-codeartsx.example.com" {
			t.Fatalf("expected trimmed base URL, got %q", got)
		}
		expected := map[string]string{
			models.APIGRoutePipelineDetail:     "https://api-codeartsx.example.com/cd-cloud-pipeline-cache/v2/pipelinecache/pipelineDetail",
			models.APIGRouteExecutionScheme:    "https://api-codeartsx.example.com/cd-cloud-pipeline-exeplan/v2/exescheme",
			models.APIGRouteRunExecutionScheme: "https://api-codeartsx.example.com/cd-cloud-pipeline-exeplan/v2/schemes/execution",
			models.APIGRouteExecutionPlan:      "https://api-codeartsx.example.com/cd-cloud-pipeline-exeplan/v2/exeplan",
			models.APIGRouteMRBinding:          "https://api-codeartsx.example.com/cd-cloud-pipeline-trigger/v2/config/mr",
			models.APIGRouteCheckerTask:        "https://api-codeartsx.example.com/codecheck-portalservice-fusion/rest/v2/pipelineTask",
			models.APIGRouteQueryCheckerTask:   "https://api-codeartsx.example.com/codecheck-portalservice-fusion/rest/v1/tasks",
			models.APIGRouteDeleteCheckerTask:  "https://api-codeartsx.example.com/codecheck-portalservice-fusion/v4/tasks/batch",
		}
		for key, want := range expected {
			if got := apig.ResolveRouteURL(key); got != want {
				t.Errorf("ResolveRouteURL(%q) = %q, want %q", key, got, want)
			}
		}
	})

	t.Run("backward compatibility derives base_url from legacy mr_binding_url or checker_task_url", func(t *testing.T) {
		apigFromMR := models.APIGConfig{
			Timeout:      45 * time.Second,
			MRBindingURL: "https://api-codeartsx.example.com/cd-cloud-pipeline-trigger/v2/config/mr",
		}
		if got := apigFromMR.EffectiveTimeout(); got != 45*time.Second {
			t.Fatalf("expected custom APIG timeout 45s, got %s", got)
		}
		if got := apigFromMR.EffectiveBaseURL(); got != "https://api-codeartsx.example.com" {
			t.Fatalf("expected inferred base_url from mr_binding_url, got %q", got)
		}
		if got := apigFromMR.ResolveRouteURL(models.APIGRouteExecutionScheme); got != "https://api-codeartsx.example.com/cd-cloud-pipeline-exeplan/v2/exescheme" {
			t.Fatalf("expected inferred execution_scheme route, got %q", got)
		}

		apigFromChecker := models.APIGConfig{
			CheckerTaskURL: "https://api-codeartsx.example.com/codecheck-portalservice-fusion/rest/v2/pipelineTask",
		}
		if got := apigFromChecker.EffectiveBaseURL(); got != "https://api-codeartsx.example.com" {
			t.Fatalf("expected inferred base_url from checker_task_url, got %q", got)
		}
	})

	t.Run("routes override supports absolute URL and relative path over legacy fields", func(t *testing.T) {
		apig := models.APIGConfig{
			BaseURL:      "https://api-codeartsx.example.com",
			MRBindingURL: "https://legacy.example.com/mr",
			Routes: map[string]string{
				models.APIGRouteMRBinding:       "https://override.example.com/custom-mr",
				models.APIGRouteExecutionScheme: "/custom-exeplan/v2/exescheme",
			},
		}
		if got := apig.ResolveRouteURL(models.APIGRouteMRBinding); got != "https://override.example.com/custom-mr" {
			t.Fatalf("expected routes override to win over mr_binding_url, got %q", got)
		}
		if got := apig.ResolveRouteURL(models.APIGRouteExecutionScheme); got != "https://api-codeartsx.example.com/custom-exeplan/v2/exescheme" {
			t.Fatalf("expected relative routes override joined with base_url, got %q", got)
		}
	})
}

func TestMigrateDB_Idempotent(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "migrate_idempotent")
	if err := MigrateDB(db); err != nil {
		t.Fatalf("first MigrateDB failed: %v", err)
	}
	if err := MigrateDB(db); err != nil {
		t.Fatalf("second MigrateDB failed: %v", err)
	}
}

func TestLoadConfig_GovernanceAndNotificationDefaults(t *testing.T) {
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

	gov := models.AppConfig.Governance
	if gov.RemoteArchiveEnabled {
		t.Fatalf("expected RemoteArchiveEnabled=false by default")
	}
	if len(gov.ExemptRepoTags) < 5 {
		t.Fatalf("expected default ExemptRepoTags, got %+v", gov.ExemptRepoTags)
	}
	if len(gov.BranchCleanupWhitelist) < 5 {
		t.Fatalf("expected default BranchCleanupWhitelist, got %+v", gov.BranchCleanupWhitelist)
	}
	if gov.BranchCleanupConcurrency != 5 || gov.UnmergedCandidateDays != 365 ||
		gov.OverdueEscalationCooldownHours != 72 || gov.DailySnapshotRetentionDays != 180 {
		t.Fatalf("unexpected governance defaults: %+v", gov)
	}
	if len(gov.ExemptionRemindDays) != 2 || gov.ExemptionRemindDays[0] != 7 || gov.ExemptionRemindDays[1] != 3 {
		t.Fatalf("unexpected ExemptionRemindDays: %+v", gov.ExemptionRemindDays)
	}
	if models.AppConfig.Notification.WebhookEnabled {
		t.Fatalf("expected WebhookEnabled=false by default")
	}
	if models.AppConfig.Notification.WebhookTimeout != 5*time.Second {
		t.Fatalf("expected WebhookTimeout=5s, got %s", models.AppConfig.Notification.WebhookTimeout)
	}
}
