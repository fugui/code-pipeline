package governance

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

// QuadrantFilter 定义四象限评估与导出筛选条件
type QuadrantFilter struct {
	Quadrant     string
	DepartmentID *uint
	GroupID      *uint
	ActivityTier string
	CIConnected  *bool
	ArchBound    *bool
	Search       string
}

// QuadrantRepoItem 描述单仓四象限评估结果视图（R1 + R2 证据复用）
type QuadrantRepoItem struct {
	RepoID             uint       `json:"repo_id"`
	RepoName           string     `json:"repo_name"`
	HTTPURL            string     `json:"http_url,omitempty"`
	SSHURL             string     `json:"ssh_url,omitempty"`
	ManagedGroupID     uint       `json:"managed_group_id"`
	GroupPath          string     `json:"group_path"`
	DepartmentID       *uint      `json:"department_id,omitempty"`
	DepartmentName     string     `json:"department_name"`
	OwnerID            uint       `json:"owner_id"`
	OwnerName          string     `json:"owner_name"`
	OwnerEmail         string     `json:"owner_email,omitempty"`
	BranchCount        int        `json:"branch_count"`
	StaleUnmergedCount int        `json:"stale_unmerged_count"`
	StaleMergedCount   int        `json:"stale_merged_count"`
	LastCommitTime     *time.Time `json:"last_commit_time,omitempty"`
	ActivityTier       string     `json:"activity_tier"`
	ActivityLabel      string     `json:"activity_label"`
	CIConnected        bool       `json:"ci_connected"`
	CISchemeCount      int        `json:"ci_scheme_count"`
	ArchBound          bool       `json:"arch_bound"`
	ArchModuleCount    int        `json:"arch_module_count"`
	Tags               string     `json:"tags"`
	Quadrant           string     `json:"quadrant"`
	QuadrantLabel      string     `json:"quadrant_label"`
	SuggestedAction    string     `json:"suggested_action"`
	MatchedExemptTag   string     `json:"matched_exempt_tag,omitempty"`
}

// QuadrantSummary 汇总各四象限仓库计数
type QuadrantSummary struct {
	Total            int `json:"total"`
	Retain           int `json:"retain"`
	BindRequired     int `json:"bind_required"`
	ArchiveCandidate int `json:"archive_candidate"`
	Exempt           int `json:"exempt"`
	PendingRefresh   int `json:"pending_refresh"`
}

// QuadrantEvaluationResult 封装全量四象限评估响应与水印时间戳
type QuadrantEvaluationResult struct {
	Items        []QuadrantRepoItem `json:"items"`
	Summary      QuadrantSummary    `json:"summary"`
	GeneratedAt  time.Time          `json:"generated_at"`
	DataCutoffAt *time.Time         `json:"data_cutoff_at,omitempty"`
}

func formatOwnerDisplay(owner *models.User, ownerID uint) (string, string) {
	if owner == nil {
		if ownerID == 0 {
			return "未分配", ""
		}
		return fmt.Sprintf("User#%d", ownerID), ""
	}
	name := strings.TrimSpace(owner.Name)
	if name == "" {
		name = strings.TrimSpace(owner.Username)
	}
	if name == "" {
		name = strings.TrimSpace(owner.Email)
	}
	if name == "" {
		name = fmt.Sprintf("User#%d", owner.ID)
	}
	return name, strings.TrimSpace(owner.Email)
}

