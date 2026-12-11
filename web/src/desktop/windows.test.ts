import { describe, expect, it } from 'vitest';

import {
  fitRect,
  initialState,
  MIN_HEIGHT,
  MIN_WIDTH,
  resizeRect,
  screenRect,
  snapTarget,
  windowsReducer,
  type WindowAction,
  type WindowsState,
} from './windows';

const bounds = { width: 1280, height: 756 };
const size = { width: 640, height: 480 };

function run(...actions: WindowAction[]): WindowsState {
  return actions.reduce(windowsReducer, initialState(bounds));
}

function open(appId = 'settings'): WindowAction {
  return { type: 'open', appId, size };
}

function ids(state: WindowsState): string[] {
  return state.windows.map((w) => w.id);
}

describe('windowsReducer', () => {
  it('opens windows on top, focused and cascaded', () => {
    const state = run(open(), open(), open('other'));

    expect(ids(state)).toEqual(['w1', 'w2', 'w3']);
    expect(state.focusedId).toBe('w3');
    const [a, b] = state.windows;
    expect(b?.rect.x).toBe((a?.rect.x ?? 0) + 24);
    expect(b?.rect.y).toBe((a?.rect.y ?? 0) + 24);
  });

  it('opens windows no larger than the desktop', () => {
    const state = windowsReducer(initialState({ width: 500, height: 400 }), open());
    expect(state.windows[0]?.rect).toMatchObject({ width: 500, height: 400 });
  });

  it('raises a window when it is focused', () => {
    const state = run(open(), open(), { type: 'focus', id: 'w1' });
    expect(ids(state)).toEqual(['w2', 'w1']);
    expect(state.focusedId).toBe('w1');
  });

  it('ignores focus for a window that does not exist', () => {
    const before = run(open());
    expect(windowsReducer(before, { type: 'focus', id: 'gone' })).toBe(before);
  });

  it('moves focus to the top visible window when the focused one closes or minimises', () => {
    const closed = run(open(), open(), open(), { type: 'minimize', id: 'w2' }, { type: 'close', id: 'w3' });
    expect(closed.focusedId).toBe('w1');

    const minimized = run(open(), { type: 'minimize', id: 'w1' });
    expect(minimized.focusedId).toBeNull();
    expect(minimized.windows[0]?.minimized).toBe(true);
  });

  it('restores a minimised window when it is focused', () => {
    const state = run(open(), { type: 'minimize', id: 'w1' }, { type: 'focus', id: 'w1' });
    expect(state.windows[0]?.minimized).toBe(false);
    expect(state.focusedId).toBe('w1');
  });

  it('cycles through windows with focusNext', () => {
    let state = run(open(), open(), open());
    const order: (string | null)[] = [];
    for (let i = 0; i < 3; i++) {
      state = windowsReducer(state, { type: 'focusNext' });
      order.push(state.focusedId);
    }
    expect(order).toEqual(['w1', 'w2', 'w3']);
  });

  it('stores app state on the window, and restores it', () => {
    const state = run(open(), { type: 'setState', id: 'w1', state: { tabs: 2 } });
    expect(state.windows[0]?.state).toEqual({ tabs: 2 });

    const restored = run({
      type: 'restore',
      windows: [{ appId: 'settings', rect: { x: 0, y: 0, width: 400, height: 300 }, placement: 'normal', minimized: false, state: 'saved' }],
    });
    expect(restored.windows[0]?.state).toBe('saved');
  });

  it('maximises and restores the previous geometry', () => {
    const opened = run(open());
    const rect = opened.windows[0]?.rect;

    const maximized = windowsReducer(opened, { type: 'toggleMaximize', id: 'w1' });
    const win = maximized.windows[0];
    expect(win && screenRect(win, bounds)).toEqual({ x: 0, y: 0, ...bounds });

    const restored = windowsReducer(maximized, { type: 'toggleMaximize', id: 'w1' });
    expect(restored.windows[0]?.placement).toBe('normal');
    expect(restored.windows[0]?.rect).toEqual(rect);
  });

  it('snaps to either half of the desktop', () => {
    const left = run(open(), { type: 'place', id: 'w1', placement: 'left' }).windows[0];
    const right = run(open(), { type: 'place', id: 'w1', placement: 'right' }).windows[0];
    expect(left && screenRect(left, bounds)).toEqual({ x: 0, y: 0, width: 640, height: 756 });
    expect(right && screenRect(right, bounds)).toEqual({ x: 640, y: 0, width: 640, height: 756 });
  });

  it('gives an odd-width desktop fully to the two halves', () => {
    const odd = { width: 1281, height: 700 };
    const state = windowsReducer(windowsReducer(initialState(odd), open()), { type: 'place', id: 'w1', placement: 'right' });
    const win = state.windows[0];
    expect(win && screenRect(win, odd)).toEqual({ x: 640, y: 0, width: 641, height: 700 });
  });

  it('un-snaps a window that is moved or resized', () => {
    const moved = run(open(), { type: 'place', id: 'w1', placement: 'left' }, { type: 'move', id: 'w1', x: 100, y: 50 });
    expect(moved.windows[0]).toMatchObject({ placement: 'normal', rect: { x: 100, y: 50 } });

    const resized = run(
      open(),
      { type: 'toggleMaximize', id: 'w1' },
      { type: 'resize', id: 'w1', rect: { x: 10, y: 10, width: 700, height: 500 } },
    );
    expect(resized.windows[0]).toMatchObject({ placement: 'normal', rect: { x: 10, y: 10, width: 700, height: 500 } });
  });

  it('enforces the minimum size', () => {
    const state = run(open(), { type: 'resize', id: 'w1', rect: { x: 0, y: 0, width: 10, height: 10 } });
    expect(state.windows[0]?.rect).toMatchObject({ width: MIN_WIDTH, height: MIN_HEIGHT });
  });

  it('lets a dragged window go partly off screen, but keeps it grabbable', () => {
    const state = run(open(), { type: 'move', id: 'w1', x: 5000, y: 5000 });
    expect(state.windows[0]?.rect).toMatchObject({ x: 1280 - 64, y: 756 - 32 });
  });

  it('pulls windows back inside when the desktop shrinks', () => {
    const state = run(open(), { type: 'move', id: 'w1', x: 1000, y: 600 }, { type: 'setBounds', bounds: { width: 800, height: 500 } });
    expect(state.windows[0]?.rect).toEqual({ x: 160, y: 20, width: 640, height: 480 });
  });

  it('restores saved windows fitted to the desktop', () => {
    const state = run({
      type: 'restore',
      windows: [
        { appId: 'settings', rect: { x: 5000, y: -50, width: 9000, height: 400 }, placement: 'normal', minimized: false },
        { appId: 'settings', rect: { x: 0, y: 0, width: 400, height: 300 }, placement: 'left', minimized: true },
      ],
    });
    expect(ids(state)).toEqual(['w1', 'w2']);
    expect(state.windows[0]?.rect).toEqual({ x: 0, y: 0, width: 1280, height: 400 });
    // The top window is minimised, so the one below it gets focus.
    expect(state.focusedId).toBe('w1');
    expect(windowsReducer(state, open()).windows[2]?.id).toBe('w3');
  });
});

