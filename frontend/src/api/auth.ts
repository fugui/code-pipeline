import type { DashboardStats, ExecutionLog, MessageResponse, User } from '../types';
import { request } from './client';

export interface ApiContext {
  apiBase?: string;
  token?: string | null;
}

export function getCurrentUser(ctx?: ApiContext): Promise<User> {
  return request<User>('/me', { ...ctx });
}

export function getDashboardStats(ctx?: ApiContext): Promise<DashboardStats> {
  return request<DashboardStats>('/dashboard/stats', { ...ctx });
}

export function getExecutionDetail(id: number, ctx?: ApiContext): Promise<ExecutionLog> {
  return request<ExecutionLog>(`/executions/${id}`, { ...ctx });
}

export function cancelExecution(id: number, ctx?: ApiContext): Promise<MessageResponse> {
  return request<MessageResponse>(`/executions/${id}/cancel`, {
    method: 'POST',
    ...ctx,
  });
}
