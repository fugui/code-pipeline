package services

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
	"code-pipeline/database"
	"code-pipeline/models"
)

const benchSyncBatchLimit = 200

// BenchSyncItem 对应 code-bench POST /api/repos/sync-from-managed 的单条请求结构。
type BenchSyncItem struct {
	ProjectID        string    `json:"project_id"`
	Name             string    `json:"name"`
	URL              string    `json:"url"`
	HTTPURL          string    `json:"http_url"`
	Branch           *string   `json:"branch"`
	OwnerID          *uint     `json:"owner_id"`
	DepartmentID     *uint     `json:"department_id"`
	SubsystemID      *uint     `json:"subsystem_id"`
	RelatedMembers   *[]string `json:"related_members"`
	ManagedGroupPath *string   `json:"managed_group_path"`
	IsArchived       *bool     `json:"is_archived"`
	IsActive         *bool     `json:"is_active"`
}

// BenchSyncResult 对应 code-bench 单条代码仓同步返回。
type BenchSyncResult struct {
	ProjectID   string `json:"project_id"`
	BenchRepoID uint   `json:"bench_repo_id,omitempty"`
	Action      string `json:"action"` // "created" | "updated" | "conflict" | "error"
	Error       string `json:"error,omitempty"`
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

// SyncManagedRepoIDsToBench 根据仓库 ID 列表加载最新记录并推送至 code-bench。
func SyncManagedRepoIDsToBench(ctx context.Context, repoIDs []uint, callerToken string) ([]BenchSyncResult, error) {
	if len(repoIDs) == 0 || database.DB == nil {
		return nil, nil
	}
	var repos []models.ManagedRepository
	if err := database.DB.Preload("ManagedGroup").Where("id IN ?", repoIDs).Find(&repos).Error; err != nil {
		return nil, fmt.Errorf("failed to load managed repos for bench sync: %w", err)
	}
	return SyncManagedReposToBench(ctx, repos, callerToken)
}

// SyncManagedReposToBench 将被管代码仓单向推送至 code-bench（支持人工透传与内部服务 JWT 双模鉴权）。
func SyncManagedReposToBench(ctx context.Context, repos []models.ManagedRepository, callerToken string) ([]BenchSyncResult, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(models.AppConfig.BenchSync.BaseURL), "/")
	if baseURL == "" || len(repos) == 0 {
		return nil, nil
	}

	groupPathMap := resolveManagedGroupPaths(repos)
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
		if err := doBenchSyncRequest(ctx, baseURL+"/api/repos/sync-from-managed", reqBody, callerToken, &resp); err != nil {
			markReposSyncFailed(chunkIDs, err.Error())
			return allResults, err
		}

		writebackSyncResults(resp.Results)
		allResults = append(allResults, resp.Results...)
	}

	return allResults, nil
}

// DeactivateManagedRepoProjectIDsInBench 通知 code-bench 对取消纳管或已删除的代码仓执行软停用。
func DeactivateManagedRepoProjectIDsInBench(ctx context.Context, projectIDs []string, reason string, callerToken string) ([]BenchDeactivateResult, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(models.AppConfig.BenchSync.BaseURL), "/")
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
		reqBody := struct {
			ProjectIDs []string `json:"project_ids"`
			Reason     string   `json:"reason"`
		}{
			ProjectIDs: cleaned[start:end],
			Reason:     reason,
		}
		var resp struct {
			Results []BenchDeactivateResult `json:"results"`
		}
		if err := doBenchSyncRequest(ctx, baseURL+"/api/repos/deactivate-from-managed", reqBody, callerToken, &resp); err != nil {
			return allResults, err
		}
		allResults = append(allResults, resp.Results...)
	}

	return allResults, nil
}

func resolveManagedGroupPaths(repos []models.ManagedRepository) map[uint]string {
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

	if len(missingIDs) > 0 && database.DB != nil {
		var groups []models.ManagedGroup
		if err := database.DB.Select("id, full_path").Where("id IN ?", missingIDs).Find(&groups).Error; err == nil {
			for _, g := range groups {
				out[g.ID] = g.FullPath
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

func resolveBenchSyncBearerToken(callerToken string) (string, error) {
	trimmed := strings.TrimSpace(callerToken)
	if trimmed != "" {
		return strings.TrimPrefix(trimmed, "Bearer "), nil
	}

	sysUserID := models.AppConfig.Auth.SystemUserID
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
		models.AppConfig.Auth.JWTSecret,
		2*time.Minute,
	)
	if err != nil {
		return "", fmt.Errorf("failed to sign internal bench sync JWT: %w", err)
	}
	return tok, nil
}

func doBenchSyncRequest(ctx context.Context, targetURL string, payload interface{}, callerToken string, out interface{}) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal bench sync payload: %w", err)
	}

	token, err := resolveBenchSyncBearerToken(callerToken)
	if err != nil {
		return err
	}

	timeout := models.AppConfig.BenchSync.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	maxRetries := models.AppConfig.BenchSync.RetryCount
	if maxRetries < 0 {
		maxRetries = 0
	}

	client := &http.Client{Timeout: timeout}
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

func markReposSyncFailed(repoIDs []uint, errMsg string) {
	if database.DB == nil || len(repoIDs) == 0 {
		return
	}
	if err := database.DB.Model(&models.ManagedRepository{}).
		Where("id IN ?", repoIDs).
		Updates(map[string]interface{}{
			"bench_sync_status": "failed",
			"bench_sync_error":  errMsg,
		}).Error; err != nil {
		log.Printf("[BenchSync] Warning: failed marking repos %v as failed: %v", repoIDs, err)
	}
}

func writebackSyncResults(results []BenchSyncResult) {
	if database.DB == nil || len(results) == 0 {
		return
	}
	now := time.Now()
	for _, r := range results {
		repoID, err := strconv.ParseUint(strings.TrimSpace(r.ProjectID), 10, 64)
		if err != nil || repoID == 0 {
			continue
		}
		if r.Action == "created" || r.Action == "updated" {
			if dbErr := database.DB.Model(&models.ManagedRepository{}).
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
			if dbErr := database.DB.Model(&models.ManagedRepository{}).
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
