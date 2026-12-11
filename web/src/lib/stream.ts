import { createContext, useContext, useEffect, useEffectEvent, useState } from 'react';

import { isRecord } from './api';

type Listener = (data: unknown) => void;

// Sent by kaged when the panel session ended; see internal/httpapi.
const closeSignedOut = 4003;
const minDelay = 1000;
const maxDelay = 30_000;

/** What components need from the stream; tests provide their own. */
export interface Stream {
  subscribe: (topic: string, listener: Listener) => () => void;
}

/**
 * The one WebSocket a browser tab opens for live data. Components subscribe
 * to topics; the socket opens with the first subscription, subscribes to
 * every topic with listeners after reconnecting, and closes with the last.
 */
export class StreamClient implements Stream {
  private socket: WebSocket | null = null;
  private readonly listeners = new Map<string, Set<Listener>>();
  private delay = minDelay;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private onSignedOut: () => void = () => undefined;

  /** Sets what runs when the server ends the stream because the session ended. */
  setSignedOutHandler(handler: () => void): void {
    this.onSignedOut = handler;
  }

  subscribe(topic: string, listener: Listener): () => void {
    let set = this.listeners.get(topic);
    if (!set) {
      set = new Set();
      this.listeners.set(topic, set);
      this.send({ type: 'subscribe', topic });
    }
    set.add(listener);
    this.connect();

    return () => {
      const current = this.listeners.get(topic);
      current?.delete(listener);
      if (current?.size === 0) {
        this.listeners.delete(topic);
        this.send({ type: 'unsubscribe', topic });
      }
      if (this.listeners.size === 0) {
        this.disconnect();
      }
    };
  }

  private send(message: { type: string; topic: string }) {
    if (this.socket?.readyState === WebSocket.OPEN) {
      this.socket.send(JSON.stringify(message));
    }
  }

  private connect() {
    if (this.socket || this.timer !== undefined) {
      return;
    }
    const scheme = window.location.protocol === 'https:' ? 'wss' : 'ws';
    const ws = new WebSocket(`${scheme}://${window.location.host}/api/stream`);
    this.socket = ws;
    ws.onopen = () => {
      this.delay = minDelay;
      for (const topic of this.listeners.keys()) {
        this.send({ type: 'subscribe', topic });
      }
    };
    ws.onmessage = (event: MessageEvent<string>) => {
      const message: unknown = JSON.parse(event.data);
      if (isRecord(message) && typeof message.topic === 'string') {
        for (const listener of this.listeners.get(message.topic) ?? []) {
          listener(message.data);
        }
      }
    };
    ws.onclose = (event) => {
      if (this.socket !== ws) {
        return;
      }
      this.socket = null;
      if (event.code === closeSignedOut) {
        this.onSignedOut();
      } else if (this.listeners.size > 0) {
        this.timer = setTimeout(() => {
          this.timer = undefined;
          this.connect();
        }, this.delay);
        this.delay = Math.min(this.delay * 2, maxDelay);
      }
    };
  }

  private disconnect() {
    clearTimeout(this.timer);
    this.timer = undefined;
    const ws = this.socket;
    this.socket = null;
    ws?.close(1000);
  }
}

const StreamContext = createContext<Stream | null>(null);

export const StreamProvider = StreamContext;

/**
 * The latest data of a topic, validated by parse; null until the first
 * update arrives, and for updates parse rejects.
 */
export function useStream<T>(topic: string, parse: (data: unknown) => T | null): T | null {
  const client = useContext(StreamContext);
  if (!client) {
    throw new Error('useStream must be used inside StreamProvider');
  }
  const [value, setValue] = useState<T | null>(null);
  const onData = useEffectEvent((data: unknown) => {
    setValue(parse(data));
  });
  useEffect(() => client.subscribe(topic, onData), [client, topic]);
  return value;
}

/** Creates the tab's StreamClient, to be provided to the signed-in desktop. */
export function useStreamClient(onSignedOut: () => void): StreamClient {
  const [client] = useState(() => new StreamClient());
  useEffect(() => {
    client.setSignedOutHandler(onSignedOut);
  }, [client, onSignedOut]);
  return client;
}
