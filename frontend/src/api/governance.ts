import type {
  BatchNotifyBranchClaimsPayload,
  BatchNotifyBranchClaimsResult,
  BranchClaimItem,
  BranchCleanupDryRunResult,
  BranchCleanupFilter,
  BranchCleanupItem,
  BranchCleanupJob,
  BranchCleanupJobDetail,
  BranchCleanupJobListResponse,
  ClaimBranchPayload,
  GovernanceProgressResult,
  GovernanceTrendsResult,
  HousekeepingResult,
  LeaderboardResult,
  MessageResponse,
  NotificationItem,
  NotificationListResponse,
  QuadrantEvaluationResponse,
  UnreadCountResponse,
  WeeklyReportResult,
} from '../types';
import {
  buildQueryString,
  createAuthFetch,
  request,
  resolveApiUrl,
} from './client';
import type { ApiContext } from './auth';

export interface ListNotificationsParams {
  unread_only?: boolean;
  category?: string;
  page?: number;
  page_size?: number;
}

export interface QuadrantFilterParams {
  quadrant?: string;
  department_id?: number;
  group_id?: number;
  activity_tier?: string;
  ci_connected?: boolean;
  arch_bound?: boolean;
  search?: string;
}

export interface ListBranchClaimsParams {
  status?: string;
  repo_id?: number;
  claimant_id?: number;
  only_mine?: boolean;
  claim_token?: string;
  search?: string;
}

export interface LeaderboardQueryParams {
  group_by?: 'department' | 'managed_group';
  sort_by?: string;
  order?: 'asc' | 'desc';
}

export interface TrendsQueryParams {
  scope_type?: 'global' | 'department' | 'managed_group';
  scope_id?: number;
  days?: number;
}

