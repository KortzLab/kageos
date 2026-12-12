import { afterEach, describe, expect, it, vi } from 'vitest';

import { CHUNK_SIZE, Upload, type UploadState } from './uploads';

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

type Reply = { status: number; body?: unknown } | 'network';

/** A fake server that answers requests in order and records them. */
function server(replies: Reply[]) {
  const calls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn((url: string, init?: RequestInit) => {
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      const reply = replies.shift();
      if (!reply || reply === 'network') {
        return Promise.reject(new TypeError('Failed to fetch'));
      }
      return Promise.resolve(new Response(reply.body === undefined ? null : JSON.stringify(reply.body), { status: reply.status }));
    }),
  );
  return calls;
}

function file(size: number) {
  return new File([new Uint8Array(size)], 'data.bin');
}

describe('Upload', () => {
  it('sends chunks in order and completes', async () => {
    const size = CHUNK_SIZE + 10;
    const calls = server([
      { status: 201, body: { id: 'u1', offset: 0, size } },
      { status: 200, body: { id: 'u1', offset: 0, size } },
      { status: 200, body: { id: 'u1', offset: CHUNK_SIZE, size } },
      { status: 200, body: { id: 'u1', offset: size, size } },
      { status: 204 },
    ]);
    const states: UploadState[] = [];
    await new Upload(file(size), '/srv/data.bin', (s) => states.push(s)).run();

    expect(calls).toEqual([
      'POST /api/files/uploads',
      'GET /api/files/uploads/u1',
      'PUT /api/files/uploads/u1?offset=0',
      `PUT /api/files/uploads/u1?offset=${String(CHUNK_SIZE)}`,
      'POST /api/files/uploads/u1/complete',
    ]);
    expect(states.at(-1)).toEqual({ status: 'done' });
  });

  it('continues from the offset the server reports', async () => {
    const calls = server([
      { status: 201, body: { id: 'u1', offset: 0, size: 20 } },
      { status: 200, body: { id: 'u1', offset: 0, size: 20 } },
      { status: 409, body: { error: { code: 'offset_mismatch', message: 'The upload continues from byte 20.' }, offset: 20 } },
      { status: 204 },
    ]);
    const states: UploadState[] = [];
    await new Upload(file(20), '/srv/data.bin', (s) => states.push(s)).run();

    expect(calls.at(-1)).toBe('POST /api/files/uploads/u1/complete');
    expect(states.at(-1)).toEqual({ status: 'done' });
  });

  it('retries a dropped chunk', async () => {
    vi.useFakeTimers();
    const calls = server([
      { status: 201, body: { id: 'u1', offset: 0, size: 5 } },
      { status: 200, body: { id: 'u1', offset: 0, size: 5 } },
      'network',
      { status: 200, body: { id: 'u1', offset: 5, size: 5 } },
      { status: 204 },
    ]);
    const done = new Upload(file(5), '/srv/data.bin', vi.fn()).run();
    await vi.runAllTimersAsync();
    await done;

    expect(calls.filter((c) => c.startsWith('PUT'))).toHaveLength(2);
    expect(calls.at(-1)).toBe('POST /api/files/uploads/u1/complete');
  });

  it('reports a refusal as a failure', async () => {
    server([{ status: 507, body: { error: { code: 'no_space', message: 'Not enough disk space for this file.' } } }]);
    const states: UploadState[] = [];
    await new Upload(file(5), '/srv/data.bin', (s) => states.push(s)).run();
    expect(states.at(-1)).toEqual({ status: 'failed', error: 'Not enough disk space for this file.' });
  });
});
