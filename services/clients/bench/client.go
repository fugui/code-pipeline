package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	"code-pipeline/utils"

	"gorm.io/gorm"
)

const (
	benchSyncBatchLimit     = 200
	benchDeptSyncBatchLimit = 20
	benchDeptSyncMinTimeout = 60 * time.Second
)

// BenchExistingArchBind 表示绑定既有架构节点入参。
type BenchExistingArchBind struct {
	ElementID    uint   `json:"element_id"`
	Subdirectory string `json:"subdirectory,omitempty"`
}

// BenchArchBindingInput 表示推送至 code-bench 时附带的架构绑定指令（仅支持已有节点）。
type BenchArchBindingInput struct {
	Mode     string                  `json:"mode"` // "existing"
	Bindings []BenchExistingArchBind `json:"bindings,omitempty"`
}

// BenchSyncItem 对应 code-bench POST /api/repos/sync-from-managed 的单条请求结构。
// CloneToken 为 code-pipeline 以操作者身份换发的 30 分钟仓级 CI token（code-bench 克隆专用，
// 短时效且仓库级隔离；为空时 code-bench 沿用既有克隆凭证）。
type BenchSyncItem struct {
	ProjectID        string                 `json:"project_id"`
	Name             string                 `json:"name"`
	URL              string                 `json:"url"`
	HTTPURL          string                 `json:"http_url"`
	Branch           *string                `json:"branch"`
	OwnerID          *uint                  `json:"owner_id"`
	DepartmentID     *uint                  `json:"department_id"`
	SubsystemID      *uint                  `json:"subsystem_id"`
	RelatedMembers   *[]string              `json:"related_members"`
	ManagedGroupPath *string                `json:"managed_group_path"`
	IsArchived       *bool                  `json:"is_archived"`
	IsActive         *bool                  `json:"is_active"`
	ArchBinding      *BenchArchBindingInput `json:"arch_binding,omitempty"`
	CloneToken       string                 `json:"clone_token,omitempty"`
}

// BenchSyncResult 对应 code-bench 单条代码仓同步返回。
type BenchSyncResult struct {
	ProjectID           string `json:"project_id"`
	BenchRepoID         uint   `json:"bench_repo_id,omitempty"`
	Action              string `json:"action"` // "created" | "updated" | "conflict" | "error"
	Error               string `json:"error,omitempty"`
	BoundArchElementIDs []uint `json:"bound_arch_element_ids,omitempty"`
}

// BenchSyncResponse 对应 code-bench 同步响应体。
type BenchSyncResponse struct {
	Results []BenchSyncResult `json:"results"`
}

// BenchDeactivateResult 对应 code-bench 取消纳管软停用返回。
type BenchDeactivateResult struct {
	ProjectID         string `json:"project_id"`
	BenchRepoID       uint   `json:"bench_repo_id,omitempty"`
	AffectedArchCount int64  `json:"affected_arch_count"`
	Action            string `json:"action"` // "deactivated" | "not_found" | "error"
	Error             string `json:"error,omitempty"`
}

// BenchUserDeptSyncRequest 对应 code-bench POST /api/users/sync-departments 请求体。
type BenchUserDeptSyncRequest struct {
	UserIDs         []uint `json:"user_ids"`
	Force           bool   `json:"force"`
	StaleAfterHours int    `json:"stale_after_hours"`
}

// BenchUserDeptSyncItemResult 对应单用户部门同步结果。
type BenchUserDeptSyncItemResult struct {
	UserID        uint   `json:"user_id"`
	Synced        bool   `json:"synced"`
	Skipped       bool   `json:"skipped,omitempty"`
	SkippedReason string `json:"skipped_reason,omitempty"`
	DepartmentID  *uint  `json:"department_id,omitempty"`
	NewDeptPath   string `json:"new_dept_path,omitempty"`
	Error         string `json:"error,omitempty"`
}

// BenchUserDeptSyncResponse 对应 code-bench 批量部门同步聚合响应。
type BenchUserDeptSyncResponse struct {
	Enabled bool                          `json:"enabled"`
	Total   int                           `json:"total"`
	Synced  int                           `json:"synced"`
	Skipped int                           `json:"skipped"`
	Failed  int                           `json:"failed"`
	Results []BenchUserDeptSyncItemResult `json:"results,omitempty"`
}

