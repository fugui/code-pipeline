import type { GitMr, MrEvent, PagedResponse } from '../types';
import { buildQueryString, request } from './client';
import type { ApiContext } from './auth';

export interface ListMrHooksParams {
  page?: number;
  pageSize?: number;
  repo?: string;
  author?: string;
}

export function listRealtimeMrHooks(
  params: ListMrHooksParams = {},
  ctx?: ApiContext,
): Promise<PagedResponse<MrEvent>> {
  const qs = buildQueryString({
    page: params.page,
    pageSize: params.pageSize,
    repo: params.repo,
    author: params.author,
  });
  return request<PagedResponse<MrEvent>>(`/mr/hook${qs}`, { ...ctx });
}

export function listRealtimeMrList(repoId?: string | number, ctx?: ApiContext): Promise<GitMr[]> {
  const qs = buildQueryString({ repo_id: repoId });
  return request<GitMr[]>(`/mr/list${qs}`, { ...ctx });
}
