import { useEffect, useRef, useState } from 'react';

import { ApiError } from '../lib/api';
import { Button } from '../ui/Button';
import { reportActivity, type Account } from './api';
import styles from './SessionWatch.module.css';

/** What counts as using the desktop. Typing in the terminal is a keydown too. */
const activityEvents = ['keydown', 'pointerdown', 'wheel', 'touchstart'] as const;
/** Activity is reported at most this often. */
const reportEvery = 60_000;
/** The idle warning appears this long before the timeout. */
const idleWarning = 60_000;
/** The 24-hour limit is announced this long before it. */
const endWarning = 5 * 60_000;
/** Shared by the tabs of this browser, so activity in one keeps all alive. */
const storageKey = 'kageos.activity';

export type EndReason = 'idle' | 'limit';

interface Props {
  account: Account;
  /** Called when the session has to end; the caller signs out. */
  onEnd: (reason: EndReason) => void;
}

/**
 * Keeps the session alive while the person uses the desktop, warns before
 * it ends for inactivity or at its 24-hour limit, and ends it then.
 */
export function SessionWatch({ account, onEnd }: Props) {
  const timeout = account.sessionTimeoutMinutes * 60_000;
  const expiresAt = account.sessionExpiresAt.getTime();
  const lastReport = useRef(0);
  const [idleDeadline, setIdleDeadline] = useState(() => Date.now() + timeout);
  const [now, setNow] = useState(() => Date.now());
  const [endSeen, setEndSeen] = useState(false);
  const onEndRef = useRef(onEnd);
  useEffect(() => {
    onEndRef.current = onEnd;
  });

  // Report activity: on load, then on input at most once a minute.
  useEffect(() => {
    function heard(at: number) {
      lastReport.current = at;
      setIdleDeadline(at + timeout);
    }
    function report() {
      const at = Date.now();
      heard(at);
      localStorage.setItem(storageKey, String(at));
      reportActivity().catch((error: unknown) => {
        if (error instanceof ApiError && error.status === 401) {
          onEndRef.current('idle');
        }
      });
    }
    function onActivity() {
      if (Date.now() - lastReport.current >= reportEvery) {
        report();
      }
    }
    function onStorage(event: StorageEvent) {
      const at = Number(event.newValue);
      if (event.key === storageKey && at > lastReport.current) {
        heard(at);
      }
    }
    report();
    for (const name of activityEvents) {
      window.addEventListener(name, onActivity, { capture: true, passive: true });
    }
    window.addEventListener('storage', onStorage);
    return () => {
      for (const name of activityEvents) {
        window.removeEventListener(name, onActivity, { capture: true });
      }
      window.removeEventListener('storage', onStorage);
    };
  }, [timeout]);

  useEffect(() => {
    const timer = setInterval(() => {
      setNow(Date.now());
    }, 1000);
    return () => {
      clearInterval(timer);
    };
  }, []);

  const idleLeft = idleDeadline - now;
  const endLeft = expiresAt - now;
  useEffect(() => {
    if (endLeft <= 0) {
      onEndRef.current('limit');
    } else if (idleLeft <= 0) {
      onEndRef.current('idle');
    }
  }, [idleLeft, endLeft]);

  if (idleLeft > 0 && idleLeft <= idleWarning) {
    return (
      <div className={styles.notice} role="alert">
        <p className={styles.text}>
          You will be signed out in <span className={styles.count}>{seconds(idleLeft)}</span> because the desktop has
          not been used.
        </p>
        {/* The click is activity in itself; it is reported like any other. */}
        <Button variant="primary">Stay signed in</Button>
      </div>
    );
  }
  if (!endSeen && endLeft > 0 && endLeft <= endWarning) {
    return (
      <div className={styles.notice} role="status">
        <p className={styles.text}>
          This session ends in <span className={styles.count}>{minutesSeconds(endLeft)}</span>. Sessions last at most 24
          hours; sign in again to continue after that.
        </p>
        <Button
          onClick={() => {
            setEndSeen(true);
          }}
        >
          OK
        </Button>
      </div>
    );
  }
  return null;
}

function seconds(ms: number): string {
  return `${String(Math.ceil(ms / 1000))} s`;
}

function minutesSeconds(ms: number): string {
  const total = Math.ceil(ms / 1000);
  return `${String(Math.floor(total / 60))} min ${String(total % 60)} s`;
}
