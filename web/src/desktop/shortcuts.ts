export type ShortcutAction = 'palette' | 'close' | 'minimize' | 'maximize' | 'snapLeft' | 'snapRight' | 'next';

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.userAgent);

/** Shortcut labels for menus and tooltips. */
export const shortcutLabels: Record<ShortcutAction, string> = {
  palette: isMac ? 'Cmd+K' : 'Ctrl+K',
  close: 'Alt+Shift+W',
  minimize: 'Alt+Shift+M',
  maximize: 'Alt+Shift+Up',
  snapLeft: 'Alt+Shift+Left',
  snapRight: 'Alt+Shift+Right',
  next: 'Alt+Shift+N',
};

// event.code, not event.key: Alt+Shift changes the character a key types on
// many layouts, and Option does on every Mac layout.
const windowKeys: Partial<Record<string, ShortcutAction>> = {
  KeyW: 'close',
  KeyM: 'minimize',
  ArrowUp: 'maximize',
  ArrowLeft: 'snapLeft',
  ArrowRight: 'snapRight',
  KeyN: 'next',
};

/**
 * Maps a key press to a desktop action. Window actions use Alt+Shift so they
 * do not collide with browser shortcuts such as Ctrl+W.
 */
export function shortcutFor(event: Pick<KeyboardEvent, 'code' | 'altKey' | 'shiftKey' | 'ctrlKey' | 'metaKey'>): ShortcutAction | null {
  if (event.code === 'KeyK' && (event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey) {
    return 'palette';
  }
  if (event.altKey && event.shiftKey && !event.ctrlKey && !event.metaKey) {
    return windowKeys[event.code] ?? null;
  }
  return null;
}
