/**
 * Window manager state. A pure reducer: React components dispatch actions,
 * and everything about geometry, stacking and focus is decided here.
 */

export interface Rect {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** The area windows live in: the viewport above the taskbar. */
export interface Bounds {
  width: number;
  height: number;
}

/** Where a window sits. Snapped and maximised windows keep their normal rect to return to. */
export type Placement = 'normal' | 'maximized' | 'left' | 'right';

/** A placement the desktop decides the geometry of. */
export type SnapPlacement = Exclude<Placement, 'normal'>;

export interface AppWindow {
  id: string;
  appId: string;
  /** The window's own geometry, used when placement is 'normal'. */
  rect: Rect;
  placement: Placement;
  minimized: boolean;
  /**
   * What the app inside wants restored with the window, such as the
   * terminal's tabs. Opaque here; each app validates its own.
   */
  state?: unknown;
}

export interface WindowsState {
  /** Bottom to top: the last window is drawn on top. */
  windows: AppWindow[];
  focusedId: string | null;
  bounds: Bounds;
  nextId: number;
}

/** A window as saved for session restore. */
export type SavedWindow = Pick<AppWindow, 'appId' | 'rect' | 'placement' | 'minimized' | 'state'>;

export type WindowAction =
  | { type: 'open'; appId: string; size: { width: number; height: number }; state?: unknown }
  | { type: 'focus'; id: string }
  | { type: 'focusNext' }
  | { type: 'close'; id: string }
  | { type: 'minimize'; id: string }
  | { type: 'toggleMaximize'; id: string }
  | { type: 'place'; id: string; placement: Placement }
  | { type: 'move'; id: string; x: number; y: number }
  | { type: 'resize'; id: string; rect: Rect }
  | { type: 'setBounds'; bounds: Bounds }
  | { type: 'setState'; id: string; state: unknown }
  | { type: 'restore'; windows: SavedWindow[] };

export const MIN_WIDTH = 320;
export const MIN_HEIGHT = 200;
export const TITLE_BAR_HEIGHT = 32;
/** How much of a window must stay on screen so it can still be grabbed. */
const GRAB_MARGIN = 64;
const CASCADE_STEP = 24;
const CASCADE_STEPS = 8;
/** Distance from a desktop edge at which a dragged window snaps. */
export const SNAP_DISTANCE = 8;

export function initialState(bounds: Bounds): WindowsState {
  return { windows: [], focusedId: null, bounds, nextId: 1 };
}

/** The area a maximised or snapped window fills. */
export function placementRect(placement: SnapPlacement, bounds: Bounds): Rect {
  const half = Math.floor(bounds.width / 2);
  switch (placement) {
    case 'maximized':
      return { x: 0, y: 0, width: bounds.width, height: bounds.height };
    case 'left':
      return { x: 0, y: 0, width: half, height: bounds.height };
    case 'right':
      return { x: half, y: 0, width: bounds.width - half, height: bounds.height };
  }
}

/** The rectangle a window occupies on screen, after maximising or snapping. */
export function screenRect(win: AppWindow, bounds: Bounds): Rect {
  return win.placement === 'normal' ? win.rect : placementRect(win.placement, bounds);
}

/** The placement a window dragged to this pointer position would snap to. */
export function snapTarget(pointer: { x: number; y: number }, bounds: Bounds): SnapPlacement | null {
  if (pointer.y <= SNAP_DISTANCE) {
    return 'maximized';
  }
  if (pointer.x <= SNAP_DISTANCE) {
    return 'left';
  }
  if (pointer.x >= bounds.width - SNAP_DISTANCE) {
    return 'right';
  }
  return null;
}

/** Keeps a window at least its minimum size and grabbable inside bounds. */
export function fitRect(rect: Rect, bounds: Bounds): Rect {
  const width = Math.max(MIN_WIDTH, Math.min(rect.width, bounds.width));
  const height = Math.max(MIN_HEIGHT, Math.min(rect.height, bounds.height));
  const x = clamp(rect.x, GRAB_MARGIN - width, bounds.width - GRAB_MARGIN);
  const y = clamp(rect.y, 0, Math.max(0, bounds.height - TITLE_BAR_HEIGHT));
  return { x: Math.round(x), y: Math.round(y), width: Math.round(width), height: Math.round(height) };
}

/**
 * Keeps a window its minimum size and wholly inside bounds, as far as it
 * fits. Used where the user did not place the window themselves: new
 * windows, restored layouts and a resized browser.
 */
export function containRect(rect: Rect, bounds: Bounds): Rect {
  const width = Math.max(MIN_WIDTH, Math.min(rect.width, bounds.width));
  const height = Math.max(MIN_HEIGHT, Math.min(rect.height, bounds.height));
  const x = clamp(rect.x, 0, bounds.width - width);
  const y = clamp(rect.y, 0, bounds.height - height);
  return { x: Math.round(x), y: Math.round(y), width: Math.round(width), height: Math.round(height) };
}

export type Edge = 'n' | 's' | 'e' | 'w' | 'ne' | 'nw' | 'se' | 'sw';

/**
 * The rect after dragging a resize handle by (dx, dy). Dragging the north or
 * west edge past the minimum size stops the opposite edge from moving.
 */
export function resizeRect(start: Rect, edge: Edge, dx: number, dy: number): Rect {
  let { x, y, width, height } = start;
  if (edge.includes('e')) {
    width = Math.max(MIN_WIDTH, start.width + dx);
  }
  if (edge.includes('s')) {
    height = Math.max(MIN_HEIGHT, start.height + dy);
  }
  if (edge.includes('w')) {
    width = Math.max(MIN_WIDTH, start.width - dx);
    x = start.x + start.width - width;
  }
  if (edge.includes('n')) {
    height = Math.max(MIN_HEIGHT, start.height - dy);
    y = start.y + start.height - height;
  }
  return { x, y, width, height };
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(Math.max(value, min), Math.max(min, max));
}

/** The window that gets focus when the focused one goes: the topmost shown one. */
export function topVisible(windows: AppWindow[]): string | null {
  return windows.findLast((w) => !w.minimized)?.id ?? null;
}

function update(state: WindowsState, id: string, change: (win: AppWindow) => AppWindow): AppWindow[] {
  return state.windows.map((w) => (w.id === id ? change(w) : w));
}

function raise(windows: AppWindow[], id: string): AppWindow[] {
  const win = windows.find((w) => w.id === id);
  return win ? [...windows.filter((w) => w.id !== id), { ...win, minimized: false }] : windows;
}

export function windowsReducer(state: WindowsState, action: WindowAction): WindowsState {
  switch (action.type) {
    case 'open': {
      const { bounds } = state;
      const width = Math.min(action.size.width, bounds.width);
      const height = Math.min(action.size.height, bounds.height);
      const offset = (state.windows.length % CASCADE_STEPS) * CASCADE_STEP;
      const rect = containRect(
        {
          x: (bounds.width - width) / 2 - (CASCADE_STEPS / 2) * CASCADE_STEP + offset,
          y: Math.max(0, (bounds.height - height) / 2 - (CASCADE_STEPS / 2) * CASCADE_STEP) + offset,
          width,
          height,
        },
        bounds,
      );
      const id = `w${String(state.nextId)}`;
      return {
        ...state,
        windows: [...state.windows, { id, appId: action.appId, rect, placement: 'normal', minimized: false, state: action.state }],
        focusedId: id,
        nextId: state.nextId + 1,
      };
    }

    case 'focus':
      if (!state.windows.some((w) => w.id === action.id)) {
        return state;
      }
      return { ...state, windows: raise(state.windows, action.id), focusedId: action.id };

    case 'focusNext': {
      // Bring the bottom window to the top, cycling through all of them.
      const bottom = state.windows[0];
      if (!bottom || state.windows.length < 2) {
        return state;
      }
      return { ...state, windows: raise(state.windows, bottom.id), focusedId: bottom.id };
    }

    case 'close': {
      const windows = state.windows.filter((w) => w.id !== action.id);
      const focusedId = state.focusedId === action.id ? topVisible(windows) : state.focusedId;
      return { ...state, windows, focusedId };
    }

    case 'minimize': {
      const windows = update(state, action.id, (w) => ({ ...w, minimized: true }));
      const focusedId = state.focusedId === action.id ? topVisible(windows) : state.focusedId;
      return { ...state, windows, focusedId };
    }

    case 'toggleMaximize':
      return {
        ...state,
        windows: raise(
          update(state, action.id, (w) => ({ ...w, placement: w.placement === 'maximized' ? 'normal' : 'maximized' })),
          action.id,
        ),
        focusedId: action.id,
      };

    case 'place':
      return {
        ...state,
        windows: raise(
          update(state, action.id, (w) => ({ ...w, placement: action.placement })),
          action.id,
        ),
        focusedId: action.id,
      };

    case 'move':
      return {
        ...state,
        windows: update(state, action.id, (w) => ({
          ...w,
          placement: 'normal',
          rect: fitRect({ ...w.rect, x: action.x, y: action.y }, state.bounds),
        })),
      };

    case 'resize':
      return {
        ...state,
        windows: update(state, action.id, (w) => ({
          ...w,
          placement: 'normal',
          rect: fitRect(action.rect, state.bounds),
        })),
      };

    case 'setState':
      return { ...state, windows: update(state, action.id, (w) => ({ ...w, state: action.state })) };

    case 'setBounds':
      return {
        ...state,
        bounds: action.bounds,
        windows: state.windows.map((w) => ({ ...w, rect: containRect(w.rect, action.bounds) })),
      };

    case 'restore': {
      const windows = action.windows.map((saved, i) => ({
        ...saved,
        id: `w${String(state.nextId + i)}`,
        rect: containRect(saved.rect, state.bounds),
      }));
      return { ...state, windows, focusedId: topVisible(windows), nextId: state.nextId + windows.length };
    }
  }
}
