package repo

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
)

type stubManagedRepoForNameCheck struct {
	repositories.ManagedRepoRepository
	repos []models.ManagedRepository
}

func (s *stubManagedRepoForNameCheck) FindByGroupAndName(_ context.Context, groupID uint, name string) (*models.ManagedRepository, error) {
	for i := range s.repos {
		if s.repos[i].ManagedGroupID == groupID && strings.EqualFold(s.repos[i].Name, name) {
			copied := s.repos[i]
			return &copied, nil
		}
	}
	return nil, repositories.ErrNotFound
}

func (s *stubManagedRepoForNameCheck) ListByName(_ context.Context, name string, limit int) ([]models.ManagedRepository, error) {
	var out []models.ManagedRepository
	for _, r := range s.repos {
		if strings.EqualFold(r.Name, name) {
			out = append(out, r)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

type stubApprovalRepoForNameCheck struct {
	repositories.ApprovalRepository
	active []models.ManagedRepoApproval
}

func (s *stubApprovalRepoForNameCheck) ListActiveByTypes(_ context.Context, appTypes []string) ([]models.ManagedRepoApproval, error) {
	if len(appTypes) == 0 {
		return s.active, nil
	}
	allowed := make(map[string]bool, len(appTypes))
	for _, t := range appTypes {
		allowed[t] = true
	}
	var out []models.ManagedRepoApproval
	for _, a := range s.active {
		if allowed[a.Type] {
			out = append(out, a)
		}
	}
	return out, nil
}

type stubGroupRepoForNameCheck struct {
	repositories.ManagedGroupRepository
	groups map[uint]models.ManagedGroup
}

func (s *stubGroupRepoForNameCheck) FindByID(_ context.Context, id uint) (*models.ManagedGroup, error) {
	g, ok := s.groups[id]
	if !ok {
		return nil, repositories.ErrNotFound
	}
	copied := g
	return &copied, nil
}

type stubUserDeptRepoForNameCheck struct {
	repositories.UserDeptRepository
}

func (s *stubUserDeptRepoForNameCheck) FindDepartmentByID(_ context.Context, id uint) (*models.Department, error) {
	return &models.Department{ID: id, Name: "研发部"}, nil
}

func (s *stubUserDeptRepoForNameCheck) FindUserByID(_ context.Context, id uint) (*models.User, error) {
	return &models.User{ID: id, Username: "u1", Name: "张三", IsActive: true}, nil
}

func TestApprovalService_CheckRepoNameAvailability_And_CreateConflict(t *testing.T) {
	t.Parallel()

	group1 := models.ManagedGroup{ID: 10, Name: "core", Path: "core", FullPath: "org/core"}
	group2 := models.ManagedGroup{ID: 20, Name: "tools", Path: "tools", FullPath: "org/tools"}

	managedStub := &stubManagedRepoForNameCheck{
		repos: []models.ManagedRepository{
			{ID: 101, ManagedGroupID: group1.ID, ManagedGroup: group1, Name: "Auth-Service", IsArchived: false},
			{ID: 102, ManagedGroupID: group1.ID, ManagedGroup: group1, Name: "legacy-repo", IsArchived: true},
			{ID: 201, ManagedGroupID: group2.ID, ManagedGroup: group2, Name: "shared-lib", IsArchived: false},
		},
	}
	approvalStub := &stubApprovalRepoForNameCheck{
		active: []models.ManagedRepoApproval{
			{ID: 55, Type: "repo_create", ManagedGroupID: group1.ID, RepoName: "pending-svc", Status: "pending"},
		},
	}
	groupStub := &stubGroupRepoForNameCheck{
		groups: map[uint]models.ManagedGroup{group1.ID: group1, group2.ID: group2},
	}

	svc := NewApprovalService(approvalStub, nil, &stubUserDeptRepoForNameCheck{}, groupStub, managedStub, nil, nil)
	ctx := context.Background()

	// 1. 同组存在活跃同名仓（大小写不敏感匹配）
	res1, err := svc.CheckRepoNameAvailability(ctx, group1.ID, " auth-service ")
	if err != nil {
		t.Fatalf("CheckRepoNameAvailability active failed: %v", err)
	}
	if !res1.ExistsInGroup || res1.ExistingRepo == nil || res1.ExistingRepo.ID != 101 || res1.ExistingRepo.IsArchived {
		t.Fatalf("unexpected active conflict result: %+v", res1)
	}

	// 2. 同组存在已归档同名仓
	res2, err := svc.CheckRepoNameAvailability(ctx, group1.ID, "legacy-repo")
	if err != nil {
		t.Fatalf("CheckRepoNameAvailability archived failed: %v", err)
	}
	if !res2.ExistsInGroup || res2.ExistingRepo == nil || !res2.ExistingRepo.IsArchived || res2.ExistingRepo.ID != 102 {
		t.Fatalf("unexpected archived conflict result: %+v", res2)
	}

	// 3. 其他组存在同名仓（非同组冲突）
	res3, err := svc.CheckRepoNameAvailability(ctx, group1.ID, "shared-lib")
	if err != nil {
		t.Fatalf("CheckRepoNameAvailability other group failed: %v", err)
	}
	if res3.ExistsInGroup || len(res3.OtherGroupMatches) != 1 || res3.OtherGroupMatches[0].ID != 201 {
		t.Fatalf("unexpected other group matches: %+v", res3)
	}

	// 4. 同组存在在途建仓审批单
	res4, err := svc.CheckRepoNameAvailability(ctx, group1.ID, "pending-svc")
	if err != nil {
		t.Fatalf("CheckRepoNameAvailability pending approval failed: %v", err)
	}
	if res4.ExistsInGroup || res4.PendingApprovalID == nil || *res4.PendingApprovalID != 55 {
		t.Fatalf("unexpected pending approval result: %+v", res4)
	}

	// 5. 空名称安全返回空结果
	resEmpty, err := svc.CheckRepoNameAvailability(ctx, group1.ID, "   ")
	if err != nil || resEmpty.ExistsInGroup || len(resEmpty.OtherGroupMatches) != 0 || resEmpty.PendingApprovalID != nil {
		t.Fatalf("unexpected empty name check result: %+v err=%v", resEmpty, err)
	}

	// 6. CreateApproval 遇到活跃同名仓返回 409、引导绑定/纳管及结构化 details
	deptID := uint(1)
	_, err = svc.CreateApproval(ctx, 1, CreateApprovalInput{
		Type:           "repo_create",
		ManagedGroupID: group1.ID,
		RepoName:       "auth-service",
		DepartmentID:   &deptID,
	})
	se, ok := svcerr.AsServiceError(err)
	if !ok || se.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 ServiceError for active duplicate repo, got %v", err)
	}
	if !strings.Contains(se.Error(), "绑定") || !strings.Contains(se.Error(), "纳管") {
		t.Fatalf("expected bind/onboard guidance in conflict message, got %q", se.Error())
	}
	if se.Details["existing_repo_id"] != uint(101) || se.Details["is_archived"] != false {
		t.Fatalf("unexpected conflict details: %+v", se.Details)
	}

	// 7. CreateApproval 遇到已归档同名仓返回 409 并提示恢复归档仓
	_, err = svc.CreateApproval(ctx, 1, CreateApprovalInput{
		Type:           "repo_create",
		ManagedGroupID: group1.ID,
		RepoName:       "LEGACY-REPO",
		DepartmentID:   &deptID,
	})
	seArch, ok := svcerr.AsServiceError(err)
	if !ok || seArch.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 ServiceError for archived duplicate repo, got %v", err)
	}
	if !strings.Contains(seArch.Error(), "恢复") || seArch.Details["is_archived"] != true || seArch.Details["existing_repo_id"] != uint(102) {
		t.Fatalf("unexpected archived conflict error/details: msg=%q details=%+v", seArch.Error(), seArch.Details)
	}
}
