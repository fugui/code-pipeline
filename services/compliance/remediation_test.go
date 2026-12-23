package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	commonAuth "code-common/backend/auth"
	"code-common/backend/testdb"
	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/svcerr"

	"gorm.io/gorm"
)

type statefulRemediationCodeHub struct {
	codehub.Client
	mu                   sync.Mutex
	detail               *codehub.RemoteRepoDetail
	mrSetting            *codehub.RemoteMrSetting
	protectedBranches    []codehub.RemoteProtectedBranch
	verifyServices       []codehub.RemoteVerifyService
	members              []codehub.RemoteRepoMember
	putRepoPayloads      []codehub.RepoSecurityUpdatePayload
	putMRPatches         []map[string]interface{}
	createProtectedCalls []string
	updateProtectedCalls []codehub.UpdateProtectedBranchInput
	createVerifyCalls    []codehub.VerifyServicePayload
	updateVerifyCalls    []codehub.VerifyServicePayload
	deleteVerifyCalls    []uint
	forceErrByOp         map[string]error
	mrUpdateGate         chan struct{}
	mrUpdateEntered      chan struct{}
	createBranchForce409 bool
	nextVerifyID         uint
	nextCreatedRepoID    uint
	webhookRegistered    bool
	registerErr          error
	registerCalls        int
}

func newStatefulRemediationCodeHub() *statefulRemediationCodeHub {
	return &statefulRemediationCodeHub{
		nextVerifyID:      300,
		nextCreatedRepoID: 700,
		forceErrByOp:      make(map[string]error),
		detail: &codehub.RemoteRepoDetail{
			ID:                     101,
			Name:                   "auth-service",
			DefaultBranch:          "main",
			Visibility:             "private",
			Security:               "open_source",
			RequestAccessEnabled:   true,
			MainRepositoryLanguage: codehub.FlexibleLanguage("Go"),
			Description:            "auth",
		},
		mrSetting: &codehub.RemoteMrSetting{
			OnlyAllowMergeIfPipelineSucceeds:          false,
			OnlyAllowMergeIfAllDiscussionsAreResolved: false,
		},
	}
}

func (m *statefulRemediationCodeHub) GetRemoteRepoDetail(_ context.Context, _ string) (*codehub.RemoteRepoDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	copied := *m.detail
	return &copied, nil
}

func (m *statefulRemediationCodeHub) UpdateRemoteRepoSecurity(_ context.Context, _ string, payload codehub.RepoSecurityUpdatePayload) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.forceErrByOp["repo_security"]; err != nil {
		return err
	}
	m.putRepoPayloads = append(m.putRepoPayloads, payload)
	if payload.Visibility != "" {
		m.detail.Visibility = payload.Visibility
		m.detail.Security = payload.Security
	}
	if payload.RequestAccessEnabled != nil {
		m.detail.RequestAccessEnabled = *payload.RequestAccessEnabled
	}
	return nil
}

func (m *statefulRemediationCodeHub) GetRemoteMrSetting(_ context.Context, _ string) (*codehub.RemoteMrSetting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	copied := *m.mrSetting
	return &copied, nil
}

func (m *statefulRemediationCodeHub) UpdateRemoteMrSetting(_ context.Context, _ string, patch map[string]interface{}) error {
	if m.mrUpdateGate != nil {
		if m.mrUpdateEntered != nil {
			select {
			case m.mrUpdateEntered <- struct{}{}:
			default:
			}
		}
		<-m.mrUpdateGate
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.forceErrByOp["mr_setting"]; err != nil {
		return err
	}
	copiedPatch := make(map[string]interface{}, len(patch))
	for k, v := range patch {
		copiedPatch[k] = v
		switch k {
		case "disable_merge_by_self":
			m.mrSetting.MergeRequestSetting.DisableMergeBySelf = v.(bool)
		case "can_force_merge":
			m.mrSetting.MergeRequestSetting.CanForceMerge = v.(bool)
		case "reset_approvals_on_push":
			m.mrSetting.MergeRequestSetting.ResetApprovalsOnPush = v.(bool)
		case "only_allow_merge_if_all_discussions_are_resolved":
			m.mrSetting.OnlyAllowMergeIfAllDiscussionsAreResolved = v.(bool)
		case "only_allow_merge_if_pipeline_succeeds":
			m.mrSetting.OnlyAllowMergeIfPipelineSucceeds = v.(bool)
		case "must_pass_quality_gate":
			m.mrSetting.MergeRequestSetting.MustPassQualityGate = v.(bool)
		case "mr_codecheck":
			m.mrSetting.MergeRequestSetting.MrCodeCheck = v.(bool)
		case "forced_rebuild_pipeline_before_merge":
			m.mrSetting.MergeRequestSetting.ForcedRebuildPipelineBeforeMerge = v.(bool)
		case "must_relate_issue":
			m.mrSetting.MergeRequestSetting.MustRelateIssue = v.(bool)
		case "need_all_issues_check_passed":
			m.mrSetting.MergeRequestSetting.NeedAllIssuesCheckPassed = v.(bool)
		case "delete_source_branch_when_merged":
			m.mrSetting.MergeRequestSetting.DeleteSourceBranchWhenMerged = v.(bool)
		case "approval_required_approvers":
			if iv, ok := v.(int); ok {
				m.mrSetting.MergeRequestSetting.ApprovalRequiredApprovers = iv
			}
		case "evaluation_merge_gate":
			m.mrSetting.MergeRequestSetting.EvaluationMergeGate = v.(bool)
		}
	}
	m.putMRPatches = append(m.putMRPatches, copiedPatch)
	return nil
}

func (m *statefulRemediationCodeHub) GetRemoteProtectedBranches(_ context.Context, _ string) ([]codehub.RemoteProtectedBranch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]codehub.RemoteProtectedBranch, len(m.protectedBranches))
	copy(out, m.protectedBranches)
	return out, nil
}

