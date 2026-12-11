import { isRecord } from '../lib/api';
import type { AppWindow, Placement, SavedWindow } from './windows';

/** Bumped when the saved shape changes; older layouts are then ignored. */
const LAYOUT_VERSION = 1;
const MAX_WINDOWS = 32;
const placements: readonly Placement[] = ['normal', 'maximized', 'left', 'right'];

export function layoutKey(username: string): string {
  return `kageos.layout.${username}`;
}

/** Saves open windows, bottom to top, so they come back after a reload. */
export function saveLayout(storage: Storage, key: string, windows: AppWindow[]): void {
  const saved: SavedWindow[] = windows.map(({ appId, rect, placement, minimized, state }) => ({
    appId,
    rect,
    placement,
    minimized,
    state,
  }));
  try {
    storage.setItem(key, JSON.stringify({ version: LAYOUT_VERSION, windows: saved }));
  } catch {
    // Storage can be full or disabled. Restoring the layout is a convenience,
    // so the desktop keeps working without it.
  }
}

/**
 * Reads a saved layout. Anything malformed, from another version, or for an
 * app that no longer exists is dropped rather than trusted.
 */
export function loadLayout(storage: Storage, key: string, knownApps: ReadonlySet<string>): SavedWindow[] {
  let parsed: unknown;
  try {
    parsed = JSON.parse(storage.getItem(key) ?? 'null');
  } catch {
    return [];
  }
  if (!isRecord(parsed) || parsed.version !== LAYOUT_VERSION || !Array.isArray(parsed.windows)) {
    return [];
  }
  return parsed.windows.slice(-MAX_WINDOWS).flatMap((item: unknown) => {
    const win = toSavedWindow(item);
    return win && knownApps.has(win.appId) ? [win] : [];
  });
}

function isPlacement(value: unknown): value is Placement {
  return placements.some((p) => p === value);
}

function isFiniteNumber(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value);
}

function toSavedWindow(item: unknown): SavedWindow | null {
  if (!isRecord(item) || !isRecord(item.rect)) {
    return null;
  }
  const { appId, placement, minimized } = item;
  const { x, y, width, height } = item.rect;
  if (
    typeof appId !== 'string' ||
    typeof minimized !== 'boolean' ||
    !isPlacement(placement) ||
    !isFiniteNumber(x) ||
    !isFiniteNumber(y) ||
    !isFiniteNumber(width) ||
    !isFiniteNumber(height)
  ) {
    return null;
  }
  // The app's own state is passed through unchecked: the app validates it.
  return { appId, placement, minimized, rect: { x, y, width, height }, ...('state' in item ? { state: item.state } : {}) };
}
