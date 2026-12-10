package compliance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
)

func TestTriggerComplianceAudit_Async202AndPollJob(t *testing.T) {
	env := setupComplianceTestEnv(t)
	t.Cleanup(func() {
		env.h.scheduler.Stop()
		env.h.scheduler.Wait()
	})

	mg := models.ManagedGroup{ID: 1, Name: "grp", Path: "grp", FullPath: "grp"}
	env.db.Create(&mg)
	env.db.Create(&models.ManagedRepository{
		ID:             101,
		ManagedGroupID: 1,
		Name:           "async-repo-1",
		SSHURL:         "git@example.com:grp/async-repo-1.git",
		OwnerID:        env.ownerUser.ID,
		DefaultBranch:  "master",
		IsActive:       true,
	})

	// 1. 非管理员（普通用户及仓库 Owner）触发全量巡检 -> 403
	wOther := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit", env.otherToken, nil)
	if wOther.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin user, got %d (%s)", wOther.Code, wOther.Body.String())
	}
	wOwner := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit", env.ownerToken, nil)
	if wOwner.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for repo owner on global audit, got %d (%s)", wOwner.Code, wOwner.Body.String())
	}

	// 2. 管理员触发全量巡检 -> 202 Accepted + job_id
	wAdmin := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit", env.adminToken, nil)
	if wAdmin.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for admin global audit, got %d (%s)", wAdmin.Code, wAdmin.Body.String())
	}

	var enqueueResp struct {
		Message        string                    `json:"message"`
		JobID          uint                      `json:"job_id"`
		AlreadyRunning bool                      `json:"already_running"`
		Job            models.ComplianceAuditJob `json:"job"`
	}
	if err := json.Unmarshal(wAdmin.Body.Bytes(), &enqueueResp); err != nil {
		t.Fatalf("invalid 202 JSON: %v", err)
	}
	if enqueueResp.JobID == 0 || enqueueResp.Job.ID != enqueueResp.JobID {
		t.Fatalf("unexpected enqueue response: %+v", enqueueResp)
	}

	// 3. 非管理员查询 Job -> 403
	pollPath := fmt.Sprintf("/api/managed-repos/compliance/audit-jobs/%d", enqueueResp.JobID)
	wPollForbidden := testutil.PerformJSONRequest(env.r, http.MethodGet, pollPath, env.ownerToken, nil)
	if wPollForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin polling job, got %d", wPollForbidden.Code)
	}

	// 4. 管理员轮询直到完成
	var completedJob models.ComplianceAuditJob
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		wPoll := testutil.PerformJSONRequest(env.r, http.MethodGet, pollPath, env.adminToken, nil)
		if wPoll.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d (%s)", pollPath, wPoll.Code, wPoll.Body.String())
		}
		if err := json.Unmarshal(wPoll.Body.Bytes(), &completedJob); err != nil {
			t.Fatalf("invalid job JSON: %v", err)
		}
		if completedJob.Status == models.AuditJobStatusCompleted {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if completedJob.Status != models.AuditJobStatusCompleted || completedJob.TotalRepos != 1 || completedJob.CompletedRepos != 1 || completedJob.SuccessCount != 1 {
		t.Fatalf("unexpected polled completed job: %+v", completedJob)
	}

	// 5. 非法 ID -> 400；不存在 ID -> 404
	wBadID := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/audit-jobs/abc", env.adminToken, nil)
	if wBadID.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid job_id, got %d", wBadID.Code)
	}
	wMissing := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/audit-jobs/99999", env.adminToken, nil)
	if wMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing job_id, got %d", wMissing.Code)
	}
}

