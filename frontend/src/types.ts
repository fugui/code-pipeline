import type { User } from '@code/common';
export type { User };

export interface Repository {
  id: number
  name: string
  url: string
  http_url?: string
  owner_id: number
  is_active: boolean
  created_at: string
  subsystem_id?: number
  subsystem?: Subsystem
  service_group?: string
  owner_name?: string
  code_checker_task_id?: string
  schemes?: ExecutionScheme[]
}

export interface CodeCheckDetails {
  gate_status?: string
  lines_scanned?: number
  files_scanned?: number
  total_issues?: number
  fatal_issues?: number
  critical_issues?: number
  major_issues?: number
  minor_issues?: number
  code_duplication_rate?: string
  cyclomatic_complexity?: number
  checker_report_url?: string
}

export interface ExecutionLog {
  id: number
  task_id?: string
  task_type?: string
  code_checker_task_id?: string
  plan_id?: string
  pipeline_id?: string
  repo_id?: number
  repo_name: string
  repo_url?: string
  branch: string
  commit_id?: string
  execution_scheme_id?: string
  trigger_type: string
  trigger_user?: string
  status: string
  start_time: string
  end_time?: string | null
  duration_sec: number
  code_check_details?: CodeCheckDetails | string
  build_details?: Record<string, unknown> | string | null
  log_content?: string
  external_log_url?: string
  build_log?: string
  check_log?: string
  error_msg?: string
}


export interface FailedRepoStat {
  repo_name: string
  failed_count: number
}

export interface DashboardStats {
  total_schemes?: number
  total_repos: number
  active_schedulers: number
  total_runs: number
  failed_runs?: number
  success_rate: number
  running_count: number
  pending_count: number
  build_count?: number
  code_check_count?: number
  avg_duration_sec?: number
  gate_pass_rate?: number
  top_failed_repos?: FailedRepoStat[]
  recent_runs: ExecutionLog[]
}

export interface PipelineGroup {
  id: number
  group_key: string
  name: string
  type?: string
  max_schemes_per_pipeline?: number
  is_active?: boolean
  description?: string
  pipeline_count?: number
  total_capacity?: number
  used_schemes?: number
  usage_rate?: number
  pipelines?: Pipeline[]
  created_at?: string
  updated_at?: string
}

export interface Pipeline {
  id?: number
  group_id?: number
  group?: PipelineGroup
  pipeline_id: string
  name: string
  type: string
  status?: string // 'active' | 'full'
  group_name?: string
  description?: string
  service_id?: string
  workspace_id?: string
  owner_id?: string
  owner_name?: string
  service_name?: string
  web_url?: string
}

export interface ExecutionScheme {
  id?: number
  name?: string
  group_id?: number
  pipeline_id?: number
  pipeline_name?: string
  pipeline?: Pipeline
  repository_id: number
  repository?: Repository
  branchs: string
  execution_scheme_id?: string
  execution_scheme_name?: string
  execution_plan_id?: string
  execution_plan_name?: string
  mr_binding_id?: string
  mr_binding_name?: string
  username?: string
  password?: string
  code_checker_task_id?: string
  code_checker_task_name?: string
  code_checker_task_web_url?: string
  languages?: string
  custom_attributes?: string
  mr_trigger?: boolean
  daily_build?: boolean
  daily_build_time?: string
}

export interface ManagedGroup {
  id: number
  name: string
  path: string
  full_path: string
  parent_id?: number
  synced_at?: string
  is_hidden?: boolean
}

export interface Department {
  id: number
  name: string
  dept_code?: string
  parent_id?: number | null
  level?: number
  id_path?: string
  dept_path?: string
  code?: string
  created_at?: string
}

export interface Subsystem {
  id: number
  name: string
  identifier?: string
  name_cn?: string
  name_en?: string
  type?: string
  parent_id?: number | null
  parent?: Subsystem
  product_name?: string
  description?: string
  created_at?: string
}

export interface ProductOption {
  id: number
  name: string
  identifier?: string
  name_cn?: string
  name_en?: string
}