// BenchSyncStore 抽象 BenchSync 所需的本地仓读取与状态写回操作，避免客户端依赖全局 DB。
type BenchSyncStore interface {
	LoadManagedReposByIDs(repoIDs []uint) ([]models.ManagedRepository, error)
	FindGroupFullPaths(groupIDs []uint) (map[uint]string, error)
	MarkReposSyncFailed(repoIDs []uint, errMsg string)
	WritebackSyncResults(results []BenchSyncResult)
}

// GormBenchSyncStore 为 BenchSyncStore 的 GORM 实现（注入 *gorm.DB）。
type GormBenchSyncStore struct {
	db *gorm.DB
}

// NewGormBenchSyncStore 构造基于注入 *gorm.DB 的 BenchSyncStore。
func NewGormBenchSyncStore(db *gorm.DB) *GormBenchSyncStore {
	return &GormBenchSyncStore{db: db}
}

func (s *GormBenchSyncStore) LoadManagedReposByIDs(repoIDs []uint) ([]models.ManagedRepository, error) {
	if s.db == nil || len(repoIDs) == 0 {
		return nil, nil
	}
	var repos []models.ManagedRepository
	if err := s.db.Preload("ManagedGroup").Where("id IN ?", repoIDs).Find(&repos).Error; err != nil {
		return nil, fmt.Errorf("failed to load managed repos for bench sync: %w", err)
	}
	return repos, nil
}

func (s *GormBenchSyncStore) FindGroupFullPaths(groupIDs []uint) (map[uint]string, error) {
	out := make(map[uint]string)
	if s.db == nil || len(groupIDs) == 0 {
		return out, nil
	}
	var groups []models.ManagedGroup
	if err := s.db.Select("id, full_path").Where("id IN ?", groupIDs).Find(&groups).Error; err != nil {
		return nil, err
	}
	for _, g := range groups {
		out[g.ID] = g.FullPath
	}
	return out, nil
}

func (s *GormBenchSyncStore) MarkReposSyncFailed(repoIDs []uint, errMsg string) {
	if s.db == nil || len(repoIDs) == 0 {
		return
	}
	if err := s.db.Model(&models.ManagedRepository{}).
		Where("id IN ?", repoIDs).
		Updates(map[string]interface{}{
			"bench_sync_status": "failed",
			"bench_sync_error":  errMsg,
		}).Error; err != nil {
		log.Printf("[BenchSync] Warning: failed marking repos %v as failed: %v", repoIDs, err)
	}
}

func (s *GormBenchSyncStore) WritebackSyncResults(results []BenchSyncResult) {
	if s.db == nil || len(results) == 0 {
		return
	}
	now := time.Now()
	for _, r := range results {
		repoID, err := strconv.ParseUint(strings.TrimSpace(r.ProjectID), 10, 64)
		if err != nil || repoID == 0 {
			continue
		}
		if r.Action == "created" || r.Action == "updated" {
			if dbErr := s.db.Model(&models.ManagedRepository{}).
				Where("id = ?", uint(repoID)).
				Updates(map[string]interface{}{
					"bench_sync_status": "synced",
					"bench_sync_error":  "",
					"bench_synced_at":   &now,
				}).Error; dbErr != nil {
				log.Printf("[BenchSync] Warning: failed writing synced status for repo %d: %v", repoID, dbErr)
			}
		} else {
			errMsg := r.Error
			if errMsg == "" {
				errMsg = "sync action: " + r.Action
			}
			if dbErr := s.db.Model(&models.ManagedRepository{}).
				Where("id = ?", uint(repoID)).
				Updates(map[string]interface{}{
					"bench_sync_status": "failed",
					"bench_sync_error":  errMsg,
				}).Error; dbErr != nil {
				log.Printf("[BenchSync] Warning: failed writing failed status for repo %d: %v", repoID, dbErr)
			}
		}
	}
}

// BenchSyncClient 定义向 code-bench 单向同步与下线的客户端接口。
type BenchSyncClient interface {
	SyncManagedRepoIDsToBench(ctx context.Context, repoIDs []uint, callerToken string) ([]BenchSyncResult, error)
	SyncManagedReposToBench(ctx context.Context, repos []models.ManagedRepository, callerToken string) ([]BenchSyncResult, error)
	SyncManagedRepoWithArchToBench(ctx context.Context, repoID uint, archBinding *BenchArchBindingInput, actorUserID uint) (*BenchSyncResult, error)
	DeactivateManagedRepoProjectIDsInBench(ctx context.Context, projectIDs []string, reason string, callerToken string) ([]BenchDeactivateResult, error)
	DeactivateManagedReposInBench(ctx context.Context, projectIDs []string, benchRepoIDs map[string]uint, reason string, callerToken string) ([]BenchDeactivateResult, error)
	SyncUserDepartmentsInBench(ctx context.Context, userIDs []uint, staleAfterHours int) (*BenchUserDeptSyncResponse, error)
}

