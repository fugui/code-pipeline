package pipeline

import (
	"errors"

	"code-pipeline/models"
	"gorm.io/gorm"
)

// GormPipelineStore 基于注入 *gorm.DB 实现流水线客户端所需的持久层接口
type GormPipelineStore struct {
	db *gorm.DB
}

// NewGormPipelineStore 构造 GormPipelineStore 实例
func NewGormPipelineStore(db *gorm.DB) *GormPipelineStore {
	return &GormPipelineStore{db: db}
}

// FindUserForOperator 根据用户 ID、邮箱或用户名查询本地用户信息
func (s *GormPipelineStore) FindUserForOperator(uid uint, email, username string) (*models.User, error) {
	if s.db == nil {
		return nil, nil
	}
	var user models.User
	query := s.db.Select("id", "employee_id", "email", "username", "name")
	switch {
	case uid > 0:
		query = query.Where("id = ?", uid)
	case email != "":
		query = query.Where("LOWER(email) = LOWER(?)", email)
	case username != "":
		query = query.Where("LOWER(username) = LOWER(?)", username)
	default:
		return nil, nil
	}

	if err := query.First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &user, nil
}

// FindPipelineByID 按本地 ID 查询流水线记录（支持 Unscoped）
func (s *GormPipelineStore) FindPipelineByID(id uint, unscoped bool) (*models.Pipeline, error) {
	if s.db == nil || id == 0 {
		return nil, nil
	}
	var pipeline models.Pipeline
	query := s.db
	if unscoped {
		query = query.Unscoped()
	}
	if err := query.First(&pipeline, id).Error; err != nil {
		return nil, err
	}
	return &pipeline, nil
}

// FindRepositoryByID 按 ID 查询代码仓记录
func (s *GormPipelineStore) FindRepositoryByID(id uint) (*models.Repository, error) {
	if s.db == nil || id == 0 {
		return nil, nil
	}
	var repo models.Repository
	if err := s.db.First(&repo, id).Error; err != nil {
		return nil, err
	}
	return &repo, nil
}

// FindSchemeCheckerByRepoID 从已有执行方案中检索代码检查任务 ID 与名称
func (s *GormPipelineStore) FindSchemeCheckerByRepoID(repoID uint) (string, string, error) {
	if s.db == nil || repoID == 0 {
		return "", "", nil
	}
	var existing models.ExecutionScheme
	err := s.db.Where("repository_id = ? AND code_checker_task_id != ''", repoID).First(&existing).Error
	if err != nil {
		return "", "", err
	}
	return existing.CodeCheckerTaskID, existing.CodeCheckerTaskName, nil
}

// UpdateRepoCheckerTask 更新代码仓缓存的代码检查任务信息
func (s *GormPipelineStore) UpdateRepoCheckerTask(repoID uint, taskID, taskName string) error {
	if s.db == nil || repoID == 0 {
		return nil
	}
	return s.db.Model(&models.Repository{}).Where("id = ?", repoID).Updates(map[string]interface{}{
		"code_checker_task_id":   taskID,
		"code_checker_task_name": taskName,
	}).Error
}

// ResetRepoCheckerTaskByTaskID 清空绑定了指定检查任务 ID 的代码仓缓存字段
func (s *GormPipelineStore) ResetRepoCheckerTaskByTaskID(taskID string) error {
	if s.db == nil || taskID == "" {
		return nil
	}
	return s.db.Model(&models.Repository{}).Where("code_checker_task_id = ?", taskID).Updates(map[string]interface{}{
		"code_checker_task_id":   "",
		"code_checker_task_name": "",
	}).Error
}

// CountRemainingSchemesForCheckerTask 统计仍引用同一代码检查任务的其余方案数量
func (s *GormPipelineStore) CountRemainingSchemesForCheckerTask(taskID string, excludeSchemeID uint) (int64, error) {
	if s.db == nil || taskID == "" {
		return 0, nil
	}
	var count int64
	query := s.db.Model(&models.ExecutionScheme{}).Where("code_checker_task_id = ?", taskID)
	if excludeSchemeID != 0 {
		query = query.Where("id != ?", excludeSchemeID)
	}
	if err := query.Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// UpdateSchemeFields 更新执行方案指定字段
func (s *GormPipelineStore) UpdateSchemeFields(schemeID uint, fields map[string]interface{}) error {
	if s.db == nil || schemeID == 0 {
		return nil
	}
	return s.db.Model(&models.ExecutionScheme{}).Where("id = ?", schemeID).Updates(fields).Error
}
