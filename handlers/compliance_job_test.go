package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"code-pipeline/models"
)

func TestTriggerComplianceAudit_Async202AndPollJob(t *testing.T) {
	env := setupComplianceTestEnv(t)
	t.Cleanup(func() {
		env.h.svc.ComplianceScheduler.Stop()
		env.h.svc.ComplianceScheduler.Wait()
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
	wOther := performBaselineRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit", env.otherToken, nil)
	if wOther.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin user, got %d (%s)", wOther.Code, wOther.Body.String())
	}
	wOwner := performBaselineRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit", env.ownerToken, nil)
	if wOwner.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for repo owner on global audit, got %d (%s)", wOwner.Code, wOwner.Body.String())
	}

	// 2. 管理员触发全量巡检 -> 202 Accepted + job_id
	wAdmin := performBaselineRequest(env.r, http.MethodPost, "/api/managed-repos/compliance/audit", env.adminToken, nil)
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
	wPollForbidden := performBaselineRequest(env.r, http.MethodGet, pollPath, env.ownerToken, nil)
	if wPollForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin polling job, got %d", wPollForbidden.Code)
	}

	// 4. 管理员轮询直到完成
	var completedJob models.ComplianceAuditJob
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		wPoll := performBaselineRequest(env.r, http.MethodGet, pollPath, env.adminToken, nil)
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
	wBadID := performBaselineRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/audit-jobs/abc", env.adminToken, nil)
	if wBadID.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid job_id, got %d", wBadID.Code)
	}
	wMissing := performBaselineRequest(env.r, http.MethodGet, "/api/managed-repos/compliance/audit-jobs/99999", env.adminToken, nil)
	if wMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing job_id, got %d", wMissing.Code)
	}
}
