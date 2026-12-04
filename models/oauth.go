package models

import "time"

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

// UserOAuthToken 存储用户对 CodeHub 的 OAuth 授权凭证。
// AccessToken/RefreshToken 仅以 AES-256-GCM 密文落库（见 utils.EncryptAESGCM），任何 API 出参与日志均不得出现明文。
type UserOAuthToken struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	UserID           uint       `gorm:"uniqueIndex:idx_pipeline_user_oauth_provider;not null" json:"user_id"` // 平台 users.id
	Provider         string     `gorm:"uniqueIndex:idx_pipeline_user_oauth_provider;size:32;not null;default:'codehub'" json:"provider"`
	AccessTokenEnc   string     `gorm:"type:text;not null" json:"-"` // 密文，永不出参
	RefreshTokenEnc  string     `gorm:"type:text;not null" json:"-"` // 密文，永不出参
	TokenType        string     `gorm:"size:32;not null;default:'Bearer'" json:"token_type"`
	ExpiresAt        time.Time  `gorm:"index:idx_pipeline_oauth_status_exp;not null" json:"expires_at"` // access_token 过期时间
	GrantedResources string     `gorm:"size:512;not null;default:''" json:"granted_resources"`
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
}
