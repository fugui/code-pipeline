import type {
  ExecutionScheme,
  MessageResponse,
  Pipeline,
  PipelineGroup,
  RemotePipelineInfo,
  SyncSchemeData,
} from '../types';
import { buildQueryString, request } from './client';
import type { ApiContext } from './auth';

export interface SyncConfirmPayload {
  pipeline_id: number;
  add_schemes: SyncSchemeData[];
  update_schemes: SyncSchemeData[];
  delete_local_ids: number[];
}

export interface SyncItemPayload {
  pipeline_id: number;
  direction: 'pull_to_local' | 'push_to_remote';
  category: string;
  action: string;
  local_id: number;
  remote_scheme_id: string;
  scheme_data: SyncSchemeData;
}

export interface SupportedLanguagesResponse {
  langs?: string[];
  languages?: string[];
  aliases?: Record<string, string>;
}

export function listPipelines(search = '', ctx?: ApiContext): Promise<Pipeline[]> {
  const qs = buildQueryString({ search });
  return request<Pipeline[]>(`/pipelines${qs}`, { ...ctx });
}

export function savePipeline(pipeline: Pipeline, ctx?: ApiContext): Promise<Pipeline> {
  const isEdit = Boolean(pipeline.id);
  return request<Pipeline>(isEdit ? `/pipelines/${pipeline.id}` : '/pipelines', {
    method: isEdit ? 'PUT' : 'POST',
    body: pipeline,
    ...ctx,
  });
}

export function deletePipeline(id: number, ctx?: ApiContext): Promise<MessageResponse> {
  return request<MessageResponse>(`/pipelines/${id}`, {
    method: 'DELETE',
    ...ctx,
  });
}

export function fetchRemotePipelineInfo(pipelineId: string, ctx?: ApiContext): Promise<RemotePipelineInfo> {
  const qs = buildQueryString({ pipeline_id: pipelineId });
  return request<RemotePipelineInfo>(`/pipelines/fetch-info${qs}`, { ...ctx });
}

export function listPipelineGroups(ctx?: ApiContext): Promise<PipelineGroup[]> {
  return request<PipelineGroup[]>('/pipeline-groups', { ...ctx });
}

export function savePipelineGroup(
  group: Partial<PipelineGroup>,
  ctx?: ApiContext,
): Promise<PipelineGroup> {
  const isEdit = Boolean(group.id);
  return request<PipelineGroup>(isEdit ? `/pipeline-groups/${group.id}` : '/pipeline-groups', {
    method: isEdit ? 'PUT' : 'POST',
    body: group,
    ...ctx,
  });
}

export function deletePipelineGroup(id: number, ctx?: ApiContext): Promise<MessageResponse> {
  return request<MessageResponse>(`/pipeline-groups/${id}`, {
    method: 'DELETE',
    ...ctx,
  });
}

export function updatePipelineGroupMembers(
  groupId: number,
  payload: { pipeline_ids: number[]; action: 'attach' | 'detach' },
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>(`/pipeline-groups/${groupId}/pipelines`, {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function listExecutionSchemes(
  params?: { pipeline_id?: number; repository_id?: number },
  ctx?: ApiContext,
): Promise<ExecutionScheme[]> {
  const qs = buildQueryString({
    pipeline_id: params?.pipeline_id,
    repository_id: params?.repository_id,
  });
  return request<ExecutionScheme[]>(`/execution-schemes${qs}`, { ...ctx });
}

export function saveExecutionScheme(
  scheme: ExecutionScheme,
  ctx?: ApiContext,
): Promise<ExecutionScheme> {
  const isEdit = Boolean(scheme.id);
  return request<ExecutionScheme>(
    isEdit ? `/execution-schemes/${scheme.id}` : '/execution-schemes',
    {
      method: isEdit ? 'PUT' : 'POST',
      body: scheme,
      ...ctx,
    },
  );
}

export function deleteExecutionScheme(id: number, ctx?: ApiContext): Promise<MessageResponse> {
  return request<MessageResponse>(`/execution-schemes/${id}`, {
    method: 'DELETE',
    ...ctx,
  });
}

export function runExecutionScheme(id: number, ctx?: ApiContext): Promise<MessageResponse> {
  return request<MessageResponse>(`/execution-schemes/${id}/run`, {
    method: 'POST',
    ...ctx,
  });
}

export function getSupportedLanguages(ctx?: ApiContext): Promise<SupportedLanguagesResponse> {
  return request<SupportedLanguagesResponse>('/execution-schemes/supported-languages', { ...ctx });
}

export function syncExecutionSchemes(pipelineId: string, ctx?: ApiContext): Promise<MessageResponse> {
  const qs = buildQueryString({ pipeline_id: pipelineId });
  return request<MessageResponse>(`/execution-schemes/sync${qs}`, {
    method: 'POST',
    ...ctx,
  });
}

export function diffExecutionSchemes<T = unknown>(
  pipelineId: string | number,
  ctx?: ApiContext,
): Promise<T> {
  const qs = buildQueryString({ pipeline_id: pipelineId });
  return request<T>(`/execution-schemes/diff${qs}`, {
    method: 'POST',
    ...ctx,
  });
}

export function confirmSyncExecutionSchemes(
  payload: SyncConfirmPayload,
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>('/execution-schemes/sync-confirm', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}

export function syncExecutionSchemeItem(
  payload: SyncItemPayload,
  ctx?: ApiContext,
): Promise<MessageResponse> {
  return request<MessageResponse>('/execution-schemes/sync-item', {
    method: 'POST',
    body: payload,
    ...ctx,
  });
}
