package governance

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"

	"gorm.io/datatypes"
)

func TestNotification_IdempotencyWebhookAndIsolation(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_notif_svc")
	store := repositories.NewStore(db)
	ctx := context.Background()

	var webhookCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&webhookCalls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := &models.Config{
		Notification: models.NotificationConfig{
			WebhookEnabled: true,
			WebhookURL:     srv.URL,
			WebhookTimeout: 2 * time.Second,
		},
	}
	svc := NewService(store.Governance, store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, store.Approvals, nil, nil, cfg, srv.Client())

	n, created, err := svc.SendNotification(ctx, SendNotificationInput{
		RecipientID: 11,
		Category:    models.NotificationCategoryExemptionExpiring,
		Severity:    models.NotificationSeverityWarning,
		Title:       "到期提醒",
		Content:     "7 天内到期",
		DedupeKey:   "ex:1:d7:u11",
	})
	if err != nil || !created || n.WebhookStatus != models.WebhookStatusSent {
		t.Fatalf("unexpected first SendNotification: created=%v n=%+v err=%v", created, n, err)
	}

	// 同 DedupeKey 二次调用必须幂等且不重复触发 Webhook
	_, createdDup, err := svc.SendNotification(ctx, SendNotificationInput{
		RecipientID: 11,
		Category:    models.NotificationCategoryExemptionExpiring,
		Title:       "重复",
		Content:     "重复",
		DedupeKey:   "ex:1:d7:u11",
	})
	if err != nil || createdDup {
		t.Fatalf("expected duplicate suppressed, got created=%v err=%v", createdDup, err)
	}
	if atomic.LoadInt32(&webhookCalls) != 1 {
		t.Fatalf("expected 1 webhook call, got %d", webhookCalls)
	}

	// 外部 Webhook 返回 500 时，站内信仍应入库，webhook_status=failed
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()
	cfg.Notification.WebhookURL = failSrv.URL
	nFail, createdFail, err := svc.SendNotification(ctx, SendNotificationInput{
		RecipientID: 11,
		Category:    models.NotificationCategoryBranchClaim,
		Title:       "Webhook 失败容错",
		Content:     "内容",
	})
	if err != nil || !createdFail || nFail.WebhookStatus != models.WebhookStatusFailed {
		t.Fatalf("expected local notification saved despite webhook failure, got n=%+v err=%v", nFail, err)
	}
}

func TestHousekeeping_ExemptionRemindersAndDailySnapshots(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "gov_housekeeping_svc")
	store := repositories.NewStore(db)
	ctx := context.Background()

	dept := models.Department{ID: 1, Name: "基础架构部"}
	db.Create(&dept)
	owner := models.User{Username: "owner1", Email: "owner1@example.com", Name: "Owner1", IsActive: true, Roles: datatypes.JSON(`["user"]`)}
	approver := models.User{Username: "admin1", Email: "admin1@example.com", Name: "Admin1", IsActive: true, Roles: datatypes.JSON(`["pipeline_admin"]`)}
	db.Create(&owner)
	db.Create(&approver)

	grp := models.ManagedGroup{ID: 1, Name: "infra", Path: "infra", FullPath: "tech/infra"}
	db.Create(&grp)

	now := time.Now().UTC()
	deptID := dept.ID
	repo := models.ManagedRepository{
		ID: 501, ManagedGroupID: 1, Name: "svc-alpha", OwnerID: owner.ID, DepartmentID: &deptID,
		BranchCount: 10, StaleUnmergedCount: 2, StaleMergedCount: 3, LastCommitTime: &now, IsActive: true,
	}
	db.Create(&repo)
	db.Create(&models.RepoComplianceReport{
		ManagedRepositoryID: 501, BaselineID: 1, Score: 85, Grade: "B", IsLatest: true,
		SnapshotDate: now.Format("2006-01-02"), AuditedAt: now,
	})

	approverID := approver.ID
	// 1) 将在 5 天后到期 -> 命中 7 天档期；提醒 owner 与 admin1
	ex := models.ComplianceExemption{
		ManagedRepositoryID: 501,
		CheckKey:            "mr_codecheck_enabled",
		Reason:              "历史原因暂缓",
		ApplicantID:         approver.ID,
		ApproverID:          &approverID,
		Status:              models.ExemptionStatusApproved,
		ExpiresAt:           now.Add(5 * 24 * time.Hour),
	}
	db.Create(&ex)

	svc := NewService(store.Governance, store.ManagedRepos, store.ManagedGroups, store.Users, store.CodeRepos, store.Approvals, nil, nil, &models.Config{}, http.DefaultClient)

	res1, err := svc.RunDailyHousekeeping(ctx)
	if err != nil {
		t.Fatalf("RunDailyHousekeeping failed: %v", err)
	}
	if res1.SnapshotsWritten < 3 {
		t.Fatalf("expected >=3 snapshots (global, department, managed_group), got %d", res1.SnapshotsWritten)
	}
	if res1.ExemptionsReminded != 2 {
		t.Fatalf("expected 2 reminders (owner + approver), got %d", res1.ExemptionsReminded)
	}

	// 同日同档期重跑必须严格幂等（0 新增提醒）
	res2, err := svc.RunDailyHousekeeping(ctx)
	if err != nil {
		t.Fatalf("second RunDailyHousekeeping failed: %v", err)
	}
	if res2.ExemptionsReminded != 0 {
		t.Fatalf("expected 0 reminders on idempotent rerun, got %d", res2.ExemptionsReminded)
	}

	// 模拟进入 2 天到期窗口（<=3天档期），应再次触发 3 天档期提醒
	rem3, err := svc.RunExemptionExpiryReminders(ctx, ex.ExpiresAt.Add(-48*time.Hour))
	if err != nil || rem3 != 2 {
		t.Fatalf("expected 2 reminders in 3-day tier, got %d err=%v", rem3, err)
	}

	// 若续期到 30 天后，当前时间不再提醒
	db.Model(&ex).Update("expires_at", now.Add(30*24*time.Hour))
	remAfterRenew, err := svc.RunExemptionExpiryReminders(ctx, now)
	if err != nil || remAfterRenew != 0 {
		t.Fatalf("expected 0 reminders after renewing to +30d, got %d err=%v", remAfterRenew, err)
	}
}