func (m *statefulRemediationCodeHub) CreateEmptyProtectedBranch(_ context.Context, _ string, branchName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.forceErrByOp["create_protected"]; err != nil {
		return err
	}
	m.createProtectedCalls = append(m.createProtectedCalls, branchName)
	if m.createBranchForce409 {
		return &codehub.CodeHubAPIError{HTTPStatus: http.StatusConflict, Code: codehub.ErrCodeProtectedBranchExists, Message: "exists"}
	}
	m.protectedBranches = append(m.protectedBranches, codehub.RemoteProtectedBranch{
		Name:          branchName,
		NoOneCanPush:  true,
		NoOneCanMerge: true,
	})
	return nil
}

func (m *statefulRemediationCodeHub) UpdateProtectedBranch(_ context.Context, _ string, req codehub.UpdateProtectedBranchInput) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.forceErrByOp["update_protected"]; err != nil {
		return err
	}
	m.updateProtectedCalls = append(m.updateProtectedCalls, req)
	idx := -1
	for i := range m.protectedBranches {
		if m.protectedBranches[i].Name == req.Name {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.protectedBranches = append(m.protectedBranches, codehub.RemoteProtectedBranch{Name: req.Name, NoOneCanPush: true, NoOneCanMerge: true})
		idx = len(m.protectedBranches) - 1
	}
	pb := &m.protectedBranches[idx]
	if req.PushAccessLevels != nil {
		pb.DevelopersCanPush = strings.Contains(*req.PushAccessLevels, "30")
		pb.CommitterCanPush = strings.Contains(*req.PushAccessLevels, "35")
		pb.MaintainerCanPush = strings.Contains(*req.PushAccessLevels, "40")
		pb.MasterCanPush = pb.MaintainerCanPush
		pb.OwnerCanPush = strings.Contains(*req.PushAccessLevels, "50")
		pb.NoOneCanPush = !pb.DevelopersCanPush && !pb.CommitterCanPush && !pb.MaintainerCanPush && !pb.OwnerCanPush
	}
	if req.MergeAccessLevels != nil {
		pb.DevelopersCanMerge = strings.Contains(*req.MergeAccessLevels, "30")
		pb.CommitterCanMerge = strings.Contains(*req.MergeAccessLevels, "35")
		pb.MaintainerCanMerge = strings.Contains(*req.MergeAccessLevels, "40")
		pb.MasterCanMerge = pb.MaintainerCanMerge
		pb.OwnerCanMerge = strings.Contains(*req.MergeAccessLevels, "50")
		pb.NoOneCanMerge = !pb.DevelopersCanMerge && !pb.CommitterCanMerge && !pb.MaintainerCanMerge && !pb.OwnerCanMerge
	}
	if req.PushUser != nil && strings.TrimSpace(*req.PushUser) == "" {
		pb.PushUsers = nil
	}
	return nil
}

func (m *statefulRemediationCodeHub) GetRemoteVerifyServices(_ context.Context, _ string) ([]codehub.RemoteVerifyService, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]codehub.RemoteVerifyService, len(m.verifyServices))
	copy(out, m.verifyServices)
	return out, nil
}

func (m *statefulRemediationCodeHub) CreateRemoteVerifyService(_ context.Context, _ string, input codehub.VerifyServicePayload) (*codehub.RemoteVerifyService, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.forceErrByOp["create_verify"]; err != nil {
		return nil, err
	}
	m.createVerifyCalls = append(m.createVerifyCalls, input)
	m.nextVerifyID++
	svc := codehub.RemoteVerifyService{
		ID:              m.nextVerifyID,
		Name:            input.Name,
		Active:          input.Active,
		VerifyURL:       input.VerifyURL,
		AppliedBranches: input.AppliedBranches,
		AuthUser:        input.AuthUser,
	}
	m.verifyServices = append(m.verifyServices, svc)
	return &svc, nil
}

func (m *statefulRemediationCodeHub) UpdateRemoteVerifyService(_ context.Context, _ string, serviceID uint, input codehub.VerifyServicePayload) (*codehub.RemoteVerifyService, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.forceErrByOp["update_verify"]; err != nil {
		return nil, err
	}
	m.updateVerifyCalls = append(m.updateVerifyCalls, input)
	for i := range m.verifyServices {
		if m.verifyServices[i].ID == serviceID {
			m.verifyServices[i].Name = input.Name
			m.verifyServices[i].Active = input.Active
			m.verifyServices[i].VerifyURL = input.VerifyURL
			m.verifyServices[i].AppliedBranches = input.AppliedBranches
			m.verifyServices[i].AuthUser = input.AuthUser
			copied := m.verifyServices[i]
			return &copied, nil
		}
	}
	return nil, errors.New("verify service not found")
}

func (m *statefulRemediationCodeHub) DeleteRemoteVerifyService(_ context.Context, _ string, serviceID uint) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.forceErrByOp["delete_verify"]; err != nil {
		return err
	}
	m.deleteVerifyCalls = append(m.deleteVerifyCalls, serviceID)
	var next []codehub.RemoteVerifyService
	for _, s := range m.verifyServices {
		if s.ID != serviceID {
			next = append(next, s)
		}
	}
	m.verifyServices = next
	return nil
}

func (m *statefulRemediationCodeHub) GetRemoteRepoMembers(_ context.Context, _ string) ([]codehub.RemoteRepoMember, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.members, nil
}

func (m *statefulRemediationCodeHub) CreateRemoteRepo(_ context.Context, name, groupPath string, _ uint, _, _ string) (uint, string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextCreatedRepoID++
	return m.nextCreatedRepoID, "git@example.com:" + groupPath + "/" + name + ".git", "https://example.com/" + groupPath + "/" + name + ".git", nil
}

func (m *statefulRemediationCodeHub) CreateRemoteBranch(_ context.Context, _, _, _ string) error {
	return nil
}

func (m *statefulRemediationCodeHub) CheckWebhookRegistered(_ context.Context, _ string, _ map[string]string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.webhookRegistered, nil
}

func (m *statefulRemediationCodeHub) RegisterWebhook(_ context.Context, _ string, _ map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.registerCalls++
	if m.registerErr != nil {
		return m.registerErr
	}
	m.webhookRegistered = true
	return nil
}

