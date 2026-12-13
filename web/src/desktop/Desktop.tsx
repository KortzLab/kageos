import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useReducer, useState } from 'react';

import { allowedApps, type AppDefinition } from '../apps/registry';
import { usePermissions } from '../auth/permissions';
import { useSignOut } from '../auth/useSignOut';
import { useMediaQuery } from '../lib/hooks';
import { exitDuration, prefersMotion } from '../lib/motion';
import { StreamProvider, useStreamClient } from '../lib/stream';
import { useTheme } from '../lib/theme';
import { ConfirmDialog } from '../ui/ConfirmDialog';
import { Menu, type MenuEntry } from '../ui/Menu';
import { CommandPalette } from './CommandPalette';
import type { Command } from './commands';
import styles from './Desktop.module.css';
import { layoutKey, loadLayout, saveLayout } from './layout';
import { MobileLauncher } from './MobileLauncher';
import { shortcutFor, shortcutLabels, type ShortcutAction } from './shortcuts';
import { TASKBAR_HEIGHT, Taskbar } from './Taskbar';
import { WindowFrame, type Leaving } from './WindowFrame';
import {
  initialState,
  placementRect,
  topVisible,
  windowsReducer,
  type Bounds,
  type SnapPlacement,
  type WindowAction,
  type WindowsState,
} from './windows';

const MOBILE_QUERY = '(max-width: 767px)';

/** The signed-in workspace: windows on wide screens, one app at a time on narrow ones. */
export function Desktop({ username }: { username: string }) {
  const mobile = useMediaQuery(MOBILE_QUERY);
  const queryClient = useQueryClient();
  // When the server ends the stream because the session ended, checking
  // the session again shows the sign-in screen.
  const onSignedOut = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ['session'] });
  }, [queryClient]);
  const stream = useStreamClient(onSignedOut);
  return (
    <StreamProvider value={stream}>
      {mobile ? <MobileLauncher /> : <WindowedDesktop username={username} />}
    </StreamProvider>
  );
}

function desktopBounds(): Bounds {
  return { width: window.innerWidth, height: Math.max(0, window.innerHeight - TASKBAR_HEIGHT) };
}

/** The saved layout, keeping only windows of apps the account may still use. */
function restoredState({ username, allowed }: { username: string; allowed: readonly AppDefinition[] }): WindowsState {
  const state = initialState(desktopBounds());
  const known = new Set(allowed.map((app) => app.id));
  return windowsReducer(state, { type: 'restore', windows: loadLayout(localStorage, layoutKey(username), known) });
}

function without<T>(record: Record<string, T>, key: string): Record<string, T> {
  return Object.fromEntries(Object.entries(record).filter(([k]) => k !== key));
}

type Popup = { kind: 'start' | 'context'; at: { x: number; y: number } } | { kind: 'palette' } | null;