export interface ManagedRepository {
  id: number
  managed_group_id: number
  group?: ManagedGroup
  name: string
  ssh_url: string
  http_url: string
  owner_id: number
  owner?: User
  department_id?: number
  department?: Department
  subsystem_id?: number
  subsystem?: Subsystem
  language?: string
  machine_type?: string
  tags?: string
  description?: string
  default_branch?: string
  related_members?: string[]
  sync_to_bench?: boolean
  bench_sync_status?: string
  bench_sync_error?: string
  bench_synced_at?: string
  is_active: boolean
  is_archived?: boolean
  is_hidden?: boolean
  webhook_registered: boolean
  branch_count?: number
  active_count?: number
  stale_unmerged_count?: number
  stale_merged_count?: number
  last_commit_time?: string
  created_at: string
}

export interface ApprovalArchBindingItem {
  element_id: number
  subdirectory?: string
  path_snapshot?: string
  identifier?: string
  name_cn?: string
  type?: string
  fd_code?: string
}

export interface ArchTreeNodeOption {
  id: number
  identifier: string
  name_cn: string
  name_en: string
  type: 'product' | 'subsystem' | 'group' | 'module' | string
  parent_id: number | null
  repo_id: number | null
  repo_name?: string
  fd_code?: string
  subdirectory?: string
  full_path: string
  product_id?: number
  subsystem_id?: number
  pending_approval_id?: number
}

export interface ApprovalReviewer {
  id: number
  user_id: number
  user?: User
  approval_type: 'all' | 'repo_create' | 'protected_branch' | 'arch_bind' | 'archive'
  scope_type: 'global' | 'product' | 'subsystem' | 'managed_group'
  scope_id: number
  scope_name?: string
  is_active: boolean
  remark?: string
  created_by?: number
  creator?: User
  created_at: string
  updated_at: string
}

export interface ApprovalCapabilities {
  is_reviewer: boolean
  is_super_admin: boolean
  can_manage_reviewers: boolean
  pending_review_count: number
  review_rules: ApprovalReviewer[]
}

export interface ArchiveEvidenceSnapshot {
  repo_id?: number
  repo_name?: string
  quadrant?: string
  quadrant_label?: string
  activity_tier?: string
  activity_label?: string
  ci_connected?: boolean
  arch_bound?: boolean
  branch_count?: number
  stale_unmerged_count?: number
  stale_merged_count?: number
  last_commit_time?: string
  owner_confirm_mode?: 'owner_confirmed' | 'timeout_30d' | string
  owner_confirm_note?: string
  [key: string]: unknown
}

export interface ManagedRepoApproval {
  id: number
  type: 'repo_create' | 'protected_branch' | 'arch_bind' | 'archive' | 'batch_branch'
  applicant_id: number
  applicant?: User
  managed_group_id?: number
  group?: ManagedGroup
  repo_name?: string
  repo_id?: number
  repo?: ManagedRepository
  target_branch?: string
  base_branch?: string
  multi_repo_ids?: number[]
  reason?: string
  owner_id?: number
  owner?: User
  department_id?: number
  department?: Department
  subsystem_id?: number
  subsystem?: Subsystem
  language?: string
  machine_type?: string
  tags?: string
  description?: string
  default_branch?: string
  sync_to_bench?: boolean
  arch_bind_mode?: 'existing' | 'exempt' | ''
  arch_bindings?: ApprovalArchBindingItem[]
  exempt_reason?: string
  archive_evidence?: ArchiveEvidenceSnapshot | string | null
  bench_repo_id?: number
  bound_arch_element_ids?: number[]
  provision_status?: '' | 'running' | 'completed' | 'partial_failed'
  provision_error?: string
  status: 'pending' | 'approving' | 'approved' | 'rejected' | 'withdrawn'
  approver_id?: number
  approver?: User
  approval_comment?: string
  can_review?: boolean
  can_withdraw?: boolean
  can_retry_provision?: boolean
  created_at: string
  updated_at: string
}

export interface ManagedProtectedBranchRule {
  id: number
  managed_repository_id: number
  repo?: ManagedRepository
  branch_pattern: string
  allow_force_push: boolean
  require_mr_audit: boolean
  creator_id: number
  created_at: string
}

// 合规检查规则
export interface ComplianceRule {
  dimension: string
  check_key: string
  label: string
  severity: 'critical' | 'important' | 'suggestion'
  enabled: boolean
  threshold: number
}

// 合规基线模板
export interface ComplianceBaseline {
  id: number
  name: string
  description: string
  is_default: boolean
  rules: ComplianceRule[]
  group_ids: number[] | string
  creator_id: number
  created_at: string
  updated_at: string
}

