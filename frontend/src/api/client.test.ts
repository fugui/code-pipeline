import { describe, it, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import {
  ApiError,
  buildQueryString,
  configureApiClient,
  getErrorMessage,
  request,
  resetApiClientConfig,
  resolveApiUrl,
} from './client.ts';

type FetchFn = typeof globalThis.fetch;

describe('api/client', () => {
  const originalFetch = globalThis.fetch;

  beforeEach(() => {
    resetApiClientConfig();
  });

  afterEach(() => {
    globalThis.fetch = originalFetch;
    resetApiClientConfig();
  });

  it('resolveApiUrl should join apiBase and avoid duplicate prefix', () => {
    assert.equal(resolveApiUrl('/me', '/pipeline/api'), '/pipeline/api/me');
    assert.equal(resolveApiUrl('me', '/pipeline/api/'), '/pipeline/api/me');
    assert.equal(resolveApiUrl('/pipeline/api/me', '/pipeline/api'), '/pipeline/api/me');
    assert.equal(resolveApiUrl('/api/arch-elements', '/pipeline/api', true), '/api/arch-elements');
    assert.equal(resolveApiUrl('https://example.com/hook', '/pipeline/api'), 'https://example.com/hook');
  });

  it('request should inject Bearer token and serialize JSON body', async () => {
    let capturedUrl = '';
    let capturedInit: RequestInit | undefined;

    const mockFetch: FetchFn = async (input, init) => {
      capturedUrl = String(input);
      capturedInit = init;
      return new Response(JSON.stringify({ ok: true, id: 42 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    };
    globalThis.fetch = mockFetch;

    configureApiClient({
      apiBase: '/pipeline/api',
      getToken: () => 'jwt-token-123',
    });

    const data = await request<{ ok: boolean; id: number }>('/pipelines', {
      method: 'POST',
      body: { name: 'demo' },
    });

    assert.equal(capturedUrl, '/pipeline/api/pipelines');
    assert.equal(capturedInit?.method, 'POST');
    const hdrs = capturedInit?.headers as Record<string, string>;
    assert.equal(hdrs.Authorization, 'Bearer jwt-token-123');
    assert.equal(hdrs['Content-Type'], 'application/json');
    assert.equal(capturedInit?.body, JSON.stringify({ name: 'demo' }));
    assert.deepEqual(data, { ok: true, id: 42 });
  });

  it('request should set X-Portal-Request header and keep path raw in portal mode', async () => {
    let capturedUrl = '';
    let capturedHeaders: Record<string, string> = {};

    globalThis.fetch = (async (input, init) => {
      capturedUrl = String(input);
      capturedHeaders = (init?.headers as Record<string, string>) || {};
      return new Response(JSON.stringify([]), { status: 200 });
    }) as FetchFn;

    await request<unknown[]>('/api/arch-elements', {
      apiBase: '/pipeline/api',
      token: 'portal-token',
      portal: true,
    });

    assert.equal(capturedUrl, '/api/arch-elements');
    assert.equal(capturedHeaders['X-Portal-Request'], 'true');
    assert.equal(capturedHeaders.Authorization, 'Bearer portal-token');
  });

  it('request should extract error or message field from non-2xx JSON responses', async () => {
    globalThis.fetch = (async () =>
      new Response(JSON.stringify({ error: '需要管理员权限', code: 'FORBIDDEN' }), {
        status: 403,
        statusText: 'Forbidden',
      })) as FetchFn;

    await assert.rejects(
      () => request('/pipelines/1', { method: 'DELETE', token: 't1' }),
      (err: unknown) => {
        assert.ok(err instanceof ApiError);
        assert.equal(err.status, 403);
        assert.equal(err.message, '需要管理员权限');
        assert.equal(err.code, 'FORBIDDEN');
        return true;
      },
    );

    globalThis.fetch = (async () =>
      new Response(JSON.stringify({ message: '流水线不存在' }), {
        status: 404,
      })) as FetchFn;

    await assert.rejects(
      () => request('/pipelines/999', { token: 't1' }),
      (err: unknown) => {
        assert.ok(err instanceof ApiError);
        assert.equal(err.status, 404);
        assert.equal(err.message, '流水线不存在');
        return true;
      },
    );
  });

  it('request should invoke onUnauthorized callback on HTTP 401', async () => {
    let unauthorizedCount = 0;

    globalThis.fetch = (async () =>
      new Response(JSON.stringify({ error: 'Token expired' }), { status: 401 })) as FetchFn;

    configureApiClient({
      onUnauthorized: () => {
        unauthorizedCount += 1;
      },
    });

    await assert.rejects(
      () => request('/me', { token: 'expired' }),
      (err: unknown) => {
        assert.ok(err instanceof ApiError);
        assert.equal(err.status, 401);
        return true;
      },
    );

    assert.equal(unauthorizedCount, 1);
  });

  it('buildQueryString and getErrorMessage helpers work as expected', () => {
    assert.equal(buildQueryString({ a: 1, b: '', c: undefined, d: 'hi' }), '?a=1&d=hi');
    assert.equal(buildQueryString({}), '');
    assert.equal(getErrorMessage(new ApiError('boom', 500)), 'boom');
    assert.equal(getErrorMessage(new Error('oops')), 'oops');
    assert.equal(getErrorMessage(null, 'fallback'), 'fallback');
  });
});
