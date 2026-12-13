import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../test/render';
import type { Account } from './api';
import { SessionWatch } from './SessionWatch';

const start = new Date('2026-12-12T10:00:00Z');

function account(overrides: Partial<Account> = {}): Account {
  return {
    username: 'admin',
    linuxUser: 'root',
    role: 'admin',
    home: '/root',
    sessionTimeoutMinutes: 15,
    sessionExpiresAt: new Date(start.getTime() + 24 * 3600_000),
    permissions: {},
    ...overrides,
  };
}

function advance(ms: number) {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
}

beforeEach(() => {
  vi.useFakeTimers({ now: start });
  localStorage.clear();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('SessionWatch', () => {
  it('reports activity, warns a minute before the idle timeout and ends the session', () => {
    const requests = fakeServer({ 'POST /api/auth/activity': () => ({ status: 204 }) });
    const onEnd = vi.fn();
    renderWithQuery(<SessionWatch account={account()} onEnd={onEnd} />);
    expect(requests.filter((r) => r.route === 'POST /api/auth/activity')).toHaveLength(1);

    advance(13 * 60_000);
    expect(screen.queryByRole('alert')).toBeNull();
    advance(60_000 + 1000);
    expect(screen.getByRole('alert').textContent).toMatch(/signed out in 59 s/);

    // Using the desktop again reports it and the warning goes.
    fireEvent.keyDown(window, { key: 'a' });
    expect(requests.filter((r) => r.route === 'POST /api/auth/activity')).toHaveLength(2);
    advance(1000);
    expect(screen.queryByRole('alert')).toBeNull();

    advance(15 * 60_000);
    expect(onEnd).toHaveBeenCalledWith('idle');
  });

  it('reports at most once a minute', () => {
    const requests = fakeServer({ 'POST /api/auth/activity': () => ({ status: 204 }) });
    renderWithQuery(<SessionWatch account={account()} onEnd={vi.fn()} />);
    for (let i = 0; i < 10; i++) {
      fireEvent.pointerDown(window);
      advance(5000);
    }
    expect(requests.filter((r) => r.route === 'POST /api/auth/activity')).toHaveLength(1);
    advance(20_000);
    fireEvent.pointerDown(window);
    expect(requests.filter((r) => r.route === 'POST /api/auth/activity')).toHaveLength(2);
  });

  it('counts activity in another tab', () => {
    fakeServer({ 'POST /api/auth/activity': () => ({ status: 204 }) });
    const onEnd = vi.fn();
    renderWithQuery(<SessionWatch account={account()} onEnd={onEnd} />);

    advance(14 * 60_000);
    act(() => {
      window.dispatchEvent(new StorageEvent('storage', { key: 'kageos.activity', newValue: String(Date.now()) }));
    });
    advance(10 * 60_000);
    expect(onEnd).not.toHaveBeenCalled();
  });

  it('announces the 24-hour limit and ends the session there', () => {
    fakeServer({ 'POST /api/auth/activity': () => ({ status: 204 }) });
    const onEnd = vi.fn();
    const expiresAt = new Date(start.getTime() + 6 * 60_000);
    renderWithQuery(<SessionWatch account={account({ sessionExpiresAt: expiresAt })} onEnd={onEnd} />);

    advance(90_000);
    expect(screen.getByRole('status').textContent).toMatch(/ends in 4 min 30 s/);
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    expect(screen.queryByRole('status')).toBeNull();

    advance(5 * 60_000);
    expect(onEnd).toHaveBeenCalledWith('limit');
  });
});
