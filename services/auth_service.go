package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	commonAuth "code-common/backend/auth"
	"code-pipeline/models"
	"code-pipeline/repositories"

	"code-pipeline/services/svcerr"
	"golang.org/x/crypto/bcrypt"
)

// AuthConfigResult 定义前端认证配置响应结构
type AuthConfigResult struct {
	OAuth2Enabled        bool   `json:"oauth2_enabled"`
	PasswordLoginEnabled bool   `json:"password_login_enabled"`
	DeptAPIURL           string `json:"dept_api_url"`
}

// LoginResult 定义登录成功结果
type LoginResult struct {
	Token string
	User  *models.User
}

// LoginAuditFailure 定义登录失败时的审计详情
type LoginAuditFailure struct {
	StatusCode int
	Message    string
	Summary    string
	TargetID   string
	TargetName string
}

func (e *LoginAuditFailure) Error() string {
	return e.Message
}

// AuthService 封装本地密码登录、改密、个人资料与 OAuth2 SSO 用户注册同步业务
type AuthService struct {
	userRepo repositories.UserDeptRepository
	cfg      *models.Config
}

// NewAuthService 构造认证领域服务
func NewAuthService(userRepo repositories.UserDeptRepository, cfg *models.Config) *AuthService {
	return &AuthService{
		userRepo: userRepo,
		cfg:      cfg,
	}
}

// GetAuthConfig 返回前端认证能力配置
func (s *AuthService) GetAuthConfig() AuthConfigResult {
	authCfg := s.cfg.Auth
	return AuthConfigResult{
		OAuth2Enabled:        authCfg.OAuth2.Enabled,
		PasswordLoginEnabled: authCfg.StandaloneMode || authCfg.PasswordLoginEnabled,
		DeptAPIURL:           authCfg.OAuth2.DeptAPIURL,
	}
}

// Login 校验本地账号密码并签发 JWT
func (s *AuthService) Login(ctx context.Context, email, username, password, clientIP string) (*LoginResult, error) {
	authCfg := s.cfg.Auth
	if !authCfg.StandaloneMode && !authCfg.PasswordLoginEnabled {
		return nil, svcerr.NewServiceError(http.StatusForbidden, "本地直接登录已停用，请使用主门户登录。")
	}

	identifier := strings.ToLower(strings.TrimSpace(email))
	if identifier == "" {
		identifier = strings.ToLower(strings.TrimSpace(username))
	}
	if identifier == "" {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "Email or Username is required")
	}

	user, err := s.userRepo.FindUserByEmailOrUsername(ctx, identifier)
	if err != nil {
		return nil, &LoginAuditFailure{
			StatusCode: http.StatusUnauthorized,
			Message:    "Invalid email/username or password",
			Summary:    fmt.Sprintf("用户登录失败: 尝试账号 [%s], 用户不存在", identifier),
			TargetID:   "",
			TargetName: identifier,
		}
	}

	if !user.IsActive {
		return nil, &LoginAuditFailure{
			StatusCode: http.StatusForbidden,
			Message:    "Account is inactive",
			Summary:    fmt.Sprintf("用户登录失败: 尝试账号 [%s], 账号已被禁用", identifier),
			TargetID:   fmt.Sprintf("%d", user.ID),
			TargetName: user.Name,
		}
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(password)); err != nil {
		return nil, &LoginAuditFailure{
			StatusCode: http.StatusUnauthorized,
			Message:    "Invalid email/username or password",
			Summary:    fmt.Sprintf("用户登录失败: 尝试账号 [%s], 密码错误", identifier),
			TargetID:   fmt.Sprintf("%d", user.ID),
			TargetName: user.Name,
		}
	}

	tokenString, err := commonAuth.GenerateTokenWithEmployeeID(
		user.ID,
		user.Email,
		user.Email,
		user.Name,
		user.EmployeeID,
		user.IsAdmin,
		user.GetRoles(),
		s.cfg.Auth.JWTSecret,
		6*time.Hour,
	)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to generate auth token", err)
	}

	now := time.Now()
	user.LastLogin = &now
	user.LastIP = clientIP
	if saveErr := s.userRepo.SaveUser(ctx, user); saveErr != nil {
		log.Printf("[Auth] Warning: failed to update last login for user %d: %v", user.ID, saveErr)
	}

	return &LoginResult{
		Token: tokenString,
		User:  user,
	}, nil
}

// UpdatePassword 修改当前登录用户密码
func (s *AuthService) UpdatePassword(ctx context.Context, userID uint, oldPassword, newPassword string) (*models.User, error) {
	authCfg := s.cfg.Auth
	if !authCfg.StandaloneMode && !authCfg.PasswordLoginEnabled {
		return nil, svcerr.NewServiceError(http.StatusBadRequest, "请在 CodeBench 主控制台修改您的密码！")
	}

	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, svcerr.NewServiceError(http.StatusNotFound, "User not found")
		}
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query user", err)
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(oldPassword)); err != nil {
		return nil, svcerr.NewServiceError(http.StatusUnauthorized, "当前密码不正确")
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to hash password", err)
	}

	if err := s.userRepo.UpdateUserPassword(ctx, user.ID, string(hashed)); err != nil {
		return nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to update password", err)
	}

	return user, nil
}

