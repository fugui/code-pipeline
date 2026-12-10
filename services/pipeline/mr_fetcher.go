package pipeline

import (
	"context"
	"log"
	"sort"
	"sync"

	"code-pipeline/models"
	"code-pipeline/services/clients/codehub"
)

// DefaultMRMaxConcurrency 默认并发拉取远程仓库 MR 列表的信号量上限
const DefaultMRMaxConcurrency = 10

// MRRemoteFetcher 抽象单个远程仓库的 MR 列表拉取能力，便于限流并发测试与依赖注入
type MRRemoteFetcher interface {
	GetMrListFromGitRemote(ctx context.Context, projectID, repoName string, contextHeaders map[string]string) ([]codehub.GitMr, error)
}

// FetchReposMRsConcurrently 使用信号量池有界并发拉取多仓库 MR 列表，并按 UpdatedAt 降序聚合返回
func FetchReposMRsConcurrently(
	ctx context.Context,
	repos []models.Repository,
	headers map[string]string,
	fetcher MRRemoteFetcher,
	maxConcurrency int,
) []codehub.GitMr {
	if len(repos) == 0 || fetcher == nil {
		return nil
	}
	if maxConcurrency <= 0 {
		maxConcurrency = DefaultMRMaxConcurrency
	}
	if ctx == nil {
		ctx = context.Background()
	}

	type fetchResult struct {
		mrs []codehub.GitMr
		err error
	}

	sem := make(chan struct{}, maxConcurrency)
	ch := make(chan fetchResult, len(repos))
	var wg sync.WaitGroup

	for _, repo := range repos {
		if repo.ProjectID == "" {
			ch <- fetchResult{}
			continue
		}
		wg.Add(1)
		go func(r models.Repository) {
			defer wg.Done()

			select {
			case <-ctx.Done():
				ch <- fetchResult{err: ctx.Err()}
				return
			case sem <- struct{}{}:
			}
			defer func() { <-sem }()

			mrs, err := fetcher.GetMrListFromGitRemote(ctx, r.ProjectID, r.Name, headers)
			ch <- fetchResult{mrs: mrs, err: err}
		}(repo)
	}

	wg.Wait()
	close(ch)

	var allMRs []codehub.GitMr
	for res := range ch {
		if res.err != nil {
			log.Printf("[GetMrListFromGit] Failed to fetch MRs for a repository: %v", res.err)
			continue
		}
		if len(res.mrs) > 0 {
			allMRs = append(allMRs, res.mrs...)
		}
	}

	sort.Slice(allMRs, func(i, j int) bool {
		return allMRs[i].UpdatedAt > allMRs[j].UpdatedAt
	})

	return allMRs
}