function WindowedDesktop({ username }: { username: string }) {
  const permissions = usePermissions();
  const allowed = allowedApps(permissions);
  /** The apps people open directly; others open from within an app. */
  const listedApps = allowed.filter((app) => !app.hidden);
  const [state, dispatch] = useReducer(windowsReducer, { username, allowed }, restoredState);
  const [snapPreview, setSnapPreview] = useState<SnapPlacement | null>(null);
  const [popup, setPopup] = useState<Popup>(null);
  const { theme, setTheme } = useTheme();
  const signOut = useSignOut();
  const focused = state.windows.find((w) => w.id === state.focusedId);

  useEffect(() => {
    function onResize() {
      dispatch({ type: 'setBounds', bounds: desktopBounds() });
    }
    window.addEventListener('resize', onResize);
    return () => {
      window.removeEventListener('resize', onResize);
    };
  }, []);

  // Dragging dispatches on every pointer move; save once things settle, and
  // straight away if the page is closed or reloaded before they do.
  useEffect(() => {
    const save = () => {
      saveLayout(localStorage, layoutKey(username), state.windows);
    };
    const timer = setTimeout(save, 300);
    window.addEventListener('pagehide', save);
    return () => {
      clearTimeout(timer);
      window.removeEventListener('pagehide', save);
    };
  }, [state.windows, username]);

  function openApp(appId: string, appState?: unknown) {
    const app = allowed.find((a) => a.id === appId);
    if (app) {
      dispatch({ type: 'open', appId, size: app.size, state: appState });
    }
  }

  // Windows holding unsaved work, with the question to ask before closing.
  const [unsaved, setUnsaved] = useState<Record<string, string>>({});
  const [closing, setClosing] = useState<string | null>(null);

  // Windows playing their close or minimise animation. They are removed or
  // hidden when it ends, and ignore the pointer meanwhile.
  const [leaving, setLeaving] = useState<Record<string, Leaving>>({});

  function animateOut(id: string, kind: Leaving, done: () => void) {
    if (!prefersMotion()) {
      done();
      return;
    }
    if (leaving[id]) {
      return;
    }
    setLeaving((current) => ({ ...current, [id]: kind }));
    // Hand focus on now, as if the window were already gone, so the next
    // click lands in the window below without first having to raise it.
    if (state.focusedId === id) {
      const next = topVisible(state.windows.filter((w) => w.id !== id && !leaving[w.id]));
      if (next) {
        dispatch({ type: 'focus', id: next });
      }
    }
    setTimeout(() => {
      done();
      setLeaving((current) => without(current, id));
    }, exitDuration);
  }

  function minimizeWindow(id: string) {
    animateOut(id, 'minimize', () => {
      dispatch({ type: 'minimize', id });
    });
  }

  function requestClose(id: string) {
    if (unsaved[id]) {
      setClosing(id);
    } else {
      closeWindow(id);
    }
  }

  function closeWindow(id: string) {
    setClosing(null);
    animateOut(id, 'close', () => {
      dispatch({ type: 'close', id });
      setUnsaved((current) => without(current, id));
    });
  }

  const windowActions: Partial<Record<ShortcutAction, (id: string) => WindowAction>> = {
    maximize: (id) => ({ type: 'toggleMaximize', id }),
    snapLeft: (id) => ({ type: 'place', id, placement: 'left' }),
    snapRight: (id) => ({ type: 'place', id, placement: 'right' }),
  };

  function runShortcut(action: ShortcutAction) {
    if (action === 'palette') {
      setPopup((current) => (current?.kind === 'palette' ? null : { kind: 'palette' }));
    } else if (action === 'next') {
      dispatch({ type: 'focusNext' });
    } else if (action === 'close' && focused) {
      requestClose(focused.id);
    } else if (action === 'minimize' && focused) {
      minimizeWindow(focused.id);
    } else if (focused) {
      const toAction = windowActions[action];
      if (toAction) {
        dispatch(toAction(focused.id));
      }
    }
  }

  // No dependency list: the listener is replaced after every render, so it
  // always acts on the current windows and focus.
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      const action = shortcutFor(event);
      if (action) {
        event.preventDefault();
        runShortcut(action);
      }
    }
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
    };
  });

  const otherTheme = theme === 'dark' ? 'light' : 'dark';
  const commands: Command[] = [
    ...listedApps.map((app) => ({ id: `open-${app.id}`, label: `Open ${app.title}`, run: () => { openApp(app.id); } })),
    ...(focused
      ? [
          { id: 'close', label: 'Close window', shortcut: shortcutLabels.close, run: () => { runShortcut('close'); } },
          { id: 'minimize', label: 'Minimise window', shortcut: shortcutLabels.minimize, run: () => { runShortcut('minimize'); } },
          {
            id: 'maximize',
            label: focused.placement === 'maximized' ? 'Restore window' : 'Maximise window',
            shortcut: shortcutLabels.maximize,
            run: () => { runShortcut('maximize'); },
          },
          { id: 'snap-left', label: 'Snap window to the left half', shortcut: shortcutLabels.snapLeft, run: () => { runShortcut('snapLeft'); } },
          { id: 'snap-right', label: 'Snap window to the right half', shortcut: shortcutLabels.snapRight, run: () => { runShortcut('snapRight'); } },
        ]
      : []),
    { id: 'next', label: 'Switch to next window', shortcut: shortcutLabels.next, run: () => { runShortcut('next'); } },
    { id: 'theme', label: `Switch to ${otherTheme} theme`, run: () => { setTheme(otherTheme); } },
    { id: 'sign-out', label: 'Sign out', run: () => { signOut.mutate(); } },
  ];

  const appEntries: MenuEntry[] = listedApps.map((app) => ({
    kind: 'item',
    id: app.id,
    label: app.title,
    icon: <app.icon size={16} aria-hidden />,
    onSelect: () => { openApp(app.id); },
  }));

  const preview = snapPreview && placementRect(snapPreview, state.bounds);

  return (
    <div className={styles.desktop}>
      <div
        className={styles.surface}
        style={{ bottom: TASKBAR_HEIGHT }}
        onContextMenu={(event) => {
          if (event.target === event.currentTarget) {
            event.preventDefault();
            setPopup({ kind: 'context', at: { x: event.clientX, y: event.clientY } });
          }
        }}
      >
        <ul className={styles.icons} aria-label="Apps">
          {listedApps.map((app) => (
            <li key={app.id}>
              <button
                type="button"
                className={styles.icon}
                onDoubleClick={() => { openApp(app.id); }}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') {
                    openApp(app.id);
                  }
                }}
              >
                <span className={styles.tile}>
                  <app.icon size={32} aria-hidden />
                </span>
                <span>{app.title}</span>
              </button>
            </li>
          ))}
        </ul>

        {state.windows.map((win, i) => {
          const app = allowed.find((a) => a.id === win.appId);
          return (
            app && (
              <WindowFrame
                key={win.id}
                win={win}
                app={app}
                focused={win.id === state.focusedId}
                // A leaving window stays on top until its animation ends.
                zIndex={leaving[win.id] ? state.windows.length + 1 : i + 1}
                bounds={state.bounds}
                dispatch={dispatch}
                onSnapPreview={setSnapPreview}
                leaving={leaving[win.id]}
                onClose={() => {
                  requestClose(win.id);
                }}
                onMinimize={() => {
                  minimizeWindow(win.id);
                }}
                openWindow={openApp}
                onUnsaved={(question) => {
                  setUnsaved((current) => (question ? { ...current, [win.id]: question } : without(current, win.id)));
                }}
              />
            )
          );
        })}

        {preview && (
          <div
            className={styles.snapPreview}
            style={{ left: preview.x, top: preview.y, width: preview.width, height: preview.height }}
            aria-hidden
          />
        )}
      </div>

      <Taskbar
        windows={state.windows}
        focusedId={state.focusedId}
        startOpen={popup?.kind === 'start'}
        onStart={(at) => {
          setPopup((current) => (current?.kind === 'start' ? null : { kind: 'start', at }));
        }}
        onWindow={(win) => {
          if (win.id === state.focusedId && !win.minimized) {
            minimizeWindow(win.id);
          } else {
            dispatch({ type: 'focus', id: win.id });
          }
        }}
      />

      {popup?.kind === 'start' && (
        <Menu
          label="Start"
          at={popup.at}
          above
          header={<p className={styles.user}>Signed in as {username}</p>}
          entries={[
            ...appEntries,
            { kind: 'separator', id: 'sep' },
            { kind: 'item', id: 'palette', label: 'Search commands', shortcut: shortcutLabels.palette, onSelect: () => { setPopup({ kind: 'palette' }); } },
            { kind: 'item', id: 'sign-out', label: 'Sign out', onSelect: () => { signOut.mutate(); } },
          ]}
          onClose={() => { setPopup(null); }}
        />
      )}
      {popup?.kind === 'context' && (
        <Menu
          label="Desktop"
          at={popup.at}
          entries={[
            ...appEntries.map((entry) => (entry.kind === 'item' ? { ...entry, label: `Open ${entry.label}` } : entry)),
            { kind: 'separator', id: 'sep' },
            { kind: 'item', id: 'theme', label: `Switch to ${otherTheme} theme`, onSelect: () => { setTheme(otherTheme); } },
            { kind: 'item', id: 'palette', label: 'Search commands', shortcut: shortcutLabels.palette, onSelect: () => { setPopup({ kind: 'palette' }); } },
          ]}
          onClose={() => { setPopup(null); }}
        />
      )}
      {closing && unsaved[closing] && (
        <ConfirmDialog
          title={unsaved[closing]}
          confirmLabel="Close without saving"
          danger
          onConfirm={() => {
            closeWindow(closing);
          }}
          onCancel={() => {
            setClosing(null);
          }}
        >
          <p>The changes will be lost.</p>
        </ConfirmDialog>
      )}
      {popup?.kind === 'palette' && <CommandPalette commands={commands} onClose={() => { setPopup(null); }} />}
    </div>
  );
}
