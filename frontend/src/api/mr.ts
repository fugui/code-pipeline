import type { MessageResponse, MrEvent, PagedResponse } from '../types';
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

export function cleanupRealtimeMrHooks(
  days: number,
  ctx?: ApiContext,
): Promise<MessageResponse> {
  const qs = buildQueryString({ days });
  return request<MessageResponse>(`/mr/hook${qs}`, {
    method: 'DELETE',
    ...ctx,
  });
}
