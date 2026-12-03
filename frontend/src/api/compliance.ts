import type {
  ApplyRemediationRequest,
  ComplianceAuditJob,
  ComplianceBaseline,
  ComplianceRemediationLog,
  ComplianceReportsListResponse,
  ComplianceRule,
  MessageResponse,
  RemediationExecutionResponse,
  RemediationPlan,
  RepoComplianceReport,
} from '../types';
import { buildQueryString, request } from './client';
import type { ApiContext } from './auth';

export interface ComplianceAuditResponse {
  message?: string;
  job_id: number;
  already_running?: boolean;
  job?: ComplianceAuditJob;
}

export interface ListComplianceReportsParams {
  grade?: string;
  failed_key?: string;
  department_id?: number;
  subsystem_id?: number;
  page?: number;
  page_size?: number;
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

export function getComplianceAuditJob(
  jobId: number,
  ctx?: ApiContext,
): Promise<ComplianceAuditJob> {
  return request<ComplianceAuditJob>(`/managed-repos/compliance/audit-jobs/${jobId}`, { ...ctx });
}

export function getRepoComplianceReport(
  repoId: number,
  ctx?: ApiContext,
): Promise<RepoComplianceReport> {
  return request<RepoComplianceReport>(`/managed-repos/${repoId}/compliance/report`, { ...ctx });
}

export function triggerSingleRepoComplianceAudit(
  repoId: number,
  ctx?: ApiContext,
): Promise<RepoComplianceReport> {
  return request<RepoComplianceReport>(`/managed-repos/${repoId}/compliance/audit`, {
    method: 'POST',
    ...ctx,
  });
}

export function listComplianceReports(
  params: ListComplianceReportsParams = {},
  ctx?: ApiContext,
): Promise<ComplianceReportsListResponse> {
  const qs = buildQueryString(params as Record<string, string | number | boolean | null | undefined>);
  return request<ComplianceReportsListResponse>(`/managed-repos/compliance/reports${qs}`, {
    ...ctx,
  });
}

export function getRepoComplianceHistory(
  repoId: number,
  days = 90,
  ctx?: ApiContext,
): Promise<RepoComplianceReport[]> {
  const qs = buildQueryString({ days });
  return request<RepoComplianceReport[]>(`/managed-repos/${repoId}/compliance/history${qs}`, {
    ...ctx,
  });
}

export function planRepoRemediation(
  repoId: number,
  ctx?: ApiContext,
): Promise<RemediationPlan> {
  return request<RemediationPlan>(`/managed-repos/${repoId}/compliance/remediate/plan`, {
    method: 'POST',
    ...ctx,
  });
}

export function applyRepoRemediation(
  repoId: number,
  payload: ApplyRemediationRequest,
  ctx?: ApiContext,
): Promise<RemediationExecutionResponse> {
  return request<RemediationExecutionResponse>(`/managed-repos/${repoId}/compliance/remediate/apply`, {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function rollbackRepoRemediation(
  repoId: number,
  logId: number,
  ctx?: ApiContext,
): Promise<RemediationExecutionResponse> {
  return request<RemediationExecutionResponse>(
    `/managed-repos/${repoId}/compliance/remediate/${logId}/rollback`,
    {
      method: 'POST',
      ...ctx,
    },
  );
}

export function getRepoRemediationLogs(
  repoId: number,
  limit = 30,
  ctx?: ApiContext,
): Promise<ComplianceRemediationLog[]> {
  const qs = buildQueryString({ limit });
  return request<ComplianceRemediationLog[]>(`/managed-repos/${repoId}/compliance/remediate/logs${qs}`, {
    ...ctx,
  });
}
