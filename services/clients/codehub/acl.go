package codehub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"code-pipeline/utils"
)

// RemoteMemberRole 成员所属角色明细
type RemoteMemberRole struct {
	AccessLevel int         `json:"access_level"`
	ExpiresAt   *string     `json:"expires_at"`
	RoleName    string      `json:"role_name"`
	RoleType    string      `json:"role_type"`
	Type        string      `json:"type"`
	SourceName  string      `json:"source_name"`
	Group       interface{} `json:"group"`
	Branches    interface{} `json:"branches"`
}

// RemoteRepoMember 远程代码仓成员信息
type RemoteRepoMember struct {
	ID                    uint               `json:"id"`
	Name                  string             `json:"name"`
	NameCn                string             `json:"name_cn"`
	Username              string             `json:"username"`
	AvatarURL             string             `json:"avatar_url"`
	Email                 string             `json:"email"`
	AccessLevel           int                `json:"access_level"`
	ExpiresAt             *string            `json:"expires_at"`
	Type                  string             `json:"type"`
	State                 string             `json:"state"`
	WebURL                string             `json:"web_url"`
	IsCurrentSourceMember bool               `json:"is_current_source_member"`
	JoinWay               string             `json:"join_way"`
	DomainGroup           *string            `json:"domain_group"`
	InheritFrom           *string            `json:"inherit_from"`
	InheritFromPath       *string            `json:"inherit_from_path"`
	SourceName            string             `json:"source_name"`
	NewMemberRoles        []RemoteMemberRole `json:"new_member_roles"`
	CommitterSystemFrom   bool               `json:"committer_system_from"`
}

// IsCommitter 判断当前成员是否具备 Committer 角色
func (m *RemoteRepoMember) IsCommitter() bool {
	if m.CommitterSystemFrom {
		return true
	}
	for _, role := range m.NewMemberRoles {
		if strings.EqualFold(role.RoleName, "committer") || strings.Contains(strings.ToLower(role.RoleName), "committer") {
			return true
		}
	}
	return false
}

// ConfigureRemoteACL 在远程 Git 平台授权成员/用户组
func (c *HTTPClient) ConfigureRemoteACL(ctx context.Context, targetType, targetID, principalType, principalID string, accessLevel int) error {
	baseURL, err := c.baseURL()
	if err != nil {
		return err
	}

	var apiURL string
	switch targetType {
	case "repository":
		apiURL = fmt.Sprintf("%s/projects/%s/members", baseURL, targetID)
	case "group":
		apiURL = fmt.Sprintf("%s/groups/%s/members", baseURL, targetID)
	default:
		return fmt.Errorf("invalid target type: %s", targetType)
	}

	payload, err := utils.RenderJSONTemplate(c.cfg.ConfigureACLBody, map[string]string{
		"PRINCIPAL_TYPE": principalType,
		"PRINCIPAL_ID":   principalID,
		"ACCESS_LEVEL":   strconv.Itoa(accessLevel),
	})
	if err != nil {
		return fmt.Errorf("failed to render configure ACL template: %w", err)
	}

	_, err = c.sendRequest(ctx, "POST", apiURL, payload, utils.HTTPOptions{
		Headers: c.buildHeaders(true, nil),
	}, []int{http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent}, "ConfigureRemoteACL")
	if err != nil {
		return fmt.Errorf("failed to configure remote ACL: %w", err)
	}
	return nil
}

// GetRemoteRepoMembers 获取特定代码仓的全量成员列表（走 /members/all 并按 x-next-page 串行翻页）
func (c *HTTPClient) GetRemoteRepoMembers(ctx context.Context, projectID string) ([]RemoteRepoMember, error) {
	rawBaseURL := strings.TrimSpace(c.cfg.GetMembersURL)
	if rawBaseURL == "" {
		baseURL, err := c.baseURL()
		if err != nil {
			return nil, err
		}
		rawBaseURL = fmt.Sprintf("%s/projects/%s/members/all", baseURL, projectID)
	} else {
		rawBaseURL = strings.ReplaceAll(rawBaseURL, "{REPO_ID}", projectID)
		rawBaseURL = strings.ReplaceAll(rawBaseURL, "{PROJECT_ID}", projectID)
	}

	parsedBase, err := url.Parse(rawBaseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid members URL %q: %w", rawBaseURL, err)
	}

	const (
		perPage  = 100
		maxPages = 200
	)
	var allMembers []RemoteRepoMember
	page := 1

	for i := 0; i < maxPages; i++ {
		pageURL := *parsedBase
		q := pageURL.Query()
		q.Set("page", strconv.Itoa(page))
		q.Set("per_page", strconv.Itoa(perPage))
		pageURL.RawQuery = q.Encode()

		body, headers, reqErr := c.sendRequestWithMeta(ctx, "GET", pageURL.String(), nil, utils.HTTPOptions{
			Headers: c.buildHeaders(false, nil),
		}, []int{http.StatusOK}, "GetRemoteRepoMembers")
		if reqErr != nil {
			return nil, reqErr
		}

		var pageMembers []RemoteRepoMember
		var resp struct {
			Status string             `json:"status"`
			Result []RemoteRepoMember `json:"result"`
		}
		if uErr := json.Unmarshal(body, &resp); uErr == nil && resp.Status == "success" {
			pageMembers = resp.Result
		} else if uErr2 := json.Unmarshal(body, &pageMembers); uErr2 != nil {
			return nil, fmt.Errorf("failed to parse members JSON on page %d: %w", page, uErr2)
		}

		allMembers = append(allMembers, pageMembers...)

		nextPageStr := strings.TrimSpace(headers.Get("x-next-page"))
		if nextPageStr == "" {
			break
		}
		nextPage, convErr := strconv.Atoi(nextPageStr)
		if convErr != nil || nextPage <= page {
			break
		}
		page = nextPage
	}

	return allMembers, nil
}
