package codehub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"code-pipeline/utils"
)

// FlexibleLanguage 兼容 CodeHub 返回数组 ["Go", "#00ADD8"]、字符串 "Go" 与 null 的主语言类型
type FlexibleLanguage string

// UnmarshalJSON 解析数组、字符串或 null 格式的主语言字段
func (f *FlexibleLanguage) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '[' {
		var arr []string
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return err
		}
		if len(arr) > 0 {
			*f = FlexibleLanguage(strings.TrimSpace(arr[0]))
		} else {
			*f = ""
		}
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return err
	}
	*f = FlexibleLanguage(strings.TrimSpace(s))
	return nil
}

// String 返回语言名称字符串
func (f FlexibleLanguage) String() string {
	return string(f)
}

// RemoteRepoDetail 远程仓库基本信息详情
type RemoteRepoDetail struct {
	ID                                        uint             `json:"id"`
	Name                                      string           `json:"name"`
	NameWithNamespace                         string           `json:"name_with_namespace"`
	Path                                      string           `json:"path"`
	PathWithNamespace                         string           `json:"path_with_namespace"`
	Description                               string           `json:"description"`
	DefaultBranch                             string           `json:"default_branch"`
	MainRepositoryLanguage                    FlexibleLanguage `json:"main_repository_language"`
	Visibility                                string           `json:"visibility"`
	Security                                  string           `json:"security"`
	NetworkType                               string           `json:"network_type"`
	IsKIA                                     bool             `json:"is_kia"`
	Archived                                  bool             `json:"archived"`
	EmptyRepo                                 bool             `json:"empty_repo"`
	MergeRequestsEnabled                      bool             `json:"merge_requests_enabled"`
	IssuesEnabled                             bool             `json:"issues_enabled"`
	WikiEnabled                               bool             `json:"wiki_enabled"`
	JobsEnabled                               bool             `json:"jobs_enabled"`
	ContainerRegistryEnabled                  bool             `json:"container_registry_enabled"`
	SharedRunnersEnabled                      bool             `json:"shared_runners_enabled"`
	PublicJobs                                bool             `json:"public_jobs"`
	LFSEnabled                                bool             `json:"lfs_enabled"`
	RequestAccessEnabled                      bool             `json:"request_access_enabled"`
	MergeMethod                               string           `json:"merge_method"`
	OnlyAllowMergeIfPipelineSucceeds          bool             `json:"only_allow_merge_if_pipeline_succeeds"`
	OnlyAllowMergeIfAllDiscussionsAreResolved bool             `json:"only_allow_merge_if_all_discussions_are_resolved"`
	ResolveOutdatedDiffDiscussions            bool             `json:"resolve_outdated_diff_discussions"`
	BranchCount                               int              `json:"branch_count"`
	TagCount                                  int              `json:"tag_count"`
	MemberCount                               int              `json:"member_count"`
	Statistics                                struct {
		CommitCount      int     `json:"commit_count"`
		StorageSize      float64 `json:"storage_size"`
		RepositorySize   float64 `json:"repository_size"`
		LfsObjectsSize   float64 `json:"lfs_objects_size"`
		JobArtifactsSize float64 `json:"job_artifacts_size"`
	} `json:"statistics"`
	Creator struct {
		ID       uint   `json:"id"`
		Name     string `json:"name"`
		Username string `json:"username"`
		Email    string `json:"email"`
		NameCn   string `json:"name_cn"`
	} `json:"creator"`
}

