import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { StreamClient } from './stream';

class FakeSocket {
  static instances: FakeSocket[] = [];
  static readonly OPEN = 1;
  readyState = 0;
  sent: string[] = [];
  closed = false;
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: string }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  constructor(readonly url: string) {
    FakeSocket.instances.push(this);
  }
  send(data: string) {
    this.sent.push(data);
  }
  close() {
    this.closed = true;
  }
  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  deliver(topic: string, data: unknown) {
    this.onmessage?.({ data: JSON.stringify({ topic, data }) });
  }
}

function socket(): FakeSocket {
  const s = FakeSocket.instances.at(-1);
  if (!s) {
    throw new Error('no socket');
  }
  return s;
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

describe('StreamClient', () => {
  it('opens one socket and subscribes each topic once', () => {
    const client = new StreamClient();
    const a = vi.fn();
    const b = vi.fn();
    client.subscribe('metrics', a);
    client.subscribe('metrics', b);
    client.subscribe('processes', vi.fn());
    socket().open();

    expect(FakeSocket.instances).toHaveLength(1);
    expect(socket().url).toMatch(/\/api\/stream$/);
    expect(socket().sent.map((m) => JSON.parse(m) as unknown)).toEqual([
      { type: 'subscribe', topic: 'metrics' },
      { type: 'subscribe', topic: 'processes' },
    ]);

    socket().deliver('metrics', { cpu: 5 });
    expect(a).toHaveBeenCalledWith({ cpu: 5 });
    expect(b).toHaveBeenCalledWith({ cpu: 5 });
  });

  it('unsubscribes with the last listener and closes with the last topic', () => {
    const client = new StreamClient();
    const stopA = client.subscribe('metrics', vi.fn());
    const stopB = client.subscribe('metrics', vi.fn());
    socket().open();

    stopA();
    expect(socket().sent).toHaveLength(1);
    stopB();
    expect(JSON.parse(socket().sent.at(-1) ?? '')).toEqual({ type: 'unsubscribe', topic: 'metrics' });
    expect(socket().closed).toBe(true);
  });

  it('reconnects with backoff and subscribes again', () => {
    const client = new StreamClient();
    client.subscribe('metrics', vi.fn());
    socket().open();
    socket().onclose?.({ code: 1006 });

    vi.advanceTimersByTime(999);
    expect(FakeSocket.instances).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeSocket.instances).toHaveLength(2);
    socket().open();
    expect(socket().sent).toEqual([JSON.stringify({ type: 'subscribe', topic: 'metrics' })]);
  });

  it('reports a session that ended instead of reconnecting', () => {
    const onSignedOut = vi.fn();
    const client = new StreamClient();
    client.setSignedOutHandler(onSignedOut);
    client.subscribe('metrics', vi.fn());
    socket().open();
    socket().onclose?.({ code: 4003 });
    vi.advanceTimersByTime(60_000);

    expect(onSignedOut).toHaveBeenCalledOnce();
    expect(FakeSocket.instances).toHaveLength(1);
  });
});
