import { describe, it, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildCodeHubOAuthAuthorizeUrl,
  deleteCodeHubOAuth,
  getCodeHubOAuthAuthorizeUrl,
  getCodeHubOAuthStatus,
} from './codehubOAuth.ts';
import { resetApiClientConfig } from './client.ts';

type FetchFn = typeof globalThis.fetch;

describe('api/codehubOAuth', () => {
  const originalFetch = globalThis.fetch;

  beforeEach(() => {
    resetApiClientConfig();
  });

  afterEach(() => {
    globalThis.fetch = originalFetch;
    resetApiClientConfig();
  });

  it('getCodeHubOAuthAuthorizeUrl sends Bearer header and return_to param', async () => {
    let capturedUrl = '';
    let capturedHeaders: Record<string, string> = {};

    globalThis.fetch = (async (input, init) => {
      capturedUrl = String(input);
      capturedHeaders = (init?.headers as Record<string, string>) || {};
      return new Response(
        JSON.stringify({ authorize_url: 'https://codehub.example.com/oauth/authorize?state=abc' }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    }) as FetchFn;

    const res = await getCodeHubOAuthAuthorizeUrl({
      apiBase: '/pipeline/api',
      token: 'jwt-user-1',
      returnTo: '/managed-repos?page=2',
    });

    assert.equal(
      capturedUrl,
      '/pipeline/api/codehub/oauth/authorize?format=json&return_to=%2Fmanaged-repos%3Fpage%3D2',
    );
    assert.equal(capturedHeaders.Authorization, 'Bearer jwt-user-1');
    assert.equal(res.authorize_url, 'https://codehub.example.com/oauth/authorize?state=abc');
  });

  it('buildCodeHubOAuthAuthorizeUrl resolves standalone and embedded prefixes cleanly', () => {
    assert.equal(
      buildCodeHubOAuthAuthorizeUrl({ apiBase: '/api', token: 'tok-1' }),
      '/api/codehub/oauth/authorize?token=tok-1',
    );
    assert.equal(
      buildCodeHubOAuthAuthorizeUrl({
        apiBase: '/pipeline/api/',
        token: 'tok-2',
        returnTo: '/managed-repos',
      }),
      '/pipeline/api/codehub/oauth/authorize?token=tok-2&return_to=%2Fmanaged-repos',
    );
  });

  it('getCodeHubOAuthStatus and deleteCodeHubOAuth call expected endpoints', async () => {
    const calls: Array<{ url: string; method: string }> = [];
    globalThis.fetch = (async (input, init) => {
      calls.push({ url: String(input), method: init?.method || 'GET' });
      return new Response(JSON.stringify({ enabled: true, authorized: false, status: 'invalid' }), {
        status: 200,
      });
    }) as FetchFn;

    const st = await getCodeHubOAuthStatus({ apiBase: '/api', token: 't1' });
    assert.equal(st.enabled, true);
    assert.equal(st.authorized, false);
    assert.equal(st.status, 'invalid');

    await deleteCodeHubOAuth({ apiBase: '/api', token: 't1' });
    assert.deepEqual(calls, [
      { url: '/api/codehub/oauth/status', method: 'GET' },
      { url: '/api/codehub/oauth', method: 'DELETE' },
    ]);
  });

  it('serializes resources param cleanly and decodes granted_resources from status', async () => {
    let capturedUrl = '';
    globalThis.fetch = (async (input) => {
      capturedUrl = String(input);
      if (capturedUrl.includes('/authorize')) {
        return new Response(
          JSON.stringify({ authorize_url: 'https://codehub.example.com/oauth/authorize?state=xyz' }),
          { status: 200 },
        );
      }
      return new Response(
        JSON.stringify({
          enabled: true,
          authorized: true,
          status: 'active',
          granted_resources: ['CMC/demo1', 'GRP/repo2'],
        }),
        { status: 200 },
      );
    }) as FetchFn;

    await getCodeHubOAuthAuthorizeUrl({
      apiBase: '/api',
      token: 'jwt-1',
      resources: [' CMC/demo1 ', '', 'GRP/repo2'],
    });
    assert.equal(
      capturedUrl,
      '/api/codehub/oauth/authorize?format=json&resources=CMC%2Fdemo1%2CGRP%2Frepo2',
    );

    await getCodeHubOAuthAuthorizeUrl({
      apiBase: '/api',
      token: 'jwt-1',
      resources: ['   ', ''],
    });
    assert.equal(capturedUrl, '/api/codehub/oauth/authorize?format=json');

    assert.equal(
      buildCodeHubOAuthAuthorizeUrl({
        apiBase: '/api',
        token: 'tok-3',
        resources: ['CMC/demo1'],
      }),
      '/api/codehub/oauth/authorize?token=tok-3&resources=CMC%2Fdemo1',
    );

    const status = await getCodeHubOAuthStatus({ apiBase: '/api', token: 'jwt-1' });
    assert.deepEqual(status.granted_resources, ['CMC/demo1', 'GRP/repo2']);
  });

  it('serializes optional mode=popup only when requested', async () => {
    let capturedUrl = '';
    globalThis.fetch = (async (input) => {
      capturedUrl = String(input);
      return new Response(
        JSON.stringify({ authorize_url: 'https://codehub.example.com/oauth/authorize?state=pop' }),
        { status: 200 },
      );
    }) as FetchFn;

    await getCodeHubOAuthAuthorizeUrl({
      apiBase: '/pipeline/api',
      token: 'jwt-pop',
      resources: ['CMC/demo1'],
      mode: 'popup',
    });
    assert.equal(
      capturedUrl,
      '/pipeline/api/codehub/oauth/authorize?format=json&resources=CMC%2Fdemo1&mode=popup',
    );

    assert.equal(
      buildCodeHubOAuthAuthorizeUrl({
        apiBase: '/pipeline/api',
        token: 'tok-pop',
        mode: 'popup',
      }),
      '/pipeline/api/codehub/oauth/authorize?token=tok-pop&mode=popup',
    );
  });

  it('passes optional resource query param to status and delete endpoints', async () => {
    const calls: Array<{ url: string; method: string }> = [];
    globalThis.fetch = (async (input, init) => {
      calls.push({ url: String(input), method: init?.method || 'GET' });
      return new Response(JSON.stringify({ enabled: true, authorized: true }), { status: 200 });
    }) as FetchFn;

    await getCodeHubOAuthStatus({ apiBase: '/api', token: 'jwt-r', resource: 'CMC/repo-a' });
    await deleteCodeHubOAuth({ apiBase: '/api', token: 'jwt-r', resource: 'CMC/repo-a' });

    assert.deepEqual(calls, [
      { url: '/api/codehub/oauth/status?resource=CMC%2Frepo-a', method: 'GET' },
      { url: '/api/codehub/oauth?resource=CMC%2Frepo-a', method: 'DELETE' },
    ]);
  });
});
