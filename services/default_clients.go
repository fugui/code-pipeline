package services

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"code-pipeline/database"
	"code-pipeline/models"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/clients/pipeline"
)

// CodeHub 客户端数据模型类型别名，保持 M2 过渡期对 handlers 与内部服务的兼容
type (
	GitMr              = codehub.GitMr
	RemoteRepoMember   = codehub.RemoteRepoMember
	RemoteRepoDetail   = codehub.RemoteRepoDetail
	RemoteMrSetting    = codehub.RemoteMrSetting
	RemoteBranchDetail = codehub.RemoteBranchDetail
	RemoteSubgroup     = codehub.RemoteSubgroup
	RemoteProject      = codehub.RemoteProject
)

// GitPlatformBaseURL 保存兼容测试与运行时覆盖的 CodeHub API 基准地址
var GitPlatformBaseURL string

var (
	defaultHTTPClient     = &http.Client{Timeout: 60 * time.Second}
	defaultTokenManagerMu sync.Mutex
	defaultTokenManager   *TokenManager
	defaultTokenConfig    models.APIGConfig
)

// InitGitPlatform 初始化默认 CodeHub 平台基准地址（由 main 与测试调用）
func InitGitPlatform() {
	GitPlatformBaseURL = strings.TrimRight(models.AppConfig.CodeHub.BaseURL, "/")
}

// DefaultTokenManager 返回基于当前 AppConfig 的默认 TokenManager
func DefaultTokenManager() *TokenManager {
	defaultTokenManagerMu.Lock()
	defer defaultTokenManagerMu.Unlock()

	cfg := models.AppConfig.PipelineSystem.APIG
	if defaultTokenManager == nil || !reflect.DeepEqual(defaultTokenConfig, cfg) {
		defaultTokenManager = NewTokenManager(cfg, defaultHTTPClient)
		defaultTokenConfig = cfg
	}
	return defaultTokenManager
}

// DefaultPipelineClient 返回基于当前 AppConfig 与 database.DB 的流水线客户端（M2 过渡桥接，将在 M3 由 Handler DI 替换）
func DefaultPipelineClient() *pipeline.HTTPClient {
	var store pipeline.Store
	if database.DB != nil {
		store = NewGormPipelineStore(database.DB)
	}
	return pipeline.NewHTTPClient(models.AppConfig.PipelineSystem, DefaultTokenManager(), store, defaultHTTPClient)
}

// DefaultCodeHubClient 返回基于当前 AppConfig 的 CodeHub 客户端（兼容测试覆盖 GitPlatformBaseURL）
func DefaultCodeHubClient() *codehub.HTTPClient {
	cfg := models.AppConfig.CodeHub
	if GitPlatformBaseURL != "" {
		cfg.BaseURL = GitPlatformBaseURL
	}
	return codehub.NewHTTPClient(cfg, defaultHTTPClient)
}

// DefaultStarClient 返回基于当前 AppConfig 的 Star 智慧表格客户端
func DefaultStarClient() StarClient {
	return NewStarClient(models.AppConfig.StarSmartSheet, defaultHTTPClient)
}

// DefaultBenchSyncClient 返回基于当前 AppConfig 与 database.DB 的工作台同步客户端
func DefaultBenchSyncClient() BenchSyncClient {
	var store BenchSyncStore
	if database.DB != nil {
		store = NewGormBenchSyncStore(database.DB)
	}
	return NewBenchSyncClient(models.AppConfig.BenchSync, models.AppConfig.Auth, store, defaultHTTPClient)
}

// --- Pipeline 客户端兼容性包级包装（将在 M3 迁移至 Service/Handler DI） ---

// ResolveOperatorIdentifier 解析当前操作人员工号或用户名
func ResolveOperatorIdentifier(ctx context.Context) string {
	return DefaultPipelineClient().ResolveOperatorIdentifier(ctx)
}

// FetchRemotePipelineInfo 从远程流水线系统获取流水线详情
func FetchRemotePipelineInfo(ctx context.Context, pipelineID string, headers map[string]string) (*models.Pipeline, error) {
	return DefaultPipelineClient().FetchRemotePipelineInfo(ctx, pipelineID, headers)
}

// FetchRemoteExecutionSchemes 从远程获取执行方案列表
func FetchRemoteExecutionSchemes(ctx context.Context, pipelineBusinessID string, headers map[string]string) ([]models.RemoteExecutionScheme, error) {
	return DefaultPipelineClient().FetchRemoteExecutionSchemes(ctx, pipelineBusinessID, headers)
}

