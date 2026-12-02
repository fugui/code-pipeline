import type { ArchElement, SystemOptionsResponse } from '../types';
import { request } from './client';
import type { ApiContext } from './auth';

export function getSystemOptions(ctx?: ApiContext): Promise<SystemOptionsResponse> {
  return request<SystemOptionsResponse>('/system-options', { ...ctx });
}

export function listArchElements(ctx?: ApiContext): Promise<ArchElement[]> {
  return request<ArchElement[]>('/api/arch-elements', {
    ...ctx,
    portal: true,
  });
}

export function updateArchElement(
  id: number,
  payload: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<ArchElement> {
  return request<ArchElement>(`/api/arch-elements/${id}`, {
    method: 'PATCH',
    body: payload,
    ...ctx,
    portal: true,
  });
}

export function createArchElement(
  payload: Record<string, unknown>,
  ctx?: ApiContext,
): Promise<ArchElement> {
  return request<ArchElement>('/api/arch-elements', {
    method: 'POST',
    body: payload,
    ...ctx,
    portal: true,
  });
}