// RemoteMrSetting 远程代码仓 MR 设置详情
type RemoteMrSetting struct {
	MergeRequestSetting struct {
		ID                                 uint   `json:"id"`
		ProjectID                          uint   `json:"project_id"`
		DisableMergeBySelf                 bool   `json:"disable_merge_by_self"`
		CanForceMerge                      bool   `json:"can_force_merge"`
		ResetApprovalsOnPush               bool   `json:"reset_approvals_on_push"`
		ResetReviewersOnPush               bool   `json:"reset_reviewers_on_push"`
		ReviewMode                         string `json:"review_mode"`
		ApprovalRequiredReviewers          int    `json:"approval_required_reviewers"`
		ApprovalRequiredApprovers          int    `json:"approval_required_approvers"`
		OnlyCommitterCanApprove            bool   `json:"only_committer_can_approve"`
		CommitterMustCastTwoVotes          bool   `json:"committer_must_cast_two_votes"`
		OnlyAllowMergeIfVoteBiggerThan     int    `json:"only_allow_merge_if_vote_bigger_than"`
		MustPassQualityGate                bool   `json:"must_pass_quality_gate"`
		MrCodeCheck                        bool   `json:"mr_codecheck"`
		ForcedRebuildPipelineBeforeMerge   bool   `json:"forced_rebuild_pipeline_before_merge"`
		SourceBranchPipelineMustSucceeds   bool   `json:"source_branch_pipeline_must_succeeds"`
		NewestPremergePipelineMustSucceeds bool   `json:"newest_premerge_pipeline_must_succeeds"`
		MustRelateIssue                    bool   `json:"must_relate_issue"`
		NeedAllIssuesCheckPassed           bool   `json:"need_all_issues_check_passed"`
		DeleteSourceBranchWhenMerged       bool   `json:"delete_source_branch_when_merged"`
		AutoSquashMerge                    bool   `json:"auto_squash_merge"`
		ForbiddenGuestCreateMr             bool   `json:"forbidden_guest_create_mr"`
		CloseIssueWhenMrMerged             bool   `json:"close_issue_when_mr_merged"`
		EvaluationMergeGate                bool   `json:"evaluation_merge_gate"`
	} `json:"merge_request_setting"`
	OnlyAllowMergeIfAllDiscussionsAreResolved bool   `json:"only_allow_merge_if_all_discussions_are_resolved"`
	OnlyAllowMergeIfPipelineSucceeds          bool   `json:"only_allow_merge_if_pipeline_succeeds"`
	MergeMethod                               string `json:"merge_method"`
	OnlyAllowMergeIfVoteBiggerThan            int    `json:"only_allow_merge_if_vote_bigger_than"`
}

// escapeJSONStringContent 将普通字符串编码为可直接嵌入 JSON 字符串字面量内部的内容（不含首尾双引号）。
func escapeJSONStringContent(s string) string {
	b, err := json.Marshal(s)
	if err != nil || len(b) < 2 {
		return s
	}
	return string(b[1 : len(b)-1])
}

type createRepoResult struct {
	ID            uint   `json:"id"`
	SSHURL        string `json:"ssh_url"`
	HTTPURL       string `json:"http_url"`
	SSHURLToRepo  string `json:"ssh_url_to_repo"`
	HTTPURLToRepo string `json:"http_url_to_repo"`
}

func (r createRepoResult) urls() (string, string) {
	sshURL := r.SSHURL
	if sshURL == "" {
		sshURL = r.SSHURLToRepo
	}
	httpURL := r.HTTPURL
	if httpURL == "" {
		httpURL = r.HTTPURLToRepo
	}
	return sshURL, httpURL
}

// CreateRemoteRepo 在远程 Git 平台创建代码仓
func (c *HTTPClient) CreateRemoteRepo(ctx context.Context, name, groupPath string, groupID uint, tags, description string) (uint, string, string, error) {
	if groupID == 0 {
		return 0, "", "", fmt.Errorf("groupID must be positive")
	}

	baseURL, err := c.baseURL()
	if err != nil {
		return 0, "", "", err
	}
	apiURL := baseURL + "/projects"

	groupIDStr := strconv.FormatUint(uint64(groupID), 10)
	payload, err := utils.RenderJSONTemplate(c.cfg.CreateRepoBody, map[string]string{
		"REPO_NAME":    escapeJSONStringContent(name),
		"GROUP_PATH":   escapeJSONStringContent(groupPath),
		"GROUP_ID":     groupIDStr,
		"NAMESPACE_ID": groupIDStr,
		"TAG_LIST":     FormatTagList(tags),
		"DESCRIPTION":  escapeJSONStringContent(description),
	})
	if err != nil {
		return 0, "", "", fmt.Errorf("failed to render create repo template: %w", err)
	}

	// 兼容现网旧模板：统一强制 namespace_id 为数值型并移除 namespace_path
	if bodyMap, ok := payload.(map[string]interface{}); ok {
		bodyMap["namespace_id"] = groupID
		delete(bodyMap, "namespace_path")
	}

	body, err := c.sendRequest(ctx, "POST", apiURL, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated}, "CreateRemoteRepo")
	if err != nil {
		return 0, "", "", fmt.Errorf("failed to create remote repo: %w", err)
	}

	var wrapped struct {
		Status string           `json:"status"`
		Result createRepoResult `json:"result"`
	}
	if err := json.Unmarshal(body, &wrapped); err == nil && wrapped.Status == "success" && wrapped.Result.ID > 0 {
		sshURL, httpURL := wrapped.Result.urls()
		return wrapped.Result.ID, sshURL, httpURL, nil
	}

	var resp createRepoResult
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, "", "", fmt.Errorf("failed to parse create repo response: %w", err)
	}
	if resp.ID == 0 {
		return 0, "", "", fmt.Errorf("create repo response missing valid project id")
	}

	sshURL, httpURL := resp.urls()
	return resp.ID, sshURL, httpURL, nil
}

