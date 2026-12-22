package governance

import (
	"context"
	"strings"

	"code-pipeline/repositories"
)

// firstNonEmptyRepoURL 优先返回 HTTPURL，缺失时回退 SSHURL（供前端统一归一化为浏览器可访问链接）
func firstNonEmptyRepoURL(httpURL, sshURL string) string {
	if u := strings.TrimSpace(httpURL); u != "" {
		return u
	}
	return strings.TrimSpace(sshURL)
}

// resolveRepoURLMap 批量查询并构建 managed_repository_id -> repo_url 映射，避免 N+1 查询
func resolveRepoURLMap(ctx context.Context, managedRepo repositories.ManagedRepoRepository, ids []uint) map[uint]string {
	out := make(map[uint]string)
	if managedRepo == nil || len(ids) == 0 {
		return out
	}
	seen := make(map[uint]bool, len(ids))
	uniq := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return out
	}
	repos, err := managedRepo.ListByIDs(ctx, uniq)
	if err != nil {
		return out
	}
	for _, r := range repos {
		if u := firstNonEmptyRepoURL(r.HTTPURL, r.SSHURL); u != "" {
			out[r.ID] = u
		}
	}
	return out
}
