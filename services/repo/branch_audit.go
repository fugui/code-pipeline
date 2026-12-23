package repo

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"code-pipeline/models"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/utils"
	"gorm.io/gorm"
)

// BranchAuditor 定义被管仓库分支活跃度审计与缓存更新接口
type BranchAuditor interface {
	AuditAllReposBranches(ctx context.Context)
	AuditSingleRepoBranches(ctx context.Context, repoID uint) error
}

// GormBranchAuditor 为 BranchAuditor 的默认 GORM + CodeHub 实现
type GormBranchAuditor struct {
	db            *gorm.DB
	codehubClient codehub.Client
	oauthResolver codehub.OAuthTokenResolver
	cfg           *models.Config
}

// SetOAuthTokenResolver 注入用户 OAuth 凭证解析器与配置（仅用于交互式单仓分支审计）
func (a *GormBranchAuditor) SetOAuthTokenResolver(resolver codehub.OAuthTokenResolver, cfg *models.Config) {
	a.oauthResolver = resolver
	a.cfg = cfg
}

// NewBranchAuditor 构造注入 *gorm.DB 与 codehub.Client 的分支审计器
func NewBranchAuditor(db *gorm.DB, codehubClient codehub.Client) *GormBranchAuditor {
	return &GormBranchAuditor{
		db:            db,
		codehubClient: codehubClient,
	}
}

// AuditAllReposBranches 全量审计所有被管仓库的分支并写入本地 DB 缓存
func (a *GormBranchAuditor) AuditAllReposBranches(ctx context.Context) {
	if a.db == nil {
		log.Println("[BranchAudit] Database is not initialized, skipping audit.")
		return
	}
	ctx = utils.WithRateLimitPriority(ctx, utils.RateLimitPriorityBackground)
	log.Println("[BranchAudit] Triggering stale branch audit for all managed repositories...")
	var repos []models.ManagedRepository
	if err := a.db.Where("is_active = ? AND is_archived = ? AND is_hidden = ?", true, false, false).Find(&repos).Error; err != nil {
		log.Printf("[BranchAudit] Failed to query managed repositories: %v", err)
		return
	}

	for _, repo := range repos {
		// 每次审计之间加入 400 毫秒的平滑等待，防止瞬间高频访问 CodeHub 触发 429 限流
		timer := time.NewTimer(400 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			log.Println("[BranchAudit] Audit cancelled via context closure")
			return
		case <-timer.C:
		}

		if err := a.AuditSingleRepoBranches(ctx, repo.ID); err != nil {
			log.Printf("[BranchAudit] Error auditing repo %s (ID: %d): %v", repo.Name, repo.ID, err)
		}
	}
	log.Println("[BranchAudit] Branch audit completed successfully.")
}

func (a *GormBranchAuditor) fetchRemoteBranches(ctx context.Context, client codehub.Client, repoID uint, repoStrID string) (int, []codehub.RemoteBranchDetail, bool, error) {
	// 1. 获取远程分支总数
	branchCount, countErr := client.GetRemoteProjectBranchCount(ctx, repoStrID)
	if countErr != nil {
		log.Printf("[BranchAudit] Warning: failed to fetch branch count for repo %d: %v. Defaulting to 1 page.", repoID, countErr)
		branchCount = 0
		if codehub.IsAuthDeniedErr(countErr) {
			return 0, nil, true, countErr
		}
	}

	// 2. 分页并合并获取远程详细分支清单
	branches, err := client.GetRemoteBranchesDetail(ctx, repoStrID, branchCount)
	if err != nil {
		return branchCount, nil, codehub.IsAuthDeniedErr(err), fmt.Errorf("failed to fetch remote branch details: %w", err)
	}
	return branchCount, branches, false, nil
}

