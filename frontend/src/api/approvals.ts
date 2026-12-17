import type {
  ApprovalCapabilities,
  ApprovalReviewer,
  ManagedRepoApproval,
  MessageResponse,
} from '../types';
import { buildQueryString, request } from './client';
import type { ApiContext } from './auth';

export interface ListManagedApprovalsParams {
  status?: string;
  type?: string;
  view?: 'pending_my_review' | 'mine' | 'all' | string;
}

export interface ListApprovalReviewersParams {
  approval_type?: string;
  scope_type?: string;
  active_only?: boolean;
}

export interface ApprovalReviewerPayload {
  user_id?: number;
  approval_type?: 'all' | 'repo_create' | 'protected_branch' | 'arch_bind' | 'archive';
  scope_type?: 'global' | 'product' | 'subsystem' | 'managed_group';
  scope_id?: number;
  is_active?: boolean;
  remark?: string;
}

export function getApprovalCapabilities(ctx?: ApiContext): Promise<ApprovalCapabilities> {
  return request<ApprovalCapabilities>('/managed-approvals/capabilities', { ...ctx });
}

export function listManagedApprovals(
  params: ListManagedApprovalsParams = {},
  ctx?: ApiContext,
): Promise<ManagedRepoApproval[]> {
  const qs = buildQueryString({
    status: params.status && params.status !== 'all' ? params.status : undefined,
    type: params.type && params.type !== 'all' ? params.type : undefined,
    view: params.view && params.view !== 'all' ? params.view : undefined,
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

export function withdrawManagedApproval(
  id: number,
  ctx?: ApiContext,
): Promise<ManagedRepoApproval> {
  return request<ManagedRepoApproval>(`/managed-approvals/${id}/withdraw`, {
    method: 'POST',
    ...ctx,
  });
}

export function reviewManagedApproval(
  id: number,
  action: 'approve' | 'reject',
  comment: string,
  ctx?: ApiContext,
): Promise<ManagedRepoApproval & MessageResponse> {
  return request<ManagedRepoApproval & MessageResponse>(`/managed-approvals/${id}/${action}`, {
    method: 'POST',
    body: { comment },
    ...ctx,
  });
}

export function retryManagedApprovalProvision(
  id: number,
  ctx?: ApiContext,
): Promise<ManagedRepoApproval> {
  return request<ManagedRepoApproval>(`/managed-approvals/${id}/retry-provision`, {
    method: 'POST',
    ...ctx,
  });
}

export function listApprovalReviewers(
  params: ListApprovalReviewersParams = {},
  ctx?: ApiContext,
): Promise<ApprovalReviewer[]> {
  const qs = buildQueryString({
    approval_type: params.approval_type && params.approval_type !== 'all' ? params.approval_type : undefined,
    scope_type: params.scope_type && params.scope_type !== 'all' ? params.scope_type : undefined,
    active_only: params.active_only ? 'true' : undefined,
  });
  return request<ApprovalReviewer[]>(`/managed-approvals/reviewers${qs}`, { ...ctx });
}

export function createApprovalReviewer(
  payload: ApprovalReviewerPayload,
  ctx?: ApiContext,
): Promise<ApprovalReviewer> {
  return request<ApprovalReviewer>('/managed-approvals/reviewers', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function updateApprovalReviewer(
  id: number,
  payload: ApprovalReviewerPayload,
  ctx?: ApiContext,
): Promise<ApprovalReviewer> {
  return request<ApprovalReviewer>(`/managed-approvals/reviewers/${id}`, {
    method: 'PUT',
    body: payload,
    ...ctx,
  });
}

export function deleteApprovalReviewer(
  id: number,
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-approvals/reviewers/${id}`, {
    method: 'DELETE',
    ...ctx,
  });
}
