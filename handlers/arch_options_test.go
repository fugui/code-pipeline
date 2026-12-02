package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"code-common/backend/testdb"
	"code-pipeline/database"
	"code-pipeline/models"

	"github.com/gin-gonic/gin"
)

func TestArchOptionsAndCascadeRepoFiltering(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testdb.SetupIsolatedDB(t, "pipeline_arch_options",
		&models.User{},
		&models.Department{},
		&models.Subsystem{},
		&models.ManagedGroup{},
		&models.PipelineGroup{},
		&models.Pipeline{},
		&models.Repository{},
		&models.ExecutionScheme{},
		&models.ManagedRepository{},
	)
	if db == nil {
		return
	}
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()

	prodA := models.Subsystem{Identifier: "PRODUCT_A", NameCn: "产品 A", NameEn: "Product A", Type: "product"}
	prodB := models.Subsystem{Identifier: "PRODUCT_B", NameCn: "产品 B", NameEn: "Product B", Type: "product"}
	if err := db.Create(&prodA).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&prodB).Error; err != nil {
		t.Fatal(err)
	}

	subA := models.Subsystem{Identifier: "gateway", NameCn: "网关", NameEn: "Gateway", Type: "subsystem", ParentID: &prodA.ID}
	subB := models.Subsystem{Identifier: "gateway", NameCn: "网关", NameEn: "Gateway", Type: "subsystem", ParentID: &prodB.ID}
	if err := db.Create(&subA).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&subB).Error; err != nil {
		t.Fatal(err)
	}

	grp := models.ManagedGroup{ID: 1001, Name: "root", Path: "root", FullPath: "root"}
	if err := db.Create(&grp).Error; err != nil {
		t.Fatal(err)
	}
	owner := models.User{Username: "pipe_owner", Email: "pipe_owner@test.com", Name: "Owner"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}

	repoA := models.Repository{Name: "repo-a", URL: "http://example.com/a.git", OwnerID: owner.ID, SubsystemID: &subA.ID, ServiceGroup: "gateway", IsActive: true}
	repoB := models.Repository{Name: "repo-b", URL: "http://example.com/b.git", OwnerID: owner.ID, SubsystemID: &subB.ID, ServiceGroup: "gateway", IsActive: true}
	if err := db.Create(&repoA).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&repoB).Error; err != nil {
		t.Fatal(err)
	}

	mRepoA := models.ManagedRepository{ID: 2001, ManagedGroupID: grp.ID, Name: "mrepo-a", SSHURL: "git@example.com:a/mrepo.git", OwnerID: owner.ID, SubsystemID: &subA.ID}
	mRepoB := models.ManagedRepository{ID: 2002, ManagedGroupID: grp.ID, Name: "mrepo-b", SSHURL: "git@example.com:b/mrepo.git", OwnerID: owner.ID, SubsystemID: &subB.ID}
	if err := db.Create(&mRepoA).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&mRepoB).Error; err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	r.GET("/api/system-options", GetSystemOptions)
	r.GET("/api/repos/filter-options", GetRepoFilterOptions)
	r.GET("/api/repos", GetRepos)
	r.GET("/api/managed-repos", GetManagedRepos)

	// 1. 验证 GetSystemOptions 严禁将 product 混入 subsystems
	wSys := httptest.NewRecorder()
	r.ServeHTTP(wSys, httptest.NewRequest(http.MethodGet, "/api/system-options", nil))
	if wSys.Code != http.StatusOK {
		t.Fatalf("system-options 状态码异常: %d", wSys.Code)
	}
	var sysResp struct {
		Products []struct {
			ID   uint
			Name string
		} `json:"products"`
		Subsystems []struct {
			ID         uint   `json:"id"`
			ParentID   *uint  `json:"parent_id"`
			Identifier string `json:"identifier"`
		} `json:"subsystems"`
	}
	if err := json.Unmarshal(wSys.Body.Bytes(), &sysResp); err != nil {
		t.Fatal(err)
	}
	if len(sysResp.Products) != 2 {
		t.Fatalf("期望 2 个产品，实际 %d", len(sysResp.Products))
	}
	if len(sysResp.Subsystems) != 2 {
		t.Fatalf("期望 2 个子系统（不得包含 product），实际 %d", len(sysResp.Subsystems))
	}
	for _, sub := range sysResp.Subsystems {
		if sub.ID == prodA.ID || sub.ID == prodB.ID {
			t.Fatalf("子系统列表中不应包含产品节点 ID=%d", sub.ID)
		}
		if sub.ParentID == nil {
			t.Fatalf("子系统 ID=%d 缺少 parent_id", sub.ID)
		}
	}

	// 2. 验证 GetRepoFilterOptions 返回 products & subsystems
	wFilter := httptest.NewRecorder()
	r.ServeHTTP(wFilter, httptest.NewRequest(http.MethodGet, "/api/repos/filter-options", nil))
	if wFilter.Code != http.StatusOK {
		t.Fatalf("repos filter-options 状态码异常: %d", wFilter.Code)
	}
	var filterResp struct {
		Products   []map[string]interface{} `json:"products"`
		Subsystems []map[string]interface{} `json:"subsystems"`
	}
	if err := json.Unmarshal(wFilter.Body.Bytes(), &filterResp); err != nil {
		t.Fatal(err)
	}
	if len(filterResp.Products) != 2 || len(filterResp.Subsystems) != 2 {
		t.Fatalf("repos/filter-options 期望 2 产品与 2 子系统，实际 %d / %d", len(filterResp.Products), len(filterResp.Subsystems))
	}

	// 3. 验证 GetRepos 按 product_id 与 subsystem_id 隔离同名子系统
	wRepoA := httptest.NewRecorder()
	r.ServeHTTP(wRepoA, httptest.NewRequest(http.MethodGet, "/api/repos?product_id="+strconv.FormatUint(uint64(prodA.ID), 10), nil))
	if wRepoA.Code != http.StatusOK {
		t.Fatalf("GetRepos 状态码异常: %d", wRepoA.Code)
	}
	var repoList struct {
		Items []models.Repository `json:"items"`
		Total int64               `json:"total"`
	}
	if err := json.Unmarshal(wRepoA.Body.Bytes(), &repoList); err != nil {
		t.Fatal(err)
	}
	if repoList.Total != 1 || repoList.Items[0].ID != repoA.ID {
		t.Fatalf("按 product_id=%d 筛选应仅返回 repoA(%d)，实际 total=%d", prodA.ID, repoA.ID, repoList.Total)
	}

	// 4. 验证 GetManagedRepos 按 subsystem_id 过滤
	wMRepoB := httptest.NewRecorder()
	r.ServeHTTP(wMRepoB, httptest.NewRequest(http.MethodGet, "/api/managed-repos?subsystem_id="+strconv.FormatUint(uint64(subB.ID), 10), nil))
	if wMRepoB.Code != http.StatusOK {
		t.Fatalf("GetManagedRepos 状态码异常: %d", wMRepoB.Code)
	}
	var mList []models.ManagedRepository
	if err := json.Unmarshal(wMRepoB.Body.Bytes(), &mList); err != nil {
		t.Fatal(err)
	}
	if len(mList) != 1 || mList[0].ID != mRepoB.ID || mList[0].Subsystem == nil || mList[0].Subsystem.Parent == nil {
		t.Fatalf("按 subsystem_id=%d 筛选被管仓结果异常: %+v", subB.ID, mList)
	}
}
