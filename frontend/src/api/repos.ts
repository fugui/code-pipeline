import type { MessageResponse, PagedResponse, RepoFilterOptions, Repository } from '../types';
import { buildQueryString, request } from './client';
import type { ApiContext } from './auth';

export interface ListReposParams {
  page?: number;
  page_size?: number;
  pageSize?: number;
  search?: string;
  product_id?: string | number;
  subsystem_id?: string | number;
  service_group?: string;
  owner_name?: string;
  has_scheme?: string;
}

export interface RepoBranchesResponse {
  branches?: string[];
}

export interface RepoWebhookStatusResponse {
  registered: boolean;
}

export function listRepos<T = Repository>(
  params: ListReposParams = {},
  ctx?: ApiContext,
): Promise<PagedResponse<T>> {
  const qs = buildQueryString({
    page: params.page,
    page_size: params.page_size,
    pageSize: params.pageSize,
    search: params.search,
    product_id: params.product_id,
    subsystem_id: params.subsystem_id,
    service_group: params.service_group,
    owner_name: params.owner_name,
    has_scheme: params.has_scheme,
  });
  return request<PagedResponse<T>>(`/repos${qs}`, { ...ctx });
}

export function getRepoFilterOptions(ctx?: ApiContext): Promise<RepoFilterOptions> {
  return request<RepoFilterOptions>('/repos/filter-options', { ...ctx });
}

export function listRepoBranches(repoId: number, ctx?: ApiContext): Promise<string[]> {
  return request<string[]>(`/repos/${repoId}/branches`, { ...ctx });
}

export function getRepoWebhookStatus(
  repoId: number,
  ctx?: ApiContext,
): Promise<RepoWebhookStatusResponse> {
  return request<RepoWebhookStatusResponse>(`/repos/${repoId}/webhook`, { ...ctx });
}

export function registerRepoWebhook(repoId: number, ctx?: ApiContext): Promise<MessageResponse> {
  return request<MessageResponse>(`/repos/${repoId}/webhook`, {
    method: 'POST',
    ...ctx,
  });
}