// GetMe 获取当前用户信息及其角色列表
func (s *AuthService) GetMe(ctx context.Context, userID uint) (*models.User, []string, error) {
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, repositories.ErrNotFound) {
			return nil, nil, svcerr.NewServiceError(http.StatusNotFound, "User not found")
		}
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "Failed to query user", err)
	}

	var roles []string
	if len(user.Roles) > 0 {
		if unmarshalErr := json.Unmarshal(user.Roles, &roles); unmarshalErr != nil {
			log.Printf("[Auth] Warning: failed to unmarshal roles for user %d: %v", user.ID, unmarshalErr)
		}
	}
	return user, roles, nil
}

// CompleteOAuth2Login 完成 OAuth2 回调中的换票、拉取用户信息、用户自动注册与 JWT 签发
func (s *AuthService) CompleteOAuth2Login(ctx context.Context, code, codeVerifier, clientIP string) (*LoginResult, error) {
	oauth2Cfg := s.cfg.Auth.OAuth2
	tokenData, err := commonAuth.ExchangeCodeForToken(oauth2Cfg, code, codeVerifier)
	if err != nil {
		log.Printf("[OAuth2] Token exchange failed: %v", err)
		return nil, errors.New("SSO Token 交换失败")
	}

	rawToken, ok := tokenData["access_token"]
	accessToken := ""
	if ok {
		if str, isStr := rawToken.(string); isStr {
			accessToken = str
		}
	}
	if accessToken == "" {
		return nil, errors.New("SSO 未返回有效的 access_token")
	}

	userInfo, err := commonAuth.FetchUserInfo(oauth2Cfg.UserInfoURL, oauth2Cfg.ClientID, oauth2Cfg.Scopes, accessToken)
	if err != nil {
		log.Printf("[OAuth2] UserInfo fetch failed: %v", err)
		return nil, errors.New("SSO 用户信息获取失败")
	}

	mapping := oauth2Cfg.FieldMapping
	email := strings.ToLower(strings.TrimSpace(commonAuth.GetStringField(userInfo, mapping.Email)))
	rawUsername := commonAuth.GetStringField(userInfo, mapping.Username)
	name := commonAuth.ParseSSOAttribute(rawUsername)
	if customName := commonAuth.GetStringField(userInfo, mapping.Name); customName != "" {
		name = customName
	}
	employeeID := strings.TrimSpace(commonAuth.GetStringField(userInfo, mapping.EmployeeID))

	if email == "" {
		email = strings.ToLower(strings.TrimSpace(commonAuth.ParseSSOEnglishName(rawUsername)))
	}
	if email == "" {
		return nil, errors.New("SSO 未返回用户邮箱或标识信息")
	}

	if !commonAuth.IsEmailDomainAllowed(email, oauth2Cfg.AllowedEmailDomains) {
		count, countErr := s.userRepo.CountUsersByEmail(ctx, email)
		if countErr != nil || count == 0 {
			return nil, errors.New("邮箱域名未被允许，请联系系统管理员")
		}
	}

	isAdmin := false
	for _, adminEmail := range oauth2Cfg.AdminList {
		if strings.EqualFold(strings.TrimSpace(adminEmail), strings.TrimSpace(email)) {
			isAdmin = true
			break
		}
	}

	user, err := s.userRepo.FindUserByEmail(ctx, email)
	if err != nil {
		var initialRoles []byte
		if isAdmin {
			var marshalErr error
			initialRoles, marshalErr = json.Marshal([]string{"super_admin", "pipeline_admin"})
			if marshalErr != nil {
				log.Printf("[OAuth2] Warning: failed to marshal initial admin roles: %v", marshalErr)
			}
		}
		user = &models.User{
			Email:      email,
			Username:   email,
			Name:       name,
			EmployeeID: employeeID,
			IsActive:   true,
			Roles:      initialRoles,
			Password:   "SSO_USER_NO_PASSWORD",
		}
		if createErr := s.userRepo.CreateUser(ctx, user); createErr != nil {
			log.Printf("[OAuth2] Auto register pipeline user failed: %v", createErr)
			return nil, errors.New("SSO 用户自动创建失败")
		}
	}

	now := time.Now()
	user.LastLogin = &now
	user.LastIP = clientIP
	if saveErr := s.userRepo.SaveUser(ctx, user); saveErr != nil {
		log.Printf("[OAuth2] Warning: failed to update last login for user %d: %v", user.ID, saveErr)
	}

	tokenString, err := commonAuth.GenerateTokenWithEmployeeID(
		user.ID,
		user.Email,
		user.Email,
		user.Name,
		user.EmployeeID,
		user.IsAdmin,
		user.GetRoles(),
		s.cfg.Auth.JWTSecret,
		6*time.Hour,
	)
	if err != nil {
		return nil, errors.New("登录凭证生成失败")
	}

	return &LoginResult{
		Token: tokenString,
		User:  user,
	}, nil
}
