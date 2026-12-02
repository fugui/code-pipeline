import type { ManagedRepoApproval, MessageResponse } from '../types';
import { buildQueryString, request } from './client';
import type { ApiContext } from './auth';

export interface ListManagedApprovalsParams {
  status?: string;
  type?: string;
}

export function listManagedApprovals(
  params: ListManagedApprovalsParams = {},
  ctx?: ApiContext,
): Promise<ManagedRepoApproval[]> {
  const qs = buildQueryString({
    status: params.status && params.status !== 'all' ? params.status : undefined,
    type: params.type && params.type !== 'all' ? params.type : undefined,
  });
  return request<ManagedRepoApproval[]>(`/managed-approvals${qs}`, { ...ctx });
}

export function createManagedApproval(
  payload: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<ManagedRepoApproval & MessageResponse> {
  return request<ManagedRepoApproval & MessageResponse>('/managed-approvals', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function reviewManagedApproval(
  id: number,
  action: 'approve' | 'reject',
  comment: string,
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-approvals/${id}/${action}`, {
    method: 'POST',
    body: { comment },
    ...ctx,
  });
}
