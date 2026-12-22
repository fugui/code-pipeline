package repo

import (
	"context"
	"strconv"
	"strings"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/utils"

	"gorm.io/gorm"
)

// BenchLinkageIndex 为 CodeBench repositories 表的只读匹配索引，
// 作为被管代码仓「是否已纳管并需单向同步」的唯一事实源（SSOT）。
type BenchLinkageIndex struct {
	byProjectID map[string]models.Repository
	byNormPath  map[string]models.Repository
}

// BuildBenchLinkageIndex 基于 CodeBench 代码仓记录构建 project_id 与归一化路径索引。
// 同一路径存在多条历史记录时优先保留活跃记录（其次归档记录），避免已停用旧记录遮蔽在管台账。
func BuildBenchLinkageIndex(benchRepos []models.Repository) *BenchLinkageIndex {
	idx := &BenchLinkageIndex{
		byProjectID: make(map[string]models.Repository, len(benchRepos)),
		byNormPath:  make(map[string]models.Repository, len(benchRepos)),
	}

	insertPath := func(rawURL string, br models.Repository) {
		p := utils.ExtractRepoPath(rawURL)
		if p == "" {
			return
		}
		existing, exists := idx.byNormPath[p]
		if !exists {
			idx.byNormPath[p] = br
			return
		}
		// 活跃记录优先于非活跃；同样非活跃时归档记录优先于软停用记录。
		if !existing.IsActive && br.IsActive {
			idx.byNormPath[p] = br
			return
		}
		if !existing.IsActive && !existing.IsArchived && br.IsArchived {
			idx.byNormPath[p] = br
		}
	}

	for _, br := range benchRepos {
		if pid := strings.TrimSpace(br.ProjectID); pid != "" {
			idx.byProjectID[pid] = br
		}
		insertPath(br.URL, br)
		insertPath(br.HTTPURL, br)
	}
	return idx
}

// Match 按 project_id 优先、归一化 URL 路径兜底匹配被管代码仓对应的 CodeBench 台账记录。
// URL 路径兜底严禁匹配已被其他 project_id 占用的记录。
func (idx *BenchLinkageIndex) Match(repo models.ManagedRepository) (*models.Repository, string) {
	if idx == nil {
		return nil, "none"
	}
	pid := strconv.FormatUint(uint64(repo.ID), 10)
	if br, ok := idx.byProjectID[pid]; ok {
		brCopy := br
		return &brCopy, "project_id"
	}
	for _, candidateURL := range []string{repo.SSHURL, repo.HTTPURL} {
		norm := utils.ExtractRepoPath(candidateURL)
		if norm == "" {
			continue
		}
		br, ok := idx.byNormPath[norm]
		if !ok {
			continue
		}
		brPID := strings.TrimSpace(br.ProjectID)
		if brPID == "" || brPID == pid {
			brCopy := br
			return &brCopy, "url_path"
		}
	}
	return nil, "none"
}

// IsBenchRepoManaged 判断匹配到的 CodeBench 台账是否处于在管状态（活跃或归档）。
// 因取消纳管而软停用（!IsActive && !IsArchived）的记录不视为在管。
func IsBenchRepoManaged(br *models.Repository) bool {
	return br != nil && (br.IsActive || br.IsArchived)
}

// IsBenchRepoActive 判断匹配到的 CodeBench 台账是否处于活跃状态。
func IsBenchRepoActive(br *models.Repository) bool {
	return br != nil && br.IsActive
}

func loadBenchLinkageIndex(ctx context.Context, codeRepoRepo repositories.CodeRepoRepository) *BenchLinkageIndex {
	if codeRepoRepo == nil || !codeRepoRepo.HasRepoTable(ctx) {
		return BuildBenchLinkageIndex(nil)
	}
	benchRepos, err := codeRepoRepo.ListForLinkage(ctx)
	if err != nil {
		return BuildBenchLinkageIndex(nil)
	}
	return BuildBenchLinkageIndex(benchRepos)
}

func loadBenchLinkageIndexFromDB(ctx context.Context, db *gorm.DB) *BenchLinkageIndex {
	if db == nil {
		return BuildBenchLinkageIndex(nil)
	}
	return loadBenchLinkageIndex(ctx, repositories.NewGormCodeRepoRepository(db))
}