export type ComplianceCheckStatus = 'passed' | 'failed' | 'unknown' | 'exempted'
export type RemediationType = 'auto' | 'guided' | 'manual'
export type RiskLevel = 'safe' | 'blocking' | 'high_risk'

// 合规检查结果详情
export interface ComplianceCheckResult {
  check_key: string
  dimension: string
  label: string
  severity: string
  status?: ComplianceCheckStatus
  passed: boolean
  current_value: string
  expected_value: string
  error_reason?: string
  remediation_type?: RemediationType
  risk_level?: RiskLevel
  exemption_id?: number | null
}

// 仓库合规报告
export interface RepoComplianceReport {
  id: number
  managed_repository_id: number
  repo?: ManagedRepository
  baseline_id: number
  baseline?: ComplianceBaseline
  score: number
  grade: 'A' | 'B' | 'C' | 'D'
  total_checks: number
  passed_checks: number
  failed_checks: number
  unknown_checks?: number
  exempted_checks?: number
  is_latest?: boolean
  snapshot_date?: string
  details: ComplianceCheckResult[]
  audited_at: string
  created_at: string
}

// 异步全量合规巡检任务
export interface ComplianceAuditJob {
  id: number
  trigger_type: 'manual' | 'scheduled'
  triggered_by: number
  status: 'pending' | 'running' | 'completed' | 'failed' | 'cancelled'
  total_repos: number
  completed_repos: number
  success_count: number
  fail_count: number
  error_message?: string
  started_at?: string
  finished_at?: string
  created_at: string
  updated_at: string
}

// 全域合规台账分页响应
export interface ComplianceReportsListResponse {
  items: RepoComplianceReport[]
  total: number
  page: number
  page_size: number
}

// 一键合格修复预览条目
export interface RemediationPlanItem {
  check_key: string
  dimension: string
  label: string
  severity: string
  remediation_type: RemediationType
  risk_level: RiskLevel
  default_selected: boolean
  preflight_passed: boolean
  preflight_warning?: string
  before_value: string
  target_value: string
}

// 一键合格 Dry-Run 计划
export interface RemediationPlan {
  repo_id: number
  repo_name: string
  baseline_id: number
  plan_hash: string
  can_apply: boolean
  service_account_hint: string
  items: RemediationPlanItem[]
}

// 一键合格下发请求体
export interface ApplyRemediationRequest {
  plan_hash: string
  check_keys: string[]
  acknowledge_blocking: boolean
}

// 单项修复/回滚执行结果
export interface RemediationItemResult {
  check_key: string
  label: string
  status: 'success' | 'failed' | 'skipped'
  before_value: string
  target_value: string
  error_code?: string
  error_reason?: string
}

// 合规修复与回滚审计流水记录
export interface ComplianceRemediationLog {
  id: number
  managed_repository_id: number
  action_type: 'apply' | 'rollback' | 'init_on_create'
  rollback_from_id?: number | null
  operator_id: number
  operator_name: string
  status: 'running' | 'success' | 'partial_failed' | 'failed'
  // 实际执行 CodeHub 调用所用身份：user:<id>(cache|refreshed) 或 service(fallback:...)
  exec_identity?: string
  selected_keys: string[]
  item_results: RemediationItemResult[]
  report_id_after?: number | null
  created_at: string
  finished_at?: string | null
}

// CodeHub OAuth 用户授权状态
export interface CodeHubOAuthStatus {
  enabled: boolean
  authorized: boolean
  status?: string
  expires_at?: string
  last_refreshed_at?: string
  last_refresh_error?: string
  granted_resources?: string[]
}

// 修复或回滚执行返回
export interface RemediationExecutionResponse {
  remediation_log?: ComplianceRemediationLog
  log?: ComplianceRemediationLog
  report?: RepoComplianceReport
  service_account_hint?: string
}

// 管控 Dashboard 统计数据
export interface ManagedDashboardStats {
  total_repos: number
  active_repos: number
  archived_repos: number
  hidden_repos: number
  total_groups: number
  repos_with_owner: number
  webhook_registered: number
  repos_with_protection: number
  pending_approvals: number
  total_stale_unmerged: number
  total_stale_merged: number
  compliance_total_reports: number
  compliance_avg_score: number
  compliance_rate: number
  compliance_grade_a: number
  compliance_grade_b: number
  compliance_grade_c: number
  compliance_grade_d: number
  stale_top5: Array<{ repo_id: number; repo_name: string; stale_unmerged_count: number }>
  compliance_bottom5: Array<{ repo_id: number; repo_name: string; score: number; grade: string }>
}

