import { useQuery } from '@tanstack/react-query';
import type { MouseEvent } from 'react';

import { appsById, titleOf } from '../apps/registry';
import { request } from '../lib/api';
import { useNow } from '../lib/hooks';
import { BrandMark } from '../ui/BrandMark';
import styles from './Taskbar.module.css';
import type { AppWindow } from './windows';

export const TASKBAR_HEIGHT = 44;

interface Props {
  windows: AppWindow[];
  focusedId: string | null;
  startOpen: boolean;
  onStart: (anchor: { x: number; y: number }) => void;
  onWindow: (win: AppWindow) => void;
}

/** Windows in the order they were opened, which unlike stacking order stays put. */
function byOpenOrder(windows: AppWindow[]): AppWindow[] {
  return windows.toSorted((a, b) => Number(a.id.slice(1)) - Number(b.id.slice(1)));
}

export function Taskbar({ windows, focusedId, startOpen, onStart, onWindow }: Props) {
  return (
    <footer className={styles.taskbar} style={{ height: TASKBAR_HEIGHT }}>
      <button
        type="button"
        className={styles.start}
        aria-label="Start"
        aria-haspopup="menu"
        aria-expanded={startOpen}
        onClick={(event: MouseEvent<HTMLButtonElement>) => {
          const { left, top } = event.currentTarget.getBoundingClientRect();
          onStart({ x: left, y: top - 4 });
        }}
      >
        <BrandMark variant="mono" size={20} />
      </button>
      <nav className={styles.windows} aria-label="Open windows">
        {byOpenOrder(windows).map((win) => {
          const app = appsById.get(win.appId);
          if (!app) {
            return null;
          }
          const active = win.id === focusedId;
          return (
            <button
              key={win.id}
              type="button"
              className={styles.window}
              data-active={active}
              data-minimized={win.minimized}
              aria-pressed={active}
              onClick={() => {
                onWindow(win);
              }}
            >
              <app.icon size={16} aria-hidden />
              <span>{titleOf(app, win.state)}</span>
            </button>
          );
        })}
      </nav>
      <div className={styles.tray}>
        <ConnectionState />
        <Clock />
      </div>
    </footer>
  );
}

const healthInterval = 15_000;

function ConnectionState() {
  const health = useQuery({
    queryKey: ['health'],
    queryFn: async () => {
      await request('GET', '/api/health');
      return true;
    },
    refetchInterval: healthInterval,
    refetchIntervalInBackground: true,
    retry: false,
  });
  const lost = health.isError;
  const label = lost ? 'Connection to the server lost' : 'Connected to the server';
  return (
    <span className={styles.connection} data-lost={lost} role="status" aria-label={label} title={label}>
      <span className={styles.dot} aria-hidden />
      {lost && <span>Offline</span>}
    </span>
  );
}

function Clock() {
  const now = useNow(10_000);
  return (
    <time className={styles.clock} dateTime={now.toISOString()} title={now.toLocaleDateString(undefined, { dateStyle: 'full' })}>
      {now.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}
    </time>
  );
}
