package repo

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type approvalWorkflowEnv struct {
	db             *gorm.DB
	cfg            *models.Config
	r              *gin.Engine
	superAdmin     models.User
	pipelineAdmin  models.User
	globalReviewer models.User
	subReviewer    models.User
	applicant      models.User
	dept           models.Department
	group1         models.ManagedGroup
	group2         models.ManagedGroup
	prod1          models.Subsystem
	prod2          models.Subsystem
	sub1           models.Subsystem
	sub2           models.Subsystem
	grp1           models.Subsystem
	modInGrp1      models.Subsystem
	modFree1       models.Subsystem
	modFree2       models.Subsystem
	modSub2        models.Subsystem
	modOccupied    models.Subsystem
	gitRepoCreates *int32
	benchFail      *int32
	benchAuthHdrs  *[]string
	benchItems     *[]map[string]interface{}
}

func setupApprovalWorkflowEnv(t *testing.T) *approvalWorkflowEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	allModels := append(testutil.PipelineModels(), &models.Subsystem{})
	db := testdb.SetupIsolatedDB(t, "pipeline_approval_wf", allModels...)
	if db == nil {
		t.Fatal("isolated test db must not be nil")
	}

	var gitRepoCreates int32
	var benchFail int32
	var benchAuthHdrs []string
	var benchItems []map[string]interface{}

	gitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/projects") {
			id := atomic.AddInt32(&gitRepoCreates, 1) + 8000
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":` + strconv.Itoa(int(id)) + `,"ssh_url":"git@example.com:org/repo-` + strconv.Itoa(int(id)) + `.git","http_url":"https://example.com/org/repo-` + strconv.Itoa(int(id)) + `.git"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(gitSrv.Close)

	benchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/repos/sync-from-managed" {
			benchAuthHdrs = append(benchAuthHdrs, r.Header.Get("Authorization"))
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				Items []map[string]interface{} `json:"items"`
			}
			_ = json.Unmarshal(raw, &payload)
			benchItems = append(benchItems, payload.Items...)

			if atomic.LoadInt32(&benchFail) == 1 {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"error":"bench sync failed temporarily"}`))
				return
			}
			var results []map[string]interface{}
			for _, it := range payload.Items {
				results = append(results, map[string]interface{}{
					"project_id":             it["project_id"],
					"bench_repo_id":          501,
					"action":                 "created",
					"bound_arch_element_ids": []uint{101, 102},
				})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"results": results})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(benchSrv.Close)

	cfg := &models.Config{}
	cfg.Auth.JWTSecret = "approval-workflow-secret-123456"
	cfg.Auth.SystemUserID = 1
	cfg.CodeHub.BaseURL = gitSrv.URL + "/api/v1"
	cfg.CodeHub.CreateRepoBody = `{"name":"{REPO_NAME}"}`
	cfg.CodeHub.CreateBranchBody = `{"branch_name":"{BRANCH_NAME}","ref":"{SOURCE_REF}"}`
	cfg.CodeHub.ConfigureProtectionBody = `{"name":"{BRANCH_PATTERN}"}`
	cfg.PipelineSystem.CreateWebhookBody = `{"url":"{WEBHOOK_URL}"}`
	cfg.PipelineSystem.UpdateRepoSettingsURL = gitSrv.URL + "/api/v1/projects/{REPO_ID}/settings"
	cfg.PipelineSystem.UpdateRepoSettingsBody = `{"merge_requests_enabled":true}`
	cfg.BenchSync.BaseURL = benchSrv.URL
	cfg.BenchSync.RetryCount = 0

	dept := models.Department{Name: "基础架构部"}
	db.Create(&dept)

	superAdmin := models.User{Username: "sadmin", Email: "sadmin@example.com", Name: "SuperAdmin", Roles: datatypes.JSON([]byte(`["super_admin"]`)), IsActive: true}
	pipelineAdmin := models.User{Username: "padmin", Email: "padmin@example.com", Name: "PipelineAdmin", Roles: datatypes.JSON([]byte(`["pipeline_admin"]`)), IsActive: true}
	globalReviewer := models.User{Username: "grev", Email: "grev@example.com", Name: "GlobalReviewer", Roles: datatypes.JSON([]byte(`[]`)), IsActive: true}
	subReviewer := models.User{Username: "srev", Email: "srev@example.com", Name: "SubReviewer", Roles: datatypes.JSON([]byte(`[]`)), IsActive: true}
	applicant := models.User{Username: "dev", Email: "dev@example.com", Name: "DevUser", Roles: datatypes.JSON([]byte(`[]`)), IsActive: true, DepartmentID: &dept.ID}
	db.Create(&superAdmin)
	db.Create(&pipelineAdmin)
	db.Create(&globalReviewer)
	db.Create(&subReviewer)
	db.Create(&applicant)

	group1 := models.ManagedGroup{ID: 71, Name: "infra", Path: "infra", FullPath: "org/infra"}
	group2 := models.ManagedGroup{ID: 72, Name: "app", Path: "app", FullPath: "org/app"}
	db.Create(&group1)
	db.Create(&group2)

	prod1 := models.Subsystem{Identifier: "PROD_1", NameCn: "产品一", NameEn: "ProdOne", Type: "product"}
	prod2 := models.Subsystem{Identifier: "PROD_2", NameCn: "产品二", NameEn: "ProdTwo", Type: "product"}
	db.Create(&prod1)
	db.Create(&prod2)

	sub1 := models.Subsystem{Identifier: "SUB_1", NameCn: "子系统一", NameEn: "SubOne", Type: "subsystem", ParentID: &prod1.ID}
	sub2 := models.Subsystem{Identifier: "SUB_2", NameCn: "子系统二", NameEn: "SubTwo", Type: "subsystem", ParentID: &prod2.ID}
	db.Create(&sub1)
	db.Create(&sub2)

	existingBenchRepo := models.Repository{Name: "occupied-repo", ProjectID: "9001", URL: "git@example.com:o/occ.git", OwnerID: applicant.ID, IsActive: true}
	db.Create(&existingBenchRepo)

	grp1 := models.Subsystem{Identifier: "GRP_1", NameCn: "功能组1", NameEn: "Grp1", Type: "group", ParentID: &sub1.ID}
	db.Create(&grp1)
	modInGrp1 := models.Subsystem{Identifier: "MOD_IN_GRP1", NameCn: "组内模块1", NameEn: "ModInGrp1", Type: "module", ParentID: &grp1.ID}
	modFree1 := models.Subsystem{Identifier: "MOD_F1", NameCn: "自由模块1", NameEn: "FreeMod1", Type: "module", ParentID: &sub1.ID}
	modFree2 := models.Subsystem{Identifier: "MOD_F2", NameCn: "自由模块2", NameEn: "FreeMod2", Type: "module", ParentID: &sub1.ID}
	modSub2 := models.Subsystem{Identifier: "MOD_S2", NameCn: "子系统2模块", NameEn: "Sub2Mod", Type: "module", ParentID: &sub2.ID}
	modOccupied := models.Subsystem{Identifier: "MOD_OCC", NameCn: "已绑模块", NameEn: "OccMod", Type: "module", ParentID: &sub1.ID, RepoID: &existingBenchRepo.ID}
	db.Create(&modInGrp1)
	db.Create(&modFree1)
	db.Create(&modFree2)
	db.Create(&modSub2)
	db.Create(&modOccupied)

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

	return &approvalWorkflowEnv{
		db:             db,
		cfg:            cfg,
		r:              r,
		superAdmin:     superAdmin,
		pipelineAdmin:  pipelineAdmin,
		globalReviewer: globalReviewer,
		subReviewer:    subReviewer,
		applicant:      applicant,
		dept:           dept,
		group1:         group1,
		group2:         group2,
		prod1:          prod1,
		prod2:          prod2,
		sub1:           sub1,
		sub2:           sub2,
		grp1:           grp1,
		modInGrp1:      modInGrp1,
		modFree1:       modFree1,
		modFree2:       modFree2,
		modSub2:        modSub2,
		modOccupied:    modOccupied,
		gitRepoCreates: &gitRepoCreates,
		benchFail:      &benchFail,
		benchAuthHdrs:  &benchAuthHdrs,
		benchItems:     &benchItems,
	}
}

func (e *approvalWorkflowEnv) tokenFor(t *testing.T, u models.User, roles []string) string {
	return signPipelineTestToken(t, e.cfg.Auth.JWTSecret, u, roles)
}

func TestApprovalReviewers_CRUD_RBAC_And_Audit(t *testing.T) {
	env := setupApprovalWorkflowEnv(t)
	t.Cleanup(func() {
		_ = commonAudit.Close(context.Background())
	})
	_ = commonAudit.Close(context.Background())
	commonAudit.Init(env.db)
	adminTok := env.tokenFor(t, env.pipelineAdmin, []string{commonAuth.RolePipelineAdmin})
	normalTok := env.tokenFor(t, env.applicant, nil)

	// 1. 普通用户无权配置审核人
	w403 := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", normalTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.globalReviewer.ID))+`,"approval_type":"all","scope_type":"global"}`))
	if w403.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin reviewer create, got %d", w403.Code)
	}

	// 2. pipeline_admin 新增全局审核人成功
	wCreate := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", adminTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.globalReviewer.ID))+`,"approval_type":"all","scope_type":"global","remark":"全局审核"}`))
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 on create reviewer, got %d: %s", wCreate.Code, wCreate.Body.String())
	}
	var created models.ApprovalReviewer
	if err := json.Unmarshal(wCreate.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal reviewer: %v", err)
	}
	if created.UserID != env.globalReviewer.ID || !created.IsActive {
		t.Fatalf("unexpected created reviewer: %+v", created)
	}

	// 3. 重复配置同一作用域返回 409
	wDup := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", adminTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.globalReviewer.ID))+`,"approval_type":"all","scope_type":"global"}`))
	if wDup.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate reviewer, got %d: %s", wDup.Code, wDup.Body.String())
	}

	// 4. 新增子系统维度审核人并验证 ScopeName 回填
	wSubRev := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", adminTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.subReviewer.ID))+`,"approval_type":"repo_create","scope_type":"subsystem","scope_id":`+strconv.Itoa(int(env.sub1.ID))+`}`))
	if wSubRev.Code != http.StatusCreated {
		t.Fatalf("expected 201 for subsystem reviewer, got %d: %s", wSubRev.Code, wSubRev.Body.String())
	}
	var subCreated models.ApprovalReviewer
	_ = json.Unmarshal(wSubRev.Body.Bytes(), &subCreated)
	if subCreated.ScopeName == "" {
		t.Fatalf("expected ScopeName populated for subsystem reviewer, got %+v", subCreated)
	}

	// 5. 更新启用状态并删除
	wUpd := testutil.PerformJSONRequest(env.r, http.MethodPut, "/api/managed-approvals/reviewers/"+strconv.Itoa(int(created.ID)), adminTok,
		[]byte(`{"is_active":false,"remark":"暂停"}`))
	if wUpd.Code != http.StatusOK {
		t.Fatalf("expected 200 on update reviewer, got %d: %s", wUpd.Code, wUpd.Body.String())
	}
	wDel := testutil.PerformJSONRequest(env.r, http.MethodDelete, "/api/managed-approvals/reviewers/"+strconv.Itoa(int(created.ID)), adminTok, nil)
	if wDel.Code != http.StatusOK {
		t.Fatalf("expected 200 on delete reviewer, got %d: %s", wDel.Code, wDel.Body.String())
	}

	if err := commonAudit.Close(context.Background()); err != nil {
		t.Fatalf("flush audit failed: %v", err)
	}
	var auditCnt int64
	env.db.Model(&models.SysAuditLog{}).Where("module = ?", "approval_reviewer").Count(&auditCnt)
	if auditCnt < 3 {
		t.Fatalf("expected >= 3 audit logs for reviewer CRUD, got %d", auditCnt)
	}
}

func TestRepoApproval_ArchValidation_Withdraw_And_Permissions(t *testing.T) {
	env := setupApprovalWorkflowEnv(t)
	adminTok := env.tokenFor(t, env.pipelineAdmin, []string{commonAuth.RolePipelineAdmin})
	superTok := env.tokenFor(t, env.superAdmin, []string{commonAuth.RoleSuperAdmin})
	appTok := env.tokenFor(t, env.applicant, nil)
	globalRevTok := env.tokenFor(t, env.globalReviewer, nil)
	subRevTok := env.tokenFor(t, env.subReviewer, nil)

	// 配置 globalReviewer (global/all) 与 subReviewer (subsystem:sub1/repo_create)
	testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", adminTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.globalReviewer.ID))+`,"approval_type":"all","scope_type":"global"}`))
	testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", adminTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.subReviewer.ID))+`,"approval_type":"repo_create","scope_type":"subsystem","scope_id":`+strconv.Itoa(int(env.sub1.ID))+`}`))

	// 1. 缺架构绑定 -> 400
	wNoArch := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"no-arch","department_id":`+strconv.Itoa(int(env.dept.ID))+`}`))
	if wNoArch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when arch binding missing, got %d: %s", wNoArch.Code, wNoArch.Body.String())
	}

	// 2. sync_to_bench=false -> 400
	wNoBench := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"no-bench","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"sync_to_bench":false,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`}]}`))
	if wNoBench.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when sync_to_bench=false, got %d", wNoBench.Code)
	}

	// 3. 绑定已绑仓节点 -> 400
	wOcc := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"occ-test","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modOccupied.ID))+`}]}`))
	if wOcc.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for occupied arch element, got %d: %s", wOcc.Code, wOcc.Body.String())
	}

	// 4. 跨子系统多选 -> 400
	wCrossSub := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"cross-sub","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`},{"element_id":`+strconv.Itoa(int(env.modSub2.ID))+`}]}`))
	if wCrossSub.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-subsystem arch bindings, got %d: %s", wCrossSub.Code, wCrossSub.Body.String())
	}

	// 4.1 禁止同步新建架构元素模式 (create) -> 400
	wCreateMode := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"create-mode-deny","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"create","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`}]}`))
	if wCreateMode.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when arch_bind_mode=create, got %d: %s", wCreateMode.Code, wCreateMode.Body.String())
	}

	// 4.2 父子互斥：功能组与下属模块不可同时绑定 -> 400
	wParentChild := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"parent-child-deny","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.grp1.ID))+`},{"element_id":`+strconv.Itoa(int(env.modInGrp1.ID))+`}]}`))
	if wParentChild.Code != http.StatusBadRequest || !strings.Contains(wParentChild.Body.String(), "父级功能组") {
		t.Fatalf("expected 400 with parent-child conflict error, got %d: %s", wParentChild.Code, wParentChild.Body.String())
	}

	// 5. 正常提交 Monorepo 多模块绑定申请（自动反推 subsystem_id = sub1）
	wCreate := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"svc-mono","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`,"subdirectory":"svc/a"},{"element_id":`+strconv.Itoa(int(env.modFree2.ID))+`,"subdirectory":"svc/b"}]}`))
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 on valid create approval, got %d: %s", wCreate.Code, wCreate.Body.String())
	}
	var app1 models.ManagedRepoApproval
	_ = json.Unmarshal(wCreate.Body.Bytes(), &app1)
	if app1.SubsystemID == nil || *app1.SubsystemID != env.sub1.ID || !app1.SyncToBench {
		t.Fatalf("expected auto-derived subsystem_id=%d and sync_to_bench=true, got %+v", env.sub1.ID, app1)
	}

	// 6. GET /api/managed-repos/arch-tree 显示在途占用与已绑仓名
	wTree := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/arch-tree", appTok, nil)
	if wTree.Code != http.StatusOK {
		t.Fatalf("GET arch-tree failed: %d", wTree.Code)
	}
	var treeNodes []map[string]interface{}
	_ = json.Unmarshal(wTree.Body.Bytes(), &treeNodes)
	foundPending := false
	foundRepoName := false
	for _, n := range treeNodes {
		if uint(n["id"].(float64)) == env.modFree1.ID && n["pending_approval_id"] != nil {
			foundPending = true
		}
		if uint(n["id"].(float64)) == env.modOccupied.ID && n["repo_name"] == "occupied-repo" {
			foundRepoName = true
		}
	}
	if !foundPending {
		t.Fatalf("expected modFree1 marked with pending_approval_id in arch-tree")
	}
	if !foundRepoName {
		t.Fatalf("expected modOccupied marked with repo_name=occupied-repo in arch-tree")
	}

	// 7. 重复占位同一节点被拦截
	wDupNode := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"svc-another","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`}]}`))
	if wDupNode.Code != http.StatusConflict && wDupNode.Code != http.StatusBadRequest {
		t.Fatalf("expected 400/409 when arch node occupied by pending approval, got %d", wDupNode.Code)
	}

	// 8. 申请人撤回单据 -> 释放占位
	wOtherWithdraw := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(app1.ID))+"/withdraw", globalRevTok, nil)
	if wOtherWithdraw.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when non-applicant withdraws, got %d", wOtherWithdraw.Code)
	}
	wWithdraw := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(app1.ID))+"/withdraw", appTok, nil)
	if wWithdraw.Code != http.StatusOK {
		t.Fatalf("expected 200 on withdraw, got %d: %s", wWithdraw.Code, wWithdraw.Body.String())
	}

	// 9. 撤回后可重新使用相同名称和相同模块提交
	wReCreate := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"svc-mono","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`}]}`))
	if wReCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 after withdraw released slot, got %d: %s", wReCreate.Code, wReCreate.Body.String())
	}
	var app2 models.ManagedRepoApproval
	_ = json.Unmarshal(wReCreate.Body.Bytes(), &app2)

	// 10. 权限矩阵验证：
	// (a) 不在审核人名单的 pipeline_admin 不可审批
	wAdminDeny := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(app2.ID))+"/approve", adminTok, []byte(`{"comment":"try"}`))
	if wAdminDeny.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when pipeline_admin is NOT in reviewer list, got %d", wAdminDeny.Code)
	}
	// (b) 不在审核人名单的普通申请人不可审批自己的单据
	wSelfDeny := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(app2.ID))+"/approve", appTok, []byte(`{"comment":"self"}`))
	if wSelfDeny.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on self-review, got %d", wSelfDeny.Code)
	}
	// (c) sub2 的申请单对 subReviewer（仅配了 sub1）越权
	wAppSub2 := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group2.ID))+`,"repo_name":"svc-sub2","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modSub2.ID))+`}]}`))
	if wAppSub2.Code != http.StatusCreated {
		t.Fatalf("create sub2 approval failed: %d", wAppSub2.Code)
	}
	var appSub2 models.ManagedRepoApproval
	_ = json.Unmarshal(wAppSub2.Body.Bytes(), &appSub2)

	wScopeDeny := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(appSub2.ID))+"/approve", subRevTok, []byte(`{"comment":"scope"}`))
	if wScopeDeny.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when subsystem reviewer approves another subsystem, got %d", wScopeDeny.Code)
	}

	// (d) 审核人获取 capabilities & 待审批视图
	wCap := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-approvals/capabilities", globalRevTok, nil)
	if wCap.Code != http.StatusOK {
		t.Fatalf("GET capabilities failed: %d", wCap.Code)
	}
	var capResp map[string]interface{}
	_ = json.Unmarshal(wCap.Body.Bytes(), &capResp)
	if capResp["is_reviewer"] != true || capResp["can_manage_reviewers"] != false || int(capResp["pending_review_count"].(float64)) != 2 {
		t.Fatalf("unexpected capabilities for global reviewer: %+v", capResp)
	}

	// (e) 非 admin 独立审核人核准 app2 -> 成功且 code-bench 收到内部服务 JWT
	wApprove := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(app2.ID))+"/approve", globalRevTok, []byte(`{"comment":"LGTM"}`))
	if wApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 when global reviewer approves, got %d: %s", wApprove.Code, wApprove.Body.String())
	}
	var approved2 models.ManagedRepoApproval
	_ = json.Unmarshal(wApprove.Body.Bytes(), &approved2)
	if approved2.Status != "approved" || approved2.ProvisionStatus != "completed" || approved2.BenchRepoID == nil || *approved2.BenchRepoID != 501 {
		t.Fatalf("unexpected approved2 state: %+v", approved2)
	}
	if len(*env.benchAuthHdrs) == 0 {
		t.Fatal("expected code-bench sync HTTP call")
	}
	sentJWT := strings.TrimPrefix((*env.benchAuthHdrs)[0], "Bearer ")
	if sentJWT == globalRevTok {
		t.Fatal("must NOT passthrough non-admin reviewer token to code-bench")
	}
	claims, err := commonAuth.ParseToken(sentJWT, env.cfg.Auth.JWTSecret)
	if err != nil {
		t.Fatalf("parse internal service JWT failed: %v", err)
	}
	hasPipeAdmin := false
	for _, r := range claims.Roles {
		if r == commonAuth.RolePipelineAdmin {
			hasPipeAdmin = true
		}
	}
	if !hasPipeAdmin {
		t.Fatalf("expected RolePipelineAdmin in internal JWT, got %+v", claims.Roles)
	}

	// (f) super_admin 兜底审批他人单据 appSub2 成功
	wSuperApprove := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(appSub2.ID))+"/approve", superTok, []byte(`{"comment":"super fallback"}`))
	if wSuperApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 on super_admin fallback approve, got %d: %s", wSuperApprove.Code, wSuperApprove.Body.String())
	}
}

func TestRepoApproval_ExistingArchBinding_PartialFailure_And_RetryProvision(t *testing.T) {
	env := setupApprovalWorkflowEnv(t)
	adminTok := env.tokenFor(t, env.pipelineAdmin, []string{commonAuth.RolePipelineAdmin})
	appTok := env.tokenFor(t, env.applicant, nil)
	revTok := env.tokenFor(t, env.globalReviewer, nil)

	testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", adminTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.globalReviewer.ID))+`,"approval_type":"all","scope_type":"global"}`))

	// 1. 绑定已有组内模块提单（自动反推 sub1）
	wCreate := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"svc-existing-arch","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modInGrp1.ID))+`,"subdirectory":"src/mod1"}]}`))
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create approval with existing arch_bindings failed: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var app models.ManagedRepoApproval
	_ = json.Unmarshal(wCreate.Body.Bytes(), &app)
	if app.SubsystemID == nil || *app.SubsystemID != env.sub1.ID {
		t.Fatalf("expected auto-derived subsystem_id=%d, got %+v", env.sub1.ID, app.SubsystemID)
	}

	// 同节点在途重复申请被拒
	wDupSpec := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"svc-existing-arch-2","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modInGrp1.ID))+`}]}`))
	if wDupSpec.Code != http.StatusBadRequest && wDupSpec.Code != http.StatusConflict {
		t.Fatalf("expected 400/409 for pending occupied node, got %d", wDupSpec.Code)
	}

	// 2. 模拟 code-bench 首次同步失败 -> approved + partial_failed + 保留 repo_id
	atomic.StoreInt32(env.benchFail, 1)
	wFailApprove := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(app.ID))+"/approve", revTok, []byte(`{"comment":"ok"}`))
	if wFailApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 with partial_failed on bench failure, got %d: %s", wFailApprove.Code, wFailApprove.Body.String())
	}
	var partial models.ManagedRepoApproval
	_ = json.Unmarshal(wFailApprove.Body.Bytes(), &partial)
	if partial.Status != "approved" || partial.ProvisionStatus != "partial_failed" || partial.RepoID == nil || partial.ProvisionError == "" {
		t.Fatalf("expected approved + partial_failed + repo_id, got %+v", partial)
	}
	createsBeforeRetry := atomic.LoadInt32(env.gitRepoCreates)

	// 3. 恢复 code-bench 并调用 retry-provision -> 跳过建仓、幂等完成绑定
	atomic.StoreInt32(env.benchFail, 0)
	wRetry := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(app.ID))+"/retry-provision", revTok, nil)
	if wRetry.Code != http.StatusOK {
		t.Fatalf("expected 200 on retry-provision, got %d: %s", wRetry.Code, wRetry.Body.String())
	}
	if atomic.LoadInt32(env.gitRepoCreates) != createsBeforeRetry {
		t.Fatalf("retry-provision must NOT re-create remote git repo")
	}
	var retried models.ManagedRepoApproval
	_ = json.Unmarshal(wRetry.Body.Bytes(), &retried)
	if retried.ProvisionStatus != "completed" || retried.BenchRepoID == nil || *retried.BenchRepoID != 501 {
		t.Fatalf("expected completed provision after retry, got %+v", retried)
	}
}

func TestRepoApproval_ProtectedBranch_And_Reject(t *testing.T) {
	env := setupApprovalWorkflowEnv(t)
	adminTok := env.tokenFor(t, env.pipelineAdmin, []string{commonAuth.RolePipelineAdmin})
	appTok := env.tokenFor(t, env.applicant, nil)
	revTok := env.tokenFor(t, env.globalReviewer, nil)

	testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", adminTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.globalReviewer.ID))+`,"approval_type":"protected_branch","scope_type":"subsystem","scope_id":`+strconv.Itoa(int(env.sub1.ID))+`}`))

	repo := models.ManagedRepository{
		ID:             8801,
		ManagedGroupID: env.group1.ID,
		Name:           "branch-target-repo",
		SSHURL:         "git@example.com:org/infra/branch-target-repo.git",
		OwnerID:        env.applicant.ID,
		SubsystemID:    &env.sub1.ID,
		DefaultBranch:  "master",
		IsActive:       true,
	}
	env.db.Create(&repo)

	// 1. 提交保护分支申请
	wBr1 := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"protected_branch","repo_id":8801,"target_branch":"release/v2.0","base_branch":"master","reason":"发版保护"}`))
	if wBr1.Code != http.StatusCreated {
		t.Fatalf("create protected_branch approval failed: %d %s", wBr1.Code, wBr1.Body.String())
	}
	var br1 models.ManagedRepoApproval
	_ = json.Unmarshal(wBr1.Body.Bytes(), &br1)

	// 2. 驳回必须填写原因（空理由 400）
	wEmptyRej := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(br1.ID))+"/reject", revTok, []byte(`{"comment":"   "}`))
	if wEmptyRej.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty reject comment, got %d", wEmptyRej.Code)
	}

	// 3. 独立审核人驳回成功
	wRej := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(br1.ID))+"/reject", revTok, []byte(`{"comment":"分支命名需加业务前缀"}`))
	if wRej.Code != http.StatusOK {
		t.Fatalf("expected 200 on reject, got %d: %s", wRej.Code, wRej.Body.String())
	}

	// 4. 再次提交并由子系统作用域保护分支审核人核准通过
	wBr2 := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"protected_branch","repo_id":8801,"target_branch":"release/pay-v2.0","base_branch":"master"}`))
	if wBr2.Code != http.StatusCreated {
		t.Fatalf("create second protected_branch approval failed: %d", wBr2.Code)
	}
	var br2 models.ManagedRepoApproval
	_ = json.Unmarshal(wBr2.Body.Bytes(), &br2)

	wApp := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(br2.ID))+"/approve", revTok, []byte(`{"comment":"approved"}`))
	if wApp.Code != http.StatusOK {
		t.Fatalf("expected 200 on protected_branch approve by scoped reviewer, got %d: %s", wApp.Code, wApp.Body.String())
	}
}

func TestRepoApproval_ArchBind_AutoOnboard_Monorepo_And_Retry(t *testing.T) {
	env := setupApprovalWorkflowEnv(t)
	adminTok := env.tokenFor(t, env.pipelineAdmin, []string{commonAuth.RolePipelineAdmin})
	appTok := env.tokenFor(t, env.applicant, nil)
	subRevTok := env.tokenFor(t, env.subReviewer, nil)

	// 配置子系统级 arch_bind 独立审核人
	wRev := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", adminTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.subReviewer.ID))+`,"approval_type":"arch_bind","scope_type":"subsystem","scope_id":`+strconv.Itoa(int(env.sub1.ID))+`}`))
	if wRev.Code != http.StatusCreated {
		t.Fatalf("create arch_bind reviewer failed: %d %s", wRev.Code, wRev.Body.String())
	}

	// 准备未纳管且缺少责任人/部门/子系统的存量代码仓，以及一个已归档仓
	unlinkedRepo := models.ManagedRepository{
		ID:             8901,
		ManagedGroupID: env.group1.ID,
		Name:           "legacy-unlinked-repo",
		SSHURL:         "git@example.com:org/infra/legacy-unlinked-repo.git",
		IsActive:       true,
	}
	archivedRepo := models.ManagedRepository{
		ID:             8902,
		ManagedGroupID: env.group1.ID,
		Name:           "legacy-archived-repo",
		SSHURL:         "git@example.com:org/infra/legacy-archived-repo.git",
		IsArchived:     true,
		IsActive:       false,
	}
	monorepoManaged := models.ManagedRepository{
		ID:             9001,
		ManagedGroupID: env.group1.ID,
		Name:           "occupied-repo",
		SSHURL:         "git@example.com:o/occ.git",
		OwnerID:        env.applicant.ID,
		SubsystemID:    &env.sub1.ID,
		IsActive:       true,
	}
	env.db.Create(&unlinkedRepo)
	env.db.Create(&archivedRepo)
	env.db.Create(&monorepoManaged)

	// 1. 已归档仓禁止申请架构绑定
	wArch := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"arch_bind","repo_id":8902,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`}]}`))
	if wArch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for archived repo arch_bind, got %d", wArch.Code)
	}

	// 2. 禁止同步新建架构节点 (arch_bind_mode=create)
	wCreateMode := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"arch_bind","repo_id":8901,"arch_bind_mode":"create","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`}]}`))
	if wCreateMode.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for create mode arch_bind, got %d", wCreateMode.Code)
	}

	// 3. 普通用户提交架构绑定申请（同时可选补全 owner_id 与 department_id）
	wBind := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"arch_bind","repo_id":8901,"owner_id":`+strconv.Itoa(int(env.applicant.ID))+`,"department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`,"subdirectory":"svc/f1"}],"reason":"存量仓补绑架构模块"}`))
	if wBind.Code != http.StatusCreated {
		t.Fatalf("create arch_bind approval failed: %d %s", wBind.Code, wBind.Body.String())
	}
	var bindApp models.ManagedRepoApproval
	_ = json.Unmarshal(wBind.Body.Bytes(), &bindApp)
	if bindApp.SubsystemID == nil || *bindApp.SubsystemID != env.sub1.ID || !bindApp.SyncToBench {
		t.Fatalf("expected subsystem_id=%d and sync_to_bench=true, got %+v", env.sub1.ID, bindApp)
	}

	// 4. 验证 linkage-summary 标出 pending_arch_bind_approval_id，arch-tree 标出 pending_approval_id
	wLink := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/linkage-summary?repo_ids=8901", appTok, nil)
	if wLink.Code != http.StatusOK || !strings.Contains(wLink.Body.String(), `"pending_arch_bind_approval_id":`+strconv.Itoa(int(bindApp.ID))) {
		t.Fatalf("expected pending_arch_bind_approval_id in linkage-summary, got %d %s", wLink.Code, wLink.Body.String())
	}
	wTree := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/arch-tree", appTok, nil)
	if wTree.Code != http.StatusOK || !strings.Contains(wTree.Body.String(), `"pending_approval_id":`+strconv.Itoa(int(bindApp.ID))) {
		t.Fatalf("expected pending_approval_id in arch-tree, got %d %s", wTree.Code, wTree.Body.String())
	}

	// 5. 同仓重复提交在途 arch_bind 拦截 (409) & 建仓审批占用同一节点拦截 (409)
	wDupRepo := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"arch_bind","repo_id":8901,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree2.ID))+`}]}`))
	if wDupRepo.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate in-flight arch_bind on same repo, got %d", wDupRepo.Code)
	}
	wCrossOcc := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"conflict-with-arch-bind","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`}]}`))
	if wCrossOcc.Code != http.StatusConflict {
		t.Fatalf("expected 409 for repo_create occupying arch_bind node, got %d", wCrossOcc.Code)
	}

	// 6. 非审核人（含普通申请人）不可审批
	wSelf := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(bindApp.ID))+"/approve", appTok, nil)
	if wSelf.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for self-approve on arch_bind, got %d", wSelf.Code)
	}

	// 7. 模拟 Bench 临时失败 -> partial_failed，并验证本地自动开启纳管与元数据回填；随后 retry-provision 完成补偿
	atomic.StoreInt32(env.benchFail, 1)
	wFailApp := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(bindApp.ID))+"/approve", subRevTok, []byte(`{"comment":"同意绑定"}`))
	if wFailApp.Code != http.StatusOK {
		t.Fatalf("expected 200 partial_failed on bench error, got %d: %s", wFailApp.Code, wFailApp.Body.String())
	}
	var partialBind models.ManagedRepoApproval
	_ = json.Unmarshal(wFailApp.Body.Bytes(), &partialBind)
	if partialBind.Status != "approved" || partialBind.ProvisionStatus != "partial_failed" {
		t.Fatalf("expected approved + partial_failed, got %+v", partialBind)
	}
	var updatedRepo models.ManagedRepository
	env.db.First(&updatedRepo, 8901)
	if updatedRepo.SubsystemID == nil || *updatedRepo.SubsystemID != env.sub1.ID || updatedRepo.OwnerID != env.applicant.ID || updatedRepo.DepartmentID == nil || *updatedRepo.DepartmentID != env.dept.ID {
		t.Fatalf("expected metadata backfill on managed_repository, got %+v", updatedRepo)
	}

	atomic.StoreInt32(env.benchFail, 0)
	wRetry := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(bindApp.ID))+"/retry-provision", subRevTok, nil)
	if wRetry.Code != http.StatusOK {
		t.Fatalf("expected 200 on arch_bind retry-provision, got %d: %s", wRetry.Code, wRetry.Body.String())
	}
	var retriedBind models.ManagedRepoApproval
	_ = json.Unmarshal(wRetry.Body.Bytes(), &retriedBind)
	if retriedBind.ProvisionStatus != "completed" || retriedBind.BenchRepoID == nil || *retriedBind.BenchRepoID != 501 {
		t.Fatalf("expected completed provision after arch_bind retry, got %+v", retriedBind)
	}

	// 8. Monorepo 存量仓追加绑定校验：跨子系统 (sub2) 拒绝、重复绑本仓节点拒绝、同子系统追加成功且可撤回释放
	wCrossSub := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"arch_bind","repo_id":9001,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modSub2.ID))+`}]}`))
	if wCrossSub.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-subsystem append on monorepo, got %d: %s", wCrossSub.Code, wCrossSub.Body.String())
	}
	wSameNode := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"arch_bind","repo_id":9001,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modOccupied.ID))+`}]}`))
	if wSameNode.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for re-binding already bound node on same repo, got %d: %s", wSameNode.Code, wSameNode.Body.String())
	}
	wAppend := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"arch_bind","repo_id":9001,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree2.ID))+`,"subdirectory":"svc/f2"}]}`))
	if wAppend.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid monorepo append arch_bind, got %d: %s", wAppend.Code, wAppend.Body.String())
	}
	var appendApp models.ManagedRepoApproval
	_ = json.Unmarshal(wAppend.Body.Bytes(), &appendApp)
	wWd := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(appendApp.ID))+"/withdraw", appTok, nil)
	if wWd.Code != http.StatusOK {
		t.Fatalf("expected 200 on withdraw arch_bind, got %d", wWd.Code)
	}
}

func TestRepoApproval_SelfReview_AllowedWhenAuthorized(t *testing.T) {
	env := setupApprovalWorkflowEnv(t)
	adminTok := env.tokenFor(t, env.pipelineAdmin, []string{commonAuth.RolePipelineAdmin})
	superTok := env.tokenFor(t, env.superAdmin, []string{commonAuth.RoleSuperAdmin})
	subRevTok := env.tokenFor(t, env.subReviewer, nil)

	// 配置 subReviewer 为 sub1 子系统的 repo_create 审核人
	wRev := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/reviewers", adminTok,
		[]byte(`{"user_id":`+strconv.Itoa(int(env.subReviewer.ID))+`,"approval_type":"repo_create","scope_type":"subsystem","scope_id":`+strconv.Itoa(int(env.sub1.ID))+`}`))
	if wRev.Code != http.StatusCreated {
		t.Fatalf("create subReviewer rule failed: %d %s", wRev.Code, wRev.Body.String())
	}

	containsApproval := func(items []models.ManagedRepoApproval, id uint) (bool, bool) {
		for _, it := range items {
			if it.ID == id {
				return true, it.CanReview
			}
		}
		return false, false
	}

	// 1. 名单内审核人在作用域内提交并自审成功
	wSelfSub1 := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", subRevTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"self-sub1-repo","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`}]}`))
	if wSelfSub1.Code != http.StatusCreated {
		t.Fatalf("create self sub1 approval failed: %d %s", wSelfSub1.Code, wSelfSub1.Body.String())
	}
	var selfSub1 models.ManagedRepoApproval
	_ = json.Unmarshal(wSelfSub1.Body.Bytes(), &selfSub1)

	wCap := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-approvals/capabilities", subRevTok, nil)
	if wCap.Code != http.StatusOK {
		t.Fatalf("GET capabilities failed: %d %s", wCap.Code, wCap.Body.String())
	}
	var capResp map[string]interface{}
	_ = json.Unmarshal(wCap.Body.Bytes(), &capResp)
	if int(capResp["pending_review_count"].(float64)) < 1 {
		t.Fatalf("expected pending_review_count >= 1 for authorized self-review, got %+v", capResp)
	}

	wPending := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-approvals?view=pending_my_review&status=pending", subRevTok, nil)
	if wPending.Code != http.StatusOK {
		t.Fatalf("GET pending_my_review failed: %d %s", wPending.Code, wPending.Body.String())
	}
	var pendingList []models.ManagedRepoApproval
	_ = json.Unmarshal(wPending.Body.Bytes(), &pendingList)
	if found, canRev := containsApproval(pendingList, selfSub1.ID); !found || !canRev {
		t.Fatalf("expected selfSub1 #%d in pending_my_review with can_review=true, got found=%v can_review=%v", selfSub1.ID, found, canRev)
	}

	wApproveSub1 := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(selfSub1.ID))+"/approve", subRevTok, []byte(`{"comment":"self approve ok"}`))
	if wApproveSub1.Code != http.StatusOK {
		t.Fatalf("expected 200 on scoped self-approve, got %d: %s", wApproveSub1.Code, wApproveSub1.Body.String())
	}
	var approvedSub1 models.ManagedRepoApproval
	_ = json.Unmarshal(wApproveSub1.Body.Bytes(), &approvedSub1)
	if approvedSub1.Status != "approved" {
		t.Fatalf("expected approved status, got %q", approvedSub1.Status)
	}

	// 2. 名单内审核人跨作用域自审仍被拦截 (403)
	wSelfSub2 := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", subRevTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group2.ID))+`,"repo_name":"self-sub2-repo","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modSub2.ID))+`}]}`))
	if wSelfSub2.Code != http.StatusCreated {
		t.Fatalf("create self sub2 approval failed: %d %s", wSelfSub2.Code, wSelfSub2.Body.String())
	}
	var selfSub2 models.ManagedRepoApproval
	_ = json.Unmarshal(wSelfSub2.Body.Bytes(), &selfSub2)

	wCrossDeny := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(selfSub2.ID))+"/approve", subRevTok, []byte(`{"comment":"cross scope self"}`))
	if wCrossDeny.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-scope self-approve, got %d: %s", wCrossDeny.Code, wCrossDeny.Body.String())
	}

	// 3. super_admin 自审成功且出现在 pending_my_review
	wSelfSuper := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", superTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"self-super-repo","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree2.ID))+`}]}`))
	if wSelfSuper.Code != http.StatusCreated {
		t.Fatalf("create self super approval failed: %d %s", wSelfSuper.Code, wSelfSuper.Body.String())
	}
	var selfSuper models.ManagedRepoApproval
	_ = json.Unmarshal(wSelfSuper.Body.Bytes(), &selfSuper)

	wSuperPending := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-approvals?view=pending_my_review&status=pending", superTok, nil)
	if wSuperPending.Code != http.StatusOK {
		t.Fatalf("GET super pending_my_review failed: %d %s", wSuperPending.Code, wSuperPending.Body.String())
	}
	var superPendingList []models.ManagedRepoApproval
	_ = json.Unmarshal(wSuperPending.Body.Bytes(), &superPendingList)
	if found, canRev := containsApproval(superPendingList, selfSuper.ID); !found || !canRev {
		t.Fatalf("expected selfSuper #%d in pending_my_review with can_review=true, got found=%v can_review=%v", selfSuper.ID, found, canRev)
	}

	wSuperApprove := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(selfSuper.ID))+"/approve", superTok, []byte(`{"comment":"super self ok"}`))
	if wSuperApprove.Code != http.StatusOK {
		t.Fatalf("expected 200 on super_admin self-approve, got %d: %s", wSuperApprove.Code, wSuperApprove.Body.String())
	}

	// 4. 未入名单的 pipeline_admin 自审仍被拦截 (403)
	wSelfAdmin := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", adminTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"self-admin-repo","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modInGrp1.ID))+`}]}`))
	if wSelfAdmin.Code != http.StatusCreated {
		t.Fatalf("create self admin approval failed: %d %s", wSelfAdmin.Code, wSelfAdmin.Body.String())
	}
	var selfAdmin models.ManagedRepoApproval
	_ = json.Unmarshal(wSelfAdmin.Body.Bytes(), &selfAdmin)

	wAdminDeny := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals/"+strconv.Itoa(int(selfAdmin.ID))+"/approve", adminTok, []byte(`{"comment":"admin not in list"}`))
	if wAdminDeny.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when unlisted pipeline_admin tries self-approve, got %d: %s", wAdminDeny.Code, wAdminDeny.Body.String())
	}
}

