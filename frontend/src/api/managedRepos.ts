import type {
  ArchTreeNodeOption,
  BranchAuditItem,
  ManagedDashboardStats,
  ManagedGroup,
  ManagedRepository,
  MessageResponse,
} from '../types';
import { buildQueryString, request } from './client';
import type { ManagedRepoMembersResponse } from '../pages/managed-repos/types';
import type { ApiContext } from './auth';

export interface LinkageSummaryResponse {
  items?: Record<string, unknown>;
  total?: number;
  synced?: number;
  unsynced?: number;
  failed?: number;
  arch_bound?: number;
  archived_synced?: number;
  [key: string]: unknown;
}

export interface ListManagedReposParams {
  group_id?: number;
  include_hidden?: boolean;
  include_archived?: boolean;
  search?: string;
}

export interface BenchActionResponse {
  message?: string;
  sync_warning?: string;
  offboarded_count?: number;
  succeeded?: number;
  failed?: number;
  errors?: Array<{ repo_id?: number; repo_name?: string; error?: string }>;
  [key: string]: unknown;
}

export interface BatchEditReposResponse {
  message?: string;
  sync_warning?: string;
  updated?: number;
  synced?: number;
  sync_failed?: number;
  [key: string]: unknown;
}

export function listManagedGroups(ctx?: ApiContext): Promise<ManagedGroup[]> {
  return request<ManagedGroup[]>('/managed-groups', { ...ctx });
}

export function createManagedGroup(
  payload: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<ManagedGroup> {
  return request<ManagedGroup>('/managed-groups', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function deleteManagedGroup(groupId: number, ctx?: ApiContext): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-groups/${groupId}`, {
    method: 'DELETE',
    ...ctx,
  });
}

export function syncManagedGroup(groupId: number, ctx?: ApiContext): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-groups/${groupId}/sync`, {
    method: 'POST',
    ...ctx,
  });
}

export function toggleManagedGroupHide(
  groupId: number,
  ctx?: ApiContext,
): Promise<MessageResponse & { is_hidden?: boolean }> {
  return request<MessageResponse & { is_hidden?: boolean }>(
    `/managed-groups/${groupId}/toggle-hide`,
    {
      method: 'POST',
      ...ctx,
    },
  );
}

export function listManagedRepos(
  params: ListManagedReposParams = {},
  ctx?: ApiContext,
): Promise<ManagedRepository[]> {
  const qs = buildQueryString({
    group_id: params.group_id,
    include_hidden: params.include_hidden,
    include_archived: params.include_archived,
    search: params.search,
  });
  return request<ManagedRepository[]>(`/managed-repos${qs}`, { ...ctx });
}

export interface RepoNameMatchItem {
  id: number;
  name: string;
  group_id: number;
  group_full_path: string;
  is_archived: boolean;
  is_hidden: boolean;
  http_url?: string;
  ssh_url?: string;
}

export interface RepoNameCheckResult {
  exists_in_group: boolean;
  existing_repo?: RepoNameMatchItem;
  other_group_matches?: RepoNameMatchItem[];
  pending_approval_id?: number;
}

export function checkManagedRepoName(
  params: { group_id?: number; name: string },
  ctx?: ApiContext,
): Promise<RepoNameCheckResult> {
  const qs = buildQueryString({
    group_id: params.group_id,
    name: params.name,
  });
  return request<RepoNameCheckResult>(`/managed-repos/check-name${qs}`, { ...ctx });
}

export function getManagedRepoArchTree(ctx?: ApiContext): Promise<ArchTreeNodeOption[]> {
  return request<ArchTreeNodeOption[]>('/managed-repos/arch-tree', { ...ctx });
}

export function getManagedDashboardStats(ctx?: ApiContext): Promise<ManagedDashboardStats> {
  return request<ManagedDashboardStats>('/managed-repos/dashboard/stats', { ...ctx });
}

export function getManagedLinkageSummary(
  includeHidden = true,
  ctx?: ApiContext,
): Promise<LinkageSummaryResponse> {
  const qs = buildQueryString({ include_hidden: includeHidden });
  return request<LinkageSummaryResponse>(`/managed-repos/linkage-summary${qs}`, { ...ctx });
}

export function toggleManagedRepoArchive(
  repoId: number,
  ctx?: ApiContext,
): Promise<MessageResponse & { is_archived?: boolean }> {
  return request<MessageResponse & { is_archived?: boolean }>(
    `/managed-repos/${repoId}/toggle-archive`,
    {
      method: 'POST',
      ...ctx,
    },
  );
}

export function restoreManagedRepo(
  repoId: number,
  reason: string,
  ctx?: ApiContext,
): Promise<MessageResponse & { sync_warning?: string }> {
  return request<MessageResponse & { sync_warning?: string }>(
    `/managed-repos/${repoId}/restore`,
    {
      method: 'POST',
      body: { reason },
      ...ctx,
    },
  );
}

export function offboardManagedReposFromBench(
  repoIds: number[],
  ctx?: ApiContext,
): Promise<BenchActionResponse> {
  return request<BenchActionResponse>('/managed-repos/offboard-bench', {
    method: 'POST',
    body: { repo_ids: repoIds },
    ...ctx,
  });
}

export function retryManagedRepoSync(
  repoId: number,
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-repos/${repoId}/retry-sync`, {
    method: 'POST',
    ...ctx,
  });
}

export function updateManagedRepo(
  repoId: number,
  payload: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<ManagedRepository & MessageResponse & { sync_warning?: string }> {
  return request<ManagedRepository & MessageResponse & { sync_warning?: string }>(
    `/managed-repos/${repoId}`,
    {
      method: 'PATCH',
      body: payload,
      ...ctx,
    },
  );
}

export function batchUpdateManagedRepos(
  payload: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<BatchEditReposResponse> {
  return request<BatchEditReposResponse>('/managed-repos/batch', {
    method: 'PATCH',
    body: payload,
    ...ctx,
  });
}

export function createManagedRepoBranch(
  repoId: number,
  payload: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<MessageResponse & { warning?: string }> {
  return request<MessageResponse & { warning?: string }>(`/managed-repos/${repoId}/branches`, {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function getManagedRepoBranchesAudit(
  repoId: number,
  status?: string,
  ctx?: ApiContext,
): Promise<BranchAuditItem[]> {
  const qs = buildQueryString({ status });
  return request<BranchAuditItem[]>(`/managed-repos/${repoId}/branches_audit${qs}`, { ...ctx });
}

export function triggerManagedRepoBranchAudit(
  repoId: number,
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-repos/${repoId}/branches_audit/trigger`, {
    method: 'POST',
    ...ctx,
  });
}

export function notifyManagedRepoBranchOwner(
  repoId: number,
  payload?: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-repos/${repoId}/branches_audit/notify`, {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function cleanupManagedRepoBranches(
  repoId: number,
  branchNames: string[],
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-repos/${repoId}/branches/cleanup`, {
    method: 'POST',
    body: { branch_names: branchNames },
    ...ctx,
  });
}

export function getManagedRepoMembers(
  repoId: number,
  ctx?: ApiContext,
): Promise<ManagedRepoMembersResponse> {
  return request<ManagedRepoMembersResponse>(`/managed-repos/${repoId}/members`, {
    ...ctx,
  });
}
