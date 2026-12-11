import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { fakeServer } from '../../test/render';
import { attachUrl, connectTerminal, type ConnectionStatus } from './connection';

/** A stand-in WebSocket the tests drive by hand. */
class FakeSocket {
  static instances: FakeSocket[] = [];
  static readonly OPEN = 1;
  readyState = 0;
  binaryType = 'blob';
  sent: unknown[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;

  constructor(readonly url: string) {
    FakeSocket.instances.push(this);
  }
  send(data: unknown) {
    this.sent.push(data);
  }
  close() {
    this.readyState = 3;
  }
  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  drop(code: number) {
    this.readyState = 3;
    this.onclose?.({ code });
  }
}

function latest(): FakeSocket {
  const socket = FakeSocket.instances.at(-1);
  if (!socket) {
    throw new Error('no socket opened');
  }
  return socket;
}

function setup() {
  const statuses: ConnectionStatus[] = [];
  const output: string[] = [];
  const exits: number[] = [];
  const connection = connectTerminal('s1', {
    onOutput: (data) => output.push(new TextDecoder().decode(data)),
    onStatus: (status) => statuses.push(status),
    onExit: (code) => exits.push(code),
  });
  return { connection, statuses, output, exits };
}

beforeEach(() => {
  FakeSocket.instances = [];
  vi.stubGlobal('WebSocket', FakeSocket);
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('attachUrl', () => {
  it('uses wss on https pages', () => {
    expect(attachUrl('a b', { protocol: 'https:', host: 'vps:7443' })).toBe('wss://vps:7443/api/terminal/sessions/a%20b/attach');
    expect(attachUrl('x', { protocol: 'http:', host: 'localhost:5173' })).toBe('ws://localhost:5173/api/terminal/sessions/x/attach');
  });
});

describe('connectTerminal', () => {
  it('sends input and the terminal size, and delivers output', () => {
    const { connection, statuses, output } = setup();
    connection.resize(100, 30);
    latest().open();

    expect(latest().binaryType).toBe('arraybuffer');
    expect(latest().sent).toEqual([JSON.stringify({ type: 'resize', cols: 100, rows: 30 })]);
    connection.send('ls\r');
    expect(new TextDecoder().decode(latest().sent[1] as Uint8Array)).toBe('ls\r');

    latest().onmessage?.({ data: new TextEncoder().encode('file.txt').buffer });
    expect(output).toEqual(['file.txt']);
    expect(statuses).toEqual(['connecting', 'open']);
  });

  it('reports the exit code and stops', () => {
    const { statuses, exits } = setup();
    latest().open();
    latest().onmessage?.({ data: '{"type":"exit","code":3}' });
    latest().drop(1000);

    expect(exits).toEqual([3]);
    expect(statuses.at(-1)).toBe('exited');
    expect(FakeSocket.instances).toHaveLength(1);
  });

  it('does not reconnect after another window took the session', () => {
    const { statuses } = setup();
    latest().open();
    latest().drop(4001);
    vi.advanceTimersByTime(60_000);

    expect(statuses.at(-1)).toBe('replaced');
    expect(FakeSocket.instances).toHaveLength(1);
  });

  it('reconnects after a drop when the session still exists', async () => {
    fakeServer({ 'GET /api/terminal/sessions': () => ({ status: 200, body: [{ id: 's1', created_at: '2026-12-12T00:00:00Z', attached: false }] }) });
    const { statuses } = setup();
    latest().open();
    latest().drop(1006);
    expect(statuses.at(-1)).toBe('reconnecting');

    await vi.advanceTimersByTimeAsync(1000);
    expect(FakeSocket.instances).toHaveLength(2);
    latest().open();
    expect(statuses.at(-1)).toBe('open');
  });

  it('gives up when the session is gone', async () => {
    fakeServer({ 'GET /api/terminal/sessions': () => ({ status: 200, body: [] }) });
    const { statuses } = setup();
    latest().open();
    latest().drop(1006);
    await vi.advanceTimersByTimeAsync(1000);

    expect(statuses.at(-1)).toBe('gone');
    expect(FakeSocket.instances).toHaveLength(1);
  });

  it('stops when signed out', async () => {
    fakeServer({ 'GET /api/terminal/sessions': () => ({ status: 401, body: { error: { code: 'unauthenticated', message: 'Sign in.' } } }) });
    const { statuses } = setup();
    latest().open();
    latest().drop(1006);
    await vi.advanceTimersByTimeAsync(1000);

    expect(statuses.at(-1)).toBe('signedOut');
  });

  it('backs off while the server is unreachable', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new TypeError('offline'))));
    setup();
    latest().open();
    latest().drop(1006);

    await vi.advanceTimersByTimeAsync(1000); // first retry fails
    await vi.advanceTimersByTimeAsync(1999); // the next waits 2 s
    expect(vi.mocked(fetch)).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(vi.mocked(fetch)).toHaveBeenCalledTimes(2);
  });
});