// RemoteVerifyService 远程 Merge Gate 校验服务信息（刻意忽略 private_key 等敏感凭据字段）
type RemoteVerifyService struct {
	ID              uint   `json:"id"`
	Name            string `json:"name"`
	Active          bool   `json:"active"`
	VerifyURL       string `json:"verify_url"`
	AppliedBranches string `json:"applied_branches"`
	AuthUser        string `json:"auth_user"`
}

// GetRemoteRepoDetail 调用托管平台接口获取特定代码仓的详细信息
func (c *HTTPClient) GetRemoteRepoDetail(ctx context.Context, projectID string) (*RemoteRepoDetail, error) {
	cache := repoDetailCacheFromContext(ctx)
	if cached, ok := cache.get(projectID); ok {
		return cached, nil
	}

	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}
	apiURL := fmt.Sprintf("%s/projects/%s", baseURL, projectID)

	body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
		Headers:     c.buildHeaders(false, nil),
		QueryParams: map[string]string{"statistics": "true"},
	}, []int{http.StatusOK}, "GetRemoteRepoDetail")
	if err != nil {
		return nil, err
	}

	type WrappedResp struct {
		Status string           `json:"status"`
		Result RemoteRepoDetail `json:"result"`
	}

	var resp WrappedResp
	if err := json.Unmarshal(body, &resp); err == nil && resp.Status == "success" && resp.Result.ID > 0 {
		cache.set(projectID, &resp.Result)
		return &resp.Result, nil
	}

	var detail RemoteRepoDetail
	if err := json.Unmarshal(body, &detail); err != nil {
		return nil, fmt.Errorf("failed to parse project details JSON: %w", err)
	}

	cache.set(projectID, &detail)
	return &detail, nil
}

// GetRemoteMrSetting 调用托管平台接口获取特定代码仓的 MR 设置信息（单数路径 /merge_requests/setting）
func (c *HTTPClient) GetRemoteMrSetting(ctx context.Context, projectID string) (*RemoteMrSetting, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}
	apiURL := fmt.Sprintf("%s/projects/%s/merge_requests/setting", baseURL, projectID)

	body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
		Headers: c.buildHeaders(false, nil),
	}, []int{http.StatusOK}, "GetRemoteMrSetting")
	if err != nil {
		return nil, err
	}

	type WrappedResp struct {
		Status string          `json:"status"`
		Result RemoteMrSetting `json:"result"`
	}

	var resp WrappedResp
	if err := json.Unmarshal(body, &resp); err == nil && resp.Status == "success" {
		return &resp.Result, nil
	}

	var setting RemoteMrSetting
	if err := json.Unmarshal(body, &setting); err != nil {
		return nil, fmt.Errorf("failed to parse mr settings JSON: %w", err)
	}

	return &setting, nil
}

