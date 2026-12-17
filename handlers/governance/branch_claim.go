package governance

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	commonAudit "code-common/backend/audit"
	"code-pipeline/handlers/httpx"
	"code-pipeline/models"
	govsvc "code-pipeline/services/governance"

	"github.com/gin-gonic/gin"
)

func parseBranchClaimListInput(c *gin.Context) govsvc.BranchClaimListInput {
	input := govsvc.BranchClaimListInput{
		Status:     strings.TrimSpace(c.Query("status")),
		OnlyMine:   c.Query("only_mine") == "true",
		ClaimToken: strings.TrimSpace(c.Query("claim_token")),
		Search:     strings.TrimSpace(c.Query("search")),
		ViewerID:   httpx.GetCurrentUserID(c),
	}
	if repoStr := strings.TrimSpace(c.Query("repo_id")); repoStr != "" {
		if id, err := strconv.ParseUint(repoStr, 10, 32); err == nil && id > 0 {
			rid := uint(id)
			input.RepoID = &rid
		}
	}
	if cidStr := strings.TrimSpace(c.Query("claimant_id")); cidStr != "" {
		if id, err := strconv.ParseUint(cidStr, 10, 32); err == nil && id > 0 {
			cid := uint(id)
			input.ClaimantID = &cid
		}
	}
	return input
}

// ListBranchClaims 查询未合并分支认领与超期台账
func (h *Handler) ListBranchClaims(c *gin.Context) {
	items, err := h.govSvc.ListBranchClaims(c.Request.Context(), parseBranchClaimListInput(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, items)
}

// ExportBranchClaims 导出未合并分支认领与超期台账 CSV
func (h *Handler) ExportBranchClaims(c *gin.Context) {
	csvBytes, err := h.govSvc.ExportBranchClaimsCSV(c.Request.Context(), parseBranchClaimListInput(c))
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}
	filename := fmt.Sprintf("branch-claims-%s.csv", time.Now().Format("20060102-150405"))
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.Data(http.StatusOK, "text/csv; charset=utf-8", csvBytes)
}

// ClaimBranch 一键认领未合并分支并声明处置动作与承诺期限（P1 审计）
func (h *Handler) ClaimBranch(c *gin.Context) {
	var req govsvc.ClaimBranchInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的认领请求格式"})
		return
	}
	before, updated, err := h.govSvc.ClaimBranch(c.Request.Context(), httpx.GetCurrentUserID(c), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "governance", "claim_branch", models.AuditLevelP1,
		fmt.Sprintf("认领未合并分支: %s / %s (action=%s)", updated.RepoName, updated.BranchName, updated.ExpectedAction),
		"branch_claim", strconv.FormatUint(uint64(updated.ID), 10), updated.BranchName,
		before, updated)

	c.JSON(http.StatusOK, updated)
}

// BatchNotifyBranchClaims 管理员批量发起未合并分支认领通知（P1 审计）
func (h *Handler) BatchNotifyBranchClaims(c *gin.Context) {
	var req govsvc.BatchNotifyBranchClaimsInput
	if err := c.ShouldBindJSON(&req); err != nil && c.Request.ContentLength > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的请求格式"})
		return
	}
	res, err := h.govSvc.BatchNotifyBranchClaims(c.Request.Context(), req)
	if err != nil {
		httpx.RespondServiceError(c, err)
		return
	}

	commonAudit.SetAuditContext(c, "governance", "batch_notify_branch_claims", models.AuditLevelP1,
		fmt.Sprintf("批量发起未合并分支认领通知: 成功=%d 跳过=%d", res.NotifiedCount, res.SkippedCount),
		"branch_claim", "batch", "batch_notify",
		nil, res)

	c.JSON(http.StatusOK, res)
}
