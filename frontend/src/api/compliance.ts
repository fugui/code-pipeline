import type {
  ApplyRemediationRequest,
  BatchRemediationApplyRequest,
  BatchRemediationApplyResponse,
  BatchRemediationPlanRequest,
  BatchRemediationPlanResponse,
  ComplianceAuditJob,
  ComplianceBaseline,
  ComplianceExemption,
  ComplianceRemediationLog,
  ComplianceReportsListResponse,
  ComplianceRule,
  CreateComplianceExemptionRequest,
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

export interface ActiveComplianceAuditJobResponse {
  job: ComplianceAuditJob | null;
}

export interface CancelComplianceAuditJobResponse {
  message?: string;
  job: ComplianceAuditJob;
}

export interface ListComplianceReportsParams {
  grade?: string;
  failed_key?: string;
  department_id?: number;
  subsystem_id?: number;
  page?: number;
  page_size?: number;
}

export interface ComplianceBaselineMutationPayload {
  name: string;
  description?: string;
  is_default?: boolean;
  rules?: ComplianceRule[];
  group_ids?: number[];
}

export function getGlobalComplianceBaseline(ctx?: ApiContext): Promise<ComplianceBaseline> {
  return request<ComplianceBaseline>('/managed-repos/compliance/baseline', { ...ctx });
}

export function listComplianceBaselines(ctx?: ApiContext): Promise<ComplianceBaseline[]> {
  return request<ComplianceBaseline[]>('/managed-repos/compliance/baselines', { ...ctx });
}

export function getComplianceBaseline(
  id: number,
  ctx?: ApiContext,
): Promise<ComplianceBaseline> {
  return request<ComplianceBaseline>(`/managed-repos/compliance/baselines/${id}`, { ...ctx });
}

export function createComplianceBaseline(
  payload: ComplianceBaselineMutationPayload,
  ctx?: ApiContext,
): Promise<ComplianceBaseline> {
  return request<ComplianceBaseline>('/managed-repos/compliance/baselines', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function updateComplianceBaseline(
  id: number,
  payload: ComplianceBaselineMutationPayload,
  ctx?: ApiContext,
): Promise<ComplianceBaseline & MessageResponse> {
  return request<ComplianceBaseline & MessageResponse>(`/managed-repos/compliance/baselines/${id}`, {
    method: 'PUT',
    body: payload,
    ...ctx,
  });
}

export function deleteComplianceBaseline(
  id: number,
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>(`/managed-repos/compliance/baselines/${id}`, {
    method: 'DELETE',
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

export function getActiveComplianceAuditJob(
  ctx?: ApiContext,
): Promise<ActiveComplianceAuditJobResponse> {
  return request<ActiveComplianceAuditJobResponse>('/managed-repos/compliance/audit-jobs/active', { ...ctx });
}

export function cancelComplianceAuditJob(
  jobId: number,
  ctx?: ApiContext,
): Promise<CancelComplianceAuditJobResponse> {
  return request<CancelComplianceAuditJobResponse>(`/managed-repos/compliance/audit-jobs/${jobId}/cancel`, {
    method: 'POST',
    ...ctx,
  });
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

export function listRepoComplianceExemptions(
  repoId: number,
  ctx?: ApiContext,
): Promise<ComplianceExemption[]> {
  return request<ComplianceExemption[]>(`/managed-repos/${repoId}/compliance/exemptions`, {
    ...ctx,
  });
}

export function createRepoComplianceExemption(
  repoId: number,
  payload: CreateComplianceExemptionRequest,
  ctx?: ApiContext,
): Promise<ComplianceExemption> {
  return request<ComplianceExemption>(`/managed-repos/${repoId}/compliance/exemptions`, {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function deleteRepoComplianceExemption(
  repoId: number,
  exemptionId: number,
  ctx?: ApiContext,
): Promise<ComplianceExemption> {
  return request<ComplianceExemption>(`/managed-repos/${repoId}/compliance/exemptions/${exemptionId}`, {
    method: 'DELETE',
    ...ctx,
  });
}

export function renewRepoComplianceExemption(
  repoId: number,
  exemptionId: number,
  payload: { expires_at: string; reason: string },
  ctx?: ApiContext,
): Promise<ComplianceExemption> {
  return request<ComplianceExemption>(
    `/managed-repos/${repoId}/compliance/exemptions/${exemptionId}/renew`,
    {
      method: 'POST',
      body: payload,
      ...ctx,
    },
  );
}

export function batchPlanComplianceRemediation(
  payload: BatchRemediationPlanRequest,
  ctx?: ApiContext,
): Promise<BatchRemediationPlanResponse> {
  return request<BatchRemediationPlanResponse>('/managed-repos/compliance/batch-remediate/plan', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function batchApplyComplianceRemediation(
  payload: BatchRemediationApplyRequest,
  ctx?: ApiContext,
): Promise<BatchRemediationApplyResponse> {
  return request<BatchRemediationApplyResponse>('/managed-repos/compliance/batch-remediate/apply', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}
