package codehub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"code-pipeline/utils"
)

// RemoteProtectedBranchUser 保护分支指定推/合人员摘要
type RemoteProtectedBranchUser struct {
	ID       uint   `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	NameCn   string `json:"name_cn"`
}

// RemoteProtectedBranchAction CodeHub 保护分支动作权限描述
type RemoteProtectedBranchAction struct {
	Action      string `json:"action"`
	AccessLevel int    `json:"access_level"`
}

// RemoteProtectedBranch 远程保护分支规则详情（对齐 CodeHub api/v4 布尔组与指定名单）
type RemoteProtectedBranch struct {
	ID                 uint                          `json:"id"`
	Name               string                        `json:"name"`
	DevelopersCanPush  bool                          `json:"developers_can_push"`
	DevelopersCanMerge bool                          `json:"developers_can_merge"`
	CommitterCanPush   bool                          `json:"committer_can_push"`
	CommitterCanMerge  bool                          `json:"committer_can_merge"`
	MasterCanPush      bool                          `json:"master_can_push"`
	MasterCanMerge     bool                          `json:"master_can_merge"`
	MaintainerCanPush  bool                          `json:"maintainer_can_push"`
	MaintainerCanMerge bool                          `json:"maintainer_can_merge"`
	OwnerCanPush       bool                          `json:"owner_can_push"`
	OwnerCanMerge      bool                          `json:"owner_can_merge"`
	NoOneCanPush       bool                          `json:"no_one_can_push"`
	NoOneCanMerge      bool                          `json:"no_one_can_merge"`
	PushUsers          []RemoteProtectedBranchUser   `json:"push_users"`
	MergeUsers         []RemoteProtectedBranchUser   `json:"merge_users"`
	Actions            []RemoteProtectedBranchAction `json:"actions"`
}

// HasPushPermission 判断是否允许任何人直推（no_one_can_push==false 或存在直推白名单人员/角色）
func (b *RemoteProtectedBranch) HasPushPermission() bool {
	if !b.NoOneCanPush {
		return true
	}
	if len(b.PushUsers) > 0 {
		return true
	}
	return b.DevelopersCanPush || b.CommitterCanPush || b.MasterCanPush || b.MaintainerCanPush || b.OwnerCanPush
}

// HasMergePermission 判断是否存在合法可合入角色或指定可合入人员
func (b *RemoteProtectedBranch) HasMergePermission() bool {
	if !b.NoOneCanMerge {
		return true
	}
	if len(b.MergeUsers) > 0 {
		return true
	}
	return b.DevelopersCanMerge || b.CommitterCanMerge || b.MasterCanMerge || b.MaintainerCanMerge || b.OwnerCanMerge
}

// IsEmptyRule 判断是否为旧建仓产生的“全员无权空规则”（无人可推且无人可合入）
func (b *RemoteProtectedBranch) IsEmptyRule() bool {
	return !b.HasPushPermission() && !b.HasMergePermission()
}

// PushAllowedSummary 返回允许直推的角色或人员说明，供诊断展示
func (b *RemoteProtectedBranch) PushAllowedSummary() string {
	var roles []string
	if b.DevelopersCanPush {
		roles = append(roles, "Developer")
	}
	if b.CommitterCanPush {
		roles = append(roles, "Committer")
	}
	if b.MasterCanPush {
		roles = append(roles, "Master")
	}
	if b.MaintainerCanPush {
		roles = append(roles, "Maintainer")
	}
	if b.OwnerCanPush {
		roles = append(roles, "Owner")
	}
	for _, u := range b.PushUsers {
		if u.Username != "" {
			roles = append(roles, u.Username)
		} else if u.Name != "" {
			roles = append(roles, u.Name)
		}
	}
	if len(roles) == 0 && !b.NoOneCanPush {
		return "no_one_can_push=false"
	}
	return strings.Join(roles, ", ")
}

// RemoteBranchDetail 用于分支大盘审计的分支详情
type RemoteBranchDetail struct {
	Name            string    `json:"name"`
	LastCommitHash  string    `json:"last_commit_hash"`
	LastCommitTime  time.Time `json:"last_commit_time"`
	LastAuthor      string    `json:"last_author"`
	LastAuthorEmail string    `json:"last_author_email"`
	IsMerged        bool      `json:"is_merged"`
	IsProtected     bool      `json:"is_protected"`
}

// CreateRemoteBranch 在远程 Git 平台创建分支
func (c *HTTPClient) CreateRemoteBranch(ctx context.Context, projectID, branchName, ref string) error {
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}
	apiURL := fmt.Sprintf("%s/projects/%s/branches", baseURL, projectID)

	payload, err := utils.RenderJSONTemplate(c.cfg.CreateBranchBody, map[string]string{
		"BRANCH_NAME": branchName,
		"SOURCE_REF":  ref,
	})
	if err != nil {
		return fmt.Errorf("failed to render create branch template: %w", err)
	}

	_, err = c.sendRequest(ctx, "POST", apiURL, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated, http.StatusAccepted}, "CreateRemoteBranch")
	if err != nil {
		return fmt.Errorf("failed to create remote branch: %w", err)
	}
	return nil
}

// DeleteRemoteBranch 在远程 Git 平台物理删除指定分支
func (c *HTTPClient) DeleteRemoteBranch(ctx context.Context, projectID, branchName string) error {
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}
	encodedBranch := url.PathEscape(branchName)
	apiURL := fmt.Sprintf("%s/projects/%s/repository/branches/%s", baseURL, projectID, encodedBranch)

	_, err = c.sendRequest(ctx, "DELETE", apiURL, nil, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusNoContent, http.StatusAccepted}, "DeleteRemoteBranch")
	if err != nil {
		return fmt.Errorf("failed to delete remote branch %s: %w", branchName, err)
	}
	return nil
}

// ConfigureBranchProtection 在远程 Git 平台设置保护分支规则
func (c *HTTPClient) ConfigureBranchProtection(ctx context.Context, projectID, branchPattern string) error {
	name := strings.TrimSpace(branchPattern)
	if name == "" {
		return fmt.Errorf("protected branch name cannot be empty")
	}
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}

	// 两步建规（实测结论）：POST 只能建空规则（角色字段全部被静默忽略），
	// push/merge 角色必须经 PUT /repository/branches/protect 以 access_level_string 写入。
	apiURL := fmt.Sprintf("%s/projects/%s/protected_branches", baseURL, projectID)
	var payload interface{} = map[string]string{"name": name}
	if strings.TrimSpace(c.cfg.ConfigureProtectionBody) != "" {
		rendered, renderErr := utils.RenderJSONTemplate(c.cfg.ConfigureProtectionBody, map[string]string{
			"BRANCH_PATTERN": name,
		})
		if renderErr != nil {
			return fmt.Errorf("failed to render branch protection template: %w", renderErr)
		}
		payload = rendered
	}

	_, err = c.sendRequest(ctx, "POST", apiURL, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent}, "ConfigureBranchProtection")
	if err != nil && !IsProtectedBranchExistsErr(err) {
		return fmt.Errorf("failed to configure branch protection: %w", err)
	}

	pushLevels := strings.TrimSpace(c.cfg.ProtectPushLevels)
	mergeLevels := strings.TrimSpace(c.cfg.ProtectMergeLevels)
	if mergeLevels == "" {
		mergeLevels = "35,40,50"
	}
	emptyUser := ""
	if err := c.UpdateProtectedBranch(ctx, projectID, UpdateProtectedBranchInput{
		Name:              name,
		PushAccessLevels:  &pushLevels,
		MergeAccessLevels: &mergeLevels,
		PushUser:          &emptyUser,
	}); err != nil {
		return fmt.Errorf("failed to configure branch protection roles: %w", err)
	}
	return nil
}

// GetRemoteProtectedBranches 查询代码仓全部保护分支规则
func (c *HTTPClient) GetRemoteProtectedBranches(ctx context.Context, projectID string) ([]RemoteProtectedBranch, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}
	apiURL := fmt.Sprintf("%s/projects/%s/protected_branches", baseURL, projectID)

	body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
		Headers: c.buildHeaders(false, nil),
	}, []int{http.StatusOK}, "GetRemoteProtectedBranches")
	if err != nil {
		return nil, err
	}

	var wrappedCodeHub struct {
		Total             int                     `json:"total"`
		ProtectedBranches []RemoteProtectedBranch `json:"protected_branches"`
	}
	if err := json.Unmarshal(body, &wrappedCodeHub); err == nil && wrappedCodeHub.ProtectedBranches != nil {
		return wrappedCodeHub.ProtectedBranches, nil
	}

	var wrappedResult struct {
		Status string                  `json:"status"`
		Result []RemoteProtectedBranch `json:"result"`
	}
	if err := json.Unmarshal(body, &wrappedResult); err == nil && wrappedResult.Status == "success" {
		return wrappedResult.Result, nil
	}

	var list []RemoteProtectedBranch
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse protected branches JSON: %w", err)
	}
	return list, nil
}

// GetRemoteProjectBranchCount 获取特定代码仓的分支总数
func (c *HTTPClient) GetRemoteProjectBranchCount(ctx context.Context, projectID string) (int, error) {
	detail, err := c.GetRemoteRepoDetail(ctx, projectID)
	if err != nil {
		return 0, err
	}
	return detail.BranchCount, nil
}

// GetRemoteBranchesDetail 分页获取包含最后 Commit 信息的全量分支明细
func (c *HTTPClient) GetRemoteBranchesDetail(ctx context.Context, projectID string, branchCount int) ([]RemoteBranchDetail, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}

	perPage := 100
	totalPages := 1
	if branchCount > 0 {
		totalPages = (branchCount + perPage - 1) / perPage
	}

	reqHeaders := c.buildHeaders(true, nil)
	var allBranches []RemoteBranchDetail

	for page := 1; page <= totalPages; page++ {
		apiURL := fmt.Sprintf("%s/projects/%s/repository/branches?page=%d&per_page=%d", baseURL, projectID, page, perPage)

		body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
			Headers: reqHeaders,
		}, []int{http.StatusOK}, "GetRemoteBranchesDetail")
		if err != nil {
			return nil, err
		}

		type CodehubBranchResp struct {
			Name      string `json:"name"`
			Merged    bool   `json:"merged"`
			Protected bool   `json:"protected"`
			Commit    struct {
				ID            string    `json:"id"`
				CommittedDate time.Time `json:"committed_date"`
				AuthorName    string    `json:"author_name"`
				AuthorEmail   string    `json:"author_email"`
			} `json:"commit"`
		}

		type RemoteResp struct {
			Status string              `json:"status"`
			Result []CodehubBranchResp `json:"result"`
		}

		var pageItems []CodehubBranchResp
		var resp RemoteResp
		if err := json.Unmarshal(body, &resp); err == nil && resp.Status == "success" {
			pageItems = resp.Result
		} else {
			var list []CodehubBranchResp
			if err := json.Unmarshal(body, &list); err != nil {
				return nil, fmt.Errorf("failed to parse page %d branches JSON: %w", page, err)
			}
			pageItems = list
		}

		for _, item := range pageItems {
			allBranches = append(allBranches, RemoteBranchDetail{
				Name:            item.Name,
				LastCommitHash:  item.Commit.ID,
				LastCommitTime:  item.Commit.CommittedDate,
				LastAuthor:      item.Commit.AuthorName,
				LastAuthorEmail: strings.TrimSpace(item.Commit.AuthorEmail),
				IsMerged:        item.Merged,
				IsProtected:     item.Protected,
			})
		}

		if len(pageItems) < perPage {
			break
		}
	}

	return allBranches, nil
}

// CreateEmptyProtectedBranch 调用 POST /projects/{id}/protected_branches 创建保护分支规则（两步建规第一步）
func (c *HTTPClient) CreateEmptyProtectedBranch(ctx context.Context, projectID, branchName string) error {
	name := strings.TrimSpace(branchName)
	if name == "" {
		return fmt.Errorf("protected branch name cannot be empty")
	}
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}

	apiURL := fmt.Sprintf("%s/projects/%s/protected_branches", baseURL, projectID)
	payload := map[string]string{"name": name}
	_, err = c.sendRequest(ctx, http.MethodPost, apiURL, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated}, "CreateEmptyProtectedBranch")
	return err
}

// UpdateProtectedBranchInput 定义 PUT /projects/{id}/repository/branches/protect 局部更新参数
// 使用指针类型以精确区分“未传字段（保持原值）”与“显式传空字符串（如 push_access_levels=\"\" 禁直推）”
type UpdateProtectedBranchInput struct {
	Name              string
	PushAccessLevels  *string
	MergeAccessLevels *string
	PushUser          *string
	MergeUser         *string
}

// UpdateProtectedBranch 调用 PUT /projects/{id}/repository/branches/protect 局部更新保护分支权限角色
// 注意：push/merge 角色必须放在 access_level_string 包裹对象内（现网 A/B 实验实测顶层同名字段会被服务端误解，push 不生效且 merge 被清乱）
func (c *HTTPClient) UpdateProtectedBranch(ctx context.Context, projectID string, req UpdateProtectedBranchInput) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return fmt.Errorf("protected branch name cannot be empty")
	}
	if req.PushAccessLevels == nil &&
		req.MergeAccessLevels == nil &&
		req.PushUser == nil &&
		req.MergeUser == nil {
		return fmt.Errorf("at least one protected branch permission field must be provided")
	}

	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}

	payload := map[string]interface{}{
		"name": name,
	}
	if req.PushAccessLevels != nil || req.MergeAccessLevels != nil {
		accessLevelString := map[string]string{}
		if req.PushAccessLevels != nil {
			accessLevelString["push_access_levels"] = *req.PushAccessLevels
		}
		if req.MergeAccessLevels != nil {
			accessLevelString["merge_access_levels"] = *req.MergeAccessLevels
		}
		payload["access_level_string"] = accessLevelString
	}
	if req.PushUser != nil {
		payload["push_user"] = *req.PushUser
	}
	if req.MergeUser != nil {
		payload["merge_user"] = *req.MergeUser
	}

	apiURL := fmt.Sprintf("%s/projects/%s/repository/branches/protect", baseURL, projectID)
	_, err = c.sendRequest(ctx, http.MethodPut, apiURL, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK}, "UpdateProtectedBranch")
	return err
}