// AuditSingleRepoBranches 审计单个被管仓库分支的活跃状态并缓存至本地。
// 交互式调用（userID > 0）仅使用当前操作人本人 OAuth 凭证或服务账号；
// 后台全量调用（userID == 0）在服务账号鉴权失败时按 Owner 优先顺延委托授权兜底。
func (a *GormBranchAuditor) AuditSingleRepoBranches(ctx context.Context, repoID uint) error {
	if a.db == nil {
		return errors.New("database is not initialized")
	}
	if a.codehubClient == nil {
		return errors.New("codehub client is not initialized")
	}
	client := a.codehubClient
	userID := codehub.OAuthUserIDFromContext(ctx)
	if userID > 0 && a.oauthResolver != nil && a.oauthResolver.Enabled() {
		var repo models.ManagedRepository
		if qErr := a.db.Preload("ManagedGroup").First(&repo, repoID).Error; qErr == nil {
			repoPath := codehub.ResolveRepoResourcePath(&repo, repo.ManagedGroup.FullPath)
			client, _ = codehub.ResolveIdentityClient(ctx, a.codehubClient, a.oauthResolver, a.cfg, userID, repoPath)
		}
	}
	log.Printf("[BranchAudit] Auditing branches for repo ID %d...", repoID)

	repoStrID := strconv.Itoa(int(repoID))
	branchCount, branches, authDenied, err := a.fetchRemoteBranches(ctx, client, repoID, repoStrID)
	if err != nil && authDenied && userID == 0 && a.oauthResolver != nil && a.oauthResolver.Enabled() {
		if delegated, ok := a.oauthResolver.(codehub.DelegatedOAuthResolver); ok && delegated.Enabled() {
			var repo models.ManagedRepository
			if qErr := a.db.Preload("ManagedGroup").First(&repo, repoID).Error; qErr == nil {
				repoPath := codehub.ResolveRepoResourcePath(&repo, repo.ManagedGroup.FullPath)
				candidates := delegated.ResolveDelegatedTokensForRepo(ctx, repoPath, repo.OwnerID)
				for _, cand := range candidates {
					derived, ok := codehub.DeriveUserClient(a.codehubClient, a.cfg, cand.Token)
					if !ok {
						break
					}
					bc, brs, candDenied, candErr := a.fetchRemoteBranches(ctx, derived, repoID, repoStrID)
					if candErr == nil {
						log.Printf("[BranchAudit] 仓库 %d 服务账号无权限，已使用委托授权 delegated_user:%d (owner=%v) 完成只读分支审计",
							repoID, cand.UserID, repo.OwnerID > 0 && cand.UserID == repo.OwnerID)
						branchCount, branches, err = bc, brs, nil
						break
					}
					if !candDenied {
						log.Printf("[BranchAudit] 仓库 %d 委托授权 delegated_user:%d 分支审计异常: %v", repoID, cand.UserID, candErr)
						continue
					}
					log.Printf("[BranchAudit] 仓库 %d 委托授权 delegated_user:%d 鉴权失败，尝试下一候选", repoID, cand.UserID)
				}
			}
		}
	}
	if err != nil {
		return err
	}
	if branchCount > 0 {
		if errDb := a.db.Model(&models.ManagedRepository{}).Where("id = ?", repoID).Update("branch_count", branchCount).Error; errDb != nil {
			log.Printf("[BranchAudit] Failed to update BranchCount in db for repo %d: %v", repoID, errDb)
		}
	}

	now := time.Now()

	// 取出本地已记录的分支作为对比缓存，以便找出已被物理删除的分支
	var existingMonitors []models.ManagedBranchMonitor
	if err := a.db.Where("managed_repository_id = ?", repoID).Find(&existingMonitors).Error; err != nil {
		return fmt.Errorf("failed to load local branch monitors: %w", err)
	}

	localMap := make(map[string]*models.ManagedBranchMonitor)
	for i := range existingMonitors {
		localMap[existingMonitors[i].BranchName] = &existingMonitors[i]
	}

	activeRemoteBranches := make(map[string]bool)

	// 3. 计算活跃度并写入本地缓存表
	for _, br := range branches {
		activeRemoteBranches[br.Name] = true

		// 活跃状态算法判定
		status := "active"
		age := now.Sub(br.LastCommitTime)

		if br.IsMerged && age > 7*24*time.Hour {
			// 分支已合入 master 且超过 7 天无改动，判为“已合并待清理”
			status = "merged_stale"
		} else if !br.IsMerged && age > 30*24*time.Hour {
			// 分支未合入 master 且超过 30 天无改动，判为“未合并僵尸分支”
			status = "unmerged_stale"
		}

		if monitor, ok := localMap[br.Name]; ok {
			if err := a.db.Model(monitor).Updates(map[string]interface{}{
				"last_commit_hash":  br.LastCommitHash,
				"last_commit_time":  br.LastCommitTime,
				"last_author":       br.LastAuthor,
				"last_author_email": br.LastAuthorEmail,
				"is_merged":         br.IsMerged,
				"is_protected":      br.IsProtected,
				"status":            status,
				"updated_at":        now,
			}).Error; err != nil {
				log.Printf("[BranchAudit] Failed to update branch monitor %s: %v", br.Name, err)
			}
		} else {
			newMonitor := models.ManagedBranchMonitor{
				ManagedRepositoryID: repoID,
				BranchName:          br.Name,
				LastCommitHash:      br.LastCommitHash,
				LastCommitTime:      br.LastCommitTime,
				LastAuthor:          br.LastAuthor,
				LastAuthorEmail:     br.LastAuthorEmail,
				IsMerged:            br.IsMerged,
				IsProtected:         br.IsProtected,
				Status:              status,
				UpdatedAt:           now,
			}
			if err := a.db.Create(&newMonitor).Error; err != nil {
				log.Printf("[BranchAudit] Failed to create branch monitor %s: %v", br.Name, err)
			}
		}
	}

	// 4. 清理在托管平台上已被物理删除、但本地 DB 缓存中仍存在的分支
	for i := range existingMonitors {
		monitor := &existingMonitors[i]
		if !activeRemoteBranches[monitor.BranchName] {
			log.Printf("[BranchAudit] Branch %s deleted in remote, cleaning local cache...", monitor.BranchName)
			if err := a.db.Delete(monitor).Error; err != nil {
				log.Printf("[BranchAudit] Failed to delete stale branch monitor %s: %v", monitor.BranchName, err)
			}
		}
	}

	// 5. 汇总该仓库的分支状态并更新到 ManagedRepository 表中
	var activeCount, staleUnmergedCount, staleMergedCount int64
	if err := a.db.Model(&models.ManagedBranchMonitor{}).Where("managed_repository_id = ? AND status = 'active'", repoID).Count(&activeCount).Error; err != nil {
		log.Printf("[BranchAudit] Failed to count active branches for repo %d: %v", repoID, err)
	}
	if err := a.db.Model(&models.ManagedBranchMonitor{}).Where("managed_repository_id = ? AND status = 'unmerged_stale'", repoID).Count(&staleUnmergedCount).Error; err != nil {
		log.Printf("[BranchAudit] Failed to count unmerged stale branches for repo %d: %v", repoID, err)
	}
	if err := a.db.Model(&models.ManagedBranchMonitor{}).Where("managed_repository_id = ? AND status = 'merged_stale'", repoID).Count(&staleMergedCount).Error; err != nil {
		log.Printf("[BranchAudit] Failed to count merged stale branches for repo %d: %v", repoID, err)
	}

	var maxCommitTime *time.Time
	for _, br := range branches {
		if br.LastCommitTime.IsZero() {
			continue
		}
		if maxCommitTime == nil || br.LastCommitTime.After(*maxCommitTime) {
			t := br.LastCommitTime
			maxCommitTime = &t
		}
	}

	if err := a.db.Model(&models.ManagedRepository{}).Where("id = ?", repoID).Updates(map[string]interface{}{
		"active_count":         int(activeCount),
		"stale_unmerged_count": int(staleUnmergedCount),
		"stale_merged_count":   int(staleMergedCount),
		"last_commit_time":     maxCommitTime,
	}).Error; err != nil {
		log.Printf("[BranchAudit] Failed to update branch aggregation stats for repo %d: %v", repoID, err)
	}

	return nil
}