func (m *statefulRemediationCodeHub) UpdateRepoSettings(_ context.Context, _ string, _ map[string]string) error {
	return nil
}

func setupRemediationTestFixture(t *testing.T, ch codehub.Client) (*gorm.DB, *repositories.Store, *ComplianceService, *RemediationService, *models.ManagedRepository) {
	t.Helper()
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_rem", testutil.PipelineModels()...)
	store := repositories.NewStore(db)
	ctx := context.Background()

	mg := models.ManagedGroup{ID: 1, Name: "tech", Path: "tech", FullPath: "tech"}
	if err := db.Create(&mg).Error; err != nil {
		t.Fatalf("create group failed: %v", err)
	}
	depID := uint(10)
	subID := uint(20)
	repo := models.ManagedRepository{
		ID:             101,
		ManagedGroupID: 1,
		Name:           "auth-service",
		SSHURL:         "git@example.com:tech/auth-service.git",
		HTTPURL:        "https://example.com/tech/auth-service.git",
		OwnerID:        501,
		DepartmentID:   &depID,
		SubsystemID:    &subID,
		Language:       "Go",
		Description:    "auth service",
		DefaultBranch:  "main",
		IsActive:       true,
	}
	if err := db.Create(&repo).Error; err != nil {
		t.Fatalf("create managed repo failed: %v", err)
	}

	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = "https://codehub.local/api/v4"
	cfg.CodeHub.WebhookCallbackURL = "https://pipeline.local/api/webhook"
	cfg.PipelineSystem.MergeGateCallbackURL = "https://pipeline.local/api/merge-gate"
	cfg.CodeHub.ProtectPushLevels = ""
	cfg.CodeHub.ProtectMergeLevels = "35,40,50"
	cfg.CodeHub.ServiceAccountName = "svc-code-bot"

	compSvc := NewComplianceService(
		store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals,
		ch, store.CodeRepos, store.Pipelines, store.Committers, cfg,
	)
	compSvc.EnsureDefaultBaseline(ctx)
	remSvc := NewRemediationService(
		compSvc, store.Compliance, store.ManagedRepos, ch,
		store.CodeRepos, store.Pipelines, store.Committers, cfg,
	)
	return db, store, compSvc, remSvc, &repo
}

func TestComplianceRemediation_PlanPreflightAndSafeSelection(t *testing.T) {
	ch := newStatefulRemediationCodeHub()
	_, _, _, remSvc, _ := setupRemediationTestFixture(t, ch)

	ctx := context.Background()
	plan, err := remSvc.Plan(ctx, 101, 501, []string{"user"})
	if err != nil {
		t.Fatalf("Owner Plan failed: %v", err)
	}
	if !strings.HasPrefix(plan.PlanHash, "sha256:") || plan.ServiceAccountHint != "svc-code-bot" {
		t.Fatalf("unexpected plan header: %+v", plan)
	}

	itemByKey := make(map[string]RemediationPlanItem, len(plan.Items))
	for _, item := range plan.Items {
		itemByKey[item.CheckKey] = item
	}

	// D-1: safe+auto+preflight_passed 默认勾选
	for _, safeKey := range []string{
		"non_open_source_required",
		"request_access_disabled",
		"disable_merge_by_self",
		"default_branch_protected",
		"webhook_registered",
		"merge_gate_registered",
	} {
		it, ok := itemByKey[safeKey]
		if !ok {
			t.Fatalf("expected %s in plan items", safeKey)
		}
		if !it.DefaultSelected || !it.PreflightPassed {
			t.Fatalf("expected %s default_selected=true & preflight_passed=true, got %+v", safeKey, it)
		}
	}

	// 阻断类未绑定流水线/CodeCheck/Committer：default_selected 必须 false 且 preflight_passed=false
	for _, blkKey := range []string{"pipeline_succeed_required", "mr_codecheck_enabled", "approval_min_approvers"} {
		it, ok := itemByKey[blkKey]
		if !ok {
			t.Fatalf("expected blocking %s in plan items", blkKey)
		}
		if it.DefaultSelected || it.PreflightPassed || it.PreflightWarning == "" {
			t.Fatalf("expected %s blocked by preflight, got %+v", blkKey, it)
		}
	}

	// 非 Owner 普通用户返回 403
	if _, err := remSvc.Plan(ctx, 101, 999, []string{"user"}); err == nil || !strings.Contains(err.Error(), "负责人") {
		t.Fatalf("expected 403 for non-owner, got %v", err)
	}

	// 空仓时保护分支 Pre-flight 不可用
	ch.detail.EmptyRepo = true
	emptyPlan, err := remSvc.Plan(ctx, 101, 501, []string{"user"})
	if err != nil {
		t.Fatalf("empty repo Plan failed: %v", err)
	}
	for _, it := range emptyPlan.Items {
		if it.CheckKey == "default_branch_protected" && (it.PreflightPassed || it.DefaultSelected) {
			t.Fatalf("expected EmptyRepo protection preflight=false, got %+v", it)
		}
	}
}