// CloneTokenIssuer 以指定用户身份为仓库换发短期克隆 CI token 的回调契约（见 OAuthTokenManager.CreateCIToken）。
// 返回错误或为 nil 时，同步项不携带 clone_token（code-bench 回落既有克隆凭证）。
type CloneTokenIssuer func(ctx context.Context, userID uint, projectID string) (string, error)

// HTTPBenchSyncClient 为 BenchSyncClient 的 HTTP 实现。
type HTTPBenchSyncClient struct {
	cfg              models.BenchSyncConfig
	authCfg          models.AuthConfig
	store            BenchSyncStore
	httpClient       *http.Client
	cloneTokenIssuer CloneTokenIssuer
}

// NewBenchSyncClient 构造注入配置、认证配置、Store 与 *http.Client 的 BenchSync 客户端。
func NewBenchSyncClient(cfg models.BenchSyncConfig, authCfg models.AuthConfig, store BenchSyncStore, httpClient *http.Client) *HTTPBenchSyncClient {
	return &HTTPBenchSyncClient{
		cfg:        cfg,
		authCfg:    authCfg,
		store:      store,
		httpClient: httpClient,
	}
}

// SyncManagedRepoIDsToBench 根据仓库 ID 列表加载最新记录并推送至 code-bench。
func (c *HTTPBenchSyncClient) SyncManagedRepoIDsToBench(ctx context.Context, repoIDs []uint, callerToken string) ([]BenchSyncResult, error) {
	if len(repoIDs) == 0 || c.store == nil {
		return nil, nil
	}
	repos, err := c.store.LoadManagedReposByIDs(repoIDs)
	if err != nil {
		return nil, err
	}
	return c.SyncManagedReposToBench(ctx, repos, callerToken)
}

// SyncManagedReposToBench 将被管代码仓单向推送至 code-bench（支持人工透传与内部服务 JWT 双模鉴权）。
func (c *HTTPBenchSyncClient) SyncManagedReposToBench(ctx context.Context, repos []models.ManagedRepository, callerToken string) ([]BenchSyncResult, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/")
	if baseURL == "" || len(repos) == 0 {
		return nil, nil
	}

	groupPathMap := c.resolveManagedGroupPaths(repos)
	allResults := make([]BenchSyncResult, 0, len(repos))

	for start := 0; start < len(repos); start += benchSyncBatchLimit {
		end := start + benchSyncBatchLimit
		if end > len(repos) {
			end = len(repos)
		}
		chunk := repos[start:end]

		items := make([]BenchSyncItem, 0, len(chunk))
		chunkIDs := make([]uint, 0, len(chunk))
		for _, r := range chunk {
			chunkIDs = append(chunkIDs, r.ID)
			items = append(items, buildBenchSyncItem(r, groupPathMap[r.ManagedGroupID]))
		}

		reqBody := struct {
			Items []BenchSyncItem `json:"items"`
		}{Items: items}

		var resp BenchSyncResponse
		if err := c.doBenchSyncRequest(ctx, baseURL+"/api/repos/sync-from-managed", reqBody, callerToken, &resp); err != nil {
			if c.store != nil {
				c.store.MarkReposSyncFailed(chunkIDs, err.Error())
			}
			return allResults, err
		}

		if c.store != nil {
			c.store.WritebackSyncResults(resp.Results)
		}
		allResults = append(allResults, resp.Results...)
	}

	return allResults, nil
}

// SetCloneTokenIssuer 注入用户级 CI token 换发钩子（nil 安全，仅用于 OAuth 功能启用后装配）。
func (c *HTTPBenchSyncClient) SetCloneTokenIssuer(issuer CloneTokenIssuer) {
	c.cloneTokenIssuer = issuer
}

