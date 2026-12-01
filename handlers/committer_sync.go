package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	commonAuth "code-common/backend/auth"
	"code-pipeline/database"
	"code-pipeline/models"
	"code-pipeline/services"

	"github.com/gin-gonic/gin"
)

// SyncCommitters 从 Star smartSheet 同步 Committer 数据
func SyncCommitters(c *gin.Context) {
	uc := commonAuth.GetUserContext(c)

	headers := prepareRequestHeaders(c)

	starCommitters, err := services.FetchAllStarCommitters(c.Request.Context(), headers)
	if HandleSSOExpired(c, err) {
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("同步失败: %v", err)})
		return
	}

	result := syncCommittersToDB(starCommitters, uc.UserID)

	// 刷新缓存
	services.RefreshCommitterCache()

	log.Printf("[SyncCommitters] 同步完成: %+v", result)
	c.JSON(http.StatusOK, result)
}

// syncCommittersToDB 将 Star smartSheet 数据同步到本地数据库
func syncCommittersToDB(starCommitters []services.StarCommitterData, operatorID uint) services.SyncResult {
	result := services.SyncResult{TotalSynced: len(starCommitters)}

	// 构建 Star account 集合，用于后续检测"Star 无本地有"
	starAccounts := make(map[string]bool)
	for _, sc := range starCommitters {
		starAccounts[sc.Account] = true
	}

	// 处理 Star 侧数据
	for _, sc := range starCommitters {

		// 匹配或创建本地 User
		userID, autoCreated := matchOrCreateUser(sc)
		if autoCreated {
			result.AutoCreatedUsers++
		}

		// 查询本地是否已有该 account 的 Committer
		var committer models.ManagedCommitter
		found := database.DB.Where("account = ?", sc.Account).First(&committer).Error == nil

		appointedAt, _ := time.ParseInLocation("2006-01-02 15:04:05", sc.AppointTime, time.Local)
		if appointedAt.IsZero() {
			appointedAt = time.Now()
		}

		if !found {
			// Star 有本地无 → 新增 (§4.6.1: status = active)
			committer = models.ManagedCommitter{
				UserID:       userID,
				Account:      sc.Account,
				ExternalID:   &sc.ID,
				AppointedAt:  appointedAt,
				Status:       "active",
				Role:         sc.Role,
				PositionType: sc.Type,
			}
			appendChangeLog(&committer, changeLogEntry{
				Action:     "appoint",
				Source:     "star_sync",
				OperatedAt: time.Now().Format(time.RFC3339),
				OperatorID: &operatorID,
			})
			if err := database.DB.Create(&committer).Error; err != nil {
				log.Printf("[SyncCommitters] 创建 Committer 失败 (account=%s): %v", sc.Account, err)
			} else {
				result.New++
			}
		} else {
			// Star 有本地也有 → 更新
			changed := false
			newStatus := "active"
			if sc.Status != "normal" {
				newStatus = "deactive"
			}
			if committer.ExternalID == nil || *committer.ExternalID != sc.ID {
				committer.ExternalID = &sc.ID
				changed = true
			}
			if committer.Role != sc.Role {
				committer.Role = sc.Role
				changed = true
			}
			if committer.PositionType != sc.Type {
				committer.PositionType = sc.Type
				changed = true
			}
			if committer.UserID == nil && userID != nil {
				committer.UserID = userID
				changed = true
			}
			if committer.Status != newStatus {
				oldStatus := committer.Status
				committer.Status = newStatus
				if newStatus == "deactive" {
					now := time.Now()
					committer.DismissedAt = &now
					appendChangeLog(&committer, changeLogEntry{
						Action:     "dismiss",
						Source:     "star_sync",
						OperatedAt: time.Now().Format(time.RFC3339),
						OperatorID: &operatorID,
						Note:       fmt.Sprintf("Star 侧状态变更: %s → %s", oldStatus, sc.Status),
					})
				} else {
					committer.AppointedAt = appointedAt
					committer.DismissedAt = nil
					appendChangeLog(&committer, changeLogEntry{
						Action:     "appoint",
						Source:     "star_sync",
						OperatedAt: time.Now().Format(time.RFC3339),
						OperatorID: &operatorID,
						Note:       fmt.Sprintf("Star 侧状态恢复: %s → %s", oldStatus, sc.Status),
					})
				}
				changed = true
			}
			if changed {
				if err := database.DB.Save(&committer).Error; err != nil {
					log.Printf("[SyncCommitters] 更新 Committer 失败 (account=%s): %v", sc.Account, err)
				} else {
					result.Updated++
				}
			}
		}
	}

	// Star 无本地有 → 标记 deactive (仅处理 source=star_sync 的记录)
	// 通过 change_log 中是否存在 star_sync 来源的记录来判断
	var localCommitters []models.ManagedCommitter
	database.DB.Find(&localCommitters)
	for _, lc := range localCommitters {
		if starAccounts[lc.Account] {
			continue
		}
		if !isStarSyncedCommitter(&lc) {
			continue
		}
		if lc.Status == "deactive" {
			continue
		}
		now := time.Now()
		lc.Status = "deactive"
		lc.DismissedAt = &now
		appendChangeLog(&lc, changeLogEntry{
			Action:     "dismiss",
			Source:     "star_sync",
			OperatedAt: now.Format(time.RFC3339),
			OperatorID: &operatorID,
			Note:       "Star 侧已移除",
		})
		if err := database.DB.Save(&lc).Error; err != nil {
			log.Printf("[SyncCommitters] 免职 Committer 失败 (account=%s): %v", lc.Account, err)
		} else {
			result.Dismissed++
		}
	}

	return result
}

// isStarSyncedCommitter 检查 Committer 是否由 Star 同步创建 (change_log 中含 star_sync 来源)
func isStarSyncedCommitter(committer *models.ManagedCommitter) bool {
	var entries []changeLogEntry
	if len(committer.ChangeLog) == 0 {
		return false
	}
	if err := json.Unmarshal(committer.ChangeLog, &entries); err != nil {
		return false
	}
	for _, e := range entries {
		if e.Source == "star_sync" {
			return true
		}
	}
	return false
}

// matchOrCreateUser 通过 Star account 的 8 位工号模糊匹配本地 User，匹配失败则自动创建
func matchOrCreateUser(sc services.StarCommitterData) (*uint, bool) {
	employeeNum := services.ExtractEmployeeDigits(sc.Account)
	if employeeNum == "" {
		return nil, false
	}

	var user models.User
	if err := database.DB.Where("employee_id LIKE ?", "%"+employeeNum+"%").First(&user).Error; err == nil {
		return &user.ID, false
	}

	// 匹配失败，自动创建 User
	email := sc.Account + "@sunlit-cn.com"
	newUser := models.User{
		EmployeeID: sc.Account,
		Name:       sc.Name,
		Email:      email,
		Username:   email,
		Password:   "SSO_USER_NO_PASSWORD",
		RegMethod:  "star_sync",
		IsActive:   true,
	}
	if err := database.DB.Create(&newUser).Error; err != nil {
		log.Printf("[SyncCommitters] 自动创建 User 失败 (account=%s): %v", sc.Account, err)
		return nil, false
	}
	return &newUser.ID, true
}
