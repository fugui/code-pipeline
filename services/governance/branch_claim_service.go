package governance

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
)

// BatchNotifyBranchClaimItem 定义批量通知中的单条仓+分支定位项
type BatchNotifyBranchClaimItem struct {
	RepoID     uint   `json:"repo_id"`
	BranchName string `json:"branch_name"`
}

// BatchNotifyBranchClaimsInput 定义管理员批量发起未合并分支认领通知入参
type BatchNotifyBranchClaimsInput struct {
	Items        []BatchNotifyBranchClaimItem `json:"items"`
	RepoIDs      []uint                       `json:"repo_ids"`
	MinStaleDays int                          `json:"min_stale_days"`
}

// BatchNotifyBranchClaimsResult 汇总批量分支认领通知结果
type BatchNotifyBranchClaimsResult struct {
	NotifiedCount int `json:"notified_count"`
	CreatedCount  int `json:"created_count"`
	SkippedCount  int `json:"skipped_count"`
}

// ClaimBranchInput 定义研发一键认领未合并分支入参
type ClaimBranchInput struct {
	ClaimID          uint   `json:"claim_id"`
	ClaimToken       string `json:"claim_token"`
	RepoID           uint   `json:"repo_id"`
	BranchName       string `json:"branch_name"`
	ExpectedAction   string `json:"expected_action"`   // merge | delete | keep
	ExpectedDeadline string `json:"expected_deadline"` // YYYY-MM-DD or RFC3339
	Reason           string `json:"reason"`
}

// BranchClaimListInput 定义认领台账筛选入参
type BranchClaimListInput struct {
	Status     string
	RepoID     *uint
	ClaimantID *uint
	OnlyMine   bool
	ClaimToken string
	Search     string
	ViewerID   uint
}

func generateClaimToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("claim-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func parseExpectedDeadline(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, fmt.Errorf("expected_deadline 不能为空")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if d, err := time.Parse("2006-01-02", s); err == nil {
		return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 0, time.UTC), nil
	}
	return time.Time{}, fmt.Errorf("无效的承诺处理日期格式，请使用 YYYY-MM-DD 或 RFC3339")
}

func (s *Service) resolveBranchRecipientUserID(ctx context.Context, email, authorName string, repoOwnerID uint) uint {
	if s.userRepo != nil {
		if e := strings.TrimSpace(email); e != "" {
			if u, err := s.userRepo.FindUserByEmail(ctx, e); err == nil && u != nil && u.ID > 0 {
				return u.ID
			}
		}
		if a := strings.TrimSpace(authorName); a != "" {
			if u, err := s.userRepo.FindUserByEmailOrUsername(ctx, a); err == nil && u != nil && u.ID > 0 {
				return u.ID
			}
		}
	}
	return repoOwnerID
}