// Committer 个体管理模型
export interface ManagedCommitter {
  id: number
  user_id?: number
  user?: User
  account: string
  external_id?: number
  appointed_at: string
  status: 'active' | 'deactive'
  dismissed_at?: string
  role: string
  position_type: string
  change_log: ChangeLogEntry[]
  created_at: string
  updated_at: string
}

// Committer 变更日志条目
export interface ChangeLogEntry {
  action: 'appoint' | 'dismiss'
  source: 'manual' | 'star_sync'
  operated_at: string
  operator_id?: number
  note?: string
}

// Merge Gate 门禁拦截日志
export interface MergeGateLog {
  id: number
  project_id: number
  mr_iid: number
  username: string
  committer_id?: number
  passed: boolean
  interceptor: string
  message: string
  created_at: string
  repo_name?: string
  repo_url?: string
  user_name?: string
  employee_id?: string
}

// Star smartSheet 同步结果
export interface SyncResult {
  new: number
  updated: number
  dismissed: number
  auto_created_users: number
  total_synced: number
  dept_sync_enabled?: boolean
  dept_synced?: number
  dept_skipped?: number
  dept_failed?: number
}

// 系统公共选项
export interface SystemOptionsResponse {
  users?: User[]
  departments?: Department[]
  subsystems?: Subsystem[]
  products?: ProductOption[]
  exempt_repo_tags?: string[]
}

// Portal 架构元素
export interface ArchElement {
  id: number
  name: string
  name_cn?: string
  name_en?: string
  identifier?: string
  type?: string
  parent_id?: number | null
  description?: string
  repo_urls?: string[] | string
  repos?: Array<{ url?: string; http_url?: string; ssh_url?: string }>
  [key: string]: unknown
}

// 远端拉取流水线元数据响应
export interface RemotePipelineInfo {
  name?: string
  type?: string
  group_name?: string
  description?: string
  service_id?: string
  workspace_id?: string
  owner_id?: string
  owner_name?: string
  service_name?: string
  is_mock?: boolean
}

// 分支审计条目
export interface BranchAuditItem {
  id?: number
  branch_name: string
  last_commit_id?: string
  last_commit_hash?: string
  last_commit_time?: string
  last_commit_author?: string
  last_author?: string
  last_author_email?: string
  last_commit_message?: string
  is_protected?: boolean
  is_merged?: boolean
  status: 'active' | 'stale_merged' | 'stale_unmerged' | 'merged_stale' | string
  stale_days?: number
}

// 代码仓分页查询结果
export interface RepoFilterOptions {
  service_groups: string[]
  owner_names: string[]
  products?: ProductOption[]
  subsystems?: Subsystem[]
}

// 执行方案同步差异相关类型
export interface SyncSchemeData extends Partial<ExecutionScheme> {
  [key: string]: unknown
}

// 通用分页响应
export interface PagedResponse<T> {
  items: T[]
  total: number
  page?: number
  page_size?: number
  pageSize?: number
  totalPages?: number
}

// 实时 MR Hook 事件
export interface MrEvent {
  id: number
  mr_id: number
  mr_num: number
  repo_name: string
  repo_url: string
  title: string
  source_branch: string
  target_branch: string
  author: string
  action: string
  mr_url: string
  payload: string
  is_proto_change: boolean
  interface_files: string
  created_at: string
}

// 实时拉取 Git MR 列表项
export interface GitMr {
  id: string | number
  iid: number
  title: string
  state: string
  description: string
  target_branch: string
  source_branch: string
  web_url: string
  repo_name: string
  author: {
    name: string
    username: string
  }
  created_at: string
  updated_at: string
}

// Committer 筛选选项
export interface CommitterFilterOptions {
  position_types: string[]
  departments: Department[]
}

// 通用简单消息响应
export interface MessageResponse {
  message?: string
  error?: string
  [key: string]: unknown
}

// 单仓规则豁免记录
export interface ComplianceExemption {
  id: number
  managed_repository_id: number
  check_key: string
  reason: string
  applicant_id: number
  approver_id?: number | null
  status: 'pending' | 'approved' | 'rejected' | 'expired' | 'revoked'
  expires_at: string
  created_at: string
  updated_at: string
}