func TestComplianceRemediation_ApplyVerifyAndRollbackSelective(t *testing.T) {
	ch := newStatefulRemediationCodeHub()
	_, store, _, remSvc, _ := setupRemediationTestFixture(t, ch)
	ctx := context.Background()

	plan, err := remSvc.Plan(ctx, 101, 501, []string{"user"})
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	// 1. blocking 项未显式确认应被拒绝
	if _, err := remSvc.Apply(ctx, 101, 501, "owner", []string{"user"}, ApplyRemediationRequest{
		PlanHash:  plan.PlanHash,
		CheckKeys: []string{"must_relate_issue"},
	}); err == nil {
		t.Fatalf("expected error when applying blocking item without acknowledge_blocking=true")
	}

	// 2. plan_hash 漂移检测应返 409
	if _, err := remSvc.Apply(ctx, 101, 501, "owner", []string{"user"}, ApplyRemediationRequest{
		PlanHash:  "sha256:stale-hash",
		CheckKeys: []string{"disable_merge_by_self"},
	}); err == nil {
		t.Fatalf("expected error on stale plan_hash")
	}

	// 3. 选中 safe 项执行 Apply + Verify
	selected := []string{
		"non_open_source_required",
		"request_access_disabled",
		"disable_merge_by_self",
		"discussions_resolved_required",
		"default_branch_protected",
		"force_push_disabled",
		"mr_audit_required",
		"webhook_registered",
		"merge_gate_registered",
	}
	res, err := remSvc.Apply(ctx, 101, 501, "owner", []string{"user"}, ApplyRemediationRequest{
		PlanHash:  plan.PlanHash,
		CheckKeys: selected,
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if res.Log.Status != models.RemediationStatusSuccess {
		t.Fatalf("expected log status success, got %s (items=%s)", res.Log.Status, string(res.Log.ItemResults))
	}
	if res.Log.ReportIDAfter == nil || res.Report == nil || res.Report.ID != *res.Log.ReportIDAfter {
		t.Fatalf("expected Verify audit report attached, got log=%+v report=%+v", res.Log, res.Report)
	}

	// 验证成对 security+visibility 与独立 request_access_enabled
	if ch.detail.Visibility != "private" || ch.detail.Security != "confidential" || ch.detail.RequestAccessEnabled {
		t.Fatalf("unexpected remote security state after apply: %+v", ch.detail)
	}
	// 验证局部更新只包含勾选的 MR 字段 + evaluation_merge_gate
	if !ch.mrSetting.MergeRequestSetting.DisableMergeBySelf || !ch.mrSetting.OnlyAllowMergeIfAllDiscussionsAreResolved || !ch.mrSetting.MergeRequestSetting.EvaluationMergeGate {
		t.Fatalf("unexpected remote mr setting after apply: %+v", ch.mrSetting)
	}
	if len(ch.createProtectedCalls) != 1 || ch.createProtectedCalls[0] != "main" || len(ch.updateProtectedCalls) == 0 {
		t.Fatalf("expected two-step protected branch setup, create=%v update=%v", ch.createProtectedCalls, ch.updateProtectedCalls)
	}
	// 验证 snapshot 脱敏不包含 token 或 private_key
	beforeStr := string(res.Log.BeforeSnapshot)
	afterStr := string(res.Log.AfterSnapshot)
	if strings.Contains(beforeStr, "private_key") || strings.Contains(afterStr, "private_key") ||
		strings.Contains(beforeStr, "\"token\"") || strings.Contains(afterStr, "\"token\"") {
		t.Fatalf("snapshot must not persist private_key or token")
	}

	// 4. 模拟业务人员在修复后手工调整了无关字段 auto_squash_merge = true
	ch.mu.Lock()
	ch.mrSetting.MergeRequestSetting.AutoSquashMerge = true
	ch.mu.Unlock()

	// 5. 回滚该次 Apply，应只还原 selected 中的字段且绝不覆盖 AutoSquashMerge
	rbRes, err := remSvc.Rollback(ctx, 101, res.Log.ID, 501, "owner", []string{"user"})
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if rbRes.Log.ActionType != models.RemediationActionRollback || rbRes.Log.RollbackFromID == nil || *rbRes.Log.RollbackFromID != res.Log.ID {
		t.Fatalf("unexpected rollback log metadata: %+v", rbRes.Log)
	}
	if ch.detail.Security != "open_source" || !ch.detail.RequestAccessEnabled {
		t.Fatalf("expected security & request_access_enabled rolled back, got %+v", ch.detail)
	}
	if ch.mrSetting.MergeRequestSetting.DisableMergeBySelf || ch.mrSetting.OnlyAllowMergeIfAllDiscussionsAreResolved || ch.mrSetting.MergeRequestSetting.EvaluationMergeGate {
		t.Fatalf("expected MR settings rolled back, got %+v", ch.mrSetting)
	}
	if !ch.mrSetting.MergeRequestSetting.AutoSquashMerge {
		t.Fatalf("rollback must NOT overwrite unrelated field AutoSquashMerge modified later")
	}
	if len(ch.deleteVerifyCalls) != 1 {
		t.Fatalf("expected newly created verify service deleted on rollback, calls=%v", ch.deleteVerifyCalls)
	}
	// 验证流水记录已持久化
	logs, err := store.Compliance.ListRemediationLogsByRepoID(ctx, 101, 20)
	if err != nil || len(logs) != 2 {
		t.Fatalf("expected 2 remediation logs persisted, got %d err=%v", len(logs), err)
	}
}

func TestComplianceRemediation_ErrorsAndPerRepoMutex(t *testing.T) {
	ch := newStatefulRemediationCodeHub()
	_, _, _, remSvc, _ := setupRemediationTestFixture(t, ch)
	ctx := context.Background()

	// 1. CH.00401008 与 CH.00405174 错误码精确记录 + CH.00404001 降级
	ch.createBranchForce409 = true
	ch.forceErrByOp["repo_security"] = &codehub.CodeHubAPIError{
		HTTPStatus: http.StatusForbidden,
		Code:       codehub.ErrCodeNoWritePermission,
		Message:    "forbidden",
	}
	ch.forceErrByOp["create_verify"] = &codehub.CodeHubAPIError{
		HTTPStatus: http.StatusUnprocessableEntity,
		Code:       codehub.ErrCodeVerifyServiceProbeError,
		Message:    "probe timeout",
	}

	res, err := remSvc.Apply(ctx, 101, 1, "admin", []string{commonAuth.RolePipelineAdmin}, ApplyRemediationRequest{
		CheckKeys: []string{"non_open_source_required", "default_branch_protected", "merge_gate_registered"},
	})
	if err != nil {
		t.Fatalf("Apply should return partial_failed log rather than fatal err: %v", err)
	}
	if res.Log.Status != models.RemediationStatusPartialFailed {
		t.Fatalf("expected partial_failed, got %s", res.Log.Status)
	}

	var items []models.RemediationItemResult
	_ = json.Unmarshal(res.Log.ItemResults, &items)
	resByKey := make(map[string]models.RemediationItemResult)
	for _, it := range items {
		resByKey[it.CheckKey] = it
	}
	if resByKey["non_open_source_required"].ErrorCode != codehub.ErrCodeNoWritePermission ||
		!strings.Contains(resByKey["non_open_source_required"].ErrorReason, "svc-code-bot") {
		t.Fatalf("expected CH.00401008 with service account hint, got %+v", resByKey["non_open_source_required"])
	}
	if resByKey["default_branch_protected"].Status != "success" {
		t.Fatalf("expected 409 CH.00404001 to degrade cleanly to PUT success, got %+v", resByKey["default_branch_protected"])
	}
	if resByKey["merge_gate_registered"].ErrorCode != codehub.ErrCodeVerifyServiceProbeError {
		t.Fatalf("expected CH.00405174 recorded, got %+v", resByKey["merge_gate_registered"])
	}

	// 2. 按 repo_id 互斥锁：正在执行 Apply 时并发第二个 Apply 必须立刻返回 409 Conflict
	delete(ch.forceErrByOp, "repo_security")
	delete(ch.forceErrByOp, "create_verify")
	ch.mrUpdateGate = make(chan struct{})
	ch.mrUpdateEntered = make(chan struct{}, 1)

	errCh := make(chan error, 1)
	go func() {
		_, applyErr := remSvc.Apply(ctx, 101, 1, "admin", []string{commonAuth.RolePipelineAdmin}, ApplyRemediationRequest{
			CheckKeys: []string{"disable_merge_by_self"},
		})
		errCh <- applyErr
	}()

	select {
	case <-ch.mrUpdateEntered:
	case <-time.After(3 * time.Second):
		close(ch.mrUpdateGate)
		t.Fatal("timed out waiting for first Apply to acquire lock and enter UpdateRemoteMrSetting")
	}

	_, concurrentErr := remSvc.Apply(ctx, 101, 1, "admin", []string{commonAuth.RolePipelineAdmin}, ApplyRemediationRequest{
		CheckKeys: []string{"can_force_merge_disabled"},
	})
	close(ch.mrUpdateGate)
	if firstErr := <-errCh; firstErr != nil {
		t.Fatalf("first Apply failed: %v", firstErr)
	}
	if concurrentErr == nil || !strings.Contains(concurrentErr.Error(), "正在执行") {
		t.Fatalf("expected 409 concurrent lock rejection, got %v", concurrentErr)
	}
}

// 跨领域审批建仓+基线初始化集成测试已迁移至根包 services/domain_services_test.go。
// 此处补充单测直接验证 RemediationService.EnsureProtectedBranchTwoStep 与 InitializeSafeBaselineForNewRepo。
func TestRemediationService_InitBaselineAndTwoStepProtectedBranch(t *testing.T) {
	ch := newStatefulRemediationCodeHub()
	_, store, _, remSvc, _ := setupRemediationTestFixture(t, ch)
	ctx := context.Background()

	newRepo := &models.ManagedRepository{
		ID:            701,
		Name:          "new-compliant-repo",
		DefaultBranch: "main",
		IsActive:      true,
	}
	status, err := remSvc.InitializeSafeBaselineForNewRepo(ctx, newRepo, 10)
	if err != nil {
		t.Fatalf("InitializeSafeBaselineForNewRepo failed: %v", err)
	}
	if status != "completed" {
		t.Fatalf("expected status=completed, got %q", status)
	}
	logs, _ := store.Compliance.ListRemediationLogsByRepoID(ctx, newRepo.ID, 10)
	if len(logs) == 0 || logs[0].ActionType != models.RemediationActionInitOnCreate {
		t.Fatalf("expected init_on_create remediation log for new repo, got %+v", logs)
	}

	prevCreateCount := len(ch.createProtectedCalls)
	prevUpdateCount := len(ch.updateProtectedCalls)
	if err := remSvc.EnsureProtectedBranchTwoStep(ctx, "101", "release-v1"); err != nil {
		t.Fatalf("EnsureProtectedBranchTwoStep failed: %v", err)
	}
	if len(ch.createProtectedCalls) != prevCreateCount+1 || len(ch.updateProtectedCalls) != prevUpdateCount+1 {
		t.Fatalf("expected two-step CreateEmptyProtectedBranch + UpdateProtectedBranch, create=%d update=%d",
			len(ch.createProtectedCalls)-prevCreateCount, len(ch.updateProtectedCalls)-prevUpdateCount)
	}
}

type fakeOAuthTokenResolver struct {
	enabled          bool
	tokens           map[uint]string
	errs             map[uint]error
	grantedResources map[uint][]string
}

func (f *fakeOAuthTokenResolver) Enabled() bool {
	return f != nil && f.enabled
}

func (f *fakeOAuthTokenResolver) ResolveAccessToken(_ context.Context, userID uint) (string, string, error) {
	if err, ok := f.errs[userID]; ok {
		return "", "", err
	}
	if tok := f.tokens[userID]; tok != "" {
		return tok, "cache", nil
	}
	return "", "", svcerr.ErrOAuthUnavailable
}

func (f *fakeOAuthTokenResolver) Status(_ context.Context, userID uint) models.UserOAuthStatus {
	tok := ""
	if f != nil && f.tokens != nil {
		tok = f.tokens[userID]
	}
	var granted []string
	if f != nil && f.grantedResources != nil {
		granted = f.grantedResources[userID]
	}
	return models.UserOAuthStatus{
		Enabled:          f.Enabled(),
		Authorized:       tok != "",
		GrantedResources: granted,
	}
}

func TestComplianceRemediation_BatchPlanAndApply(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_batch_rem", testutil.PipelineModels()...)
	store := repositories.NewStore(db)
	ctx := context.Background()

	grp := models.ManagedGroup{ID: 1, Name: "batch-grp", Path: "batch-grp", FullPath: "batch-grp"}
	db.Create(&grp)
	db.Create(&models.ManagedRepository{ID: 101, ManagedGroupID: 1, Name: "repo-101", DefaultBranch: "main", IsActive: true})
	db.Create(&models.ManagedRepository{ID: 102, ManagedGroupID: 1, Name: "repo-102", DefaultBranch: "main", IsActive: true})

	ch := newStatefulRemediationCodeHub()
	cfg := &models.Config{}
	cfg.CodeHub.BaseURL = "https://codehub.example.test"
	cfg.Compliance.AuditConcurrency = 2

	compSvc := NewComplianceService(store.Compliance, store.ManagedRepos, store.ManagedGroups, store.Approvals, ch, store.CodeRepos, store.Pipelines, store.Committers, cfg)
	if _, err := compSvc.GetGlobalBaseline(ctx); err != nil {
		t.Fatalf("GetGlobalBaseline failed: %v", err)
	}
	remSvc := NewRemediationService(compSvc, store.Compliance, store.ManagedRepos, ch, store.CodeRepos, store.Pipelines, store.Committers, cfg)

	adminRoles := []string{commonAuth.RolePipelineAdmin}
	planResp, err := remSvc.BatchPlan(ctx, 1, adminRoles, BatchRemediationPlanRequest{
		RepoIDs: []uint{101, 102, 9999},
	})
	if err != nil {
		t.Fatalf("BatchPlan failed: %v", err)
	}
	if planResp.TotalRepos != 3 || planResp.ReadyRepos != 2 || planResp.FailedRepos != 1 {
		t.Fatalf("unexpected BatchPlan counts: %+v", planResp)
	}
	if planResp.TotalSafeItems == 0 {
		t.Fatalf("expected non-zero TotalSafeItems, got %+v", planResp)
	}

	// 默认不传 CheckKeys 时：自动为每仓仅勾选 safe 项下发并生成独立修复流水
	applyResp, err := remSvc.BatchApply(ctx, 1, "admin", adminRoles, BatchRemediationApplyRequest{
		RepoIDs: []uint{101, 102, 9999},
	})
	if err != nil {
		t.Fatalf("BatchApply failed: %v", err)
	}
	if applyResp.TotalRepos != 3 || applyResp.SucceededRepos != 2 || applyResp.FailedRepos != 1 {
		t.Fatalf("unexpected BatchApply summary: %+v", applyResp)
	}
	for _, rID := range []uint{101, 102} {
		logs, logErr := remSvc.ListLogs(ctx, rID, 10)
		if logErr != nil || len(logs) == 0 {
			t.Fatalf("expected remediation log for repo %d, err=%v, len=%d", rID, logErr, len(logs))
		}
	}
}

func TestComplianceRemediation_OAuthResolveIdentityAndErrorMessages(t *testing.T) {
	ctx := context.Background()

	var mu sync.Mutex
	var defaultServerPriv []string
	var userBaseServerAuth, userBaseServerPriv []string

	defaultSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defaultServerPriv = append(defaultServerPriv, r.Header.Get("private-token"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":101,"default_branch":"main","visibility":"private","security":"open_source"}`))
	}))
	defer defaultSrv.Close()

	userBaseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		userBaseServerAuth = append(userBaseServerAuth, r.Header.Get("Authorization"))
		userBaseServerPriv = append(userBaseServerPriv, r.Header.Get("private-token"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":101,"default_branch":"main","visibility":"private","security":"open_source"}`))
	}))
	defer userBaseSrv.Close()

	chClient := codehub.NewHTTPClient(models.CodeHubConfig{
		BaseURL: defaultSrv.URL,
		Headers: map[string]string{
			"private-token": "svc-secret-token",
		},
	}, defaultSrv.Client())

	oauthCfg := models.CodeHubOAuthConfig{
		Enabled:        true,
		ClientID:       "cid",
		ClientSecret:   "csec",
		AuthorizeURL:   "https://codehub.example.com/oauth/authorize",
		RedirectURL:    "http://platform.example.com/api/codehub/oauth/callback",
		RefreshBefore:  24 * time.Hour,
		UserAPIBaseURL: userBaseSrv.URL,
	}
	oauthResolver := &fakeOAuthTokenResolver{
		enabled:          true,
		tokens:           make(map[uint]string),
		errs:             make(map[uint]error),
		grantedResources: make(map[uint][]string),
	}
	cfg := &models.Config{CodeHubOAuth: oauthCfg}
	svc := &RemediationService{
		codehubClient: chClient,
		cfg:           cfg,
		oauthResolver: oauthResolver,
	}

	// 1. 未授权回落服务身份
	cSvc, idSvc := svc.resolveIdentity(ctx, 10, nil)
	if idSvc != "service(fallback:no_token)" {
		t.Fatalf("expected service fallback identity, got %q", idSvc)
	}
	if _, err := cSvc.GetRemoteRepoDetail(ctx, "101"); err != nil {
		t.Fatalf("service call failed: %v", err)
	}

	// 2. 授权后走用户 Bearer + user_api_base_url + 默认移除 private-token
	oauthResolver.tokens[10] = "user-oauth-at-1"
	cUser, idUser := svc.resolveIdentity(ctx, 10, nil)
	if idUser != "user:10(cache)" {
		t.Fatalf("expected user:10(cache), got %q", idUser)
	}
	if _, err := cUser.GetRemoteRepoDetail(ctx, "101"); err != nil {
		t.Fatalf("user call failed: %v", err)
	}
	mu.Lock()
	if len(defaultServerPriv) == 0 || defaultServerPriv[0] != "svc-secret-token" {
		mu.Unlock()
		t.Fatalf("expected service server to receive private-token, got %v", defaultServerPriv)
	}
	if len(userBaseServerAuth) == 0 || userBaseServerAuth[0] != "Bearer user-oauth-at-1" || userBaseServerPriv[0] != "" {
		mu.Unlock()
		t.Fatalf("expected user base server Bearer without private-token, auth=%v priv=%v", userBaseServerAuth, userBaseServerPriv)
	}
	mu.Unlock()

	// 3. keep_service_token_with_bearer=true 保留 private-token
	cfg.CodeHubOAuth.KeepServiceToken = true
	cKeep, _ := svc.resolveIdentity(ctx, 10, nil)
	if _, err := cKeep.GetRemoteRepoDetail(ctx, "101"); err != nil {
		t.Fatalf("keep_service_token call failed: %v", err)
	}
	mu.Lock()
	last := len(userBaseServerPriv) - 1
	if userBaseServerAuth[last] != "Bearer user-oauth-at-1" || userBaseServerPriv[last] != "svc-secret-token" {
		mu.Unlock()
		t.Fatalf("expected both Bearer and private-token when KeepServiceToken=true, auth=%q priv=%q", userBaseServerAuth[last], userBaseServerPriv[last])
	}
	mu.Unlock()

	// 4. 仓库路径提取与 granted_resources 匹配/失配回落防护
	repoHTTP := &models.ManagedRepository{Name: "demo1", HTTPURL: "https://codehub.example.com/CMC/demo1.git"}
	repoSSH := &models.ManagedRepository{Name: "other-repo", SSHURL: "git@codehub.example.com:CMC/other-repo.git"}
	repoGroup := &models.ManagedRepository{Name: "group-repo", ManagedGroup: models.ManagedGroup{FullPath: "ORG/team"}}
	if got := svc.resolveRepoResourcePath(ctx, repoHTTP); got != "CMC/demo1" {
		t.Fatalf("expected HTTP repo path CMC/demo1, got %q", got)
	}
	if got := svc.resolveRepoResourcePath(ctx, repoSSH); got != "CMC/other-repo" {
		t.Fatalf("expected SSH repo path CMC/other-repo, got %q", got)
	}
	if got := svc.resolveRepoResourcePath(ctx, repoGroup); got != "ORG/team/group-repo" {
		t.Fatalf("expected group repo path ORG/team/group-repo, got %q", got)
	}
	// 无仓库级限制（通用授权）对任意仓库放行用户身份
	if _, idAny := svc.resolveIdentity(ctx, 10, repoSSH); idAny != "user:10(cache)" {
		t.Fatalf("expected generic grant to allow any repo, got %q", idAny)
	}
	// 仅授权 CMC/demo1 时，命中放行，未命中安全回落服务身份
	oauthResolver.grantedResources[10] = []string{"CMC/demo1"}
	if _, idMatch := svc.resolveIdentity(ctx, 10, repoHTTP); idMatch != "user:10(cache)" {
		t.Fatalf("expected matching repo grant to use user identity, got %q", idMatch)
	}
	if _, idMismatch := svc.resolveIdentity(ctx, 10, repoSSH); idMismatch != "service(fallback:resource_mismatch)" {
		t.Fatalf("expected mismatched repo grant to fallback service(fallback:resource_mismatch), got %q", idMismatch)
	}

	// 5. 用户身份 403/401 错误提示文案
	msg403 := svc.formatCodeHubErrMsgForIdentity("", idUser, &codehub.CodeHubAPIError{
		HTTPStatus: http.StatusForbidden,
		Code:       codehub.ErrCodeNoWritePermission,
	})
	if !strings.Contains(msg403, "本人") || !strings.Contains(msg403, "解除授权") {
		t.Fatalf("expected user-identity 403 message, got %q", msg403)
	}
	msg401 := svc.formatCodeHubErrMsgForIdentity("", idUser, &codehub.CodeHubAPIError{
		HTTPStatus: http.StatusUnauthorized,
	})
	if !strings.Contains(msg401, "凭证已失效") || !strings.Contains(msg401, "重新授权") {
		t.Fatalf("expected user-identity 401 message, got %q", msg401)
	}
}