// FetchRemoteExecutionPlans 从远程获取执行计划列表
func FetchRemoteExecutionPlans(ctx context.Context, pipelineBusinessID string, headers map[string]string) ([]models.RemoteExecutionPlan, error) {
	return DefaultPipelineClient().FetchRemoteExecutionPlans(ctx, pipelineBusinessID, headers)
}

// SyncUpdateCheckerTaskRemote 同步更新三方代码检查任务
func SyncUpdateCheckerTaskRemote(ctx context.Context, taskID, taskName, repoURL, branch, languages string, headers map[string]string) (string, error) {
	return DefaultPipelineClient().SyncUpdateCheckerTaskRemote(ctx, taskID, taskName, repoURL, branch, languages, headers)
}

// QueryCheckerTaskInfo 查询三方代码检查任务信息
func QueryCheckerTaskInfo(ctx context.Context, taskName string, headers map[string]string) ([]models.CheckerTaskInfo, error) {
	return DefaultPipelineClient().QueryCheckerTaskInfo(ctx, taskName, headers)
}

// GetCheckerTaskName 查询并解析代码检查任务名称
func GetCheckerTaskName(ctx context.Context, searchName, taskID string, headers map[string]string) (string, error) {
	return DefaultPipelineClient().GetCheckerTaskName(ctx, searchName, taskID, headers)
}

// CreateMRBindingStep 在远程平台创建 MR 门禁绑定
func CreateMRBindingStep(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID, repoURL string, headers map[string]string) (string, error) {
	return DefaultPipelineClient().CreateMRBindingStep(ctx, pipelineBusinessID, scheme, schemeID, repoURL, headers)
}

// SyncUpdateMRBindingRemote 同步更新远程 MR 门禁绑定
func SyncUpdateMRBindingRemote(ctx context.Context, scheme *models.ExecutionScheme, repoURL string, headers map[string]string) error {
	return DefaultPipelineClient().SyncUpdateMRBindingRemote(ctx, scheme, repoURL, headers)
}

// SyncUpdateExecutionSchemeRemote 同步更新远程执行方案
func SyncUpdateExecutionSchemeRemote(ctx context.Context, scheme *models.ExecutionScheme, repoURL string, headers map[string]string) error {
	return DefaultPipelineClient().SyncUpdateExecutionSchemeRemote(ctx, scheme, repoURL, headers)
}

// CreateExecutionPlanStep 在远程创建执行计划
func CreateExecutionPlanStep(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, schemeID string, headers map[string]string) (string, error) {
	return DefaultPipelineClient().CreateExecutionPlanStep(ctx, pipelineBusinessID, scheme, schemeID, headers)
}

// SyncCreateExecutionSchemeRemote 在远程全流程创建执行方案及联动资源
func SyncCreateExecutionSchemeRemote(ctx context.Context, pipelineBusinessID string, scheme *models.ExecutionScheme, headers map[string]string) (string, error) {
	return DefaultPipelineClient().SyncCreateExecutionSchemeRemote(ctx, pipelineBusinessID, scheme, headers)
}

// SyncDeleteExecutionPlanRemote 同步删除远程执行计划
func SyncDeleteExecutionPlanRemote(planID string, headers map[string]string) error {
	return DefaultPipelineClient().SyncDeleteExecutionPlanRemote(context.Background(), planID, headers)
}

// SyncDeleteCheckerTaskRemote 同步删除远程代码检查任务
func SyncDeleteCheckerTaskRemote(ctx context.Context, taskID string, headers map[string]string) error {
	return DefaultPipelineClient().SyncDeleteCheckerTaskRemote(ctx, taskID, headers)
}

// SyncDeleteExecutionSchemeRemote 同步级联删除远程执行方案
func SyncDeleteExecutionSchemeRemote(scheme models.ExecutionScheme, headers map[string]string) error {
	return DefaultPipelineClient().SyncDeleteExecutionSchemeRemote(context.Background(), scheme, headers)
}

// SyncDeleteMRBindingRemote 同步删除远程 MR 绑定
func SyncDeleteMRBindingRemote(ctx context.Context, scheme *models.ExecutionScheme, headers map[string]string) error {
	return DefaultPipelineClient().SyncDeleteMRBindingRemote(ctx, scheme, headers)
}

// CheckRepoAuthorized 检查代码仓是否已在流水线系统授权
func CheckRepoAuthorized(ctx context.Context, repository string, headers map[string]string) (string, error) {
	return DefaultPipelineClient().CheckRepoAuthorized(ctx, repository, headers)
}