export interface CreateComplianceExemptionRequest {
  check_key: string
  reason: string
  expires_at: string
}

// 批量一键合格 Dry-Run 与执行契约
export interface BatchRemediationPlanRequest {
  repo_ids: number[]
}

export interface BatchRemediationPlanRepoItem {
  repo_id: number
  repo_name: string
  status: 'ready' | 'failed'
  can_apply: boolean
  safe_keys: string[]
  blocking_keys: string[]
  manual_keys: string[]
  error?: string
}

export interface BatchRemediationPlanResponse {
  total_repos: number
  ready_repos: number
  failed_repos: number
  total_safe_items: number
  total_blocking_items: number
  items: BatchRemediationPlanRepoItem[]
}

export interface BatchRemediationApplyRequest {
  repo_ids: number[]
  check_keys?: string[]
  acknowledge_blocking?: boolean
}

export interface BatchRemediationApplyRepoResult {
  repo_id: number
  repo_name: string
  status: 'success' | 'partial_failed' | 'failed' | 'skipped'
  log_id?: number
  score_after?: number
  grade_after?: string
  error?: string
}

export interface BatchRemediationApplyResponse {
  total_repos: number
  succeeded_repos: number
  partial_failed_repos: number
  failed_repos: number
  skipped_repos: number
  results: BatchRemediationApplyRepoResult[]
}

// ==================== 治理专项 R1-R7 扩展类型 ====================

export type NotificationCategory =
  | 'branch_claim'
  | 'branch_overdue'
  | 'exemption_expiring'
  | 'repo_archive'
  | string

export interface NotificationItem {
  id: number
  recipient_id: number
  category: NotificationCategory
  severity: 'info' | 'warning' | 'critical' | string
  title: string
  content: string
  link_path: string
  resource_type: string
  resource_id: string
  dedupe_key?: string
  is_read: boolean
  read_at?: string | null
  webhook_status: string
  webhook_error?: string
  created_at: string
}

export interface NotificationListResponse {
  items: NotificationItem[]
  total: number
  unread_count: number
  page: number
  page_size: number
}

export interface UnreadCountResponse {
  unread_count: number
}

export type QuadrantCode =
  | 'retain'
  | 'bind_required'
  | 'archive_candidate'
  | 'exempt'
  | 'pending_refresh'

export interface QuadrantRepoItem {
  repo_id: number
  repo_name: string
  managed_group_id: number
  group_path: string
  department_id?: number | null
  department_name: string
  owner_id: number
  owner_name: string
  owner_email?: string
  branch_count: number
  stale_unmerged_count: number
  stale_merged_count: number
  last_commit_time?: string | null
  activity_tier: string
  activity_label: string
  ci_connected: boolean
  ci_scheme_count: number
  arch_bound: boolean
  arch_module_count: number
  tags: string
  quadrant: QuadrantCode
  quadrant_label: string
  suggested_action: string
  matched_exempt_tag?: string
}

export interface QuadrantSummary {
  total: number
  retain: number
  bind_required: number
  archive_candidate: number
  exempt: number
  pending_refresh: number
}

export interface QuadrantEvaluationResponse {
  items: QuadrantRepoItem[]
  summary: QuadrantSummary
  generated_at: string
  data_cutoff_at?: string | null
}

export interface BranchCleanupFilter {
  managed_group_ids?: number[]
  department_ids?: number[]
  repo_ids?: number[]
  min_stale_days?: number
}

export interface BranchCleanupCandidate {
  managed_repository_id: number
  repo_name: string
  group_path: string
  branch_name: string
  commit_hash: string
  last_author: string
  last_author_email: string
  last_commit_time: string
  stale_days: number
}

export interface BranchCleanupDryRunResult {
  candidates: BranchCleanupCandidate[]
  total_repos: number
  total_branches: number
  excluded_protected_count: number
  excluded_whitelist_count: number
  excluded_recent_count: number
}

export interface BranchCleanupJob {
  id: number
  operator_id: number
  operator_name: string
  status: 'pending' | 'running' | 'completed' | 'partial_failed' | 'failed' | 'cancelled' | string
  filter_snapshot?: BranchCleanupFilter | string | null
  total_branches: number
  completed_branches: number
  success_count: number
  fail_count: number
  error_message?: string
  started_at?: string | null
  finished_at?: string | null
  created_at: string
  updated_at: string
}

