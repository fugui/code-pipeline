package repositories

import (
	"context"

	depttree "code-common/backend/depttree"
	"code-pipeline/models"

	"gorm.io/gorm"
)

// UserListFilter 定义用户分页搜索条件
type UserListFilter struct {
	Search         string
	DepartmentID   *uint
	UnassignedDept bool
	UserID         *uint
	Page           int
	PageSize       int
}

// UserDeptRepository 定义用户、部门及子系统字典访问契约
type UserDeptRepository interface {
	FindUserByID(ctx context.Context, id uint) (*models.User, error)
	FindUserByEmail(ctx context.Context, email string) (*models.User, error)
	FindUserByEmailOrUsername(ctx context.Context, identifier string) (*models.User, error)
	FindUserByEmployeeIDLike(ctx context.Context, employeeDigits string) (*models.User, error)
	CountUsersByEmail(ctx context.Context, email string) (int64, error)
	CreateUser(ctx context.Context, user *models.User) error
	SaveUser(ctx context.Context, user *models.User) error
	UpdateUserPassword(ctx context.Context, userID uint, hashedPassword string) error
	ListUsersForOptions(ctx context.Context) ([]models.User, error)
	ListAllUsers(ctx context.Context) ([]models.User, error)
	ListUsersByIDs(ctx context.Context, ids []uint) ([]models.User, error)
	ListUsersPaginated(ctx context.Context, filter UserListFilter) ([]models.User, int64, error)
	FindDepartmentByID(ctx context.Context, id uint) (*models.Department, error)
	ListDepartments(ctx context.Context) ([]models.Department, error)
	ResolveDepartmentSubtreeIDs(ctx context.Context, deptID uint) ([]uint, error)
	HasSubsystemTable(ctx context.Context) bool
	ListSubsystemsByType(ctx context.Context, typ string, orderBy string) ([]models.Subsystem, error)
	FindSubsystemByIDAndType(ctx context.Context, id uint, typ string) (*models.Subsystem, error)
	ListSubsystemIDsByProductID(ctx context.Context, productID uint) ([]uint, error)
	ListAllArchNodes(ctx context.Context) ([]models.Subsystem, error)
	ListBenchRepoNamesByIDs(ctx context.Context, ids []uint) (map[uint]string, error)
}

// GormUserDeptRepository 为 UserDeptRepository 的 GORM 实现
type GormUserDeptRepository struct {
	db *gorm.DB
}

// NewGormUserDeptRepository 构造注入 *gorm.DB 的用户部门仓储
func NewGormUserDeptRepository(db *gorm.DB) *GormUserDeptRepository {
	return &GormUserDeptRepository{db: db}
}

func (r *GormUserDeptRepository) FindUserByID(ctx context.Context, id uint) (*models.User, error) {
	var user models.User
	if err := r.db.WithContext(ctx).First(&user, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &user, nil
}

func (r *GormUserDeptRepository) FindUserByEmail(ctx context.Context, email string) (*models.User, error) {
	var user models.User
	if err := r.db.WithContext(ctx).Where("LOWER(email) = LOWER(?)", email).First(&user).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &user, nil
}

func (r *GormUserDeptRepository) FindUserByEmailOrUsername(ctx context.Context, identifier string) (*models.User, error) {
	var user models.User
	if err := r.db.WithContext(ctx).
		Where("LOWER(email) = LOWER(?) OR LOWER(username) = LOWER(?)", identifier, identifier).
		First(&user).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &user, nil
}

func (r *GormUserDeptRepository) FindUserByEmployeeIDLike(ctx context.Context, employeeDigits string) (*models.User, error) {
	var user models.User
	if err := r.db.WithContext(ctx).Where("employee_id LIKE ?", "%"+employeeDigits+"%").First(&user).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &user, nil
}

func (r *GormUserDeptRepository) CountUsersByEmail(ctx context.Context, email string) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&models.User{}).Where("LOWER(email) = LOWER(?)", email).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (r *GormUserDeptRepository) CreateUser(ctx context.Context, user *models.User) error {
	return r.db.WithContext(ctx).Create(user).Error
}

func (r *GormUserDeptRepository) SaveUser(ctx context.Context, user *models.User) error {
	return r.db.WithContext(ctx).Save(user).Error
}

func (r *GormUserDeptRepository) UpdateUserPassword(ctx context.Context, userID uint, hashedPassword string) error {
	return r.db.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Update("password", hashedPassword).Error
}

