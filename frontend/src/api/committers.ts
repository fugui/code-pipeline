import type {
  CommitterFilterOptions,
  ManagedCommitter,
  MergeGateLog,
  MessageResponse,
  PagedResponse,
  SyncResult,
} from '../types';
import { buildQueryString, request } from './client';
import type { ApiContext } from './auth';

export interface ListCommittersParams {
  page?: number;
  page_size?: number;
  q?: string;
  status?: string;
  position_type?: string;
  department_id?: number | null;
  sort?: string;
  order?: string;
}

export interface ListMergeGateLogsParams {
  page?: number;
  page_size?: number;
  username?: string;
  passed?: string;
  project_id?: string;
}

export function listCommitters(
  params: ListCommittersParams = {},
  ctx?: ApiContext,
): Promise<PagedResponse<ManagedCommitter>> {
  const qs = buildQueryString({
    page: params.page,
    page_size: params.page_size,
    q: params.q,
    status: params.status && params.status !== 'all' ? params.status : undefined,
    position_type: params.position_type && params.position_type !== 'all' ? params.position_type : undefined,
    department_id: params.department_id ?? undefined,
    sort: params.sort,
    order: params.order,
  });
  return request<PagedResponse<ManagedCommitter>>(`/managed-repos/committers${qs}`, { ...ctx });
}

export function getCommitterFilterOptions(ctx?: ApiContext): Promise<CommitterFilterOptions> {
  return request<CommitterFilterOptions>('/managed-repos/committers/filter-options', { ...ctx });
}

export function syncCommitters(ctx?: ApiContext): Promise<SyncResult> {
  return request<SyncResult>('/managed-repos/committers/sync', {
    method: 'POST',
    ...ctx,
  });
}

export function createCommitter(
  payload: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<ManagedCommitter> {
  return request<ManagedCommitter>('/managed-repos/committers', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function updateCommitter(
  id: number,
  payload: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<ManagedCommitter> {
  return request<ManagedCommitter>(`/managed-repos/committers/${id}`, {
    method: 'PUT',
    body: payload,
    ...ctx,
  });
}

export function toggleCommitterStatus(
  id: number,
  action: 'dismiss' | 'reactivate',
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-repos/committers/${id}/${action}`, {
    method: 'POST',
    ...ctx,
  });
}

export function deleteCommitter(id: number, ctx?: ApiContext): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-repos/committers/${id}`, {
    method: 'DELETE',
    ...ctx,
  });
}

export function listMergeGateLogs(
  params: ListMergeGateLogsParams = {},
  ctx?: ApiContext,
): Promise<PagedResponse<MergeGateLog>> {
  const qs = buildQueryString({
    page: params.page,
    page_size: params.page_size,
    username: params.username,
    passed: params.passed && params.passed !== 'all' ? params.passed : undefined,
    project_id: params.project_id,
  });
  return request<PagedResponse<MergeGateLog>>(`/managed-repos/merge-gate-logs${qs}`, { ...ctx });
}

export function cleanupMergeGateLogs(days: number, ctx?: ApiContext): Promise<MessageResponse> {
  const qs = buildQueryString({ days });
  return request<MessageResponse>(`/managed-repos/merge-gate-logs${qs}`, {
    method: 'DELETE',
    ...ctx,
  });
}