// NotifyBranchOwnerForRepo 为单条分支创建/更新认领单并向匹配到的提交人或仓 Owner 发送带认领直链的站内通知
func (s *Service) NotifyBranchOwnerForRepo(ctx context.Context, repoID uint, branchName, ownerHint string) (string, error) {
	bName := strings.TrimSpace(branchName)
	if repoID == 0 || bName == "" {
		return "", svcerr.NewServiceError(http.StatusBadRequest, "repo_id 与 branch_name 不能为空")
	}
	repo, err := s.managedRepo.FindByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return "", svcerr.NewServiceError(http.StatusNotFound, "代码仓不存在")
		}
		return "", svcerr.WrapServiceError(http.StatusInternalServerError, "查询代码仓失败", err)
	}

	monitors, err := s.managedRepo.ListBranchMonitors(ctx, repoID, "")
	if err != nil {
		return "", svcerr.WrapServiceError(http.StatusInternalServerError, "查询分支监控记录失败", err)
	}
	var targetMon *models.ManagedBranchMonitor
	for i := range monitors {
		if monitors[i].BranchName == bName {
			targetMon = &monitors[i]
			break
		}
	}

	lastAuthor := strings.TrimSpace(ownerHint)
	var (
		lastEmail  string
		commitHash string
		commitTime = time.Now().UTC()
	)
	if targetMon != nil {
		if strings.TrimSpace(targetMon.LastAuthor) != "" {
			lastAuthor = strings.TrimSpace(targetMon.LastAuthor)
		}
		lastEmail = strings.TrimSpace(targetMon.LastAuthorEmail)
		commitHash = targetMon.LastCommitHash
		commitTime = targetMon.LastCommitTime
	}

	recipientID := s.resolveBranchRecipientUserID(ctx, lastEmail, lastAuthor, repo.OwnerID)
	var recipientPtr *uint
	if recipientID > 0 {
		rid := recipientID
		recipientPtr = &rid
	}
	now := time.Now().UTC()
	claim := &models.BranchClaim{
		ManagedRepositoryID: repo.ID,
		RepoName:            repo.Name,
		BranchName:          bName,
		ClaimToken:          generateClaimToken(),
		LastCommitHash:      commitHash,
		LastCommitTime:      commitTime,
		LastAuthor:          lastAuthor,
		LastAuthorEmail:     lastEmail,
		NotifiedUserID:      recipientPtr,
		Status:              models.BranchClaimUnclaimed,
		LastNotifiedAt:      &now,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	if _, err := s.govRepo.UpsertBranchClaim(ctx, claim); err != nil {
		return "", svcerr.WrapServiceError(http.StatusInternalServerError, "保存分支认领单失败", err)
	}

	if recipientID > 0 {
		linkPath := fmt.Sprintf("/managed-repos/branch-health?tab=claims&claim_token=%s", claim.ClaimToken)
		if _, _, sendErr := s.SendNotification(ctx, SendNotificationInput{
			RecipientID:  recipientID,
			Category:     models.NotificationCategoryBranchClaim,
			Severity:     models.NotificationSeverityWarning,
			Title:        fmt.Sprintf("未合并陈旧分支待认领：%s / %s", repo.Name, bName),
			Content:      fmt.Sprintf("仓库「%s」存在未合并停滞分支「%s」（最后提交人：%s）。请点击链接认领处置计划（合入 / 删除 / 声明保留并填写预计时间）。", repo.Name, bName, lastAuthor),
			LinkPath:     linkPath,
			ResourceType: "branch_claim",
			ResourceID:   strconv.FormatUint(uint64(claim.ID), 10),
		}); sendErr != nil {
			log.Printf("[BranchClaim] 发送站内通知失败 (claim=%d, user=%d): %v", claim.ID, recipientID, sendErr)
		}
		return fmt.Sprintf("已创建认领单并向用户 #%d 发送站内认领通知（branch=%s）", recipientID, bName), nil
	}
	return fmt.Sprintf("已登记分支认领单（branch=%s），因未匹配到系统用户及仓库负责人，暂未投递站内消息", bName), nil
}

// BatchNotifyBranchClaims 批量为未合并僵死分支生成认领单并投递站内通知
func (s *Service) BatchNotifyBranchClaims(ctx context.Context, req BatchNotifyBranchClaimsInput) (*BatchNotifyBranchClaimsResult, error) {
	out := &BatchNotifyBranchClaimsResult{}
	if len(req.Items) > 0 {
		for _, item := range req.Items {
			if item.RepoID == 0 || strings.TrimSpace(item.BranchName) == "" {
				out.SkippedCount++
				continue
			}
			if _, err := s.NotifyBranchOwnerForRepo(ctx, item.RepoID, item.BranchName, ""); err != nil {
				out.SkippedCount++
				continue
			}
			out.NotifiedCount++
			out.CreatedCount++
		}
		return out, nil
	}

	monitors, err := s.govRepo.ListBranchMonitorsByStatuses(ctx, req.RepoIDs, []string{"unmerged_stale"})
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询未合并僵尸分支失败", err)
	}
	minDays := req.MinStaleDays
	if minDays < 0 {
		minDays = 0
	}
	cutoff := time.Now().UTC().Add(-time.Duration(minDays) * 24 * time.Hour)
	for _, mon := range monitors {
		if minDays > 0 && mon.LastCommitTime.After(cutoff) {
			out.SkippedCount++
			continue
		}
		if existing, fErr := s.govRepo.FindBranchClaimByRepoBranch(ctx, mon.ManagedRepositoryID, mon.BranchName); fErr == nil && existing != nil {
			if existing.Status == models.BranchClaimClaimed || existing.Status == models.BranchClaimResolved {
				out.SkippedCount++
				continue
			}
		}
		if _, err := s.NotifyBranchOwnerForRepo(ctx, mon.ManagedRepositoryID, mon.BranchName, mon.LastAuthor); err != nil {
			out.SkippedCount++
			continue
		}
		out.NotifiedCount++
		out.CreatedCount++
	}
	return out, nil
}

