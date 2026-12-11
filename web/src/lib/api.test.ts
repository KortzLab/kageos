import { afterEach, describe, expect, it, vi } from 'vitest';

import { ApiError, request } from './api';

function respond(status: number, body?: string, statusText = '') {
  const fetchMock = vi.fn(() => Promise.resolve(new Response(body, { status, statusText })));
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

async function caught(promise: Promise<unknown>): Promise<ApiError> {
  try {
    await promise;
  } catch (error) {
    if (error instanceof ApiError) {
      return error;
    }
    throw error;
  }
  throw new Error('expected the request to fail');
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('request', () => {
  it('sends JSON and returns the decoded body', async () => {
    const fetchMock = respond(200, '{"status":"ok"}');

    await expect(request('POST', '/api/auth/login', { username: 'admin' })).resolves.toEqual({ status: 'ok' });
    expect(fetchMock).toHaveBeenCalledWith('/api/auth/login', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: '{"username":"admin"}',
    });
  });

  it('returns undefined for 204 No Content', async () => {
    respond(204);
    await expect(request('POST', '/api/auth/logout')).resolves.toBeUndefined();
  });

  it('turns the error shape into an ApiError', async () => {
    respond(422, '{"error":{"code":"invalid_input","message":"Use at least 12 characters.","field":"password"}}');

    const error = await caught(request('POST', '/api/setup/complete', {}));
    expect(error.status).toBe(422);
    expect(error.code).toBe('invalid_input');
    expect(error.message).toBe('Use at least 12 characters.');
    expect(error.field).toBe('password');
  });

  it('describes errors without the error shape', async () => {
    respond(502, '<html>Bad gateway</html>', 'Bad Gateway');

    const error = await caught(request('GET', '/api/setup'));
    expect(error.code).toBe('unexpected_response');
    expect(error.message).toContain('502 Bad Gateway');
  });

  it('rejects a successful response that is not JSON', async () => {
    respond(200, '<html></html>');
    expect((await caught(request('GET', '/api/setup'))).code).toBe('unexpected_response');
  });

  it('reports network failures', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new TypeError('Failed to fetch'))));

    const error = await caught(request('GET', '/api/setup'));
    expect(error.status).toBe(0);
    expect(error.code).toBe('network');
  });
});
