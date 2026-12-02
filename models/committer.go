package models

import (
	"time"

	"gorm.io/datatypes"
)

// ManagedCommitter Committer 个体管理模型
type ManagedCommitter struct {
	ID           uint           `gorm:"primaryKey" json:"id"`
	UserID       *uint          `gorm:"index" json:"user_id,omitempty"`                        // 关联用户 ID
	User         *User          `gorm:"foreignKey:UserID" json:"user,omitempty"`               // 关联用户对象
	Account      string         `gorm:"size:50;index;not null;default:''" json:"account"`      // Star smartSheet 账号 (如 f00025639)
	ExternalID   *int           `gorm:"index" json:"external_id,omitempty"`                    // Star smartSheet 侧记录主键
	AppointedAt  time.Time      `gorm:"not null" json:"appointed_at"`                          // 任命时间 (当前最近一次任命)
	Status       string         `gorm:"size:20;not null;index;default:'active'" json:"status"` // active / deactive
	DismissedAt  *time.Time     `json:"dismissed_at,omitempty"`                                // 免职时间 (Active 时为 NULL)
	Role         string         `gorm:"size:50;default:''" json:"role"`                        // 角色 (如 Committer)
	PositionType string         `gorm:"size:50;default:''" json:"position_type"`               // 岗位类型 (如 软件开发)
	ChangeLog    datatypes.JSON `gorm:"type:text" json:"change_log"`                           // 日志信息 (JSON, 记录多次任免情况)
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

func (ManagedCommitter) TableName() string {
	return "managed_committers"
}

// MergeGateLog Merge Gate 门禁拦截日志
type MergeGateLog struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	ProjectID   int       `gorm:"index" json:"project_id"`             // CodeHub 项目 ID
	MRIid       int       `gorm:"index" json:"mr_iid"`                 // MR 序号
	Username    string    `gorm:"size:50;index" json:"username"`       // 合并操作人账号
	CommitterID *uint     `gorm:"index" json:"committer_id,omitempty"` // 命中的 Committer ID (通过时关联)
	Passed      bool      `gorm:"not null" json:"passed"`              // 是否通过门禁
	Interceptor string    `gorm:"size:100" json:"interceptor"`         // 拦截器名称
	Message     string    `gorm:"size:500" json:"message"`             // 拦截/通过消息
	CreatedAt   time.Time `gorm:"index" json:"created_at"`             // 拦截时间
}

func (MergeGateLog) TableName() string {
	return "merge_gate_logs"
}