// GetRemoteVerifyServices 获取特定代码仓注册的 MR 校验服务列表（抑制响应体日志防泄漏 private_key）
func (c *HTTPClient) GetRemoteVerifyServices(ctx context.Context, projectID string) ([]RemoteVerifyService, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}
	apiURL := fmt.Sprintf("%s/projects/%s/mr_verify_services", baseURL, projectID)

	body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
		Headers:         c.buildHeaders(false, nil),
		SuppressBodyLog: true,
	}, []int{http.StatusOK}, "GetRemoteVerifyServices")
	if err != nil {
		return nil, err
	}

	var wrappedResult struct {
		Status string                `json:"status"`
		Result []RemoteVerifyService `json:"result"`
	}
	if err := json.Unmarshal(body, &wrappedResult); err == nil && wrappedResult.Status == "success" {
		return wrappedResult.Result, nil
	}

	var wrappedObj struct {
		MRVerifyServices []RemoteVerifyService `json:"mr_verify_services"`
	}
	if err := json.Unmarshal(body, &wrappedObj); err == nil && wrappedObj.MRVerifyServices != nil {
		return wrappedObj.MRVerifyServices, nil
	}

	var list []RemoteVerifyService
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse mr_verify_services JSON: %w", err)
	}
	return list, nil
}

// RepoSecurityUpdatePayload 定义 PUT /projects/{id} 安全属性更新参数（visibility 与 security 必须成对传递）
type RepoSecurityUpdatePayload struct {
	Visibility           string `json:"visibility,omitempty"`
	Security             string `json:"security,omitempty"`
	RequestAccessEnabled *bool  `json:"request_access_enabled,omitempty"`
}

// UpdateRemoteRepoSecurity 调用 PUT /projects/{id} 更新代码仓安全属性与访问申请开关
func (c *HTTPClient) UpdateRemoteRepoSecurity(ctx context.Context, projectID string, payload RepoSecurityUpdatePayload) error {
	vis := strings.TrimSpace(payload.Visibility)
	sec := strings.TrimSpace(payload.Security)
	if (vis != "") != (sec != "") {
		return fmt.Errorf("visibility and security must be specified together")
	}
	if vis != "" {
		if vis != "private" && vis != "internal" {
			return fmt.Errorf("invalid visibility %q: must be private or internal", vis)
		}
		if sec != "confidential" && sec != "open_source" {
			return fmt.Errorf("invalid security %q: must be confidential or open_source", sec)
		}
	}
	if vis == "" && payload.RequestAccessEnabled == nil {
		return fmt.Errorf("at least one repo security field must be provided")
	}

	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}

	reqBody := make(map[string]interface{}, 3)
	if vis != "" {
		reqBody["visibility"] = vis
		reqBody["security"] = sec
	}
	if payload.RequestAccessEnabled != nil {
		reqBody["request_access_enabled"] = *payload.RequestAccessEnabled
	}

	apiURL := fmt.Sprintf("%s/projects/%s", baseURL, projectID)
	_, err = c.sendRequest(ctx, http.MethodPut, apiURL, reqBody, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK}, "UpdateRemoteRepoSecurity")
	return err
}

// UpdateRemoteMrSetting 调用 PUT /projects/{id}/merge_requests/setting 局部更新代码仓 MR 设置（含外层字段）
func (c *HTTPClient) UpdateRemoteMrSetting(ctx context.Context, projectID string, patch map[string]interface{}) error {
	if len(patch) == 0 {
		return fmt.Errorf("mr setting patch cannot be empty")
	}
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}

	apiURL := fmt.Sprintf("%s/projects/%s/merge_requests/setting", baseURL, projectID)
	_, err = c.sendRequest(ctx, http.MethodPut, apiURL, patch, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK}, "UpdateRemoteMrSetting")
	return err
}

// VerifyServicePayload 定义 Create/Update MR 校验服务全量请求载荷（含 applied_branches）
type VerifyServicePayload struct {
	Name            string `json:"name"`
	Active          bool   `json:"active"`
	VerifyURL       string `json:"verify_url"`
	AppliedBranches string `json:"applied_branches"`
	AuthUser        string `json:"auth_user"`
	PrivateKey      string `json:"private_key"`
}

func validateVerifyServicePayload(input VerifyServicePayload) (VerifyServicePayload, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.VerifyURL = strings.TrimSpace(input.VerifyURL)
	input.AppliedBranches = strings.TrimSpace(input.AppliedBranches)
	input.AuthUser = strings.TrimSpace(input.AuthUser)
	if input.Name == "" {
		return input, fmt.Errorf("verify service name is required")
	}
	if input.VerifyURL == "" {
		return input, fmt.Errorf("verify service verify_url is required")
	}
	if input.AppliedBranches == "" {
		return input, fmt.Errorf("verify service applied_branches is required")
	}
	return input, nil
}

