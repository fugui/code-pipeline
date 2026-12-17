package governance

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"code-pipeline/models"
	"code-pipeline/repositories"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

// SendNotificationInput 定义站内通知发送入参
type SendNotificationInput struct {
	RecipientID  uint
	Category     string
	Severity     string
	Title        string
	Content      string
	LinkPath     string
	ResourceType string
	ResourceID   string
	DedupeKey    string
}

// NotificationListResult 封装通知列表分页结果
type NotificationListResult struct {
	Items       []models.Notification `json:"items"`
	Total       int64                 `json:"total"`
	UnreadCount int64                 `json:"unread_count"`
	Page        int                   `json:"page"`
	PageSize    int                   `json:"page_size"`
}

// SendNotification 落库站内通知（支持 DedupeKey 幂等去重）并在配置开启时尝试推送外部 Webhook
func (s *Service) SendNotification(ctx context.Context, input SendNotificationInput) (*models.Notification, bool, error) {
	if input.RecipientID == 0 {
		return nil, false, nil
	}
	severity := strings.TrimSpace(input.Severity)
	if severity == "" {
		severity = models.NotificationSeverityInfo
	}
	var dedupePtr *string
	if dk := strings.TrimSpace(input.DedupeKey); dk != "" {
		dedupePtr = &dk
	}

	entry := &models.Notification{
		RecipientID:   input.RecipientID,
		Category:      strings.TrimSpace(input.Category),
		Severity:      severity,
		Title:         strings.TrimSpace(input.Title),
		Content:       strings.TrimSpace(input.Content),
		LinkPath:      strings.TrimSpace(input.LinkPath),
		ResourceType:  strings.TrimSpace(input.ResourceType),
		ResourceID:    strings.TrimSpace(input.ResourceID),
		DedupeKey:     dedupePtr,
		WebhookStatus: models.WebhookStatusSkipped,
		CreatedAt:     time.Now().UTC(),
	}

	created, err := s.govRepo.CreateNotification(ctx, entry)
	if err != nil {
		return nil, false, err
	}
	if !created {
		return entry, false, nil
	}

	if s.cfg != nil && s.cfg.Notification.WebhookEnabled && strings.TrimSpace(s.cfg.Notification.WebhookURL) != "" {
		s.dispatchNotificationWebhook(ctx, entry)
	}
	return entry, true, nil
}

func (s *Service) dispatchNotificationWebhook(ctx context.Context, entry *models.Notification) {
	timeout := s.cfg.Notification.WebhookTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	pushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	payload := map[string]interface{}{
		"id":            entry.ID,
		"recipient_id":  entry.RecipientID,
		"category":      entry.Category,
		"severity":      entry.Severity,
		"title":         entry.Title,
		"content":       entry.Content,
		"link_path":     entry.LinkPath,
		"resource_type": entry.ResourceType,
		"resource_id":   entry.ResourceID,
		"created_at":    entry.CreatedAt.Format(time.RFC3339),
	}

	headers := map[string]string{"Content-Type": "application/json"}
	for k, v := range s.cfg.Notification.WebhookHeaders {
		headers[k] = v
	}

	_, pushErr := utils.SendHTTPRequestWithClient(
		pushCtx,
		s.httpClient,
		http.MethodPost,
		strings.TrimSpace(s.cfg.Notification.WebhookURL),
		payload,
		utils.HTTPOptions{Headers: headers},
		[]int{http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent},
		"NotificationWebhook",
	)
	if pushErr != nil {
		log.Printf("[NotificationWebhook] push failed for notification %d: %v", entry.ID, pushErr)
		if updErr := s.govRepo.UpdateNotificationWebhook(pushCtx, entry.ID, models.WebhookStatusFailed, pushErr.Error()); updErr != nil {
			log.Printf("[NotificationWebhook] failed updating webhook error status for %d: %v", entry.ID, updErr)
		}
		entry.WebhookStatus = models.WebhookStatusFailed
		entry.WebhookError = pushErr.Error()
		return
	}

	if updErr := s.govRepo.UpdateNotificationWebhook(pushCtx, entry.ID, models.WebhookStatusSent, ""); updErr != nil {
		log.Printf("[NotificationWebhook] failed updating webhook sent status for %d: %v", entry.ID, updErr)
	}
	entry.WebhookStatus = models.WebhookStatusSent
	entry.WebhookError = ""
}