func TestComplianceRemediation_OAuthApplyAndRollbackWithDB(t *testing.T) {
	db := testdb.SetupIsolatedDB(t, "pipeline_comp_oauth", testutil.PipelineModels()...)
	if db == nil {
		t.Fatal("isolated db must not be nil")
	}

	ctx := context.Background()
	adminRoles := []string{commonAuth.RolePipelineAdmin}

	var mu sync.Mutex
	var userBaseServerAuth, userBaseServerPriv []string
	var userVerifyGetHits int
	forceUser403 := false

	defaultSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101":
			_, _ = w.Write([]byte(`{"id":101,"default_branch":"main","visibility":"private","security":"open_source","request_access_enabled":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/merge_requests/setting":
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":false}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/protected_branches":
			_, _ = w.Write([]byte(`{"total":0,"protected_branches":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/mr_verify_services":
			_, _ = w.Write([]byte(`[]`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer defaultSrv.Close()

	userBaseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		userBaseServerAuth = append(userBaseServerAuth, r.Header.Get("Authorization"))
		userBaseServerPriv = append(userBaseServerPriv, r.Header.Get("private-token"))
		if r.Method == http.MethodGet && r.URL.Path == "/projects/101" {
			userVerifyGetHits++
		}
		f403 := forceUser403
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut && r.URL.Path == "/projects/101" && f403 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code":"CH.00401008","message":"no permission"}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101":
			_, _ = w.Write([]byte(`{"id":101,"default_branch":"main","visibility":"private","security":"open_source","request_access_enabled":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/merge_requests/setting":
			_, _ = w.Write([]byte(`{"merge_request_setting":{"disable_merge_by_self":false}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/protected_branches":
			_, _ = w.Write([]byte(`{"total":0,"protected_branches":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/projects/101/mr_verify_services":
			_, _ = w.Write([]byte(`[]`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer userBaseSrv.Close()

	chClient := codehub.NewHTTPClient(models.CodeHubConfig{
		BaseURL: defaultSrv.URL,
		Headers: map[string]string{
			"private-token": "svc-secret-token",
		},
	}, defaultSrv.Client())

	oauthCfg := models.CodeHubOAuthConfig{
		Enabled:        true,
		ClientID:       "cid",
		ClientSecret:   "csec",
		AuthorizeURL:   "https://codehub.example.com/oauth/authorize",
		RedirectURL:    "http://platform.example.com/api/codehub/oauth/callback",
		RefreshBefore:  24 * time.Hour,
		UserAPIBaseURL: userBaseSrv.URL,
	}
	oauthResolver := &fakeOAuthTokenResolver{
		enabled:          true,
		tokens:           make(map[uint]string),
		errs:             make(map[uint]error),
		grantedResources: make(map[uint][]string),
	}

	store := repositories.NewStore(db)
	r := store.Repos

	cfg := &models.Config{CodeHubOAuth: oauthCfg}
	compSvc := NewComplianceService(r.Compliance, r.ManagedRepos, r.ManagedGroups, r.Approvals, chClient, r.CodeRepos, r.Pipelines, r.Committers, cfg)
	compSvc.EnsureDefaultBaseline(ctx)
	remSvc := NewRemediationService(compSvc, r.Compliance, r.ManagedRepos, chClient, r.CodeRepos, r.Pipelines, r.Committers, cfg)
	remSvc.SetOAuthTokenResolver(oauthResolver)

	grp := &models.ManagedGroup{ID: 55, Name: "CMC", Path: "CMC", FullPath: "CMC"}
	if err := db.Create(grp).Error; err != nil {
		t.Fatalf("create group: %v", err)
	}
	repo := &models.ManagedRepository{
		ID:             101,
		ManagedGroupID: grp.ID,
		Name:           "oauth-repo",
		OwnerID:        10,
		DefaultBranch:  "main",
		IsActive:       true,
	}
	if err := db.Create(repo).Error; err != nil {
		t.Fatalf("create repo: %v", err)
	}

	plan, err := remSvc.Plan(ctx, 101, 10, adminRoles)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if plan.RepoPath != "CMC/oauth-repo" {
		t.Fatalf("expected plan.RepoPath CMC/oauth-repo, got %q", plan.RepoPath)
	}

	// 未授权 Apply → service(fallback:no_token)
	respFallback, err := remSvc.Apply(ctx, 101, 10, "dev", adminRoles, ApplyRemediationRequest{
		CheckKeys: []string{"non_open_source_required"},
	})
	if err != nil {
		t.Fatalf("fallback Apply failed: %v", err)
	}
	if respFallback.Log.ExecIdentity != "service(fallback:no_token)" {
		t.Fatalf("expected fallback exec_identity, got %q", respFallback.Log.ExecIdentity)
	}

	// 授权后 Apply & Rollback → user:10(cache) + user_api_base_url + 无 private-token（含自动 Verify 复检）
	oauthResolver.tokens[10] = "user-oauth-at-1"
	mu.Lock()
	userVerifyGetHits = 0
	mu.Unlock()
	respUser, err := remSvc.Apply(ctx, 101, 10, "dev", adminRoles, ApplyRemediationRequest{
		CheckKeys: []string{"non_open_source_required"},
	})
	if err != nil {
		t.Fatalf("user Apply failed: %v", err)
	}
	if respUser.Log.ExecIdentity != "user:10(cache)" {
		t.Fatalf("expected user:10(cache), got %q", respUser.Log.ExecIdentity)
	}
	// Apply 内部：Plan 快照(1) + Apply 后快照(1) + 自动 Verify 复检(1) = 至少 3 次 GET /projects/101 均走用户服务器
	mu.Lock()
	applyUserGets := userVerifyGetHits
	userVerifyGetHits = 0
	mu.Unlock()
	if applyUserGets < 3 {
		t.Fatalf("expected at least 3 GET /projects/101 on user server during Apply+Verify, got %d", applyUserGets)
	}

	rbResp, err := remSvc.Rollback(ctx, 101, respUser.Log.ID, 10, "dev", adminRoles)
	if err != nil {
		t.Fatalf("user Rollback failed: %v", err)
	}
	if rbResp.Log.ExecIdentity != "user:10(cache)" {
		t.Fatalf("expected rollback exec_identity user:10(cache), got %q", rbResp.Log.ExecIdentity)
	}
	mu.Lock()
	rollbackUserGets := userVerifyGetHits
	mu.Unlock()
	if rollbackUserGets < 3 {
		t.Fatalf("expected at least 3 GET /projects/101 on user server during Rollback+Verify, got %d", rollbackUserGets)
	}

	mu.Lock()
	if len(userBaseServerAuth) == 0 || userBaseServerAuth[0] != "Bearer user-oauth-at-1" || userBaseServerPriv[0] != "" {
		mu.Unlock()
		t.Fatalf("expected user server Bearer without private-token, auth=%v priv=%v", userBaseServerAuth, userBaseServerPriv)
	}
	forceUser403 = true
	mu.Unlock()

	// 用户身份 403 → item error_reason 指引本人权限
	resp403, err := remSvc.Apply(ctx, 101, 10, "dev", adminRoles, ApplyRemediationRequest{
		CheckKeys: []string{"non_open_source_required"},
	})
	if err != nil {
		t.Fatalf("403 Apply returned unexpected err: %v", err)
	}
	var results []models.RemediationItemResult
	_ = json.Unmarshal(resp403.Log.ItemResults, &results)
	if len(results) != 1 || !strings.Contains(results[0].ErrorReason, "本人") {
		t.Fatalf("expected user-specific 403 reason, got %+v", results)
	}

	// 用户仅授权了其他仓时，Apply 自动回落服务账号并记录 resource_mismatch
	oauthResolver.grantedResources[10] = []string{"CMC/other-repo"}
	respMismatch, err := remSvc.Apply(ctx, 101, 10, "dev", adminRoles, ApplyRemediationRequest{
		CheckKeys: []string{"non_open_source_required"},
	})
	if err != nil {
		t.Fatalf("mismatch Apply failed: %v", err)
	}
	if respMismatch.Log.ExecIdentity != "service(fallback:resource_mismatch)" {
		t.Fatalf("expected service(fallback:resource_mismatch), got %q", respMismatch.Log.ExecIdentity)
	}
}
