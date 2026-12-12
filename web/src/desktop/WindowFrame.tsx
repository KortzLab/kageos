import { CopySimpleIcon, CornersOutIcon, MinusIcon, XIcon } from '@phosphor-icons/react';
import { useEffect, useLayoutEffect, useRef, type Dispatch, type PointerEvent as ReactPointerEvent } from 'react';

import { titleOf, type AppDefinition } from '../apps/registry';
import { prefersMotion } from '../lib/motion';
import styles from './WindowFrame.module.css';
import {
  resizeRect,
  screenRect,
  snapTarget,
  type AppWindow,
  type Bounds,
  type Edge,
  type SnapPlacement,
  type WindowAction,
} from './windows';

const edges: readonly Edge[] = ['n', 's', 'e', 'w', 'ne', 'nw', 'se', 'sw'];
/** Pointer travel below which a press on the title bar is a click, not a drag. */
const dragThreshold = 3;
/** How long a window glides to a new placement; matches --duration-slow. */
const glideDuration = 180;

/** The animation a window plays before it is closed or minimised. */
export type Leaving = 'close' | 'minimize';

interface Props {
  win: AppWindow;
  app: AppDefinition;
  focused: boolean;
  zIndex: number;
  bounds: Bounds;
  dispatch: Dispatch<WindowAction>;
  onSnapPreview: (placement: SnapPlacement | null) => void;
  /** Set while the window animates out. */
  leaving?: Leaving;
  /** Asks to close the window; the desktop checks for unsaved work. */
  onClose: () => void;
  onMinimize: () => void;
  openWindow: (appId: string, state?: unknown) => void;
  onUnsaved: (question: string | null) => void;
}

/**
 * Follows a pointer captured by element until it is released, calling onMove
 * with the distance travelled.
 */
function track(
  event: ReactPointerEvent<HTMLElement>,
  onMove: (dx: number, dy: number, pointer: PointerEvent) => void,
  onEnd: () => void,
) {
  const element = event.currentTarget;
  const startX = event.clientX;
  const startY = event.clientY;
  element.setPointerCapture(event.pointerId);
  function move(e: PointerEvent) {
    onMove(e.clientX - startX, e.clientY - startY, e);
  }
  function end() {
    element.removeEventListener('pointermove', move);
    element.removeEventListener('pointerup', end);
    element.removeEventListener('pointercancel', end);
    onEnd();
  }
  element.addEventListener('pointermove', move);
  element.addEventListener('pointerup', end);
  element.addEventListener('pointercancel', end);
}