// ClaimBranch 研发认领未合并分支并声明处置动作与预计解决期限
func (s *Service) ClaimBranch(ctx context.Context, userID uint, req ClaimBranchInput) (*models.BranchClaim, *models.BranchClaim, error) {
	if userID == 0 {
		return nil, nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	action := strings.TrimSpace(req.ExpectedAction)
	if action != "merge" && action != "delete" && action != "keep" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "expected_action 仅支持 merge / delete / keep")
	}
	deadline, err := parseExpectedDeadline(req.ExpectedDeadline)
	if err != nil {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, err.Error())
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "认领分支必须填写保留/处置说明 (reason)")
	}

	var claim *models.BranchClaim
	switch {
	case req.ClaimID > 0:
		claim, err = s.govRepo.FindBranchClaimByID(ctx, req.ClaimID)
	case strings.TrimSpace(req.ClaimToken) != "":
		claim, err = s.govRepo.FindBranchClaimByToken(ctx, req.ClaimToken)
	case req.RepoID > 0 && strings.TrimSpace(req.BranchName) != "":
		claim, err = s.govRepo.FindBranchClaimByRepoBranch(ctx, req.RepoID, strings.TrimSpace(req.BranchName))
		if errors.Is(err, repositories.ErrNotFound) {
			repo, rErr := s.managedRepo.FindByID(ctx, req.RepoID)
			if rErr != nil {
				return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "目标代码仓不存在")
			}
			now := time.Now().UTC()
			newClaim := &models.BranchClaim{
				ManagedRepositoryID: repo.ID,
				RepoName:            repo.Name,
				BranchName:          strings.TrimSpace(req.BranchName),
				ClaimToken:          generateClaimToken(),
				LastCommitTime:      now,
				Status:              models.BranchClaimUnclaimed,
				CreatedAt:           now,
				UpdatedAt:           now,
			}
			if _, uErr := s.govRepo.UpsertBranchClaim(ctx, newClaim); uErr != nil {
				return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "创建分支认领单失败", uErr)
			}
			claim = newClaim
			err = nil
		}
	default:
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "请提供 claim_id、claim_token 或 repo_id + branch_name")
	}
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "分支认领单不存在")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询分支认领单失败", err)
	}
	if claim.Status == models.BranchClaimResolved {
		return nil, nil, svcerr.NewServiceError(http.StatusBadRequest, "该分支已处置完成，无需认领")
	}

	before := *claim
	now := time.Now().UTC()
	cid := userID
	updates := map[string]interface{}{
		"claimant_id":       cid,
		"status":            models.BranchClaimClaimed,
		"expected_action":   action,
		"expected_deadline": deadline,
		"reason":            reason,
		"escalation_level":  0,
		"claimed_at":        now,
		"updated_at":        now,
	}
	if err := s.govRepo.UpdateBranchClaimFields(ctx, claim.ID, updates); err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "保存认领信息失败", err)
	}
	updated, err := s.govRepo.FindBranchClaimByID(ctx, claim.ID)
	if err != nil {
		claim.ClaimantID = &cid
		claim.Status = models.BranchClaimClaimed
		claim.ExpectedAction = action
		claim.ExpectedDeadline = &deadline
		claim.Reason = reason
		claim.ClaimedAt = &now
		return &before, claim, nil
	}
	return &before, updated, nil
}

// ListBranchClaims 查询未合并分支认领与超期台账
func (s *Service) ListBranchClaims(ctx context.Context, input BranchClaimListInput) ([]models.BranchClaim, error) {
	filter := repositories.BranchClaimFilter{
		Status:     strings.TrimSpace(input.Status),
		RepoID:     input.RepoID,
		ClaimantID: input.ClaimantID,
		ClaimToken: strings.TrimSpace(input.ClaimToken),
		Search:     strings.TrimSpace(input.Search),
	}
	if input.OnlyMine && input.ViewerID > 0 {
		uid := input.ViewerID
		filter.ClaimantID = &uid
	}
	items, err := s.govRepo.ListBranchClaims(ctx, filter)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询分支认领台账失败", err)
	}
	if items == nil {
		items = []models.BranchClaim{}
	}
	if len(items) > 0 && s.managedRepo != nil {
		repoIDs := make([]uint, 0, len(items))
		for _, it := range items {
			repoIDs = append(repoIDs, it.ManagedRepositoryID)
		}
		urlMap := resolveRepoURLMap(ctx, s.managedRepo, repoIDs)
		for i := range items {
			items[i].RepoURL = urlMap[items[i].ManagedRepositoryID]
		}
	}
	return items, nil
}

