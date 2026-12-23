package codehub

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"code-pipeline/models"
	"code-pipeline/services/svcerr"
	"code-pipeline/utils"
)

type oauthUserIDCtxKey struct{}

// WithOAuthUserID 在上下文中附加发起本次交互式请求的平台用户 ID（0 时原样返回）
func WithOAuthUserID(ctx context.Context, userID uint) context.Context {
	if userID == 0 {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, oauthUserIDCtxKey{}, userID)
}

// OAuthUserIDFromContext 从上下文读取发起本次请求的平台用户 ID（未设置返回 0）
func OAuthUserIDFromContext(ctx context.Context) uint {
	if ctx == nil {
		return 0
	}
	if v, ok := ctx.Value(oauthUserIDCtxKey{}).(uint); ok {
		return v
	}
	return 0
}

// OAuthTokenResolver 抽象用户 OAuth 凭证解析能力，避免领域服务直接依赖认证域实现
type OAuthTokenResolver interface {
	Enabled() bool
	ResolveAccessToken(ctx context.Context, userID uint) (token, source string, err error)
	Status(ctx context.Context, userID uint) models.UserOAuthStatus
}

// DelegatedTokenCandidate 表示后台只读巡检可兜底使用的已授权候选凭证
type DelegatedTokenCandidate struct {
	UserID  uint
	TokenID uint
	Token   string
	Source  string
}

// RepoScopedOAuthResolver 由支持一人多仓分仓解析的管理器实现
type RepoScopedOAuthResolver interface {
	ResolveAccessTokenForRepo(ctx context.Context, userID uint, repoPath string) (token, source string, err error)
}

// DelegatedOAuthResolver 由支持后台只读巡检多授权顺延兜底的管理器实现
type DelegatedOAuthResolver interface {
	Enabled() bool
	ResolveDelegatedTokensForRepo(ctx context.Context, repoPath string, preferredUserID uint) []DelegatedTokenCandidate
}

// IsUserIdentity 判断身份标识是否为用户本人 OAuth 身份
func IsUserIdentity(identity string) bool {
	return strings.HasPrefix(identity, "user:")
}

// ResolveRepoResourcePath 提取目标代码仓用于 CodeHub 仓库级 OAuth 授权校验的规范路径（如 org/team/repo）。
func ResolveRepoResourcePath(repo *models.ManagedRepository, groupFullPath string) string {
	if repo == nil {
		return ""
	}
	for _, rawURL := range []string{repo.HTTPURL, repo.SSHURL} {
		if p := strings.Trim(strings.TrimSpace(utils.ExtractRepoPath(rawURL)), "/"); p != "" && models.IsValidCodeHubOAuthResource(p) {
			return p
		}
	}
	gp := strings.Trim(strings.TrimSpace(groupFullPath), "/")
	if gp == "" {
		gp = strings.Trim(strings.TrimSpace(repo.ManagedGroup.FullPath), "/")
	}
	name := strings.Trim(strings.TrimSpace(repo.Name), "/")
	candidate := name
	if gp != "" && name != "" {
		candidate = gp + "/" + name
	} else if gp != "" {
		candidate = gp
	}
	if models.IsValidCodeHubOAuthResource(candidate) {
		return candidate
	}
	return ""
}

// DeriveUserClient 基于基础客户端派生使用指定用户 Bearer token 的只读/写客户端。
// 默认移除服务 private-token（除非 cfg.CodeHubOAuth.KeepServiceToken=true），并支持切换到 user_api_base_url。
func DeriveUserClient(baseClient Client, cfg *models.Config, token string) (Client, bool) {
	if baseClient == nil || strings.TrimSpace(token) == "" {
		return baseClient, false
	}
	provider, ok := baseClient.(IdentityClientProvider)
	if !ok {
		return baseClient, false
	}
	extra := map[string]string{"Authorization": "Bearer " + token}
	if cfg == nil || !cfg.CodeHubOAuth.KeepServiceToken {
		// 默认移除服务 private-token，确保 CodeHub 侧身份唯一
		extra["private-token"] = ""
	}
	derived := provider.WithExtraHeaders(extra)
	if cfg != nil && strings.TrimSpace(cfg.CodeHubOAuth.UserAPIBaseURL) != "" {
		if baseProvider, ok := derived.(IdentityClientProvider); ok {
			derived = baseProvider.WithBaseURL(cfg.CodeHubOAuth.UserAPIBaseURL)
		}
	}
	return derived, true
}

func fallbackReasonFromTokenErr(err error) string {
	reason := "no_token"
	if err != nil && !errors.Is(err, svcerr.ErrOAuthUnavailable) {
		reason = "resolve_error"
	}
	if err != nil && strings.Contains(err.Error(), "failed to decrypt") {
		reason = "decrypt_error"
	}
	return reason
}

// ResolveIdentityClient 解析本次操作的 CodeHub 调用客户端与审计身份标记。
// 身份优先级：用户 OAuth token（Bearer，默认移除服务 private-token）→ 平台服务 token 回落。
// 若管理器实现 RepoScopedOAuthResolver，则按 repoPath 在该用户的多仓凭证中精准选取。
func ResolveIdentityClient(
	ctx context.Context,
	baseClient Client,
	oauthResolver OAuthTokenResolver,
	cfg *models.Config,
	userID uint,
	repoPath string,
) (Client, string) {
	if baseClient == nil {
		return nil, "service"
	}
	if oauthResolver == nil || !oauthResolver.Enabled() || userID == 0 {
		return baseClient, "service"
	}

	var (
		token  string
		source string
		err    error
	)
	if scoped, ok := oauthResolver.(RepoScopedOAuthResolver); ok {
		token, source, err = scoped.ResolveAccessTokenForRepo(ctx, userID, repoPath)
		if err != nil || strings.TrimSpace(token) == "" {
			if err == nil || errors.Is(err, svcerr.ErrOAuthUnavailable) {
				st := oauthResolver.Status(ctx, userID)
				if st.Authorized && !st.HasGlobalGrant && len(st.GrantedResources) > 0 &&
					!models.ContainsCodeHubOAuthResource(st.GrantedResources, repoPath) {
					return baseClient, "service(fallback:resource_mismatch)"
				}
			}
			return baseClient, fmt.Sprintf("service(fallback:%s)", fallbackReasonFromTokenErr(err))
		}
	} else {
		st := oauthResolver.Status(ctx, userID)
		if st.Authorized && !st.HasGlobalGrant && len(st.GrantedResources) > 0 {
			if !models.ContainsCodeHubOAuthResource(st.GrantedResources, repoPath) {
				return baseClient, "service(fallback:resource_mismatch)"
			}
		}
		token, source, err = oauthResolver.ResolveAccessToken(ctx, userID)
		if err != nil || strings.TrimSpace(token) == "" {
			return baseClient, fmt.Sprintf("service(fallback:%s)", fallbackReasonFromTokenErr(err))
		}
	}

	if derived, ok := DeriveUserClient(baseClient, cfg, token); ok {
		return derived, fmt.Sprintf("user:%d(%s)", userID, source)
	}
	return baseClient, "service(fallback:client_not_supported)"
}