async function triggerAuthenticatedDownload(
  path: string,
  fallbackFilename: string,
  ctx?: ApiContext,
): Promise<void> {
  const url = resolveApiUrl(path, ctx?.apiBase);
  const authFetch = createAuthFetch(ctx?.token);
  const res = await authFetch(url, { method: 'GET' });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `导出失败 (HTTP ${res.status})`);
  }

  const disposition = res.headers.get('Content-Disposition') || '';
  const match = disposition.match(/filename\*?=(?:UTF-8''|"?)([^";]+)/i);
  const filename = match && match[1] ? decodeURIComponent(match[1].replace(/"/g, '')) : fallbackFilename;

  const blob = await res.blob();
  const objectUrl = URL.createObjectURL(blob);
  const anchor = document.createElement('a');
  anchor.href = objectUrl;
  anchor.download = filename;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  URL.revokeObjectURL(objectUrl);
}

// ==================== 站内通知中心 ====================

export function listMyNotifications(
  params: ListNotificationsParams = {},
  ctx?: ApiContext,
): Promise<NotificationListResponse> {
  const qs = buildQueryString({
    unread_only: params.unread_only ? 'true' : undefined,
    category: params.category && params.category !== 'all' ? params.category : undefined,
    page: params.page,
    page_size: params.page_size,
  });
  return request<NotificationListResponse>(`/notifications${qs}`, { ...ctx });
}

export function getUnreadNotificationCount(ctx?: ApiContext): Promise<UnreadCountResponse> {
  return request<UnreadCountResponse>('/notifications/unread-count', { ...ctx });
}

export function markNotificationRead(
  id: number,
  ctx?: ApiContext,
): Promise<NotificationItem> {
  return request<NotificationItem>(`/notifications/${id}/read`, {
    method: 'POST',
    ...ctx,
  });
}

export function markAllNotificationsRead(
  ctx?: ApiContext,
): Promise<MessageResponse & { updated?: number }> {
  return request<MessageResponse & { updated?: number }>('/notifications/read-all', {
    method: 'POST',
    ...ctx,
  });
}

// ==================== R1 四象限评估与导出 ====================

export function getGovernanceQuadrants(
  params: QuadrantFilterParams = {},
  ctx?: ApiContext,
): Promise<QuadrantEvaluationResponse> {
  const qs = buildQueryString({
    quadrant: params.quadrant && params.quadrant !== 'all' ? params.quadrant : undefined,
    department_id: params.department_id,
    group_id: params.group_id,
    activity_tier: params.activity_tier && params.activity_tier !== 'all' ? params.activity_tier : undefined,
    ci_connected: typeof params.ci_connected === 'boolean' ? String(params.ci_connected) : undefined,
    arch_bound: typeof params.arch_bound === 'boolean' ? String(params.arch_bound) : undefined,
    search: params.search,
  });
  return request<QuadrantEvaluationResponse>(`/managed-repos/governance/quadrants${qs}`, { ...ctx });
}

export function downloadQuadrantsCsv(
  params: QuadrantFilterParams = {},
  ctx?: ApiContext,
): Promise<void> {
  const qs = buildQueryString({
    quadrant: params.quadrant && params.quadrant !== 'all' ? params.quadrant : undefined,
    department_id: params.department_id,
    group_id: params.group_id,
    activity_tier: params.activity_tier && params.activity_tier !== 'all' ? params.activity_tier : undefined,
    ci_connected: typeof params.ci_connected === 'boolean' ? String(params.ci_connected) : undefined,
    arch_bound: typeof params.arch_bound === 'boolean' ? String(params.arch_bound) : undefined,
    search: params.search,
  });
  return triggerAuthenticatedDownload(
    `/managed-repos/governance/quadrants/export${qs}`,
    'repo-quadrants.csv',
    ctx,
  );
}

// ==================== R3 跨仓批量分支清理编排 ====================

export function dryRunBranchCleanup(
  filter: BranchCleanupFilter,
  ctx?: ApiContext,
): Promise<BranchCleanupDryRunResult> {
  return request<BranchCleanupDryRunResult>('/managed-repos/governance/branch-cleanup/dry-run', {
    method: 'POST',
    body: filter,
    ...ctx,
  });
}

export function createBranchCleanupJob(
  payload: BranchCleanupFilter & { confirm_execute: boolean },
  ctx?: ApiContext,
): Promise<BranchCleanupJob> {
  return request<BranchCleanupJob>('/managed-repos/governance/branch-cleanup/jobs', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function listBranchCleanupJobs(
  page = 1,
  pageSize = 20,
  ctx?: ApiContext,
): Promise<BranchCleanupJobListResponse> {
  const qs = buildQueryString({ page, page_size: pageSize });
  return request<BranchCleanupJobListResponse>(`/managed-repos/governance/branch-cleanup/jobs${qs}`, {
    ...ctx,
  });
}

export function getBranchCleanupJob(
  jobId: number,
  ctx?: ApiContext,
): Promise<BranchCleanupJobDetail> {
  return request<BranchCleanupJobDetail>(`/managed-repos/governance/branch-cleanup/jobs/${jobId}`, {
    ...ctx,
  });
}

export function cancelBranchCleanupJob(
  jobId: number,
  ctx?: ApiContext,
): Promise<BranchCleanupJob> {
  return request<BranchCleanupJob>(`/managed-repos/governance/branch-cleanup/jobs/${jobId}/cancel`, {
    method: 'POST',
    ...ctx,
  });
}

export function retryBranchCleanupJob(
  jobId: number,
  ctx?: ApiContext,
): Promise<BranchCleanupJob> {
  return request<BranchCleanupJob>(`/managed-repos/governance/branch-cleanup/jobs/${jobId}/retry`, {
    method: 'POST',
    ...ctx,
  });
}

export function restoreBranchCleanupItem(
  itemId: number,
  ctx?: ApiContext,
): Promise<BranchCleanupItem> {
  return request<BranchCleanupItem>(`/managed-repos/governance/branch-cleanup/items/${itemId}/restore`, {
    method: 'POST',
    ...ctx,
  });
}

// ==================== R4 未合并分支认领台账 ====================

export function listBranchClaims(
  params: ListBranchClaimsParams = {},
  ctx?: ApiContext,
): Promise<BranchClaimItem[]> {
  const qs = buildQueryString({
    status: params.status && params.status !== 'all' ? params.status : undefined,
    repo_id: params.repo_id,
    claimant_id: params.claimant_id,
    only_mine: params.only_mine ? 'true' : undefined,
    claim_token: params.claim_token,
    search: params.search,
  });
  return request<BranchClaimItem[]>(`/managed-repos/governance/branch-claims${qs}`, { ...ctx });
}

export function downloadBranchClaimsCsv(
  params: ListBranchClaimsParams = {},
  ctx?: ApiContext,
): Promise<void> {
  const qs = buildQueryString({
    status: params.status && params.status !== 'all' ? params.status : undefined,
    repo_id: params.repo_id,
    claimant_id: params.claimant_id,
    only_mine: params.only_mine ? 'true' : undefined,
    claim_token: params.claim_token,
    search: params.search,
  });
  return triggerAuthenticatedDownload(
    `/managed-repos/governance/branch-claims/export${qs}`,
    'branch-claims.csv',
    ctx,
  );
}

export function claimBranch(
  payload: ClaimBranchPayload,
  ctx?: ApiContext,
): Promise<BranchClaimItem> {
  return request<BranchClaimItem>('/managed-repos/governance/branch-claims/claim', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function batchNotifyBranchClaims(
  payload: BatchNotifyBranchClaimsPayload = {},
  ctx?: ApiContext,
): Promise<BatchNotifyBranchClaimsResult> {
  return request<BatchNotifyBranchClaimsResult>('/managed-repos/governance/branch-claims/notify', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

// ==================== R6 排行榜、趋势、进度与周报 ====================

export function getGovernanceLeaderboard(
  params: LeaderboardQueryParams = {},
  ctx?: ApiContext,
): Promise<LeaderboardResult> {
  const qs = buildQueryString({
    group_by: params.group_by || 'department',
    sort_by: params.sort_by || 'compliance_avg_score',
    order: params.order || 'desc',
  });
  return request<LeaderboardResult>(`/managed-repos/governance/leaderboard${qs}`, { ...ctx });
}

export function getGovernanceTrends(
  params: TrendsQueryParams = {},
  ctx?: ApiContext,
): Promise<GovernanceTrendsResult> {
  const qs = buildQueryString({
    scope_type: params.scope_type || 'global',
    scope_id: params.scope_id ?? 0,
    days: params.days ?? 30,
  });
  return request<GovernanceTrendsResult>(`/managed-repos/governance/trends${qs}`, { ...ctx });
}

export function getGovernanceProgress(ctx?: ApiContext): Promise<GovernanceProgressResult> {
  return request<GovernanceProgressResult>('/managed-repos/governance/progress', { ...ctx });
}

export function getGovernanceWeeklyReport(ctx?: ApiContext): Promise<WeeklyReportResult> {
  return request<WeeklyReportResult>('/managed-repos/governance/weekly-report?format=json', { ...ctx });
}

export function downloadWeeklyReport(
  format: 'markdown' | 'csv',
  ctx?: ApiContext,
): Promise<void> {
  const ext = format === 'csv' ? 'csv' : 'md';
  return triggerAuthenticatedDownload(
    `/managed-repos/governance/weekly-report?format=${format}`,
    `governance-weekly-report.${ext}`,
    ctx,
  );
}

export function triggerGovernanceHousekeeping(ctx?: ApiContext): Promise<HousekeepingResult> {
  return request<HousekeepingResult>('/managed-repos/governance/housekeeping', {
    method: 'POST',
    ...ctx,
  });
}
