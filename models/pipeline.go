package models

import "time"

// PipelineGroup 流水线组模型 (纯逻辑物理流水线资源池)
type PipelineGroup struct {
	ID                    uint       `gorm:"primaryKey" json:"id"`
	GroupKey              string     `gorm:"size:100;uniqueIndex;not null;default:''" json:"group_key"` // 组唯一标识，如 "backend-group"
	Name                  string     `gorm:"size:150;not null;default:''" json:"name"`                  // 组展示名称
	Type                  string     `gorm:"size:50;default:''" json:"type,omitempty"`                  // 兼容保留
	MaxSchemesPerPipeline int        `gorm:"default:0" json:"max_schemes_per_pipeline,omitempty"`       // 兼容保留
	IsActive              bool       `gorm:"default:true;index" json:"is_active"`                       // 是否启用
	Description           string     `gorm:"type:text" json:"description"`                              // 描述说明
	Pipelines             []Pipeline `gorm:"foreignKey:GroupID" json:"pipelines,omitempty"`             // 组内物理流水线
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

func (PipelineGroup) TableName() string {
	return "pipeline_groups"
}

// Pipeline 物理流水线节点模型
type Pipeline struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	GroupID     *uint          `gorm:"index" json:"group_id"`                              // 关联的流水线组 ID (空代表独立流水线)
	Group       *PipelineGroup `gorm:"foreignKey:GroupID" json:"group,omitempty"`          // 关联流水线组对象
	PipelineID  string         `gorm:"uniqueIndex;not null;default:''" json:"pipeline_id"` // 流水线 ID
	Name        string         `gorm:"not null;default:''" json:"name"`                    // 名称
	Type        string         `gorm:"not null;default:''" json:"type"`                    // 类型 (MR, 每日构建)
	Status      string         `gorm:"size:20;default:'active';index" json:"status"`       // 节点状态: "active" | "full"
	GroupName   string         `json:"group_name"`                                         // 组名称 (兼容保留)
	Description string         `json:"description"`                                        // 描述
	ServiceID   string         `json:"service_id"`                                         // 第三方服务 ID
	WorkspaceID string         `json:"workspace_id"`                                       // 第三方工作区 ID
	OwnerID     string         `json:"owner_id"`                                           // 三方项目 ID
	OwnerName   string         `json:"owner_name"`                                         // 三方项目名称
	ServiceName string         `json:"service_name"`                                       // 第三方服务名称
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	WebURL      string         `gorm:"-" json:"web_url"` // 排除字段，仅在 JSON 序列化中返回
}

func (Pipeline) TableName() string {
	return "pipelines"
}

// ExecutionScheme 执行方案配置模型
type ExecutionScheme struct {
	ID           uint        `gorm:"primaryKey" json:"id"`
	Name         string      `json:"name"`                                                // 统一关联对象的全局唯一名称
	RepositoryID uint        `gorm:"index;index:idx_es_repo_branch" json:"repository_id"` // 关联本地只读 Repository 镜像表 ID
	Repository   *Repository `gorm:"foreignKey:RepositoryID" json:"repository,omitempty"`
	Branch       string      `gorm:"index:idx_es_repo_branch;not null;default:''" json:"branchs"` // 分支
	Languages    string      `json:"languages"`                                                   // 编程语言 (如: "C/C++,Python,Java")

	LocalPipelineID       uint      `gorm:"column:pipeline_id;index;not null;default:0" json:"pipeline_id"` // 关联的 Pipeline ID
	PipelineInfo          *Pipeline `gorm:"foreignKey:LocalPipelineID;references:ID" json:"pipeline,omitempty"`
	Username              string    `json:"username"`               // 用户名
	Password              string    `json:"password"`               // 密码
	ExecutionSchemeID     string    `json:"execution_scheme_id"`    // 执行方案ID (从真正流水线系统同步回来)
	ExecutionSchemeName   string    `json:"execution_scheme_name"`  // 执行方案名称
	CodeCheckerTaskID     string    `json:"code_checker_task_id"`   // 代码检查任务 ID
	CodeCheckerTaskName   string    `json:"code_checker_task_name"` // 代码检查任务名称
	CodeCheckerTaskWebURL string    `gorm:"-" json:"code_checker_task_web_url"`
	MRBindingID           string    `json:"mr_binding_id"`       // 绑定的 MR 绑定 ID
	MRBindingName         string    `json:"mr_binding_name"`     // 绑定的 MR 绑定名称
	ExecutionPlanID       string    `json:"execution_plan_id"`   // 绑定的每日构建/定时执行计划 ID
	ExecutionPlanName     string    `json:"execution_plan_name"` // 绑定的每日构建/定时执行计划名称
	MRTrigger             bool      `json:"mr_trigger"`
	DailyBuild            bool      `json:"daily_build"`
	DailyBuildTime        string    `gorm:"type:varchar(50);default:'00:30'" json:"daily_build_time"`
	CustomAttributes      string    `gorm:"type:text" json:"custom_attributes"` // 自定义属性 (JSON)
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}

func (ExecutionScheme) TableName() string {
	return "execution_schemes"
}

type MRBinding struct {
	ID         string `json:"id"`
	CodeURL    string `json:"codeUrl"`
	Branches   string `json:"branches"`
	SchemeID   string `json:"schemeId"`
	SchemeName string `json:"schemeName"`
}

type CheckerTaskInfo struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	RepoURL          string `json:"repoURL"`
	BranchName       string `json:"branchName"`
	ConfigTemplateID string `json:"configTemplateId"`
}

type RemoteExecutionScheme struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	CustomParameter string `json:"customParameter"`
}

type RemoteExecutionPlan struct {
	ID           string `json:"id"`
	ScheduleName string `json:"scheduleName"`
	PfkSchemeID  string `json:"pfkSchemeId"`
}