// resolveCloneToken 以操作者身份换发 30 分钟仓级 CI token；失败仅告警不阻断同步。
func (c *HTTPBenchSyncClient) resolveCloneToken(ctx context.Context, userID uint, projectID string) string {
	if c.cloneTokenIssuer == nil || userID == 0 || strings.TrimSpace(projectID) == "" {
		return ""
	}
	token, err := c.cloneTokenIssuer(ctx, userID, projectID)
	if err != nil || strings.TrimSpace(token) == "" {
		log.Printf("[BenchSync] Warning: resolve clone CI token for user %d repo %s failed: %v (fallback to bench default credentials)", userID, projectID, err)
		return ""
	}
	return token
}

// SyncManagedRepoWithArchToBench 使用内部服务 JWT 将代码仓与架构绑定指令原子同步至 code-bench。
// actorUserID 用于以操作者身份换发短期克隆 CI token（0 表示系统触发，不携带）。
func (c *HTTPBenchSyncClient) SyncManagedRepoWithArchToBench(ctx context.Context, repoID uint, archBinding *BenchArchBindingInput, actorUserID uint) (*BenchSyncResult, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/")
	if baseURL == "" {
		if c.store != nil {
			c.store.MarkReposSyncFailed([]uint{repoID}, "bench_sync.base_url 未配置")
		}
		return nil, fmt.Errorf("bench_sync.base_url 未配置，无法同步台账与绑定架构元素")
	}
	if c.store == nil {
		return nil, fmt.Errorf("bench sync store is not initialized")
	}

	repos, err := c.store.LoadManagedReposByIDs([]uint{repoID})
	if err != nil {
		return nil, err
	}
	if len(repos) == 0 {
		return nil, fmt.Errorf("managed repository %d not found for bench sync", repoID)
	}

	groupPathMap := c.resolveManagedGroupPaths(repos)
	item := buildBenchSyncItem(repos[0], groupPathMap[repos[0].ManagedGroupID])
	item.ArchBinding = archBinding
	item.CloneToken = c.resolveCloneToken(ctx, actorUserID, item.ProjectID)

	reqBody := struct {
		Items []BenchSyncItem `json:"items"`
	}{Items: []BenchSyncItem{item}}

	var resp BenchSyncResponse
	// 传空 callerToken 强制签发具备 pipeline_admin 的内部服务 JWT，避免非管理员审核人触发 code-bench 403
	if err := c.doBenchSyncRequest(ctx, baseURL+"/api/repos/sync-from-managed", reqBody, "", &resp); err != nil {
		c.store.MarkReposSyncFailed([]uint{repoID}, err.Error())
		return nil, err
	}
	c.store.WritebackSyncResults(resp.Results)

	if len(resp.Results) == 0 {
		errMsg := "code-bench 未返回同步结果"
		c.store.MarkReposSyncFailed([]uint{repoID}, errMsg)
		return nil, fmt.Errorf("%s", errMsg)
	}
	res := resp.Results[0]
	if res.Action != "created" && res.Action != "updated" {
		errMsg := res.Error
		if errMsg == "" {
			errMsg = fmt.Sprintf("同步状态异常 (%s)", res.Action)
		}
		return &res, fmt.Errorf("%s", errMsg)
	}
	return &res, nil
}

// DeactivateManagedRepoProjectIDsInBench 通知 code-bench 对取消纳管或已删除的代码仓执行软停用。
func (c *HTTPBenchSyncClient) DeactivateManagedRepoProjectIDsInBench(ctx context.Context, projectIDs []string, reason string, callerToken string) ([]BenchDeactivateResult, error) {
	return c.DeactivateManagedReposInBench(ctx, projectIDs, nil, reason, callerToken)
}