// EvaluateQuadrants 基于三端关联 SSOT 口径评估所有可见非归档代码仓的四象限价值分类
func (s *Service) EvaluateQuadrants(ctx context.Context, filter QuadrantFilter) (*QuadrantEvaluationResult, error) {
	repos, err := s.managedRepo.List(ctx, repositories.ManagedRepoListFilter{
		GroupID:         filter.GroupID,
		IncludeArchived: false,
		IncludeHidden:   false,
	})
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询被管代码仓失败", err)
	}

	byProjectID := make(map[string]models.Repository)
	byNormPath := make(map[string]models.Repository)
	if s.codeRepoRepo != nil && s.codeRepoRepo.HasRepoTable(ctx) && len(repos) > 0 {
		if benchRepos, listErr := s.codeRepoRepo.ListForLinkage(ctx); listErr == nil {
			for _, br := range benchRepos {
				if pid := strings.TrimSpace(br.ProjectID); pid != "" {
					byProjectID[pid] = br
				}
				if p := utils.ExtractRepoPath(br.URL); p != "" {
					if _, ok := byNormPath[p]; !ok {
						byNormPath[p] = br
					}
				}
				if p := utils.ExtractRepoPath(br.HTTPURL); p != "" {
					if _, ok := byNormPath[p]; !ok {
						byNormPath[p] = br
					}
				}
			}
		}
	}

	archCountByBenchID := make(map[uint]int)
	if s.userRepo != nil && s.userRepo.HasSubsystemTable(ctx) && len(repos) > 0 {
		if nodes, nodeErr := s.userRepo.ListAllArchNodes(ctx); nodeErr == nil {
			for _, n := range nodes {
				if n.RepoID != nil && *n.RepoID > 0 {
					archCountByBenchID[*n.RepoID]++
				}
			}
		}
	}

	matchedBenchByRepoID := make(map[uint]uint, len(repos))
	benchIDSet := make(map[uint]bool)
	benchIDs := make([]uint, 0, len(repos))
	for _, m := range repos {
		pid := strconv.FormatUint(uint64(m.ID), 10)
		var matchedID uint
		if br, ok := byProjectID[pid]; ok {
			matchedID = br.ID
		} else {
			for _, candidate := range []string{m.SSHURL, m.HTTPURL} {
				if norm := utils.ExtractRepoPath(candidate); norm != "" {
					if br, ok := byNormPath[norm]; ok {
						matchedID = br.ID
						break
					}
				}
			}
		}
		if matchedID > 0 {
			matchedBenchByRepoID[m.ID] = matchedID
			if !benchIDSet[matchedID] {
				benchIDSet[matchedID] = true
				benchIDs = append(benchIDs, matchedID)
			}
		}
	}

	ciCountByBenchID := make(map[uint]int)
	if s.govRepo != nil && len(benchIDs) > 0 {
		if counts, cntErr := s.govRepo.CountExecutionSchemesByRepoIDs(ctx, benchIDs); cntErr == nil {
			ciCountByBenchID = counts
		}
	}

	var cutoff *time.Time
	if s.govRepo != nil {
		if c, cErr := s.govRepo.GetLatestBranchMonitorCutoff(ctx); cErr == nil {
			cutoff = c
		}
	}

	now := time.Now().UTC()
	exemptTags := s.effectiveExemptTags()
	searchLower := strings.ToLower(strings.TrimSpace(filter.Search))
	quadrantFilter := strings.TrimSpace(filter.Quadrant)
	tierFilter := strings.TrimSpace(filter.ActivityTier)

	items := make([]QuadrantRepoItem, 0, len(repos))
	var summary QuadrantSummary

	for _, m := range repos {
		benchID := matchedBenchByRepoID[m.ID]
		ciCount := ciCountByBenchID[benchID]
		archCount := archCountByBenchID[benchID]

		res := ClassifyRepoQuadrant(QuadrantInput{
			BranchCount:    m.BranchCount,
			LastCommitTime: m.LastCommitTime,
			CIConnected:    ciCount > 0,
			ArchBound:      archCount > 0,
			Tags:           m.Tags,
		}, exemptTags, now)

		deptName := "未归属部门"
		if m.Department != nil && strings.TrimSpace(m.Department.Name) != "" {
			deptName = strings.TrimSpace(m.Department.Name)
		}
		groupPath := m.ManagedGroup.FullPath
		if strings.TrimSpace(groupPath) == "" {
			groupPath = m.ManagedGroup.Name
		}
		ownerName, ownerEmail := formatOwnerDisplay(m.Owner, m.OwnerID)

		item := QuadrantRepoItem{
			RepoID:             m.ID,
			RepoName:           m.Name,
			HTTPURL:            m.HTTPURL,
			SSHURL:             m.SSHURL,
			ManagedGroupID:     m.ManagedGroupID,
			GroupPath:          groupPath,
			DepartmentID:       m.DepartmentID,
			DepartmentName:     deptName,
			OwnerID:            m.OwnerID,
			OwnerName:          ownerName,
			OwnerEmail:         ownerEmail,
			BranchCount:        m.BranchCount,
			StaleUnmergedCount: m.StaleUnmergedCount,
			StaleMergedCount:   m.StaleMergedCount,
			LastCommitTime:     m.LastCommitTime,
			ActivityTier:       res.ActivityTier,
			ActivityLabel:      res.ActivityLabel,
			CIConnected:        ciCount > 0,
			CISchemeCount:      ciCount,
			ArchBound:          archCount > 0,
			ArchModuleCount:    archCount,
			Tags:               m.Tags,
			Quadrant:           res.Quadrant,
			QuadrantLabel:      res.QuadrantLabel,
			SuggestedAction:    res.SuggestedAction,
			MatchedExemptTag:   res.MatchedExempt,
		}

		if filter.DepartmentID != nil {
			if *filter.DepartmentID == 0 {
				if item.DepartmentID != nil && *item.DepartmentID != 0 {
					continue
				}
			} else if item.DepartmentID == nil || *item.DepartmentID != *filter.DepartmentID {
				continue
			}
		}
		if tierFilter != "" && tierFilter != "all" && item.ActivityTier != tierFilter {
			continue
		}
		if filter.CIConnected != nil && item.CIConnected != *filter.CIConnected {
			continue
		}
		if filter.ArchBound != nil && item.ArchBound != *filter.ArchBound {
			continue
		}
		if searchLower != "" {
			haystack := strings.ToLower(item.RepoName + " " + item.GroupPath + " " + item.DepartmentName + " " + item.OwnerName + " " + item.Tags)
			if !strings.Contains(haystack, searchLower) {
				continue
			}
		}

		// Summary 统计在 quadrant 筛选之前（保留各象限全盘分布供顶部卡片展示）
		summary.Total++
		switch item.Quadrant {
		case QuadrantRetain:
			summary.Retain++
		case QuadrantBindRequired:
			summary.BindRequired++
		case QuadrantArchiveCandidate:
			summary.ArchiveCandidate++
		case QuadrantExempt:
			summary.Exempt++
		case QuadrantPendingRefresh:
			summary.PendingRefresh++
		}

		if quadrantFilter != "" && quadrantFilter != "all" && item.Quadrant != quadrantFilter {
			continue
		}
		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Quadrant != items[j].Quadrant {
			return items[i].Quadrant < items[j].Quadrant
		}
		if items[i].GroupPath != items[j].GroupPath {
			return items[i].GroupPath < items[j].GroupPath
		}
		return items[i].RepoName < items[j].RepoName
	})

	return &QuadrantEvaluationResult{
		Items:        items,
		Summary:      summary,
		GeneratedAt:  now,
		DataCutoffAt: cutoff,
	}, nil
}

