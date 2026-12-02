package services

import (
	"context"
	"log"
	"net/http"

	"code-pipeline/models"
	"code-pipeline/repositories"
)

// UserOption 表示系统下拉用户选项
type UserOption struct {
	ID             uint   `json:"id"`
	Name           string `json:"name"`
	Username       string `json:"username"`
	Email          string `json:"email"`
	EmployeeID     string `json:"employee_id"`
	DepartmentID   *uint  `json:"department_id,omitempty"`
	DepartmentName string `json:"department_name,omitempty"`
}

// DeptOptionItem 表示系统下拉部门选项
type DeptOptionItem struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	ParentID *uint  `json:"parent_id,omitempty"`
	Level    int    `json:"level"`
	IDPath   string `json:"id_path,omitempty"`
	DeptPath string `json:"dept_path,omitempty"`
}

// ProductOption 表示产品字典选项
type ProductOption struct {
	ID         uint   `json:"id"`
	Identifier string `json:"identifier"`
	Name       string `json:"name"`
	NameCn     string `json:"name_cn"`
	NameEn     string `json:"name_en"`
}

// SubsystemOption 表示子系统字典选项
type SubsystemOption struct {
	ID          uint   `json:"id"`
	ParentID    *uint  `json:"parent_id"`
	Identifier  string `json:"identifier"`
	Name        string `json:"name"`
	NameCn      string `json:"name_cn"`
	NameEn      string `json:"name_en"`
	ProductName string `json:"product_name"`
}

// SystemOptionsResult 汇总系统下拉全集字典
type SystemOptionsResult struct {
	Users       []UserOption      `json:"users"`
	Departments []DeptOptionItem  `json:"departments"`
	Products    []ProductOption   `json:"products"`
	Subsystems  []SubsystemOption `json:"subsystems"`
}

// SystemOptionsService 封装系统字典选项与用户分页查询服务
type SystemOptionsService struct {
	userRepo repositories.UserDeptRepository
}

// NewSystemOptionsService 构造系统选项领域服务
func NewSystemOptionsService(userRepo repositories.UserDeptRepository) *SystemOptionsService {
	return &SystemOptionsService{userRepo: userRepo}
}

// GetSystemOptions 查询全量用户、部门、产品与子系统下拉字典
func (s *SystemOptionsService) GetSystemOptions(ctx context.Context) (*SystemOptionsResult, error) {
	users, err := s.userRepo.ListUsersForOptions(ctx)
	if err != nil {
		log.Printf("[SystemOptions] Warning: failed to list users: %v", err)
	}

	departments, err := s.userRepo.ListDepartments(ctx)
	if err != nil {
		log.Printf("[SystemOptions] Warning: failed to list departments: %v", err)
	}

	deptMap := make(map[uint]string, len(departments))
	for _, d := range departments {
		if d.DeptPath != "" {
			deptMap[d.ID] = d.DeptPath
		} else {
			deptMap[d.ID] = d.Name
		}
	}

	userList := make([]UserOption, 0, len(users))
	for _, u := range users {
		displayName := u.Name
		if displayName == "" {
			displayName = u.Username
		}
		if displayName == "" {
			displayName = u.Email
		}
		deptName := ""
		if u.DepartmentID != nil {
			deptName = deptMap[*u.DepartmentID]
		}
		userList = append(userList, UserOption{
			ID:             u.ID,
			Name:           displayName,
			Username:       u.Username,
			Email:          u.Email,
			EmployeeID:     u.EmployeeID,
			DepartmentID:   u.DepartmentID,
			DepartmentName: deptName,
		})
	}

	deptList := make([]DeptOptionItem, 0, len(departments))
	for _, d := range departments {
		if d.Name != "" {
			deptList = append(deptList, DeptOptionItem{
				ID:       d.ID,
				Name:     d.Name,
				ParentID: d.ParentID,
				Level:    d.Level,
				IDPath:   d.IDPath,
				DeptPath: d.DeptPath,
			})
		}
	}

	prodList := make([]ProductOption, 0)
	subList := make([]SubsystemOption, 0)
	if s.userRepo.HasSubsystemTable(ctx) {
		products, prodErr := s.userRepo.ListSubsystemsByType(ctx, "product", "id ASC")
		if prodErr != nil {
			return nil, WrapServiceError(http.StatusInternalServerError, "获取产品列表失败", prodErr)
		}
		prodNameMap := make(map[uint]string, len(products))
		for _, p := range products {
			displayName := p.NameCn
			if displayName == "" {
				displayName = p.NameEn
			}
			if displayName == "" {
				displayName = p.Identifier
			}
			prodNameMap[p.ID] = displayName
			if displayName != "" {
				prodList = append(prodList, ProductOption{
					ID:         p.ID,
					Identifier: p.Identifier,
					Name:       displayName,
					NameCn:     p.NameCn,
					NameEn:     p.NameEn,
				})
			}
		}

		subsystems, subErr := s.userRepo.ListSubsystemsByType(ctx, "subsystem", "parent_id ASC, name_cn ASC, identifier ASC")
		if subErr != nil {
			return nil, WrapServiceError(http.StatusInternalServerError, "获取子系统列表失败", subErr)
		}
		for _, sub := range subsystems {
			displayName := sub.NameCn
			if displayName == "" {
				displayName = sub.NameEn
			}
			if displayName == "" {
				displayName = sub.Identifier
			}
			prodName := ""
			if sub.ParentID != nil {
				prodName = prodNameMap[*sub.ParentID]
			}
			if displayName != "" {
				subList = append(subList, SubsystemOption{
					ID:          sub.ID,
					ParentID:    sub.ParentID,
					Identifier:  sub.Identifier,
					Name:        displayName,
					NameCn:      sub.NameCn,
					NameEn:      sub.NameEn,
					ProductName: prodName,
				})
			}
		}
	}

	return &SystemOptionsResult{
		Users:       userList,
		Departments: deptList,
		Products:    prodList,
		Subsystems:  subList,
	}, nil
}

// ListUsers 分页搜索用户列表
func (s *SystemOptionsService) ListUsers(ctx context.Context, filter repositories.UserListFilter) ([]models.User, int64, error) {
	users, total, err := s.userRepo.ListUsersPaginated(ctx, filter)
	if err != nil {
		return nil, 0, WrapServiceError(http.StatusInternalServerError, "查询用户列表失败", err)
	}
	return users, total, nil
}