// FetchRemoteMRBindings 获取远程 MR 门禁绑定列表
func FetchRemoteMRBindings(ctx context.Context, pipelineBusinessID string, headers map[string]string) ([]models.MRBinding, error) {
	return DefaultPipelineClient().FetchRemoteMRBindings(ctx, pipelineBusinessID, headers)
}

// GetRepoBranchesRemote 获取代码仓远程分支列表
func GetRepoBranchesRemote(ctx context.Context, repository, authID string, headers map[string]string) ([]string, error) {
	return DefaultPipelineClient().GetRepoBranchesRemote(ctx, repository, authID, headers)
}

// SyncRunExecutionSchemeRemote 触发运行远程执行方案
func SyncRunExecutionSchemeRemote(scheme models.ExecutionScheme, headers map[string]string) (string, error) {
	return DefaultPipelineClient().SyncRunExecutionSchemeRemote(context.Background(), scheme, headers)
}

// CheckWebhookRegistered 检查仓库 Webhook 注册状态
func CheckWebhookRegistered(ctx context.Context, projectID string, headers map[string]string) (bool, error) {
	return DefaultPipelineClient().CheckWebhookRegistered(ctx, projectID, headers)
}

// RegisterWebhook 注册代码仓 Webhook
func RegisterWebhook(ctx context.Context, projectID string, headers map[string]string) error {
	return DefaultPipelineClient().RegisterWebhook(ctx, projectID, headers)
}

// UpdateRepoSettings 更新代码仓门禁设置
func UpdateRepoSettings(ctx context.Context, projectID string, headers map[string]string) error {
	return DefaultPipelineClient().UpdateRepoSettings(ctx, projectID, headers)
}

// --- CodeHub 客户端兼容性包级包装 ---

// FormatTagList 规范化逗号分隔的标签字符串
func FormatTagList(tags string) string {
	return codehub.FormatTagList(tags)
}

// GetMrListFromGitRemote 获取远程仓库 MR 列表
func GetMrListFromGitRemote(ctx context.Context, projectID, repoName string, contextHeaders map[string]string) ([]GitMr, error) {
	return DefaultCodeHubClient().GetMrListFromGitRemote(ctx, projectID, repoName, contextHeaders)
}

// CreateRemoteRepo 在 CodeHub 远程创建仓库
func CreateRemoteRepo(ctx context.Context, name, groupPath string, groupID uint, tags, description string) (uint, string, string, error) {
	return DefaultCodeHubClient().CreateRemoteRepo(ctx, name, groupPath, groupID, tags, description)
}

// CreateRemoteBranch 在 CodeHub 创建远程分支
func CreateRemoteBranch(ctx context.Context, projectID, branchName, ref string) error {
	return DefaultCodeHubClient().CreateRemoteBranch(ctx, projectID, branchName, ref)
}

// DeleteRemoteBranch 在 CodeHub 删除远程分支
func DeleteRemoteBranch(ctx context.Context, projectID, branchName string) error {
	return DefaultCodeHubClient().DeleteRemoteBranch(ctx, projectID, branchName)
}

// ConfigureBranchProtection 在 CodeHub 配置分支保护规则
func ConfigureBranchProtection(ctx context.Context, projectID, branchPattern string) error {
	return DefaultCodeHubClient().ConfigureBranchProtection(ctx, projectID, branchPattern)
}

// ConfigureRemoteACL 配置代码组或仓库成员权限
func ConfigureRemoteACL(ctx context.Context, targetType, targetID, principalType, principalID string, accessLevel int) error {
	return DefaultCodeHubClient().ConfigureRemoteACL(ctx, targetType, targetID, principalType, principalID, accessLevel)
}

// GetRemoteRepoDetail 获取远程仓库详情
func GetRemoteRepoDetail(ctx context.Context, projectID string) (*RemoteRepoDetail, error) {
	return DefaultCodeHubClient().GetRemoteRepoDetail(ctx, projectID)
}

// GetRemoteMrSetting 获取远程仓库 MR 门禁设置
func GetRemoteMrSetting(ctx context.Context, projectID string) (*RemoteMrSetting, error) {
	return DefaultCodeHubClient().GetRemoteMrSetting(ctx, projectID)
}

// GetRemoteRepoMembers 获取远程仓库成员列表
func GetRemoteRepoMembers(ctx context.Context, projectID string) ([]RemoteRepoMember, error) {
	return DefaultCodeHubClient().GetRemoteRepoMembers(ctx, projectID)
}

// GetRemoteProjectBranchCount 获取远程仓库分支数量
func GetRemoteProjectBranchCount(ctx context.Context, projectID string) (int, error) {
	return DefaultCodeHubClient().GetRemoteProjectBranchCount(ctx, projectID)
}