// ListMyNotifications 分页查询当前登录用户的站内通知列表
func (s *Service) ListMyNotifications(ctx context.Context, userID uint, unreadOnly bool, category string, page, pageSize int) (*NotificationListResult, error) {
	if userID == 0 {
		return nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 25
	}
	if pageSize > 100 {
		pageSize = 100
	}
	items, total, err := s.govRepo.ListNotifications(ctx, repositories.NotificationFilter{
		RecipientID: userID,
		UnreadOnly:  unreadOnly,
		Category:    category,
		Page:        page,
		PageSize:    pageSize,
	})
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "查询站内通知失败", err)
	}
	unread, err := s.govRepo.CountUnreadNotifications(ctx, userID)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "统计未读通知数失败", err)
	}
	if items == nil {
		items = []models.Notification{}
	}
	return &NotificationListResult{
		Items:       items,
		Total:       total,
		UnreadCount: unread,
		Page:        page,
		PageSize:    pageSize,
	}, nil
}

// CountMyUnreadNotifications 查询当前用户未读站内通知数
func (s *Service) CountMyUnreadNotifications(ctx context.Context, userID uint) (int64, error) {
	if userID == 0 {
		return 0, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	cnt, err := s.govRepo.CountUnreadNotifications(ctx, userID)
	if err != nil {
		return 0, svcerr.WrapServiceError(http.StatusInternalServerError, "统计未读通知数失败", err)
	}
	return cnt, nil
}

// MarkMyNotificationRead 标记指定单条通知为已读（严格校验归属当前用户）
func (s *Service) MarkMyNotificationRead(ctx context.Context, userID, notificationID uint) (*models.Notification, error) {
	if userID == 0 {
		return nil, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	if notificationID == 0 {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "无效的通知 ID")
	}
	n, err := s.govRepo.MarkNotificationRead(ctx, userID, notificationID, time.Now().UTC())
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "通知不存在或无权操作")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, fmt.Sprintf("标记通知已读失败: %v", err), err)
	}
	return n, nil
}

// NotifyApprovalEvent 实现 repo.ApprovalEventNotifier 最小接口，用于归档/审批生效时投递站内通知
func (s *Service) NotifyApprovalEvent(ctx context.Context, recipientID uint, category, severity, title, content, linkPath, resourceType, resourceID string) {
	if recipientID == 0 {
		return
	}
	if _, _, err := s.SendNotification(ctx, SendNotificationInput{
		RecipientID:  recipientID,
		Category:     category,
		Severity:     severity,
		Title:        title,
		Content:      content,
		LinkPath:     linkPath,
		ResourceType: resourceType,
		ResourceID:   resourceID,
	}); err != nil {
		log.Printf("[ApprovalNotifier] 发送通知失败 (user=%d): %v", recipientID, err)
	}
}

// MarkAllMyNotificationsRead 将当前用户全部未读通知标记为已读
func (s *Service) MarkAllMyNotificationsRead(ctx context.Context, userID uint) (int64, error) {
	if userID == 0 {
		return 0, svcerr.NewServiceError(http.StatusUnauthorized, "Unauthorized")
	}
	affected, err := s.govRepo.MarkAllNotificationsRead(ctx, userID, time.Now().UTC())
	if err != nil {
		return 0, svcerr.WrapServiceError(http.StatusInternalServerError, "全部标为已读失败", err)
	}
	return affected, nil
}
