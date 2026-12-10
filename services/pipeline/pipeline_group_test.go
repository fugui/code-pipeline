package pipeline

import (
	"context"
	"fmt"
	"testing"
	"time"

	"code-pipeline/internal/testutil"
	"code-pipeline/models"
	"code-pipeline/repositories"
)

func TestSelectPipelineInGroup_LoadBalancing(t *testing.T) {
	db := testutil.SetupIsolatedTestDB(t, "services_pipeline_group")
	store := repositories.NewStore(db)
	svc := NewPipelineService(store.Pipelines, store, nil, &models.Config{})

	groupKey := fmt.Sprintf("test-group-%d", time.Now().UnixNano())
	group := models.PipelineGroup{
		GroupKey: groupKey,
		Name:     "单元测试负载均衡组",
		Type:     "MR",
		IsActive: true,
	}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("创建测试流水线组失败: %v", err)
	}

	p1 := models.Pipeline{
		PipelineID: fmt.Sprintf("pipe-node-1-%d", time.Now().UnixNano()),
		Name:       "Node-1",
		Type:       "MR",
		GroupID:    &group.ID,
		Status:     "active",
	}
	p2 := models.Pipeline{
		PipelineID: fmt.Sprintf("pipe-node-2-%d", time.Now().UnixNano()),
		Name:       "Node-2",
		Type:       "MR",
		GroupID:    &group.ID,
		Status:     "active",
	}
	p3 := models.Pipeline{
		PipelineID: fmt.Sprintf("pipe-node-3-%d", time.Now().UnixNano()),
		Name:       "Node-3",
		Type:       "MR",
		GroupID:    &group.ID,
		Status:     "active",
	}
	db.Create(&p1)
	db.Create(&p2)
	db.Create(&p3)

	ctx := context.Background()

	selected1, err := svc.SelectPipelineInGroup(ctx, group.ID)
	if err != nil {
		t.Fatalf("首次调度失败: %v", err)
	}
	if selected1.ID != p1.ID {
		t.Fatalf("预期选择 Node-1, 实际选择了: %s (ID: %d)", selected1.Name, selected1.ID)
	}

	scheme1 := models.ExecutionScheme{
		Name:            "scheme-1",
		RepositoryID:    1,
		LocalPipelineID: p1.ID,
		Branch:          "master",
	}
	db.Create(&scheme1)

	selected2, err := svc.SelectPipelineInGroup(ctx, group.ID)
	if err != nil {
		t.Fatalf("第二次调度失败: %v", err)
	}
	if selected2.ID != p2.ID {
		t.Fatalf("预期选择 Node-2, 实际选择了: %s (ID: %d)", selected2.Name, selected2.ID)
	}

	scheme2 := models.ExecutionScheme{Name: "scheme-2", RepositoryID: 1, LocalPipelineID: p2.ID, Branch: "master"}
	scheme3 := models.ExecutionScheme{Name: "scheme-3", RepositoryID: 1, LocalPipelineID: p2.ID, Branch: "develop"}
	db.Create(&scheme2)
	db.Create(&scheme3)

	selected3, err := svc.SelectPipelineInGroup(ctx, group.ID)
	if err != nil {
		t.Fatalf("第三次调度失败: %v", err)
	}
	if selected3.ID != p3.ID {
		t.Fatalf("预期选择 Node-3, 实际选择了: %s (ID: %d)", selected3.Name, selected3.ID)
	}

	scheme4 := models.ExecutionScheme{Name: "scheme-4", RepositoryID: 1, LocalPipelineID: p3.ID, Branch: "master"}
	db.Create(&scheme4)

	selected4, err := svc.SelectPipelineInGroup(ctx, group.ID)
	if err != nil {
		t.Fatalf("第四次调度失败: %v", err)
	}
	if selected4.ID != p1.ID {
		t.Fatalf("预期选择 Node-1, 实际选择了: %s (ID: %d)", selected4.Name, selected4.ID)
	}
}
