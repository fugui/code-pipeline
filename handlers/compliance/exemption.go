package compliance

import (
	commonAudit "code-common/backend/audit"
	commonAuth "code-common/backend/auth"
	"code-pipeline/handlers/httpx"
	"code-pipeline/models"
	compliancesvc "code-pipeline/services/compliance"
	"fmt"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func parseExemptionExpiresAt(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, fmt.Errorf("expires_at 不能为空")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if d, err := time.Parse("2006-01-02", s); err == nil {
		return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 0, time.UTC), nil
	}
	return time.Time{}, fmt.Errorf("无效的失效时间格式，请使用 RFC3339 或 YYYY-MM-DD")
}

// ListRepoComplianceExemptions 查询单仓规则豁免记录（全员可读）
func (h *Handler) ListRepoComplianceExemptions(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}
	items, err := h.complianceSvc.ListRepoExemptions(c.Request.Context(), uint(id))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	if items == nil {
		items = []models.ComplianceExemption{}
	}
	c.JSON(http.StatusOK, items)
}

// CreateRepoComplianceExemption 新增/审批单仓规则豁免（管理员专属，P1 审计）
func (h *Handler) CreateRepoComplianceExemption(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}
	var req struct {
		CheckKey  string `json:"check_key" binding:"required"`
		Reason    string `json:"reason" binding:"required"`
		ExpiresAt string `json:"expires_at" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}
	expTime, parseErr := parseExemptionExpiresAt(req.ExpiresAt)
	if parseErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": parseErr.Error()})
		return
	}

	uc := commonAuth.GetUserContext(c)
	entry, err := h.complianceSvc.CreateRepoExemption(c.Request.Context(), uint(id), compliancesvc.ComplianceExemptionCreateInput{
		CheckKey:    req.CheckKey,
		Reason:      req.Reason,
		ExpiresAt:   expTime,
		ApplicantID: uc.UserID,
	})
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "create_exemption", models.AuditLevelP1,
		fmt.Sprintf("新增仓库 %d 合规规则豁免 [%s] (ID: %d, 失效: %s)", id, entry.CheckKey, entry.ID, entry.ExpiresAt.Format("2006-01-02")),
		"compliance_exemption", strconv.FormatUint(uint64(entry.ID), 10), entry.CheckKey,
		nil, entry)

	c.JSON(http.StatusCreated, entry)
}

// DeleteRepoComplianceExemption 撤销单仓规则豁免（管理员专属，P0 审计）
func (h *Handler) DeleteRepoComplianceExemption(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}
	exID, err := strconv.Atoi(c.Param("exemption_id"))
	if err != nil || exID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的豁免记录 ID"})
		return
	}

	entry, err := h.complianceSvc.RevokeRepoExemption(c.Request.Context(), uint(id), uint(exID))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "revoke_exemption", models.AuditLevelP0,
		fmt.Sprintf("撤销仓库 %d 合规规则豁免 #%d (%s)", id, entry.ID, entry.CheckKey),
		"compliance_exemption", strconv.FormatUint(uint64(entry.ID), 10), entry.CheckKey,
		nil, entry)

	c.JSON(http.StatusOK, entry)
}

// RenewRepoComplianceExemption 续期单仓规则豁免有效期（管理员专属，P1 审计）
func (h *Handler) RenewRepoComplianceExemption(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的仓库 ID"})
		return
	}
	exID, err := strconv.Atoi(c.Param("exemption_id"))
	if err != nil || exID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的豁免记录 ID"})
		return
	}

	var req struct {
		ExpiresAt string `json:"expires_at" binding:"required"`
		Reason    string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}
	expTime, parseErr := parseExemptionExpiresAt(req.ExpiresAt)
	if parseErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": parseErr.Error()})
		return
	}

	before, updated, err := h.complianceSvc.RenewRepoExemption(c.Request.Context(), uint(id), uint(exID), expTime, req.Reason)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "compliance", "renew_exemption", models.AuditLevelP1,
		fmt.Sprintf("续期仓库 %d 合规规则豁免 #%d (%s -> %s)", id, updated.ID, updated.CheckKey, updated.ExpiresAt.Format("2006-01-02")),
		"compliance_exemption", strconv.FormatUint(uint64(updated.ID), 10), updated.CheckKey,
		before, updated)

	c.JSON(http.StatusOK, updated)
}