// DeactivateManagedReposInBench 通知 code-bench 软停用代码仓，并支持对未回填 project_id 的存量仓按 benchRepoIDs 兜底匹配。
func (c *HTTPBenchSyncClient) DeactivateManagedReposInBench(ctx context.Context, projectIDs []string, benchRepoIDs map[string]uint, reason string, callerToken string) ([]BenchDeactivateResult, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/")
	if baseURL == "" || len(projectIDs) == 0 {
		return nil, nil
	}

	cleaned := make([]string, 0, len(projectIDs))
	for _, id := range projectIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	if len(cleaned) == 0 {
		return nil, nil
	}

	allResults := make([]BenchDeactivateResult, 0, len(cleaned))
	for start := 0; start < len(cleaned); start += benchSyncBatchLimit {
		end := start + benchSyncBatchLimit
		if end > len(cleaned) {
			end = len(cleaned)
		}
		chunk := cleaned[start:end]
		var chunkBenchIDs map[string]uint
		if len(benchRepoIDs) > 0 {
			for _, pid := range chunk {
				if bid, ok := benchRepoIDs[pid]; ok && bid > 0 {
					if chunkBenchIDs == nil {
						chunkBenchIDs = make(map[string]uint)
					}
					chunkBenchIDs[pid] = bid
				}
			}
		}
		reqBody := struct {
			ProjectIDs   []string        `json:"project_ids"`
			BenchRepoIDs map[string]uint `json:"bench_repo_ids,omitempty"`
			Reason       string          `json:"reason"`
		}{
			ProjectIDs:   chunk,
			BenchRepoIDs: chunkBenchIDs,
			Reason:       reason,
		}
		var resp struct {
			Results []BenchDeactivateResult `json:"results"`
		}
		if err := c.doBenchSyncRequest(ctx, baseURL+"/api/repos/deactivate-from-managed", reqBody, callerToken, &resp); err != nil {
			return allResults, err
		}
		allResults = append(allResults, resp.Results...)
	}

	return allResults, nil
}

// SyncUserDepartmentsInBench 分批通知 code-bench 触发指定用户的 iData 部门同步（使用内部服务 JWT）。
func (c *HTTPBenchSyncClient) SyncUserDepartmentsInBench(ctx context.Context, userIDs []uint, staleAfterHours int) (*BenchUserDeptSyncResponse, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/")
	if baseURL == "" || len(userIDs) == 0 {
		return &BenchUserDeptSyncResponse{Enabled: false}, nil
	}

	uniqueIDs := make([]uint, 0, len(userIDs))
	seen := make(map[uint]struct{}, len(userIDs))
	for _, id := range userIDs {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return &BenchUserDeptSyncResponse{Enabled: false}, nil
	}

	agg := &BenchUserDeptSyncResponse{
		Enabled: true,
		Total:   len(uniqueIDs),
		Results: make([]BenchUserDeptSyncItemResult, 0, len(uniqueIDs)),
	}

	for start := 0; start < len(uniqueIDs); start += benchDeptSyncBatchLimit {
		end := start + benchDeptSyncBatchLimit
		if end > len(uniqueIDs) {
			end = len(uniqueIDs)
		}
		reqBody := BenchUserDeptSyncRequest{
			UserIDs:         uniqueIDs[start:end],
			StaleAfterHours: staleAfterHours,
		}
		var batchResp BenchUserDeptSyncResponse
		if err := c.doBenchSyncRequestWithMinTimeout(ctx, baseURL+"/api/users/sync-departments", reqBody, "", benchDeptSyncMinTimeout, &batchResp); err != nil {
			return agg, err
		}
		if !batchResp.Enabled {
			return &BenchUserDeptSyncResponse{
				Enabled: false,
				Total:   len(uniqueIDs),
				Skipped: len(uniqueIDs),
			}, nil
		}
		agg.Synced += batchResp.Synced
		agg.Skipped += batchResp.Skipped
		agg.Failed += batchResp.Failed
		agg.Results = append(agg.Results, batchResp.Results...)
	}

	return agg, nil
}

func (c *HTTPBenchSyncClient) resolveManagedGroupPaths(repos []models.ManagedRepository) map[uint]string {
	out := make(map[uint]string, len(repos))
	var missingIDs []uint
	seen := make(map[uint]bool)

	for _, r := range repos {
		if r.ManagedGroup.FullPath != "" {
			out[r.ManagedGroupID] = r.ManagedGroup.FullPath
			continue
		}
		if r.ManagedGroupID > 0 && !seen[r.ManagedGroupID] {
			seen[r.ManagedGroupID] = true
			missingIDs = append(missingIDs, r.ManagedGroupID)
		}
	}

	if len(missingIDs) > 0 && c.store != nil {
		loaded, err := c.store.FindGroupFullPaths(missingIDs)
		if err != nil {
			log.Printf("[BenchSync] Warning: failed resolving group paths for %v: %v", missingIDs, err)
		} else {
			for k, v := range loaded {
				out[k] = v
			}
		}
	}
	return out
}