export interface BranchCleanupItem {
  id: number
  job_id: number
  managed_repository_id: number
  repo_name: string
  branch_name: string
  commit_hash: string
  last_author: string
  last_author_email: string
  last_commit_time: string
  status: 'pending' | 'deleted' | 'failed' | 'restored' | 'skipped' | string
  error_message?: string
  executed_at?: string | null
  restored_at?: string | null
  restored_by?: number | null
  created_at: string
  updated_at: string
}

export interface BranchCleanupJobDetail {
  job: BranchCleanupJob
  items: BranchCleanupItem[]
}

export interface BranchCleanupJobListResponse {
  items: BranchCleanupJob[]
  total: number
  page: number
  page_size: number
}

export interface BranchClaimItem {
  id: number
  managed_repository_id: number
  repo_name: string
  branch_name: string
  claim_token: string
  last_commit_hash: string
  last_commit_time: string
  last_author: string
  last_author_email: string
  notified_user_id?: number | null
  claimant_id?: number | null
  claimant?: User
  status: 'unclaimed' | 'claimed' | 'overdue' | 'cleanup_candidate' | 'resolved' | string
  expected_action: 'merge' | 'delete' | 'keep' | '' | string
  expected_deadline?: string | null
  reason: string
  escalation_level: number
  last_notified_at?: string | null
  claimed_at?: string | null
  resolved_at?: string | null
  created_at: string
  updated_at: string
}

export interface ClaimBranchPayload {
  claim_id?: number
  claim_token?: string
  repo_id?: number
  branch_name?: string
  expected_action: 'merge' | 'delete' | 'keep'
  expected_deadline: string
  reason: string
}

export interface BatchNotifyBranchClaimsPayload {
  items?: Array<{ repo_id: number; branch_name: string }>
  repo_ids?: number[]
  min_stale_days?: number
}

export interface BatchNotifyBranchClaimsResult {
  notified_count: number
  created_count: number
  skipped_count: number
}

export interface LeaderboardRow {
  scope_type: 'department' | 'managed_group' | string
  scope_id: number
  scope_name: string
  total_repos: number
  exempt_repos?: number
  arch_bound_repos: number
  arch_bind_rate_pct: number
  total_branches: number
  stale_branches: number
  stale_branch_rate_pct: number
  compliance_report_count: number
  compliance_avg_score: number
  compliance_ab_count: number
  grade_ab_rate_pct: number
  arch_bind_rate_delta: number | null
  stale_rate_delta: number | null
  compliance_score_delta: number | null
  grade_ab_rate_delta: number | null
  baseline_snapshot_date?: string
}

export interface LeaderboardResult {
  group_by: 'department' | 'managed_group' | string
  sort_by: string
  order: 'asc' | 'desc' | string
  unassigned_dept_repos: number
  baseline_date_target: string
  generated_at: string
  items: LeaderboardRow[]
}

export interface TrendPoint {
  snapshot_date: string
  total_repos: number
  archived_repos: number
  arch_bind_rate_pct: number
  stale_branch_rate_pct: number
  compliance_avg_score: number
  grade_ab_rate_pct: number
  active_exemptions: number
}

export interface GovernanceTrendsResult {
  scope_type: string
  scope_id: number
  days: number
  points: TrendPoint[]
}

export interface GovernanceProgressResult {
  total_active_repos: number
  archived_repos: number
  archive_candidate_repos: number
  pending_archive_approvals: number
  bind_required_repos: number
  pending_arch_bind_approvals: number
  exempt_repos: number
  pending_refresh_repos: number
  total_remediations_30d: number
  total_remediations_7d: number
  active_exemptions: number
  expiring_exemptions_7d: number
  total_cleaned_branches: number
  total_stale_merged: number
  total_stale_unmerged: number
  claims_unclaimed: number
  claims_claimed: number
  claims_overdue: number
  claims_cleanup_candidate: number
  claims_resolved: number
}

export interface WeeklyReportResult {
  report_date: string
  generated_at: string
  progress: GovernanceProgressResult
  leaderboard: LeaderboardResult
  markdown: string
}

export interface HousekeepingResult {
  snapshot_date: string
  snapshots_written: number
  snapshots_cleaned: number
  exemptions_reminded: number
  claims_resolved: number
  claims_escalated: number
  claims_candidate: number
}



