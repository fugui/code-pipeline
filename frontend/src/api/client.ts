export class ApiError extends Error {
  status: number;
  data?: unknown;
  code?: string;

  constructor(message: string, status: number, data?: unknown, code?: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.data = data;
    this.code = code;
  }
}

export interface RequestOptions {
  method?: string;
  body?: unknown;
  headers?: Record<string, string>;
  apiBase?: string;
  token?: string | null;
  portal?: boolean;
  onUnauthorized?: () => void;
  signal?: AbortSignal;
}

export interface ApiClientConfig {
  apiBase?: string;
  getToken?: () => string | null;
  onUnauthorized?: () => void;
}

const AUTH_STORAGE_KEY = 'code_shield_token';

let clientConfig: ApiClientConfig = {
  apiBase: '/api',
};

export function configureApiClient(config: ApiClientConfig): void {
  clientConfig = {
    ...clientConfig,
    ...config,
  };
}

export function resetApiClientConfig(): void {
  clientConfig = {
    apiBase: '/api',
  };
}

export function getStoredToken(): string | null {
  if (clientConfig.getToken) {
    const t = clientConfig.getToken();
    if (t) return t;
  }
  if (typeof localStorage !== 'undefined') {
    return localStorage.getItem(AUTH_STORAGE_KEY);
  }
  return null;
}

export function resolveApiUrl(path: string, apiBase?: string, portal?: boolean): string {
  if (portal || /^https?:\/\//i.test(path)) {
    return path;
  }
  const base = (apiBase ?? clientConfig.apiBase ?? '/api').replace(/\/+$/, '');
  const normalizedPath = path.startsWith('/') ? path : `/${path}`;
  if (base && (normalizedPath === base || normalizedPath.startsWith(`${base}/`))) {
    return normalizedPath;
  }
  return `${base}${normalizedPath}`;
}

export function buildQueryString(params: Record<string, string | number | boolean | undefined | null>): string {
  const qs = new URLSearchParams();
  Object.entries(params).forEach(([key, value]) => {
    if (value !== undefined && value !== null && value !== '') {
      qs.set(key, String(value));
    }
  });
  const str = qs.toString();
  return str ? `?${str}` : '';
}

export function getErrorMessage(err: unknown, fallback = '请求失败，请稍后重试'): string {
  if (err instanceof ApiError) {
    return err.message || fallback;
  }
  if (err instanceof Error) {
    return err.message || fallback;
  }
  if (typeof err === 'string' && err.trim()) {
    return err;
  }
  return fallback;
}

function extractErrorPayload(data: unknown): { message?: string; code?: string } {
  if (!data || typeof data !== 'object') {
    return {};
  }
  const record = data as Record<string, unknown>;
  const message =
    (typeof record.error === 'string' && record.error.trim() ? record.error : undefined) ||
    (typeof record.message === 'string' && record.message.trim() ? record.message : undefined) ||
    (typeof record.msg === 'string' && record.msg.trim() ? record.msg : undefined);
  const code = typeof record.code === 'string' ? record.code : undefined;
  return { message, code };
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const {
    method = 'GET',
    body,
    headers = {},
    apiBase,
    token,
    portal = false,
    onUnauthorized,
    signal,
  } = options;

  const url = resolveApiUrl(path, apiBase, portal);
  const resolvedToken = token !== undefined ? token : getStoredToken();

  const mergedHeaders: Record<string, string> = { ...headers };
  if (resolvedToken && !mergedHeaders.Authorization && !mergedHeaders.authorization) {
    mergedHeaders.Authorization = `Bearer ${resolvedToken}`;
  }
  if (portal) {
    mergedHeaders['X-Portal-Request'] = 'true';
  }

  let serializedBody: BodyInit | undefined;
  if (body !== undefined) {
    if (typeof body === 'string' || body instanceof FormData || body instanceof Blob) {
      serializedBody = body;
    } else {
      if (!mergedHeaders['Content-Type'] && !mergedHeaders['content-type']) {
        mergedHeaders['Content-Type'] = 'application/json';
      }
      serializedBody = JSON.stringify(body);
    }
  }

  const res = await fetch(url, {
    method,
    headers: mergedHeaders,
    body: serializedBody,
    signal,
  });

  if (res.status === 401) {
    const handler = onUnauthorized ?? clientConfig.onUnauthorized;
    if (handler) {
      handler();
    }
  }

  const text = await res.text();
  let parsed: unknown = undefined;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = text;
    }
  }

  if (!res.ok) {
    const { message, code } = extractErrorPayload(parsed);
    const fallbackMessage = res.statusText
      ? `HTTP ${res.status}: ${res.statusText}`
      : `HTTP 错误 ${res.status}`;
    throw new ApiError(message || fallbackMessage, res.status, parsed, code);
  }

  return parsed as T;
}

export function createAuthFetch(token?: string | null): (url: string, options?: RequestInit) => Promise<Response> {
  return (url: string, options: RequestInit = {}) => {
    const resolvedToken = token !== undefined ? token : getStoredToken();
    const existingHeaders =
      options.headers instanceof Headers
        ? Object.fromEntries(options.headers.entries())
        : Array.isArray(options.headers)
          ? Object.fromEntries(options.headers)
          : (options.headers as Record<string, string> | undefined) || {};
    return fetch(url, {
      ...options,
      headers: {
        ...existingHeaders,
        ...(resolvedToken ? { Authorization: `Bearer ${resolvedToken}` } : {}),
      },
    });
  };
}