func buildBenchSyncItem(r models.ManagedRepository, groupPath string) BenchSyncItem {
	branch := strings.TrimSpace(r.DefaultBranch)
	if branch == "" {
		branch = "master"
	}

	var deptID uint
	if r.DepartmentID != nil && *r.DepartmentID > 0 {
		deptID = *r.DepartmentID
	}
	var subID uint
	if r.SubsystemID != nil && *r.SubsystemID > 0 {
		subID = *r.SubsystemID
	}

	var ownerPtr *uint
	if r.OwnerID > 0 {
		o := r.OwnerID
		ownerPtr = &o
	}

	members := make([]string, 0)
	if len(r.RelatedMembers) > 0 && string(r.RelatedMembers) != "null" {
		if err := json.Unmarshal(r.RelatedMembers, &members); err != nil {
			members = make([]string, 0)
		}
	}

	isArchived := r.IsArchived
	isActive := !r.IsArchived && r.IsActive
	gp := strings.TrimSpace(groupPath)

	return BenchSyncItem{
		ProjectID:        strconv.FormatUint(uint64(r.ID), 10),
		Name:             r.Name,
		URL:              r.SSHURL,
		HTTPURL:          r.HTTPURL,
		Branch:           &branch,
		OwnerID:          ownerPtr,
		DepartmentID:     &deptID,
		SubsystemID:      &subID,
		RelatedMembers:   &members,
		ManagedGroupPath: &gp,
		IsArchived:       &isArchived,
		IsActive:         &isActive,
	}
}

func (c *HTTPBenchSyncClient) resolveBenchSyncBearerToken(callerToken string) (string, error) {
	trimmed := strings.TrimSpace(callerToken)
	if trimmed != "" {
		return strings.TrimPrefix(trimmed, "Bearer "), nil
	}

	sysUserID := c.authCfg.SystemUserID
	if sysUserID == 0 {
		sysUserID = 1
	}
	tok, err := commonAuth.GenerateToken(
		sysUserID,
		"pipeline-sync",
		"",
		"Pipeline Sync",
		false,
		[]string{commonAuth.RolePipelineAdmin},
		c.authCfg.JWTSecret,
		2*time.Minute,
	)
	if err != nil {
		return "", fmt.Errorf("failed to sign internal bench sync JWT: %w", err)
	}
	return tok, nil
}

func (c *HTTPBenchSyncClient) doBenchSyncRequest(ctx context.Context, targetURL string, payload interface{}, callerToken string, out interface{}) error {
	return c.doBenchSyncRequestWithMinTimeout(ctx, targetURL, payload, callerToken, 0, out)
}

func (c *HTTPBenchSyncClient) doBenchSyncRequestWithMinTimeout(ctx context.Context, targetURL string, payload interface{}, callerToken string, minTimeout time.Duration, out interface{}) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal bench sync payload: %w", err)
	}

	token, err := c.resolveBenchSyncBearerToken(callerToken)
	if err != nil {
		return err
	}

	timeout := c.cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if minTimeout > timeout {
		timeout = minTimeout
	}
	maxRetries := c.cfg.RetryCount
	if maxRetries < 0 {
		maxRetries = 0
	}

	client := c.httpClient
	if client == nil {
		client = utils.NewInsecureHTTPClient(timeout)
	}
	backoffs := []time.Duration{100 * time.Millisecond, 300 * time.Millisecond}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			waitDur := 300 * time.Millisecond
			if attempt-1 < len(backoffs) {
				waitDur = backoffs[attempt-1]
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(waitDur):
			}
		}

		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(raw))
		if reqErr != nil {
			return reqErr
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)

		resp, doErr := client.Do(req)
		if doErr != nil {
			lastErr = fmt.Errorf("request %s failed: %w", targetURL, doErr)
			continue
		}

		respBody, readErr := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("read response from %s failed: %w", targetURL, readErr)
			continue
		}
		if closeErr != nil {
			lastErr = fmt.Errorf("close response body from %s failed: %w", targetURL, closeErr)
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if out != nil && len(bytes.TrimSpace(respBody)) > 0 {
				if unmarshalErr := json.Unmarshal(respBody, out); unmarshalErr != nil {
					return fmt.Errorf("decode response from %s failed: %w", targetURL, unmarshalErr)
				}
			}
			return nil
		}

		lastErr = fmt.Errorf("bench sync HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		// 4xx 为业务/参数错误，不重试
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return lastErr
		}
	}

	return lastErr
}