func (r *GormUserDeptRepository) ListUsersForOptions(ctx context.Context) ([]models.User, error) {
	var users []models.User
	if err := r.db.WithContext(ctx).
		Select("id, name, username, email, employee_id, department_id").
		Order("name ASC, username ASC").
		Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

func (r *GormUserDeptRepository) ListAllUsers(ctx context.Context) ([]models.User, error) {
	var users []models.User
	if err := r.db.WithContext(ctx).Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

func (r *GormUserDeptRepository) ListUsersByIDs(ctx context.Context, ids []uint) ([]models.User, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var users []models.User
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

func (r *GormUserDeptRepository) ListUsersPaginated(ctx context.Context, filter UserListFilter) ([]models.User, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.User{}).Preload("Department")

	if filter.Search != "" {
		searchPattern := "%" + filter.Search + "%"
		query = query.Where("name ILIKE ? OR username ILIKE ? OR email ILIKE ? OR employee_id ILIKE ?",
			searchPattern, searchPattern, searchPattern, searchPattern)
	}

	if filter.UnassignedDept {
		query = query.Where("department_id IS NULL")
	} else if filter.DepartmentID != nil && *filter.DepartmentID > 0 {
		if subtreeIDs, err := depttree.ResolveSubtreeIDs(r.db.WithContext(ctx), *filter.DepartmentID); err == nil && len(subtreeIDs) > 0 {
			query = query.Where("department_id IN ?", subtreeIDs)
		} else {
			query = query.Where("department_id = ?", *filter.DepartmentID)
		}
	}

	if filter.UserID != nil && *filter.UserID > 0 {
		query = query.Where("id = ?", *filter.UserID)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var users []models.User
	offset := (filter.Page - 1) * filter.PageSize
	if err := query.Order("id ASC").Offset(offset).Limit(filter.PageSize).Find(&users).Error; err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

func (r *GormUserDeptRepository) FindDepartmentByID(ctx context.Context, id uint) (*models.Department, error) {
	var dept models.Department
	if err := r.db.WithContext(ctx).Select("id").First(&dept, id).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &dept, nil
}

func (r *GormUserDeptRepository) ListDepartments(ctx context.Context) ([]models.Department, error) {
	var departments []models.Department
	if err := r.db.WithContext(ctx).
		Select("id, name, parent_id, level, id_path, dept_path").
		Order("level ASC, id ASC").
		Find(&departments).Error; err != nil {
		return nil, err
	}
	return departments, nil
}

func (r *GormUserDeptRepository) ResolveDepartmentSubtreeIDs(ctx context.Context, deptID uint) ([]uint, error) {
	return depttree.ResolveSubtreeIDs(r.db.WithContext(ctx), deptID)
}

func (r *GormUserDeptRepository) HasSubsystemTable(ctx context.Context) bool {
	return r.db.WithContext(ctx).Migrator().HasTable(&models.Subsystem{})
}

func (r *GormUserDeptRepository) ListSubsystemsByType(ctx context.Context, typ string, orderBy string) ([]models.Subsystem, error) {
	var items []models.Subsystem
	q := r.db.WithContext(ctx).Where("type = ?", typ)
	if orderBy != "" {
		q = q.Order(orderBy)
	}
	if err := q.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *GormUserDeptRepository) FindSubsystemByIDAndType(ctx context.Context, id uint, typ string) (*models.Subsystem, error) {
	var sub models.Subsystem
	if err := r.db.WithContext(ctx).Where("id = ? AND type = ?", id, typ).First(&sub).Error; err != nil {
		return nil, mapNotFound(err)
	}
	return &sub, nil
}

func (r *GormUserDeptRepository) ListSubsystemIDsByProductID(ctx context.Context, productID uint) ([]uint, error) {
	var subIDs []uint
	if err := r.db.WithContext(ctx).
		Model(&models.Subsystem{}).
		Where("type = ? AND parent_id = ?", "subsystem", productID).
		Pluck("id", &subIDs).Error; err != nil {
		return nil, err
	}
	return subIDs, nil
}

func (r *GormUserDeptRepository) ListAllArchNodes(ctx context.Context) ([]models.Subsystem, error) {
	var nodes []models.Subsystem
	if err := r.db.WithContext(ctx).
		Select("id, identifier, name_cn, name_en, type, parent_id, repo_id, fd_code, subdirectory, build_dir").
		Find(&nodes).Error; err != nil {
		return nil, err
	}
	return nodes, nil
}

func (r *GormUserDeptRepository) ListBenchRepoNamesByIDs(ctx context.Context, ids []uint) (map[uint]string, error) {
	out := make(map[uint]string)
	if len(ids) == 0 || !r.db.WithContext(ctx).Migrator().HasTable(&models.Repository{}) {
		return out, nil
	}
	var rows []struct {
		ID   uint   `gorm:"column:id"`
		Name string `gorm:"column:name"`
	}
	if err := r.db.WithContext(ctx).
		Model(&models.Repository{}).
		Select("id, name").
		Where("id IN ?", ids).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.ID > 0 && row.Name != "" {
			out[row.ID] = row.Name
		}
	}
	return out, nil
}