export function WindowFrame({
  win,
  app,
  focused,
  zIndex,
  bounds,
  dispatch,
  onSnapPreview,
  leaving,
  onClose,
  onMinimize,
  openWindow,
  onUnsaved,
}: Props) {
  const ref = useRef<HTMLElement>(null);
  // True while the pointer moves or resizes the window, which must follow
  // the pointer exactly rather than glide.
  const handling = useRef(false);
  const placement = useRef(win.placement);
  const rect = screenRect(win, bounds);
  const { id } = win;
  const maximized = win.placement === 'maximized';
  const title = titleOf(app, win.state);

  // Move keyboard focus into the window that became active, unless it is
  // already inside it.
  useEffect(() => {
    const element = ref.current;
    if (focused && element && !element.contains(document.activeElement)) {
      element.focus({ preventScroll: true });
    }
  }, [focused]);

  // Glide to a new placement (maximise, restore, snap) unless the pointer
  // is moving the window. The attribute turns on a short CSS transition of
  // position and size, and is set in the same frame as the change.
  useLayoutEffect(() => {
    const element = ref.current;
    if (placement.current === win.placement || !element) {
      return;
    }
    placement.current = win.placement;
    if (handling.current || !prefersMotion()) {
      return;
    }
    element.dataset.glide = '';
    const timer = setTimeout(() => {
      delete element.dataset.glide;
    }, glideDuration);
    return () => {
      clearTimeout(timer);
      delete element.dataset.glide;
    };
  }, [win.placement]);

  function startDrag(event: ReactPointerEvent<HTMLDivElement>) {
    if (event.button !== 0 || (event.target instanceof Element && event.target.closest('button'))) {
      return;
    }
    event.preventDefault();
    // A snapped or maximised window is restored under the pointer, keeping
    // the grab point at the same relative position along the title bar.
    const origin =
      win.placement === 'normal'
        ? rect
        : { ...win.rect, x: event.clientX - ((event.clientX - rect.x) / rect.width) * win.rect.width, y: rect.y };
    let moved = false;
    let target: SnapPlacement | null = null;
    handling.current = true;
    track(
      event,
      (dx, dy, pointer) => {
        if (!moved && Math.abs(dx) + Math.abs(dy) < dragThreshold) {
          return;
        }
        moved = true;
        dispatch({ type: 'move', id, x: origin.x + dx, y: origin.y + dy });
        target = snapTarget({ x: pointer.clientX, y: pointer.clientY }, bounds);
        onSnapPreview(target);
      },
      () => {
        handling.current = false;
        onSnapPreview(null);
        if (target) {
          dispatch({ type: 'place', id, placement: target });
        }
      },
    );
  }

  function startResize(edge: Edge, event: ReactPointerEvent<HTMLDivElement>) {
    if (event.button !== 0) {
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    dispatch({ type: 'focus', id });
    const start = rect;
    handling.current = true;
    track(
      event,
      (dx, dy) => {
        dispatch({ type: 'resize', id, rect: resizeRect(start, edge, dx, dy) });
      },
      () => {
        handling.current = false;
      },
    );
  }

  return (
    <section
      ref={ref}
      tabIndex={-1}
      aria-label={title}
      className={styles.window}
      data-focused={focused}
      data-placement={win.placement}
      data-leaving={leaving}
      hidden={win.minimized}
      style={{ left: rect.x, top: rect.y, width: rect.width, height: rect.height, zIndex }}
      onPointerDownCapture={() => {
        if (!focused) {
          dispatch({ type: 'focus', id });
        }
      }}
    >
      <div
        className={styles.titleBar}
        onPointerDown={startDrag}
        onDoubleClick={(event) => {
          if (!(event.target instanceof Element && event.target.closest('button'))) {
            dispatch({ type: 'toggleMaximize', id });
          }
        }}
      >
        <app.icon size={16} className={styles.appIcon} aria-hidden />
        <span className={styles.title}>{title}</span>
        <div className={styles.controls}>
          <button type="button" className={styles.control} aria-label="Minimise" title="Minimise (Alt+Shift+M)" onClick={onMinimize}>
            <MinusIcon size={16} aria-hidden />
          </button>
          <button
            type="button"
            className={styles.control}
            aria-label={maximized ? 'Restore' : 'Maximise'}
            title={`${maximized ? 'Restore' : 'Maximise'} (Alt+Shift+Up)`}
            onClick={() => { dispatch({ type: 'toggleMaximize', id }); }}
          >
            {maximized ? <CopySimpleIcon size={16} aria-hidden /> : <CornersOutIcon size={16} aria-hidden />}
          </button>
          <button type="button" className={[styles.control, styles.close].join(' ')} aria-label="Close" title="Close (Alt+Shift+W)" onClick={onClose}>
            <XIcon size={16} aria-hidden />
          </button>
        </div>
      </div>
      <div className={styles.content}>
        <app.Component
          state={win.state}
          onStateChange={(state) => {
            dispatch({ type: 'setState', id, state });
          }}
          openWindow={openWindow}
          setUnsaved={onUnsaved}
        />
      </div>
      {win.placement === 'normal' &&
        edges.map((edge) => (
          <div
            key={edge}
            className={styles.handle}
            data-edge={edge}
            onPointerDown={(event) => {
              startResize(edge, event);
            }}
          />
        ))}
    </section>
  );
}
