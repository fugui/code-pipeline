package services

import (
	"context"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
)

func TestMergeGateCacheAndEngine(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "services_merge_gate")
	repo := repositories.NewGormCommitterRepository(db)
	cache := NewCommitterCache()
	engine := NewDefaultMergeGateEngine(cache)

	// 测试未加载缓存时 fail-close 降级
	passed, msg, interceptor := engine.Execute(context.Background(), MergeGateParams{
		ProjectID: 1,
		MRIid:     1,
		Username:  "a00010001",
	})
	if passed || interceptor != "committer_check" || msg == "" {
		t.Fatalf("expected fail-close when cache not loaded, got passed=%v interceptor=%q msg=%q", passed, interceptor, msg)
	}

	// 插入 active 与 deactive 两条 Committer 记录
	now := time.Now()
	if err := db.Create(&models.ManagedCommitter{
		Account:     "a00010001",
		AppointedAt: now,
		Status:      "active",
		Role:        "Committer",
	}).Error; err != nil {
		t.Fatalf("create active committer failed: %v", err)
	}
	if err := db.Create(&models.ManagedCommitter{
		Account:     "b00010002",
		AppointedAt: now,
		Status:      "deactive",
		Role:        "Committer",
	}).Error; err != nil {
		t.Fatalf("create deactive committer failed: %v", err)
	}

	if err := cache.Refresh(context.Background(), repo); err != nil {
		t.Fatalf("Refresh committer cache failed: %v", err)
	}

	if !cache.IsActive("a00010001") {
		t.Fatalf("expected a00010001 to be active in cache")
	}
	if cache.IsActive("b00010002") {
		t.Fatalf("expected deactive committer b00010002 not to be active in cache")
	}

	passed, msg, interceptor = engine.Execute(context.Background(), MergeGateParams{
		ProjectID: 100,
		MRIid:     12,
		Username:  "a00010001",
	})
	if !passed || msg != "" || interceptor != "" {
		t.Fatalf("expected active committer to pass, got passed=%v msg=%q interceptor=%q", passed, msg, interceptor)
	}

	passed, _, interceptor = engine.Execute(context.Background(), MergeGateParams{
		ProjectID: 100,
		MRIid:     12,
		Username:  "b00010002",
	})
	if passed || interceptor != "committer_check" {
		t.Fatalf("expected deactive committer to be rejected, got passed=%v interceptor=%q", passed, interceptor)
	}
}