func decodeRemoteVerifyService(body []byte) (*RemoteVerifyService, error) {
	var wrapped struct {
		Status string              `json:"status"`
		Result RemoteVerifyService `json:"result"`
	}
	if err := json.Unmarshal(body, &wrapped); err == nil && wrapped.Status == "success" && wrapped.Result.ID > 0 {
		return &wrapped.Result, nil
	}
	var item RemoteVerifyService
	if err := json.Unmarshal(body, &item); err != nil {
		return nil, fmt.Errorf("failed to parse mr_verify_service JSON: %w", err)
	}
	return &item, nil
}

// CreateRemoteVerifyService 注册 Merge Gate MR 校验服务（抑制请求/响应日志防泄漏 private_key）
func (c *HTTPClient) CreateRemoteVerifyService(ctx context.Context, projectID string, input VerifyServicePayload) (*RemoteVerifyService, error) {
	validated, err := validateVerifyServicePayload(input)
	if err != nil {
		return nil, err
	}
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}

	apiURL := fmt.Sprintf("%s/projects/%s/mr_verify_services", baseURL, projectID)
	body, err := c.sendRequest(ctx, http.MethodPost, apiURL, validated, utils.HTTPOptions{
		Headers:         c.buildHeaders(true, nil),
		SuppressBodyLog: true,
	}, []int{http.StatusOK, http.StatusCreated}, "CreateRemoteVerifyService")
	if err != nil {
		return nil, err
	}
	return decodeRemoteVerifyService(body)
}

// UpdateRemoteVerifyService 全量更新已注册的 Merge Gate MR 校验服务（必传 applied_branches 等全量字段）
func (c *HTTPClient) UpdateRemoteVerifyService(ctx context.Context, projectID string, serviceID uint, input VerifyServicePayload) (*RemoteVerifyService, error) {
	if serviceID == 0 {
		return nil, fmt.Errorf("verify service id must be positive")
	}
	validated, err := validateVerifyServicePayload(input)
	if err != nil {
		return nil, err
	}
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}

	apiURL := fmt.Sprintf("%s/projects/%s/mr_verify_services/%d", baseURL, projectID, serviceID)
	body, err := c.sendRequest(ctx, http.MethodPut, apiURL, validated, utils.HTTPOptions{
		Headers:         c.buildHeaders(true, nil),
		SuppressBodyLog: true,
	}, []int{http.StatusOK}, "UpdateRemoteVerifyService")
	if err != nil {
		return nil, err
	}
	return decodeRemoteVerifyService(body)
}

// DeleteRemoteVerifyService 删除已注册的 Merge Gate MR 校验服务
func (c *HTTPClient) DeleteRemoteVerifyService(ctx context.Context, projectID string, serviceID uint) error {
	if serviceID == 0 {
		return fmt.Errorf("verify service id must be positive")
	}
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}

	apiURL := fmt.Sprintf("%s/projects/%s/mr_verify_services/%d", baseURL, projectID, serviceID)
	_, err = c.sendRequest(ctx, http.MethodDelete, apiURL, nil, utils.HTTPOptions{
		Headers:         c.buildHeaders(false, nil),
		SuppressBodyLog: true,
	}, []int{http.StatusOK, http.StatusNoContent}, "DeleteRemoteVerifyService")
	return err
}

// ArchiveRemoteRepo 调用 POST /projects/{id}/archive 将远端代码仓设为只读归档态
func (c *HTTPClient) ArchiveRemoteRepo(ctx context.Context, projectID string) error {
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}
	apiURL := fmt.Sprintf("%s/projects/%s/archive", baseURL, strings.TrimSpace(projectID))
	_, err = c.sendRequest(ctx, http.MethodPost, apiURL, nil, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated, http.StatusNoContent}, "ArchiveRemoteRepo")
	return err
}

// UnarchiveRemoteRepo 调用 POST /projects/{id}/unarchive 恢复远端归档代码仓
func (c *HTTPClient) UnarchiveRemoteRepo(ctx context.Context, projectID string) error {
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}
	apiURL := fmt.Sprintf("%s/projects/%s/unarchive", baseURL, strings.TrimSpace(projectID))
	_, err = c.sendRequest(ctx, http.MethodPost, apiURL, nil, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated, http.StatusNoContent}, "UnarchiveRemoteRepo")
	return err
}