func TestComplianceAuditJob_ActiveAndManualCancel(t *testing.T) {
	env := setupComplianceTestEnv(t)
	t.Cleanup(func() {
		env.h.scheduler.Stop()
		env.h.scheduler.Wait()
	})

	// 1. 非管理员权限校验 -> 403
	wForbiddenActive := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/audit-jobs/active", env.ownerToken, nil)
	if wForbiddenActive.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin active job query, got %d", wForbiddenActive.Code)
	}
	wForbiddenCancel := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit-jobs/1/cancel", env.otherToken, nil)
	if wForbiddenCancel.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin cancel job, got %d", wForbiddenCancel.Code)
	}

	// 2. 无活跃任务时 -> 200 {"job": null}
	wEmpty := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/audit-jobs/active", env.adminToken, nil)
	if wEmpty.Code != http.StatusOK {
		t.Fatalf("expected 200 for empty active job, got %d (%s)", wEmpty.Code, wEmpty.Body.String())
	}
	var emptyResp struct {
		Job *models.ComplianceAuditJob `json:"job"`
	}
	if err := json.Unmarshal(wEmpty.Body.Bytes(), &emptyResp); err != nil {
		t.Fatalf("invalid active job JSON: %v", err)
	}
	if emptyResp.Job != nil {
		t.Fatalf("expected nil active job initially, got %+v", emptyResp.Job)
	}

	// 3. 预置运行中任务 -> active 接口命中 -> cancel 取消 -> active 归零 -> 可提交新任务
	seeded := models.ComplianceAuditJob{
		TriggerType: models.AuditJobTriggerManual,
		TriggeredBy: 1,
		Status:      models.AuditJobStatusRunning,
		TotalRepos:  5,
	}
	if err := env.db.Create(&seeded).Error; err != nil {
		t.Fatalf("seed running job failed: %v", err)
	}

	wActive := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/audit-jobs/active", env.adminToken, nil)
	if wActive.Code != http.StatusOK {
		t.Fatalf("expected 200 for active job query, got %d", wActive.Code)
	}
	var activeResp struct {
		Job *models.ComplianceAuditJob `json:"job"`
	}
	if err := json.Unmarshal(wActive.Body.Bytes(), &activeResp); err != nil {
		t.Fatalf("invalid active job JSON: %v", err)
	}
	if activeResp.Job == nil || activeResp.Job.ID != seeded.ID {
		t.Fatalf("expected seeded active job %d, got %+v", seeded.ID, activeResp.Job)
	}

	cancelPath := fmt.Sprintf("/api/managed-repos/compliance/audit-jobs/%d/cancel", seeded.ID)
	wCancel := testutil.PerformJSONRequest(env.r, http.MethodPost, cancelPath, env.adminToken, nil)
	if wCancel.Code != http.StatusOK {
		t.Fatalf("expected 200 on cancel job, got %d (%s)", wCancel.Code, wCancel.Body.String())
	}
	var cancelResp struct {
		Message string                    `json:"message"`
		Job     models.ComplianceAuditJob `json:"job"`
	}
	if err := json.Unmarshal(wCancel.Body.Bytes(), &cancelResp); err != nil {
		t.Fatalf("invalid cancel response JSON: %v", err)
	}
	if cancelResp.Job.Status != models.AuditJobStatusCancelled {
		t.Fatalf("expected cancelled job status, got %q", cancelResp.Job.Status)
	}

	wActiveAfter := testutil.PerformJSONRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/audit-jobs/active", env.adminToken, nil)
	if err := json.Unmarshal(wActiveAfter.Body.Bytes(), &emptyResp); err != nil {
		t.Fatalf("invalid active after JSON: %v", err)
	}
	if emptyResp.Job != nil {
		t.Fatalf("expected nil active job after cancel, got %+v", emptyResp.Job)
	}

	wReEnqueue := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit", env.adminToken, nil)
	if wReEnqueue.Code != http.StatusAccepted {
		t.Fatalf("expected 202 on re-enqueue after cancel, got %d (%s)", wReEnqueue.Code, wReEnqueue.Body.String())
	}
	var enqueueResp struct {
		JobID          uint `json:"job_id"`
		AlreadyRunning bool `json:"already_running"`
	}
	if err := json.Unmarshal(wReEnqueue.Body.Bytes(), &enqueueResp); err != nil {
		t.Fatalf("invalid enqueue response JSON: %v", err)
	}
	if enqueueResp.AlreadyRunning || enqueueResp.JobID == 0 || enqueueResp.JobID == seeded.ID {
		t.Fatalf("expected fresh audit job after cancel, got %+v", enqueueResp)
	}

	// 4. 非法 ID -> 400；不存在 ID -> 404
	wBadID := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit-jobs/abc/cancel", env.adminToken, nil)
	if wBadID.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid job_id, got %d", wBadID.Code)
	}
	wMissing := testutil.PerformJSONRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit-jobs/99999/cancel", env.adminToken, nil)
	if wMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing job_id, got %d", wMissing.Code)
	}
}