// GetRemoteBranchesDetail 获取远程仓库分支详情列表
func GetRemoteBranchesDetail(ctx context.Context, projectID string, branchCount int) ([]RemoteBranchDetail, error) {
	return DefaultCodeHubClient().GetRemoteBranchesDetail(ctx, projectID, branchCount)
}

// GetRemoteGroupDetails 获取远程代码组详情
func GetRemoteGroupDetails(ctx context.Context, fullPath string) (uint, error) {
	return DefaultCodeHubClient().GetRemoteGroupDetails(ctx, fullPath)
}

// GetRemoteSubgroups 获取远程子代码组列表
func GetRemoteSubgroups(ctx context.Context, groupID uint) ([]RemoteSubgroup, error) {
	return DefaultCodeHubClient().GetRemoteSubgroups(ctx, groupID)
}

// GetRemoteProjects 获取远程代码组下项目列表
func GetRemoteProjects(ctx context.Context, groupID uint) ([]RemoteProject, error) {
	return DefaultCodeHubClient().GetRemoteProjects(ctx, groupID)
}

// --- Star 与 BenchSync 客户端兼容性包级包装 ---

// FetchAllStarCommitters 拉取全量 Star Committer 数据
func FetchAllStarCommitters(ctx context.Context, callerHeaders map[string]string) ([]StarCommitterData, error) {
	return DefaultStarClient().FetchAllCommitters(ctx, callerHeaders)
}

// SyncManagedRepoIDsToBench 将指定纳管仓库同步到工作台
func SyncManagedRepoIDsToBench(ctx context.Context, repoIDs []uint, callerBearerToken string) ([]BenchSyncResult, error) {
	return DefaultBenchSyncClient().SyncManagedRepoIDsToBench(ctx, repoIDs, callerBearerToken)
}

// SyncManagedReposToBench 批量同步纳管仓库记录到工作台
func SyncManagedReposToBench(ctx context.Context, repos []models.ManagedRepository, callerBearerToken string) ([]BenchSyncResult, error) {
	return DefaultBenchSyncClient().SyncManagedReposToBench(ctx, repos, callerBearerToken)
}

// DeactivateManagedRepoProjectIDsInBench 停用工作台中的纳管仓库记录
func DeactivateManagedRepoProjectIDsInBench(ctx context.Context, projectIDs []string, reason string, callerBearerToken string) ([]BenchDeactivateResult, error) {
	return DefaultBenchSyncClient().DeactivateManagedRepoProjectIDsInBench(ctx, projectIDs, reason, callerBearerToken)
}

// --- BranchAuditor 与 GroupSyncQueue 兼容性包级包装（将在 M3 迁移至 Service/Handler DI） ---

var (
	defaultGroupSyncQueueMu sync.RWMutex
	defaultGroupSyncQueue   *GroupSyncQueue
)

// DefaultBranchAuditor 返回基于当前 database.DB 与 DefaultCodeHubClient 的分支审计器
func DefaultBranchAuditor() BranchAuditor {
	return NewBranchAuditor(database.DB, DefaultCodeHubClient())
}

// AuditAllReposBranches 全量审计所有被管仓库的分支并写入本地 DB 缓存
func AuditAllReposBranches(ctx context.Context) {
	DefaultBranchAuditor().AuditAllReposBranches(ctx)
}

// AuditSingleRepoBranches 审计单个被管仓库分支的活跃状态并缓存至本地
func AuditSingleRepoBranches(ctx context.Context, repoID uint) error {
	return DefaultBranchAuditor().AuditSingleRepoBranches(ctx, repoID)
}

// SetDefaultGroupSyncQueue 注册运行中的默认后台同步队列实例
func SetDefaultGroupSyncQueue(q *GroupSyncQueue) {
	defaultGroupSyncQueueMu.Lock()
	defer defaultGroupSyncQueueMu.Unlock()
	defaultGroupSyncQueue = q
}

// EnqueueSyncGroup 将嵌套组的同步任务推入默认后台队列
func EnqueueSyncGroup(groupID uint, userID uint) error {
	defaultGroupSyncQueueMu.RLock()
	q := defaultGroupSyncQueue
	defaultGroupSyncQueueMu.RUnlock()

	if q == nil {
		q = NewGroupSyncQueue(database.DB, DefaultCodeHubClient(), DefaultBenchSyncClient(), DefaultBranchAuditor(), DefaultGroupSyncStepDelay)
		SetDefaultGroupSyncQueue(q)
	}
	return q.Enqueue(groupID, userID)
}
