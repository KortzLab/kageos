import { ApiError, isRecord } from '../../lib/api';
import { listSessions } from './api';

export type ConnectionStatus =
  /** Connecting for the first time, or again after a drop. */
  | 'connecting'
  | 'open'
  /** Waiting before the next attempt to reconnect. */
  | 'reconnecting'
  /** Another window attached to the session. */
  | 'replaced'
  /** The panel session ended; sign in again. */
  | 'signedOut'
  /** The session no longer exists on the server. */
  | 'gone'
  /** The shell exited. */
  | 'exited';

export interface ConnectionHandlers {
  onOutput: (data: Uint8Array) => void;
  onStatus: (status: ConnectionStatus) => void;
  onExit: (code: number) => void;
}

export interface TerminalConnection {
  /** Sends keyboard input. Input typed while disconnected is dropped. */
  send: (data: string) => void;
  resize: (cols: number, rows: number) => void;
  /** Attaches again, for example to take a session back from another window. */
  reconnect: () => void;
  close: () => void;
}

// Close codes sent by kaged; see internal/httpapi/terminal.go.
const closeReplaced = 4001;
const closeSignedOut = 4003;

const minDelay = 1000;
const maxDelay = 30_000;

export function attachUrl(sessionId: string, location: Pick<Location, 'protocol' | 'host'>): string {
  const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
  return `${scheme}://${location.host}/api/terminal/sessions/${encodeURIComponent(sessionId)}/attach`;
}

/**
 * Attaches to a terminal session and keeps the attachment alive: after a
 * dropped connection it retries with exponential backoff, first asking the
 * server whether the session still exists and the user is still signed in.
 */
export function connectTerminal(sessionId: string, handlers: ConnectionHandlers): TerminalConnection {
  const encoder = new TextEncoder();
  let socket: WebSocket | null = null;
  let size: { cols: number; rows: number } | null = null;
  let delay = minDelay;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;

  function sendSize() {
    if (socket?.readyState === WebSocket.OPEN && size) {
      socket.send(JSON.stringify({ type: 'resize', ...size }));
    }
  }

  function stop(status: ConnectionStatus) {
    stopped = true;
    clearTimeout(timer);
    handlers.onStatus(status);
  }

  function open() {
    handlers.onStatus('connecting');
    const ws = new WebSocket(attachUrl(sessionId, window.location));
    ws.binaryType = 'arraybuffer';
    socket = ws;

    ws.onopen = () => {
      delay = minDelay;
      handlers.onStatus('open');
      sendSize();
    };
    // With binaryType "arraybuffer", output arrives as ArrayBuffer and
    // control messages as strings.
    ws.onmessage = (event: MessageEvent<ArrayBuffer | string>) => {
      if (typeof event.data !== 'string') {
        handlers.onOutput(new Uint8Array(event.data));
        return;
      }
      const message: unknown = JSON.parse(event.data);
      if (isRecord(message) && message.type === 'exit') {
        stop('exited');
        handlers.onExit(typeof message.code === 'number' ? message.code : -1);
      }
    };
    ws.onclose = (event) => {
      if (socket !== ws || stopped) {
        return;
      }
      socket = null;
      if (event.code === closeReplaced) {
        stop('replaced');
      } else if (event.code === closeSignedOut) {
        stop('signedOut');
      } else {
        scheduleReconnect();
      }
    };
  }

  function scheduleReconnect() {
    handlers.onStatus('reconnecting');
    timer = setTimeout(() => {
      void retry();
    }, delay);
    delay = Math.min(delay * 2, maxDelay);
  }

  async function retry() {
    try {
      const sessions = await listSessions();
      if (stopped) {
        return;
      }
      if (!sessions.some((s) => s.id === sessionId)) {
        stop('gone');
        return;
      }
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) {
        stop('signedOut');
        return;
      }
      // The server is unreachable: keep waiting.
      scheduleReconnect();
      return;
    }
    open();
  }

  open();

  return {
    send(data) {
      if (socket?.readyState === WebSocket.OPEN) {
        socket.send(encoder.encode(data));
      }
    },
    resize(cols, rows) {
      size = { cols, rows };
      sendSize();
    },
    reconnect() {
      if (socket) {
        return;
      }
      stopped = false;
      delay = minDelay;
      clearTimeout(timer);
      open();
    },
    close() {
      stopped = true;
      clearTimeout(timer);
      socket?.close(1000);
      socket = null;
    },
  };
}