describe('snapTarget', () => {
  it.each([
    [{ x: 600, y: 0 }, 'maximized'],
    [{ x: 0, y: 300 }, 'left'],
    [{ x: 1280, y: 300 }, 'right'],
    [{ x: 600, y: 300 }, null],
  ])('%o snaps to %s', (pointer, want) => {
    expect(snapTarget(pointer, bounds)).toBe(want);
  });
});

describe('fitRect', () => {
  it('leaves a rect that already fits alone', () => {
    const rect = { x: 100, y: 100, width: 640, height: 480 };
    expect(fitRect(rect, bounds)).toEqual(rect);
  });
});

describe('resizeRect', () => {
  const start = { x: 100, y: 100, width: 600, height: 400 };

  it.each([
    ['e', 50, 0, { x: 100, y: 100, width: 650, height: 400 }],
    ['s', 0, 30, { x: 100, y: 100, width: 600, height: 430 }],
    ['w', 50, 0, { x: 150, y: 100, width: 550, height: 400 }],
    ['n', 0, -20, { x: 100, y: 80, width: 600, height: 420 }],
    ['se', 10, 10, { x: 100, y: 100, width: 610, height: 410 }],
    ['nw', -10, -10, { x: 90, y: 90, width: 610, height: 410 }],
  ] as const)('dragging %s by (%i, %i)', (edge, dx, dy, want) => {
    expect(resizeRect(start, edge, dx, dy)).toEqual(want);
  });

  it('pins the opposite edge at the minimum size', () => {
    expect(resizeRect(start, 'nw', 1000, 1000)).toEqual({
      x: 100 + 600 - MIN_WIDTH,
      y: 100 + 400 - MIN_HEIGHT,
      width: MIN_WIDTH,
      height: MIN_HEIGHT,
    });
  });
});