// ExportBranchClaimsCSV 导出未合并分支认领/超期/候选台账 CSV
func (s *Service) ExportBranchClaimsCSV(ctx context.Context, input BranchClaimListInput) ([]byte, error) {
	items, err := s.ListBranchClaims(ctx, input)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{
		"认领单ID", "仓库ID", "仓库名", "分支名", "最后作者", "作者邮箱",
		"最后提交时间", "状态", "处置动作", "承诺截止时间", "升级级别", "认领说明",
	}); err != nil {
		return nil, err
	}
	for _, it := range items {
		deadlineStr := ""
		if it.ExpectedDeadline != nil {
			deadlineStr = it.ExpectedDeadline.Local().Format("2006-01-02")
		}
		if err := w.Write([]string{
			strconv.FormatUint(uint64(it.ID), 10),
			strconv.FormatUint(uint64(it.ManagedRepositoryID), 10),
			it.RepoName,
			it.BranchName,
			it.LastAuthor,
			it.LastAuthorEmail,
			it.LastCommitTime.Local().Format("2006-01-02 15:04:05"),
			it.Status,
			it.ExpectedAction,
			deadlineStr,
			strconv.Itoa(it.EscalationLevel),
			it.Reason,
		}); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "生成认领台账 CSV 失败", err)
	}
	return buf.Bytes(), nil
}

