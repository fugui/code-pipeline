package models

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"
	"unicode"
)

// OAuth Provider 常量
const (
	OAuthProviderCodeHub = "codehub"
)

// UserOAuthToken 状态常量
const (
	OAuthTokenStatusActive  = "active"
	OAuthTokenStatusInvalid = "invalid"
	OAuthTokenStatusRevoked = "revoked"
)

// CodeHub OAuth 仓库级授权默认资源类型与长度约束
const (
	DefaultCodeHubOAuthResourceType    = "project"
	MaxCodeHubOAuthResourceItemLen     = 256
	MaxCodeHubOAuthResourceKeyLen      = 256
	MaxCodeHubOAuthGrantedResourcesLen = 2048
)

// UserOAuthToken 存储用户对 CodeHub 的 OAuth 授权凭证（支持同用户多仓并行存储）。
// AccessToken/RefreshToken 仅以 AES-256-GCM 密文落库（见 utils.EncryptAESGCM），任何 API 出参与日志均不得出现明文。
type UserOAuthToken struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	UserID           uint       `gorm:"uniqueIndex:idx_pipeline_user_oauth_provider_res;not null" json:"user_id"` // 平台 users.id
	Provider         string     `gorm:"uniqueIndex:idx_pipeline_user_oauth_provider_res;size:32;not null;default:'codehub'" json:"provider"`
	ResourceKey      string     `gorm:"uniqueIndex:idx_pipeline_user_oauth_provider_res;size:256;not null;default:''" json:"resource_key"` // 归一化资源键（空串=通用授权）
	AccessTokenEnc   string     `gorm:"type:text;not null" json:"-"`                                                                       // 密文，永不出参
	RefreshTokenEnc  string     `gorm:"type:text;not null" json:"-"`                                                                       // 密文，永不出参
	TokenType        string     `gorm:"size:32;not null;default:'Bearer'" json:"token_type"`
	ExpiresAt        time.Time  `gorm:"index:idx_pipeline_oauth_status_exp;not null" json:"expires_at"` // access_token 过期时间
	GrantedResources string     `gorm:"type:text;not null;default:''" json:"granted_resources"`
	Status           string     `gorm:"index:idx_pipeline_oauth_status_exp;size:16;not null;default:'active'" json:"status"` // active | invalid | revoked
	LastRefreshedAt  *time.Time `json:"last_refreshed_at,omitempty"`
	LastRefreshError string     `gorm:"size:512;not null;default:''" json:"last_refresh_error,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// TableName 指定带模块前缀的专属数据表名，避免共享库表名冲突。
func (UserOAuthToken) TableName() string {
	return "pipeline_user_oauth_tokens"
}

// UserOAuthStatus 用户 CodeHub 授权状态的对外只读视图（不含任何 token）
type UserOAuthStatus struct {
	Enabled          bool       `json:"enabled"`
	Authorized       bool       `json:"authorized"`
	Status           string     `json:"status,omitempty"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	LastRefreshedAt  *time.Time `json:"last_refreshed_at,omitempty"`
	LastRefreshError string     `json:"last_refresh_error,omitempty"`
	GrantedResources []string   `json:"granted_resources,omitempty"`
	HasGlobalGrant   bool       `json:"has_global_grant,omitempty"`
}

// IsValidCodeHubOAuthResourceType 校验仓库级授权 resource_type（仅允许 1..64 位 ASCII 字母/数字/'-'/'_'）。
func IsValidCodeHubOAuthResourceType(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 0 || len(trimmed) > 64 {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// IsValidCodeHubOAuthResource 校验单个仓库级授权资源路径（拦截控制符、空白、协议分隔符与路径穿越段）。
func IsValidCodeHubOAuthResource(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 0 || len(trimmed) > MaxCodeHubOAuthResourceItemLen {
		return false
	}
	if strings.ContainsAny(trimmed, ",\\?#&") {
		return false
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	segments := strings.Split(trimmed, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// ParseCodeHubOAuthResources 解析逗号分隔的已授权仓库清单，做空白裁剪与保序去重；无有效项返回 nil。
func ParseCodeHubOAuthResources(csv string) []string {
	if strings.TrimSpace(csv) == "" {
		return nil
	}
	parts := strings.Split(csv, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		item := strings.TrimSpace(p)
		if item == "" {
			continue
		}
		if _, dup := seen[item]; dup {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ContainsCodeHubOAuthResource 判断已授权仓库清单是否精确覆盖目标仓库路径（均做首尾空白与斜杠归一化）。
func ContainsCodeHubOAuthResource(granted []string, target string) bool {
	normTarget := strings.Trim(strings.TrimSpace(target), "/")
	if normTarget == "" {
		return false
	}
	for _, item := range granted {
		if strings.Trim(strings.TrimSpace(item), "/") == normTarget {
			return true
		}
	}
	return false
}

// NormalizeCodeHubOAuthResourceKey 计算用于联合唯一索引的规范化资源键：
//   - 空值（全局通用授权）返回 ""；
//   - 单仓去除首尾空白与斜杠；
//   - 多仓归一化去重并字典序排序后逗号拼接；
//   - 超出 256 字节时截断前 239 字节并附加 "#<16位sha256>" 保证确定性与唯一性。
func NormalizeCodeHubOAuthResourceKey(grantedResources string) string {
	parsed := ParseCodeHubOAuthResources(grantedResources)
	if len(parsed) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(parsed))
	items := make([]string, 0, len(parsed))
	for _, p := range parsed {
		norm := strings.Trim(strings.TrimSpace(p), "/")
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		items = append(items, norm)
	}
	if len(items) == 0 {
		return ""
	}
	var joined string
	if len(items) == 1 {
		joined = items[0]
	} else {
		sort.Strings(items)
		joined = strings.Join(items, ",")
	}
	if len(joined) <= MaxCodeHubOAuthResourceKeyLen {
		return joined
	}
	sum := sha256.Sum256([]byte(joined))
	return joined[:239] + "#" + hex.EncodeToString(sum[:8])
}