func TestRepoApproval_CheckName_And_DuplicateConflictGuidance(t *testing.T) {
	env := setupApprovalWorkflowEnv(t)
	appTok := env.tokenFor(t, env.applicant, nil)

	// 1. 查重命中同组已存在代码仓 occupied-repo
	wCheck := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/check-name?group_id="+strconv.Itoa(int(env.group1.ID))+"&name=OCCUPIED-REPO", appTok, nil)
	if wCheck.Code != http.StatusOK {
		t.Fatalf("GET check-name failed: %d %s", wCheck.Code, wCheck.Body.String())
	}
	if !strings.Contains(wCheck.Body.String(), `"exists_in_group":true`) || !strings.Contains(wCheck.Body.String(), `"name":"occupied-repo"`) {
		t.Fatalf("expected exists_in_group=true for occupied-repo, got %s", wCheck.Body.String())
	}

	// 2. 提交同名建仓申请返回 409 并提示前往绑定/纳管及返回 existing_repo_id
	wDup := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-approvals", appTok,
		[]byte(`{"type":"repo_create","managed_group_id":`+strconv.Itoa(int(env.group1.ID))+`,"repo_name":"occupied-repo","department_id":`+strconv.Itoa(int(env.dept.ID))+`,"arch_bind_mode":"existing","arch_bindings":[{"element_id":`+strconv.Itoa(int(env.modFree1.ID))+`}]}`))
	if wDup.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate repo_create, got %d: %s", wDup.Code, wDup.Body.String())
	}
	bodyStr := wDup.Body.String()
	if !strings.Contains(bodyStr, "绑定") || !strings.Contains(bodyStr, `"existing_repo_id"`) {
		t.Fatalf("expected bind guidance and existing_repo_id in 409 body, got %s", bodyStr)
	}
}