// GetRepoQuadrantEvidence 查询单仓四象限结构化证据（供 R2 归档审批自动采集使用）
func (s *Service) GetRepoQuadrantEvidence(ctx context.Context, repoID uint) (map[string]interface{}, error) {
	res, err := s.EvaluateQuadrants(ctx, QuadrantFilter{})
	if err != nil {
		return nil, err
	}
	for _, it := range res.Items {
		if it.RepoID == repoID {
			return map[string]interface{}{
				"repo_id":              it.RepoID,
				"repo_name":            it.RepoName,
				"activity_tier":        it.ActivityTier,
				"activity_label":       it.ActivityLabel,
				"last_commit_time":     it.LastCommitTime,
				"branch_count":         it.BranchCount,
				"stale_unmerged_count": it.StaleUnmergedCount,
				"stale_merged_count":   it.StaleMergedCount,
				"ci_connected":         it.CIConnected,
				"ci_scheme_count":      it.CISchemeCount,
				"arch_bound":           it.ArchBound,
				"arch_module_count":    it.ArchModuleCount,
				"quadrant":             it.Quadrant,
				"quadrant_label":       it.QuadrantLabel,
				"suggested_action":     it.SuggestedAction,
				"captured_at":          res.GeneratedAt.Format(time.RFC3339),
				"data_cutoff_at":       res.DataCutoffAt,
			}, nil
		}
	}
	return nil, nil
}

// ExportQuadrantsCSV 导出四象限清单 CSV（UTF-8 BOM + 生成时间与数据截止时间水印）
func (s *Service) ExportQuadrantsCSV(ctx context.Context, filter QuadrantFilter) ([]byte, error) {
	res, err := s.EvaluateQuadrants(ctx, filter)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	// 写入 UTF-8 BOM 避免 Excel 中文乱码
	buf.Write([]byte{0xEF, 0xBB, 0xBF})

	w := csv.NewWriter(&buf)
	cutoffText := "暂无巡检记录"
	if res.DataCutoffAt != nil {
		cutoffText = res.DataCutoffAt.Local().Format("2006-01-02 15:04:05")
	}
	if err := w.Write([]string{
		fmt.Sprintf("# 生成时间: %s | 分支数据截止时间: %s | 导出记录数: %d",
			res.GeneratedAt.Local().Format("2006-01-02 15:04:05"),
			cutoffText,
			len(res.Items)),
	}); err != nil {
		return nil, err
	}
	if err := w.Write([]string{
		"仓库ID", "仓库名称", "所属被管组", "所属部门", "负责人",
		"活跃度", "最后提交时间", "分支总数", "未合并僵尸分支", "已合并待清理分支",
		"CI接入状态", "CI执行方案数", "架构绑定状态", "绑定架构模块数", "标签",
		"四象限结论", "建议动作",
	}); err != nil {
		return nil, err
	}

	for _, it := range res.Items {
		lastCommit := ""
		if it.LastCommitTime != nil {
			lastCommit = it.LastCommitTime.Local().Format("2006-01-02 15:04:05")
		}
		ciText := "未接入"
		if it.CIConnected {
			ciText = "已接入"
		}
		archText := "未绑定"
		if it.ArchBound {
			archText = "已绑定"
		}
		if err := w.Write([]string{
			strconv.FormatUint(uint64(it.RepoID), 10),
			it.RepoName,
			it.GroupPath,
			it.DepartmentName,
			it.OwnerName,
			it.ActivityLabel,
			lastCommit,
			strconv.Itoa(it.BranchCount),
			strconv.Itoa(it.StaleUnmergedCount),
			strconv.Itoa(it.StaleMergedCount),
			ciText,
			strconv.Itoa(it.CISchemeCount),
			archText,
			strconv.Itoa(it.ArchModuleCount),
			it.Tags,
			it.QuadrantLabel,
			it.SuggestedAction,
		}); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "生成 CSV 失败", err)
	}
	return buf.Bytes(), nil
}
