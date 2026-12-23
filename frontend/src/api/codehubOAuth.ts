import type { CodeHubOAuthStatus, MessageResponse } from '../types.ts';
import { buildQueryString, getStoredToken, request, resolveApiUrl } from './client.ts';
import type { ApiContext } from './auth.ts';

export type CodeHubOAuthAuthorizeMode = 'popup';

export interface CodeHubOAuthAuthorizeUrlResponse {
  authorize_url: string;
}

function normalizeResourcesParam(resources?: string[]): string | undefined {
  if (!resources || resources.length === 0) {
    return undefined;
  }
  const normalized = resources.map((item) => item.trim()).filter(Boolean);
  return normalized.length > 0 ? normalized.join(',') : undefined;
}

/**
 * 查询当前登录用户的 CodeHub OAuth 授权状态（支持按 resource 查询目标仓库的覆盖情况与有效期）。
 * 未配置 codehub_oauth 或功能关闭时返回 { enabled: false, authorized: false }。
 */
export function getCodeHubOAuthStatus(
  ctx?: ApiContext & { resource?: string },
): Promise<CodeHubOAuthStatus> {
  const qs = buildQueryString({ resource: ctx?.resource?.trim() || undefined });
  return request<CodeHubOAuthStatus>(`/codehub/oauth/status${qs}`, { ...ctx });
}

/**
 * 解除当前用户的 CodeHub OAuth 授权（传 resource 时仅解除该仓库授权，不影响其他已授权仓库）。
 */
export function deleteCodeHubOAuth(
  ctx?: ApiContext & { resource?: string },
): Promise<MessageResponse> {
  const qs = buildQueryString({ resource: ctx?.resource?.trim() || undefined });
  return request<MessageResponse>(`/codehub/oauth${qs}`, { method: 'DELETE', ...ctx });
}

/**
 * 通过 Authorization 请求头安全获取「授权本人 CodeHub 身份」跳转地址（避免在浏览器 URL 暴露 JWT）。
 */
export function getCodeHubOAuthAuthorizeUrl(
  ctx?: ApiContext & { returnTo?: string; resources?: string[]; mode?: CodeHubOAuthAuthorizeMode },
): Promise<CodeHubOAuthAuthorizeUrlResponse> {
  const qs = buildQueryString({
    format: 'json',
    return_to: ctx?.returnTo,
    resources: normalizeResourcesParam(ctx?.resources),
    mode: ctx?.mode,
  });
  return request<CodeHubOAuthAuthorizeUrlResponse>(`/codehub/oauth/authorize${qs}`, { ...ctx });
}

/**
 * 构造「授权本人 CodeHub 身份」的直跳地址（兼容调用方拼接；推荐优先使用 getCodeHubOAuthAuthorizeUrl）。
 */
export function buildCodeHubOAuthAuthorizeUrl(
  ctx: ApiContext & { returnTo?: string; resources?: string[]; mode?: CodeHubOAuthAuthorizeMode },
): string {
  const endpoint = resolveApiUrl('/codehub/oauth/authorize', ctx.apiBase);
  const token = ctx.token ?? getStoredToken() ?? '';
  const qs = buildQueryString({
    token,
    return_to: ctx.returnTo,
    resources: normalizeResourcesParam(ctx.resources),
    mode: ctx.mode,
  });
  return `${endpoint}${qs}`;
}
