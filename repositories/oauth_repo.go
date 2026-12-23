package repositories

import (
	"context"
	"strings"
	"time"

	"code-pipeline/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// OAuthTokenRepository 定义用户 OAuth 授权凭证存储契约（支持同用户多仓并行密文存储）
type OAuthTokenRepository interface {
	FindByUser(ctx context.Context, userID uint, provider string) (*models.UserOAuthToken, error)
	ListByUser(ctx context.Context, userID uint, provider string) ([]models.UserOAuthToken, error)
	FindByID(ctx context.Context, id uint) (*models.UserOAuthToken, error)
	ListActiveByProvider(ctx context.Context, provider string) ([]models.UserOAuthToken, error)
	Upsert(ctx context.Context, token *models.UserOAuthToken) error
	UpdateRefreshed(ctx context.Context, id uint, accessEnc, refreshEnc string, expiresAt time.Time, refreshedAt time.Time) error
	UpdateStatus(ctx context.Context, id uint, status, lastErr string) error
	Delete(ctx context.Context, userID uint, provider string) error
	DeleteByResource(ctx context.Context, userID uint, provider, resourceKey string) error
	ListExpiring(ctx context.Context, before time.Time) ([]models.UserOAuthToken, error)
}

// GormOAuthTokenRepository 为 OAuthTokenRepository 的 GORM 实现
type GormOAuthTokenRepository struct {
	db *gorm.DB
}

// NewGormOAuthTokenRepository 构造注入 *gorm.DB 的 OAuth 凭证仓储
func NewGormOAuthTokenRepository(db *gorm.DB) *GormOAuthTokenRepository {
	return &GormOAuthTokenRepository{db: db}
}

func (r *GormOAuthTokenRepository) FindByUser(ctx context.Context, userID uint, provider string) (*models.UserOAuthToken, error) {
	var rec models.UserOAuthToken
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND provider = ?", userID, provider).
		Order("updated_at DESC, id DESC").
		First(&rec).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &rec, nil
}

func (r *GormOAuthTokenRepository) ListByUser(ctx context.Context, userID uint, provider string) ([]models.UserOAuthToken, error) {
	var recs []models.UserOAuthToken
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND provider = ?", userID, provider).
		Order("updated_at DESC, id DESC").
		Find(&recs).Error; err != nil {
		return nil, err
	}
	return recs, nil
}

func (r *GormOAuthTokenRepository) FindByID(ctx context.Context, id uint) (*models.UserOAuthToken, error) {
	var rec models.UserOAuthToken
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&rec).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &rec, nil
}

func (r *GormOAuthTokenRepository) ListActiveByProvider(ctx context.Context, provider string) ([]models.UserOAuthToken, error) {
	var recs []models.UserOAuthToken
	if err := r.db.WithContext(ctx).
		Where("provider = ? AND status = ?", provider, models.OAuthTokenStatusActive).
		Order("updated_at DESC, id DESC").
		Find(&recs).Error; err != nil {
		return nil, err
	}
	return recs, nil
}

func (r *GormOAuthTokenRepository) Upsert(ctx context.Context, token *models.UserOAuthToken) error {
	if token.ResourceKey == "" && strings.TrimSpace(token.GrantedResources) != "" {
		token.ResourceKey = models.NormalizeCodeHubOAuthResourceKey(token.GrantedResources)
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "provider"}, {Name: "resource_key"}},
			DoUpdates: clause.AssignmentColumns([]string{"access_token_enc", "refresh_token_enc", "token_type", "expires_at", "granted_resources", "status", "last_refreshed_at", "last_refresh_error", "updated_at"}),
		}).
		Create(token).Error
}

func (r *GormOAuthTokenRepository) UpdateRefreshed(ctx context.Context, id uint, accessEnc, refreshEnc string, expiresAt time.Time, refreshedAt time.Time) error {
	return r.db.WithContext(ctx).Model(&models.UserOAuthToken{}).Where("id = ?", id).
		Updates(map[string]interface{}{
			"access_token_enc":   accessEnc,
			"refresh_token_enc":  refreshEnc,
			"expires_at":         expiresAt,
			"status":             models.OAuthTokenStatusActive,
			"last_refreshed_at":  refreshedAt,
			"last_refresh_error": "",
		}).Error
}

func (r *GormOAuthTokenRepository) UpdateStatus(ctx context.Context, id uint, status, lastErr string) error {
	return r.db.WithContext(ctx).Model(&models.UserOAuthToken{}).Where("id = ?", id).
		Updates(map[string]interface{}{
			"status":             status,
			"last_refresh_error": lastErr,
		}).Error
}

func (r *GormOAuthTokenRepository) Delete(ctx context.Context, userID uint, provider string) error {
	return r.db.WithContext(ctx).
		Where("user_id = ? AND provider = ?", userID, provider).
		Delete(&models.UserOAuthToken{}).Error
}

func (r *GormOAuthTokenRepository) DeleteByResource(ctx context.Context, userID uint, provider, resourceKey string) error {
	return r.db.WithContext(ctx).
		Where("user_id = ? AND provider = ? AND resource_key = ?", userID, provider, resourceKey).
		Delete(&models.UserOAuthToken{}).Error
}

func (r *GormOAuthTokenRepository) ListExpiring(ctx context.Context, before time.Time) ([]models.UserOAuthToken, error) {
	var recs []models.UserOAuthToken
	if err := r.db.WithContext(ctx).
		Where("status = ? AND expires_at < ?", models.OAuthTokenStatusActive, before).
		Find(&recs).Error; err != nil {
		return nil, err
	}
	return recs, nil
}
