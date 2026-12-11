import { FitAddon } from '@xterm/addon-fit';
import { SearchAddon } from '@xterm/addon-search';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { useEffect, useEffectEvent, useRef, useState } from 'react';

import { ApiError } from '../../lib/api';
import { Button } from '../../ui/Button';
import { closeSession, createSession } from './api';
import { connectTerminal, type ConnectionStatus, type TerminalConnection } from './connection';
import styles from './Terminal.module.css';
import { terminalTheme } from './theme';

/** What the terminal window's toolbar can do to a pane. */
export interface PaneControls {
  find: (term: string, backwards: boolean) => boolean;
  clearFind: () => void;
  paste: (text: string) => void;
  focus: () => void;
}

interface Props {
  paneId: string;
  /** The session to attach to; null starts a new shell. Read once, on mount. */
  sessionId: string | null;
  active: boolean;
  /** Whether the pane shares its tab with others, so the active one is marked. */
  split: boolean;
  fontSize: number;
  onFocus: () => void;
  onSession: (sessionId: string) => void;
  onClose: () => void;
  onToggleFind: () => void;
  onControls: (paneId: string, controls: PaneControls | null) => void;
}

type Status = ConnectionStatus | 'starting' | 'failed';

const statusText: Partial<Record<Status, string>> = {
  reconnecting: 'Connection lost. Reconnecting.',
  replaced: 'This session is open in another window.',
  signedOut: 'You were signed out. Sign in again to continue.',
  gone: 'This session has ended on the server.',
  exited: 'The shell has exited.',
};

export function TerminalPane(props: Props) {
  const { paneId, active, fontSize, onFocus } = props;
  const container = useRef<HTMLDivElement>(null);
  const term = useRef<Terminal | null>(null);
  const fit = useRef<FitAddon | null>(null);
  const connection = useRef<TerminalConnection | null>(null);
  const [status, setStatus] = useState<Status>('starting');
  const [failure, setFailure] = useState<string>();

  const onSession = useEffectEvent(props.onSession);
  const onToggleFind = useEffectEvent(props.onToggleFind);
  const onControls = useEffectEvent(props.onControls);
  const initialSession = useEffectEvent(() => props.sessionId);
  const initialFontSize = useEffectEvent(() => props.fontSize);

  useEffect(() => {
    const element = container.current;
    if (!element) {
      return;
    }
    // The pane can go away while a session is being set up; a function, so
    // the check is not narrowed away across awaits.
    const unmounted = new AbortController();
    const gone = () => unmounted.signal.aborted;
    const terminal = new Terminal({
      fontFamily: '"JetBrains Mono", monospace',
      fontSize: initialFontSize(),
      theme: terminalTheme,
      cursorBlink: true,
      scrollback: 10_000,
    });
    const fitAddon = new FitAddon();
    const search = new SearchAddon();
    terminal.loadAddon(fitAddon);
    terminal.loadAddon(search);
    terminal.loadAddon(
      new WebLinksAddon((_, uri) => {
        window.open(uri, '_blank', 'noopener,noreferrer');
      }),
    );
    term.current = terminal;
    fit.current = fitAddon;

    // Ctrl+Shift+C, V and F belong to the terminal window, not the shell.
    terminal.attachCustomKeyEventHandler((event) => {
      if (event.type !== 'keydown' || !event.ctrlKey || !event.shiftKey) {
        return true;
      }
      if (event.code === 'KeyC') {
        void navigator.clipboard.writeText(terminal.getSelection());
        return false;
      }
      if (event.code === 'KeyV') {
        void navigator.clipboard.readText().then((text) => {
          terminal.paste(text);
        });
        return false;
      }
      if (event.code === 'KeyF') {
        onToggleFind();
        return false;
      }
      return true;
    });
    terminal.onData((data) => connection.current?.send(data));
    terminal.onResize(({ cols, rows }) => connection.current?.resize(cols, rows));

    const resizeObserver = new ResizeObserver(() => {
      if (element.clientWidth > 0 && element.clientHeight > 0) {
        fitAddon.fit();
      }
    });

    async function start() {
      // xterm measures the font when it opens; wait until it is loaded.
      await document.fonts.load(`${String(initialFontSize())}px "JetBrains Mono"`);
      if (gone() || !element) {
        return;
      }
      terminal.open(element);
      fitAddon.fit();
      resizeObserver.observe(element);

      let sessionId = initialSession();
      if (!sessionId) {
        try {
          sessionId = await createSession(terminal.cols, terminal.rows);
        } catch (error) {
          setStatus('failed');
          setFailure(error instanceof ApiError ? error.message : 'The shell could not be started.');
          return;
        }
        if (gone()) {
          // The pane closed before the shell started; do not leave it running.
          void closeSession(sessionId).catch(() => undefined);
          return;
        }
        onSession(sessionId);
      }
      connection.current = connectTerminal(sessionId, {
        onOutput: (data) => {
          terminal.write(data);
        },
        onStatus: setStatus,
        onExit: (code) => {
          terminal.write(`\r\n[The shell exited with code ${String(code)}.]\r\n`);
        },
      });
      connection.current.resize(terminal.cols, terminal.rows);
    }
    void start();

    onControls(paneId, {
      find: (text, backwards) => (backwards ? search.findPrevious(text) : search.findNext(text)),
      clearFind: () => {
        search.clearDecorations();
        terminal.clearSelection();
      },
      paste: (text) => {
        terminal.paste(text);
        terminal.focus();
      },
      focus: () => {
        terminal.focus();
      },
    });

    return () => {
      unmounted.abort();
      onControls(paneId, null);
      connection.current?.close();
      connection.current = null;
      resizeObserver.disconnect();
      terminal.dispose();
      term.current = null;
    };
  }, [paneId]);

  useEffect(() => {
    const terminal = term.current;
    if (terminal && terminal.options.fontSize !== fontSize) {
      terminal.options.fontSize = fontSize;
      fit.current?.fit();
    }
  }, [fontSize]);

  useEffect(() => {
    if (active) {
      term.current?.focus();
    }
  }, [active]);

  const message = status === 'failed' ? failure : statusText[status];
  return (
    <div className={styles.pane} data-active={active} data-split={props.split} onPointerDown={onFocus}>
      <div ref={container} className={styles.screen} />
      {message && (
        <div className={styles.notice} role="status">
          <span>{message}</span>
          {status === 'replaced' && (
            <Button
              onClick={() => {
                connection.current?.reconnect();
              }}
            >
              Show it here
            </Button>
          )}
          {(status === 'gone' || status === 'exited' || status === 'failed') && <Button onClick={props.onClose}>Close pane</Button>}
        </div>
      )}
    </div>
  );
}
