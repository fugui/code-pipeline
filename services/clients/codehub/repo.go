package codehub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"code-pipeline/utils"
)

// RemoteRepoDetail 远程仓库基本信息详情
type RemoteRepoDetail struct {
	ID                                        uint    `json:"id"`
	Name                                      string  `json:"name"`
	NameWithNamespace                         string  `json:"name_with_namespace"`
	Path                                      string  `json:"path"`
	PathWithNamespace                         string  `json:"path_with_namespace"`
	Description                               string  `json:"description"`
	DefaultBranch                             string  `json:"default_branch"`
	MainRepositoryLanguage                    *string `json:"main_repository_language"`
	Visibility                                string  `json:"visibility"`
	Security                                  string  `json:"security"`
	NetworkType                               string  `json:"network_type"`
	IsKIA                                     bool    `json:"is_kia"`
	Archived                                  bool    `json:"archived"`
	EmptyRepo                                 bool    `json:"empty_repo"`
	MergeRequestsEnabled                      bool    `json:"merge_requests_enabled"`
	IssuesEnabled                             bool    `json:"issues_enabled"`
	WikiEnabled                               bool    `json:"wiki_enabled"`
	JobsEnabled                               bool    `json:"jobs_enabled"`
	ContainerRegistryEnabled                  bool    `json:"container_registry_enabled"`
	SharedRunnersEnabled                      bool    `json:"shared_runners_enabled"`
	PublicJobs                                bool    `json:"public_jobs"`
	LFSEnabled                                bool    `json:"lfs_enabled"`
	RequestAccessEnabled                      bool    `json:"request_access_enabled"`
	MergeMethod                               string  `json:"merge_method"`
	OnlyAllowMergeIfPipelineSucceeds          bool    `json:"only_allow_merge_if_pipeline_succeeds"`
	OnlyAllowMergeIfAllDiscussionsAreResolved bool    `json:"only_allow_merge_if_all_discussions_are_resolved"`
	ResolveOutdatedDiffDiscussions            bool    `json:"resolve_outdated_diff_discussions"`
	BranchCount                               int     `json:"branch_count"`
	TagCount                                  int     `json:"tag_count"`
	MemberCount                               int     `json:"member_count"`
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

// CreateRemoteRepo 在远程 Git 平台创建代码仓
func (c *HTTPClient) CreateRemoteRepo(ctx context.Context, name, groupPath string, groupID uint, tags, description string) (uint, string, string, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return 0, "", "", err
	}
	apiURL := baseURL + "/projects"

	payload, err := utils.RenderJSONTemplate(c.cfg.CreateRepoBody, map[string]string{
		"REPO_NAME":   name,
		"GROUP_PATH":  groupPath,
		"GROUP_ID":    strconv.Itoa(int(groupID)),
		"TAG_LIST":    FormatTagList(tags),
		"DESCRIPTION": description,
	})
	if err != nil {
		return 0, "", "", fmt.Errorf("failed to render create repo template: %w", err)
	}

	body, err := c.sendRequest(ctx, "POST", apiURL, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated}, "CreateRemoteRepo")
	if err != nil {
		return 0, "", "", fmt.Errorf("failed to create remote repo: %w", err)
	}

	var resp struct {
		ID      uint   `json:"id"`
		SSHURL  string `json:"ssh_url"`
		HTTPURL string `json:"http_url"`
	}

	if err := json.Unmarshal(body, &resp); err != nil {
		var wrapped struct {
			Status string `json:"status"`
			Result struct {
				ID      uint   `json:"id"`
				SSHURL  string `json:"ssh_url"`
				HTTPURL string `json:"http_url"`
			} `json:"result"`
		}
		if err2 := json.Unmarshal(body, &wrapped); err2 == nil && wrapped.Status == "success" {
			resp.ID = wrapped.Result.ID
			resp.SSHURL = wrapped.Result.SSHURL
			resp.HTTPURL = wrapped.Result.HTTPURL
		} else {
			return 0, "", "", fmt.Errorf("failed to parse create repo response: %w", err)
		}
	}

	return resp.ID, resp.SSHURL, resp.HTTPURL, nil
}

// GetRemoteRepoDetail 调用托管平台接口获取特定代码仓的详细信息
func (c *HTTPClient) GetRemoteRepoDetail(ctx context.Context, projectID string) (*RemoteRepoDetail, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}
	apiURL := fmt.Sprintf("%s/projects/%s", baseURL, projectID)

	body, err := c.sendRequest(ctx, "GET", apiURL, nil, utils.HTTPOptions{
		Headers: c.buildHeaders(false, nil),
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
		return &resp.Result, nil
	}

	var detail RemoteRepoDetail
	if err := json.Unmarshal(body, &detail); err != nil {
		return nil, fmt.Errorf("failed to parse project details JSON: %w", err)
	}

	return &detail, nil
}

// GetRemoteMrSetting 调用托管平台接口获取特定代码仓的 MR 设置信息
func (c *HTTPClient) GetRemoteMrSetting(ctx context.Context, projectID string) (*RemoteMrSetting, error) {
	baseURL, err := c.baseURL()
	if err != nil {
		return nil, err
	}
	apiURL := fmt.Sprintf("%s/projects/%s/merge_requests/settings", baseURL, projectID)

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
