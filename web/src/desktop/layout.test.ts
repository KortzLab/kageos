import { beforeEach, describe, expect, it } from 'vitest';

import { layoutKey, loadLayout, saveLayout } from './layout';
import type { AppWindow } from './windows';

const known = new Set(['settings']);
const key = layoutKey('admin');

const win: AppWindow = {
  id: 'w1',
  appId: 'settings',
  rect: { x: 10, y: 20, width: 640, height: 480 },
  placement: 'left',
  minimized: false,
};

beforeEach(() => {
  localStorage.clear();
});

describe('layout', () => {
  it('round-trips windows without their ids', () => {
    saveLayout(localStorage, key, [win, { ...win, id: 'w2', minimized: true }]);
    expect(loadLayout(localStorage, key, known)).toEqual([
      { appId: 'settings', rect: win.rect, placement: 'left', minimized: false },
      { appId: 'settings', rect: win.rect, placement: 'left', minimized: true },
    ]);
  });

  it('keeps app state as it was saved', () => {
    const state = { tabs: [{ id: 't1' }] };
    saveLayout(localStorage, key, [{ ...win, state }]);
    expect(loadLayout(localStorage, key, known)[0]?.state).toEqual(state);
  });

  it('keeps layouts of different users apart', () => {
    saveLayout(localStorage, key, [win]);
    expect(loadLayout(localStorage, layoutKey('other'), known)).toEqual([]);
  });

  it.each([
    ['nothing saved', null],
    ['not JSON', '{'],
    ['another version', JSON.stringify({ version: 99, windows: [] })],
    ['windows not a list', JSON.stringify({ version: 1, windows: {} })],
  ])('returns nothing for %s', (_, raw) => {
    if (raw !== null) {
      localStorage.setItem(key, raw);
    }
    expect(loadLayout(localStorage, key, known)).toEqual([]);
  });

  it('drops entries that are malformed or for unknown apps', () => {
    const good = { appId: 'settings', rect: win.rect, placement: 'normal', minimized: false };
    localStorage.setItem(
      key,
      JSON.stringify({
        version: 1,
        windows: [
          good,
          { ...good, appId: 'removed-app' },
          { ...good, placement: 'sideways' },
          { ...good, rect: { ...win.rect, width: 'wide' } },
          { ...good, minimized: 'no' },
          'not a window',
        ],
      }),
    );
    expect(loadLayout(localStorage, key, known)).toEqual([good]);
  });
});
