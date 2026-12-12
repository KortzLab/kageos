import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';

import styles from './Menu.module.css';

export type MenuEntry =
  | { kind: 'item'; id: string; label: string; icon?: ReactNode; shortcut?: string; onSelect: () => void }
  | { kind: 'separator'; id: string };

interface Props {
  label: string;
  entries: MenuEntry[];
  /** Where to place the menu's corner; it is moved inside the viewport if needed. */
  at: { x: number; y: number };
  /** Open upwards from `at`, as the start menu does above the taskbar. */
  above?: boolean;
  header?: ReactNode;
  onClose: () => void;
}

/** A keyboard-navigable menu that closes on Escape, on selection and on a click outside. */
export function Menu({ label, entries, at, above = false, header, onClose }: Props) {
  const ref = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState(at);

  useLayoutEffect(() => {
    const menu = ref.current;
    if (!menu) {
      return;
    }
    const { width, height } = menu.getBoundingClientRect();
    const y = above ? at.y - height : at.y;
    setPosition({
      x: Math.max(0, Math.min(at.x, window.innerWidth - width)),
      y: Math.max(0, Math.min(y, window.innerHeight - height)),
    });
    menu.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
  }, [at, above]);

  useEffect(() => {
    function closeOutside(event: PointerEvent) {
      if (event.target instanceof Node && !ref.current?.contains(event.target)) {
        onClose();
      }
    }
    document.addEventListener('pointerdown', closeOutside);
    return () => {
      document.removeEventListener('pointerdown', closeOutside);
    };
  }, [onClose]);

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const items = Array.from(ref.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? []);
    const current = items.findIndex((item) => item === document.activeElement);
    const moves: Partial<Record<string, number>> = {
      ArrowDown: (current + 1) % items.length,
      ArrowUp: (current - 1 + items.length) % items.length,
      Home: 0,
      End: items.length - 1,
    };
    const next = moves[event.key];
    if (next !== undefined) {
      event.preventDefault();
      items[next]?.focus();
    } else if (event.key === 'Escape' || event.key === 'Tab') {
      event.preventDefault();
      onClose();
    }
  }

  return (
    <div
      ref={ref}
      role="menu"
      aria-label={label}
      className={styles.menu}
      data-above={above}
      style={{ left: position.x, top: position.y }}
      onKeyDown={onKeyDown}
      onContextMenu={(event) => {
        event.preventDefault();
      }}
    >
      {header}
      {entries.map((entry) =>
        entry.kind === 'separator' ? (
          <div key={entry.id} role="separator" className={styles.separator} />
        ) : (
          <button
            key={entry.id}
            type="button"
            role="menuitem"
            tabIndex={-1}
            className={styles.item}
            onClick={() => {
              onClose();
              entry.onSelect();
            }}
          >
            <span className={styles.icon}>{entry.icon}</span>
            <span className={styles.label}>{entry.label}</span>
            {entry.shortcut && <kbd className={styles.shortcut}>{entry.shortcut}</kbd>}
          </button>
        ),
      )}
    </div>
  );
}