// ProcessBranchClaimLifecycle 每日巡检推进分支认领生命周期：
// 1. 已从远端消失或不再处于 unmerged_stale 的分支自动 resolved；
// 2. 已认领且超期未处理的分支按冷却时间节流执行两级升级（认领人/Owner -> 部门负责人）；
// 3. 长期未认领（> UnmergedCandidateDays）的 unmerged_stale 分支进入 cleanup_candidate 删除候选台账。
func (s *Service) ProcessBranchClaimLifecycle(ctx context.Context, now time.Time) (resolvedCount, escalatedCount, candidateCount int, err error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}

	allClaims, err := s.govRepo.ListBranchClaims(ctx, repositories.BranchClaimFilter{})
	if err != nil {
		return 0, 0, 0, err
	}

	unmergedMonitors, err := s.govRepo.ListBranchMonitorsByStatuses(ctx, nil, []string{"unmerged_stale"})
	if err != nil {
		return 0, 0, 0, err
	}
	unmergedMap := make(map[string]models.ManagedBranchMonitor, len(unmergedMonitors))
	for _, mon := range unmergedMonitors {
		unmergedMap[fmt.Sprintf("%d:%s", mon.ManagedRepositoryID, mon.BranchName)] = mon
	}

	repos, err := s.managedRepo.List(ctx, repositories.ManagedRepoListFilter{
		IncludeArchived: true,
		IncludeHidden:   true,
	})
	if err != nil {
		return 0, 0, 0, err
	}
	repoMap := make(map[uint]models.ManagedRepository, len(repos))
	for _, r := range repos {
		repoMap[r.ID] = r
	}

	deptLeaderByID := make(map[uint]uint)
	if s.userRepo != nil {
		if depts, dErr := s.userRepo.ListDepartments(ctx); dErr == nil {
			for _, d := range depts {
				if d.LeaderID != nil && *d.LeaderID > 0 {
					deptLeaderByID[d.ID] = *d.LeaderID
				}
			}
		}
	}

	cooldown := time.Duration(s.effectiveOverdueCooldownHours()) * time.Hour

	for _, c := range allClaims {
		if c.Status == models.BranchClaimResolved {
			continue
		}
		key := fmt.Sprintf("%d:%s", c.ManagedRepositoryID, c.BranchName)
		repo, hasRepo := repoMap[c.ManagedRepositoryID]
		_, stillUnmergedStale := unmergedMap[key]
		if !stillUnmergedStale || (hasRepo && repo.IsArchived) {
			if updErr := s.govRepo.UpdateBranchClaimFields(ctx, c.ID, map[string]interface{}{
				"status":      models.BranchClaimResolved,
				"resolved_at": now,
				"updated_at":  now,
			}); updErr == nil {
				resolvedCount++
			}
			continue
		}

		// 检查已认领单是否超期
		if (c.Status == models.BranchClaimClaimed || c.Status == models.BranchClaimOverdue) &&
			c.ExpectedDeadline != nil && c.ExpectedDeadline.Before(now) {
			if c.Status != models.BranchClaimOverdue {
				if updErr := s.govRepo.UpdateBranchClaimFields(ctx, c.ID, map[string]interface{}{
					"status":     models.BranchClaimOverdue,
					"updated_at": now,
				}); updErr != nil {
					log.Printf("[BranchClaimLifecycle] 标记超期失败 claim=%d: %v", c.ID, updErr)
				}
			}

			// 冷却节流：防止每次任务都轰炸消息
			if c.LastNotifiedAt != nil && now.Sub(*c.LastNotifiedAt) < cooldown {
				continue
			}

			nextLevel := c.EscalationLevel
			if nextLevel < 2 {
				nextLevel++
			}
			var recipients []uint
			seen := make(map[uint]bool)
			addRec := func(uid uint) {
				if uid > 0 && !seen[uid] {
					seen[uid] = true
					recipients = append(recipients, uid)
				}
			}
			if c.ClaimantID != nil {
				addRec(*c.ClaimantID)
			}
			if hasRepo {
				addRec(repo.OwnerID)
				if nextLevel >= 2 && repo.DepartmentID != nil {
					addRec(deptLeaderByID[*repo.DepartmentID])
				}
			}

			title := fmt.Sprintf("未合并分支认领超期提醒（第%d级）：%s / %s", nextLevel, c.RepoName, c.BranchName)
			content := fmt.Sprintf("分支「%s」承诺于 %s 前处置（%s），目前已超期未完成，请尽快合并或清理。",
				c.BranchName, c.ExpectedDeadline.Local().Format("2006-01-02"), c.ExpectedAction)
			severity := models.NotificationSeverityWarning
			if nextLevel >= 2 {
				severity = models.NotificationSeverityCritical
			}
			link := fmt.Sprintf("/managed-repos/branch-health?tab=claims&claim_token=%s", c.ClaimToken)
			for _, uid := range recipients {
				if _, _, sErr := s.SendNotification(ctx, SendNotificationInput{
					RecipientID:  uid,
					Category:     models.NotificationCategoryBranchOverdue,
					Severity:     severity,
					Title:        title,
					Content:      content,
					LinkPath:     link,
					ResourceType: "branch_claim",
					ResourceID:   strconv.FormatUint(uint64(c.ID), 10),
				}); sErr != nil {
					log.Printf("[BranchClaimLifecycle] 发送超期升级通知失败 claim=%d user=%d: %v", c.ID, uid, sErr)
				}
			}
			if updErr := s.govRepo.UpdateBranchClaimFields(ctx, c.ID, map[string]interface{}{
				"status":           models.BranchClaimOverdue,
				"escalation_level": nextLevel,
				"last_notified_at": now,
				"updated_at":       now,
			}); updErr == nil {
				escalatedCount++
			}
		}
	}

	// 未认领且停滞超过阈值（默认 365 天）的 unmerged_stale 自动写入/升级为 cleanup_candidate
	candidateCutoff := now.Add(-time.Duration(s.effectiveUnmergedCandidateDays()) * 24 * time.Hour)
	claimByKey := make(map[string]models.BranchClaim, len(allClaims))
	for _, c := range allClaims {
		claimByKey[fmt.Sprintf("%d:%s", c.ManagedRepositoryID, c.BranchName)] = c
	}

	for key, mon := range unmergedMap {
		if mon.LastCommitTime.After(candidateCutoff) {
			continue
		}
		repo, hasRepo := repoMap[mon.ManagedRepositoryID]
		if !hasRepo || repo.IsArchived || repo.IsHidden {
			continue
		}
		if existing, ok := claimByKey[key]; ok {
			if existing.Status == models.BranchClaimUnclaimed {
				if updErr := s.govRepo.UpdateBranchClaimFields(ctx, existing.ID, map[string]interface{}{
					"status":     models.BranchClaimCleanupCandidate,
					"updated_at": now,
				}); updErr == nil {
					candidateCount++
				}
			}
			continue
		}

		recipientID := s.resolveBranchRecipientUserID(ctx, mon.LastAuthorEmail, mon.LastAuthor, repo.OwnerID)
		var recPtr *uint
		if recipientID > 0 {
			rid := recipientID
			recPtr = &rid
		}
		newCand := &models.BranchClaim{
			ManagedRepositoryID: repo.ID,
			RepoName:            repo.Name,
			BranchName:          mon.BranchName,
			ClaimToken:          generateClaimToken(),
			LastCommitHash:      mon.LastCommitHash,
			LastCommitTime:      mon.LastCommitTime,
			LastAuthor:          mon.LastAuthor,
			LastAuthorEmail:     mon.LastAuthorEmail,
			NotifiedUserID:      recPtr,
			Status:              models.BranchClaimCleanupCandidate,
			CreatedAt:           now,
			UpdatedAt:           now,
		}
		if _, upErr := s.govRepo.UpsertBranchClaim(ctx, newCand); upErr == nil {
			candidateCount++
		}
	}

	return resolvedCount, escalatedCount, candidateCount, nil
}
