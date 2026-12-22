package repo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
)

func TestArchiveApproval_Restore_ToggleGuard_AndExemptRepoCreate(t *testing.T) {
	gin.SetMode(gin.TestMode)

	allModels := append(testutil.PipelineModels(), &models.Subsystem{})
	db := testdb.SetupIsolatedDB(t, "pipeline_archive_exempt", allModels...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}
	_ = commonAudit.Close(context.Background())
	commonAudit.Init(db)
	t.Cleanup(func() { _ = commonAudit.Close(context.Background()) })

	var (
		gitRepoCreates     int32
		remoteArchiveCalls int32
		remoteUnarchCalls  int32
		failRemoteArchive  int32
		benchSyncCalls     int32
		failBenchSync      int32
		lastBenchBody      string
	)

	gitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/projects"):
			id := atomic.AddInt32(&gitRepoCreates, 1) + 7000
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":` + strconv.Itoa(int(id)) + `,"ssh_url":"git@example.com:org/tool-` + strconv.Itoa(int(id)) + `.git","http_url":"https://example.com/org/tool-` + strconv.Itoa(int(id)) + `.git"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/archive"):
			atomic.AddInt32(&remoteArchiveCalls, 1)
			if atomic.LoadInt32(&failRemoteArchive) == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"codehub archive temp failure"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"archived":true}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/unarchive"):
			atomic.AddInt32(&remoteUnarchCalls, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"archived":false}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(gitSrv.Close)

	benchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&benchSyncCalls, 1)
		buf := new(strings.Builder)
		if r.Body != nil {
			b := make([]byte, 4096)
			for {
				n, readErr := r.Body.Read(b)
				if n > 0 {
					buf.Write(b[:n])
				}
				if readErr != nil {
					break
				}
			}
		}
		lastBenchBody = buf.String()
		if atomic.LoadInt32(&failBenchSync) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"bench temp failure"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"project_id":"ok","bench_repo_id":999,"action":"created"}]}`))
	}))
	t.Cleanup(benchSrv.Close)

	cfg := testutil.LoadTestConfig(t)
	cfg.Auth.JWTSecret = "archive-exempt-test-secret-123456"
	cfg.Server.ExecutionLogDir = t.TempDir()
	cfg.CodeHub.BaseURL = gitSrv.URL + "/api/v1"
	cfg.BenchSync.BaseURL = benchSrv.URL
	cfg.BenchSync.RetryCount = 0
	cfg.Governance.RemoteArchiveEnabled = true

	dept := models.Department{Name: "测试部"}
	db.Create(&dept)
	adminU := models.User{Username: "arch_admin", Email: "arch_admin@example.com", Name: "ArchAdmin", IsAdmin: true, IsActive: true, Roles: datatypes.JSON(`["pipeline_admin"]`)}
	revU := models.User{Username: "arch_rev", Email: "arch_rev@example.com", Name: "ArchReviewer", IsActive: true, Roles: datatypes.JSON(`[]`)}
	devU := models.User{Username: "arch_dev", Email: "arch_dev@example.com", Name: "ArchDev", IsActive: true, Roles: datatypes.JSON(`[]`), DepartmentID: &dept.ID}
	db.Create(&adminU)
	db.Create(&revU)
	db.Create(&devU)

	grp := models.ManagedGroup{ID: 88, Name: "infra", Path: "infra", FullPath: "org/infra"}
	db.Create(&grp)

	// 无 subsystem_id 的存量仓，验证按 managed_group 作用域配置的 archive 审核人可正常审批
	dormant := time.Now().UTC().Add(-400 * 24 * time.Hour)
	targetRepo := models.ManagedRepository{
		ID: 8801, ManagedGroupID: 88, Name: "old-unowned", OwnerID: devU.ID,
		BranchCount: 2, LastCommitTime: &dormant, IsActive: true,
	}
	db.Create(&targetRepo)

	// 配置 archive / repo_create / arch_bind 审核人
	db.Create(&models.ApprovalReviewer{UserID: revU.ID, ApprovalType: "archive", ScopeType: "managed_group", ScopeID: 88, IsActive: true})
	db.Create(&models.ApprovalReviewer{UserID: revU.ID, ApprovalType: "repo_create", ScopeType: "global", ScopeID: 0, IsActive: true})
	db.Create(&models.ApprovalReviewer{UserID: revU.ID, ApprovalType: "arch_bind", ScopeType: "global", ScopeID: 0, IsActive: true})

	svc := services.NewContainer(db, cfg, nil)
	h := NewHandler(svc.ManagedRepos, svc.ManagedGroups, svc.Approvals, svc.ApprovalReviewers, svc.Committers, svc.MergeGate)

	r := gin.New()
	r.Use(commonAudit.Middleware("pipeline"))
	pub := r.Group("/api")
	authed := r.Group("/api")
	authed.Use(commonAuth.AuthMiddleware(commonAuth.AuthConfig{
		JWTSecretGetter: func() string { return cfg.Auth.JWTSecret },
		DB:              db,
		MergeDBRoles:    true,
	}))
	admin := authed.Group("")
	admin.Use(commonAuth.RequireAdmin(commonAuth.RolePipelineAdmin))
	h.RegisterRoutes(pub, authed, admin)
	authed.GET("/system-options", func(c *gin.Context) {
		res, err := svc.SystemOptions.GetSystemOptions(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, res)
	})

	makeTok := func(u models.User, roles []string, isAdmin bool) string {
		tok, err := commonAuth.GenerateToken(u.ID, u.Username, u.Email, u.Name, isAdmin, roles, cfg.Auth.JWTSecret, time.Hour)
		if err != nil {
			t.Fatalf("GenerateToken: %v", err)
		}
		return tok
	}
	adminTok := makeTok(adminU, []string{"pipeline_admin"}, true)
	revTok := makeTok(revU, []string{"user"}, false)
	devTok := makeTok(devU, []string{"user"}, false)

	// 1. 封堵旧 toggle-archive 直接归档入口
	wDirectArch := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/8801/toggle-archive", adminTok, nil)
	if wDirectArch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when directly toggling unarchived repo to archive, got %d %s", wDirectArch.Code, wDirectArch.Body.String())
	}

	// 2. 提交归档审批单（自动注入 archive_evidence，同仓防重，自审拦截）
	archPayload, _ := json.Marshal(map[string]interface{}{
		"type":                       "archive",
		"repo_id":                    8801,
		"reason":                     "超过1年无人提交，确认下线归档",
		"archive_owner_confirm_mode": "owner_confirmed",
		"archive_owner_confirm_note": "Owner 群内确认",
	})
	wArchCreate := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, archPayload)
	if wArchCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 create archive approval, got %d %s", wArchCreate.Code, wArchCreate.Body.String())
	}
	var archApp models.ManagedRepoApproval
	_ = json.Unmarshal(wArchCreate.Body.Bytes(), &archApp)
	if !strings.Contains(string(archApp.ArchiveEvidence), "archive_candidate") {
		t.Fatalf("expected archive_evidence to contain quadrant evidence, got %s", string(archApp.ArchiveEvidence))
	}

	if wDup := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, archPayload); wDup.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate archive approval, got %d", wDup.Code)
	}

	// 3. 模拟 CodeHub Archive API 暂时失败 -> partial_failed -> retry-provision 补偿成功
	atomic.StoreInt32(&failRemoteArchive, 1)
	wArchApprove := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(archApp.ID))+"/approve", revTok, []byte(`{"comment":"同意归档"}`))
	if wArchApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 approve archive (partial_failed), got %d %s", wArchApprove.Code, wArchApprove.Body.String())
	}
	var approvedArch models.ManagedRepoApproval
	_ = json.Unmarshal(wArchApprove.Body.Bytes(), &approvedArch)
	if approvedArch.ProvisionStatus != "partial_failed" {
		t.Fatalf("expected partial_failed on remote archive error, got %q", approvedArch.ProvisionStatus)
	}

	var repoAfter models.ManagedRepository
	db.First(&repoAfter, 8801)
	if !repoAfter.IsArchived || repoAfter.IsActive || !repoAfter.IsHidden {
		t.Fatalf("expected local soft-archived flags set, got %+v", repoAfter)
	}

	// 验证归档通知已下发
	var notifCount int64
	db.Model(&models.Notification{}).Where("recipient_id = ? AND category = ?", devU.ID, models.NotificationCategoryRepoArchive).Count(&notifCount)
	if notifCount != 1 {
		t.Fatalf("expected 1 archive notification for owner, got %d", notifCount)
	}

	atomic.StoreInt32(&failRemoteArchive, 0)
	wRetry := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(archApp.ID))+"/retry-provision", revTok, nil)
	if wRetry.Code != http.StatusOK {
		t.Fatalf("expected 200 retry-provision for archive, got %d %s", wRetry.Code, wRetry.Body.String())
	}
	var retriedArch models.ManagedRepoApproval
	_ = json.Unmarshal(wRetry.Body.Bytes(), &retriedArch)
	if retriedArch.ProvisionStatus != "completed" {
		t.Fatalf("expected completed after archive retry, got %q", retriedArch.ProvisionStatus)
	}

	// 4. 恢复已归档代码仓（无理由 400，有理由 200 并调用 CodeHub unarchive）
	if wBadRestore := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/8801/restore", adminTok, []byte(`{"reason":"   "}`)); wBadRestore.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on blank restore reason, got %d", wBadRestore.Code)
	}
	wRestore := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-repos/8801/restore", adminTok, []byte(`{"reason":"业务重新启用"}`))
	if wRestore.Code != http.StatusOK {
		t.Fatalf("expected 200 restore archive, got %d %s", wRestore.Code, wRestore.Body.String())
	}
	if atomic.LoadInt32(&remoteUnarchCalls) != 1 {
		t.Fatalf("expected 1 CodeHub unarchive call, got %d", remoteUnarchCalls)
	}
	db.First(&repoAfter, 8801)
	if repoAfter.IsArchived || !repoAfter.IsActive || repoAfter.IsHidden {
		t.Fatalf("expected repo restored to active visible, got %+v", repoAfter)
	}

	// 5. R7 公共/工具/验证仓建仓豁免（arch_bind_mode="exempt"）及 /api/system-options 下发
	wSysOpts := testutil.PerformJSONRequest(r, http.MethodGet, "/api/system-options", devTok, nil)
	if wSysOpts.Code != http.StatusOK {
		t.Fatalf("expected 200 system-options, got %d %s", wSysOpts.Code, wSysOpts.Body.String())
	}
	for _, wantTag := range []string{"构建", "公共", "接口", "文档"} {
		if !strings.Contains(wSysOpts.Body.String(), wantTag) {
			t.Fatalf("expected system-options exempt_repo_tags to contain %q, got %s", wantTag, wSysOpts.Body.String())
		}
	}

	noReasonBody, _ := json.Marshal(map[string]interface{}{
		"type":             "repo_create",
		"managed_group_id": 88,
		"repo_name":        "build-scripts",
		"department_id":    dept.ID,
		"arch_bind_mode":   "exempt",
		"tags":             "tool",
	})
	if wNoReason := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, noReasonBody); wNoReason.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when exempt_reason missing, got %d %s", wNoReason.Code, wNoReason.Body.String())
	}

	badTagBody, _ := json.Marshal(map[string]interface{}{
		"type":             "repo_create",
		"managed_group_id": 88,
		"repo_name":        "build-scripts",
		"department_id":    dept.ID,
		"arch_bind_mode":   "exempt",
		"exempt_reason":    "内部编译脚本仓",
		"tags":             "backend",
	})
	if wBadTag := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, badTagBody); wBadTag.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when exempt tag missing, got %d %s", wBadTag.Code, wBadTag.Body.String())
	}

	// 5.1 显式 sync_to_bench=false -> 不同步 Bench
	exemptNoSyncBody, _ := json.Marshal(map[string]interface{}{
		"type":             "repo_create",
		"managed_group_id": 88,
		"repo_name":        "build-scripts",
		"department_id":    dept.ID,
		"arch_bind_mode":   "exempt",
		"sync_to_bench":    false,
		"exempt_reason":    "CI 构建脚本仓，不对应业务架构模块",
		"tags":             "构建, ci",
		"reason":           "新建构建工具仓",
	})
	wExemptCreate := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, exemptNoSyncBody)
	if wExemptCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 exempt repo_create approval, got %d %s", wExemptCreate.Code, wExemptCreate.Body.String())
	}
	var exemptApp models.ManagedRepoApproval
	_ = json.Unmarshal(wExemptCreate.Body.Bytes(), &exemptApp)

	benchBefore := atomic.LoadInt32(&benchSyncCalls)
	wExemptApprove := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(exemptApp.ID))+"/approve", revTok, []byte(`{"comment":"同意豁免建仓"}`))
	if wExemptApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 approve exempt repo_create, got %d %s", wExemptApprove.Code, wExemptApprove.Body.String())
	}
	var approvedExempt models.ManagedRepoApproval
	_ = json.Unmarshal(wExemptApprove.Body.Bytes(), &approvedExempt)
	if approvedExempt.ProvisionStatus != "completed" || approvedExempt.RepoID == nil || *approvedExempt.RepoID == 0 {
		t.Fatalf("unexpected approved exempt repo_create: %+v", approvedExempt)
	}
	if atomic.LoadInt32(&benchSyncCalls) != benchBefore {
		t.Fatalf("expected exempt repo_create with sync_to_bench=false NOT to call CodeBench sync")
	}
	var createdToolRepo models.ManagedRepository
	db.First(&createdToolRepo, *approvedExempt.RepoID)
	if createdToolRepo.SyncToBench || createdToolRepo.SubsystemID != nil {
		t.Fatalf("expected tool repo SyncToBench=false and SubsystemID=nil, got %+v", createdToolRepo)
	}

	// 5.2 默认 sync_to_bench=true -> 同步 Bench 且不携带 arch_binding
	exemptSyncBody, _ := json.Marshal(map[string]interface{}{
		"type":             "repo_create",
		"managed_group_id": 88,
		"repo_name":        "common-sdk",
		"department_id":    dept.ID,
		"arch_bind_mode":   "exempt",
		"exempt_reason":    "跨部门公共 SDK 仓，需纳管做 CodeShield 扫描",
		"tags":             "公共, 接口",
		"reason":           "新建公共 SDK 仓",
	})
	wExemptSyncCreate := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, exemptSyncBody)
	if wExemptSyncCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 exempt repo_create(sync) approval, got %d %s", wExemptSyncCreate.Code, wExemptSyncCreate.Body.String())
	}
	var exemptSyncApp models.ManagedRepoApproval
	_ = json.Unmarshal(wExemptSyncCreate.Body.Bytes(), &exemptSyncApp)
	if !exemptSyncApp.SyncToBench {
		t.Fatalf("expected default SyncToBench=true for exempt repo_create")
	}
	benchBefore = atomic.LoadInt32(&benchSyncCalls)
	wExemptSyncApprove := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(exemptSyncApp.ID))+"/approve", revTok, []byte(`{"comment":"同意豁免建仓并纳管"}`))
	if wExemptSyncApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 approve exempt repo_create(sync), got %d %s", wExemptSyncApprove.Code, wExemptSyncApprove.Body.String())
	}
	var approvedExemptSync models.ManagedRepoApproval
	_ = json.Unmarshal(wExemptSyncApprove.Body.Bytes(), &approvedExemptSync)
	if approvedExemptSync.ProvisionStatus != "completed" || approvedExemptSync.RepoID == nil || *approvedExemptSync.RepoID == 0 {
		t.Fatalf("unexpected approved exempt repo_create(sync): %+v", approvedExemptSync)
	}
	if atomic.LoadInt32(&benchSyncCalls) != benchBefore+1 {
		t.Fatalf("expected 1 bench sync call for exempt repo_create(sync)")
	}
	if strings.Contains(lastBenchBody, "arch_binding") {
		t.Fatalf("expected exempt bench sync payload NOT to include arch_binding, got %s", lastBenchBody)
	}
	var createdCommonRepo models.ManagedRepository
	db.First(&createdCommonRepo, *approvedExemptSync.RepoID)
	if !createdCommonRepo.SyncToBench || createdCommonRepo.SubsystemID != nil {
		t.Fatalf("expected common repo SyncToBench=true and SubsystemID=nil, got %+v", createdCommonRepo)
	}

	// 6. 存量仓 arch_bind 豁免绑定与按需纳管
	existingRepo := models.ManagedRepository{
		ID: 8802, ManagedGroupID: 88, Name: "legacy-docs", OwnerID: devU.ID,
		Tags: "legacy", IsActive: true, SyncToBench: false,
	}
	db.Create(&existingRepo)

	// 6.1 缺理由 / 缺豁免标签 -> 400
	badBindNoReason, _ := json.Marshal(map[string]interface{}{
		"type":           "arch_bind",
		"repo_id":        8802,
		"arch_bind_mode": "exempt",
		"tags":           "文档",
	})
	if w := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, badBindNoReason); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on exempt arch_bind without reason, got %d %s", w.Code, w.Body.String())
	}
	badBindNoTag, _ := json.Marshal(map[string]interface{}{
		"type":           "arch_bind",
		"repo_id":        8802,
		"arch_bind_mode": "exempt",
		"exempt_reason":  "纯文档仓库",
		"tags":           "other",
	})
	if w := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, badBindNoTag); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on exempt arch_bind without valid tag, got %d %s", w.Code, w.Body.String())
	}

	// 6.2 存量仓豁免绑定（默认 sync_to_bench=true），先模拟 Bench 失败 -> partial_failed -> 重试成功
	exemptBindBody, _ := json.Marshal(map[string]interface{}{
		"type":           "arch_bind",
		"repo_id":        8802,
		"arch_bind_mode": "exempt",
		"exempt_reason":  "公共文档与接口规范仓，免绑架构元素",
		"tags":           "文档, 公共",
	})
	wBindCreate := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, exemptBindBody)
	if wBindCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 exempt arch_bind approval, got %d %s", wBindCreate.Code, wBindCreate.Body.String())
	}
	var bindApp models.ManagedRepoApproval
	_ = json.Unmarshal(wBindCreate.Body.Bytes(), &bindApp)
	if !bindApp.SyncToBench {
		t.Fatalf("expected default SyncToBench=true for exempt arch_bind")
	}

	atomic.StoreInt32(&failBenchSync, 1)
	wBindApprove := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(bindApp.ID))+"/approve", revTok, []byte(`{"comment":"同意豁免纳管"}`))
	if wBindApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 approve exempt arch_bind (partial_failed), got %d %s", wBindApprove.Code, wBindApprove.Body.String())
	}
	var approvedBind models.ManagedRepoApproval
	_ = json.Unmarshal(wBindApprove.Body.Bytes(), &approvedBind)
	if approvedBind.ProvisionStatus != "partial_failed" {
		t.Fatalf("expected partial_failed on bench error, got %q", approvedBind.ProvisionStatus)
	}
	var legacyAfter models.ManagedRepository
	db.First(&legacyAfter, 8802)
	if !strings.Contains(legacyAfter.Tags, "legacy") || !strings.Contains(legacyAfter.Tags, "文档") || !strings.Contains(legacyAfter.Tags, "公共") || !legacyAfter.SyncToBench {
		t.Fatalf("expected merged tags and SyncToBench=true, got %+v", legacyAfter)
	}

	atomic.StoreInt32(&failBenchSync, 0)
	wBindRetry := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(bindApp.ID))+"/retry-provision", revTok, nil)
	if wBindRetry.Code != http.StatusOK {
		t.Fatalf("expected 200 retry-provision for exempt arch_bind, got %d %s", wBindRetry.Code, wBindRetry.Body.String())
	}
	var retriedBind models.ManagedRepoApproval
	_ = json.Unmarshal(wBindRetry.Body.Bytes(), &retriedBind)
	if retriedBind.ProvisionStatus != "completed" {
		t.Fatalf("expected completed after exempt arch_bind retry, got %q", retriedBind.ProvisionStatus)
	}
	if strings.Contains(lastBenchBody, "arch_binding") {
		t.Fatalf("expected exempt arch_bind retry NOT to include arch_binding, got %s", lastBenchBody)
	}

	// 6.3 存量仓豁免绑定（sync_to_bench=false）-> 合并标签且不调 Bench
	noSyncLegacy := models.ManagedRepository{
		ID: 8803, ManagedGroupID: 88, Name: "sandbox-exp", OwnerID: devU.ID,
		Tags: "poc", IsActive: true, SyncToBench: false,
	}
	db.Create(&noSyncLegacy)
	exemptBindNoSyncBody, _ := json.Marshal(map[string]interface{}{
		"type":           "arch_bind",
		"repo_id":        8803,
		"arch_bind_mode": "exempt",
		"sync_to_bench":  false,
		"exempt_reason":  "临时验证仓，不需纳管 CodeBench",
		"tags":           "sandbox",
	})
	wBindNoSync := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals", devTok, exemptBindNoSyncBody)
	if wBindNoSync.Code != http.StatusCreated {
		t.Fatalf("expected 201 exempt arch_bind(no sync), got %d %s", wBindNoSync.Code, wBindNoSync.Body.String())
	}
	var bindNoSyncApp models.ManagedRepoApproval
	_ = json.Unmarshal(wBindNoSync.Body.Bytes(), &bindNoSyncApp)
	benchBefore = atomic.LoadInt32(&benchSyncCalls)
	wBindNoSyncApprove := testutil.PerformJSONRequest(r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(bindNoSyncApp.ID))+"/approve", revTok, []byte(`{"comment":"同意豁免不纳管"}`))
	if wBindNoSyncApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 approve exempt arch_bind(no sync), got %d %s", wBindNoSyncApprove.Code, wBindNoSyncApprove.Body.String())
	}
	if atomic.LoadInt32(&benchSyncCalls) != benchBefore {
		t.Fatalf("expected exempt arch_bind(no sync) NOT to call bench")
	}
	var noSyncAfter models.ManagedRepository
	db.First(&noSyncAfter, 8803)
	if noSyncAfter.SyncToBench || !strings.Contains(noSyncAfter.Tags, "poc") || !strings.Contains(noSyncAfter.Tags, "sandbox") {
		t.Fatalf("expected merged tags and SyncToBench=false, got %+v", noSyncAfter)
	}
}
