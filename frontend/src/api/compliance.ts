import type { ComplianceBaseline, ComplianceRule, MessageResponse } from '../types';
import { request } from './client';
import type { ApiContext } from './auth';

export interface ComplianceAuditResponse {
  success: number;
  fail: number;
  message?: string;
}

export function getComplianceBaseline(ctx?: ApiContext): Promise<ComplianceBaseline> {
  return request<ComplianceBaseline>('/managed-repos/compliance/baseline', { ...ctx });
}

export function updateComplianceBaseline(
  payload: { name: string; description: string; rules: ComplianceRule[] },
  ctx?: ApiContext,
): Promise<ComplianceBaseline & MessageResponse> {
  return request<ComplianceBaseline & MessageResponse>('/managed-repos/compliance/baseline', {
    method: 'PUT',
    body: payload,
    ...ctx,
  });
}

export function getComplianceDefaultRules(ctx?: ApiContext): Promise<ComplianceRule[]> {
  return request<ComplianceRule[]>('/managed-repos/compliance/default-rules', { ...ctx });
}

export function triggerComplianceAudit(ctx?: ApiContext): Promise<ComplianceAuditResponse> {
  return request<ComplianceAuditResponse>('/managed-repos/compliance/audit', {
    method: 'POST',
    ...ctx,
  });
}
