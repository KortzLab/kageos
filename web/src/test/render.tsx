import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render } from '@testing-library/react';
import type { ReactNode } from 'react';
import { vi } from 'vitest';

import { PermissionsContext, type Permissions } from '../auth/permissions';
import { StreamProvider, type Stream } from '../lib/stream';
import { ThemeProvider } from '../lib/ThemeProvider';

/** An admin's permissions: every module. */
export const adminPermissions: Permissions = Object.fromEntries(
  ['files', 'terminal', 'processes', 'packages', 'services', 'docker', 'sites', 'databases', 'backups', 'assistant', 'accounts'].map(
    (m) => [m, 'write'],
  ),
);

/**
 * Renders with a fresh query client that does not retry, as each test
 * needs, signed in with an admin's permissions unless others are given.
 */
export function renderWithQuery(ui: ReactNode, permissions: Permissions = { ...adminPermissions, audit: 'read' }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <PermissionsContext value={permissions}>
        <ThemeProvider>{ui}</ThemeProvider>
      </PermissionsContext>
    </QueryClientProvider>,
  );
}

type Route = (body: unknown) => { status: number; body?: unknown };

/**
 * Replaces fetch with a fake server that answers "METHOD /path" from routes
 * and records the JSON body of every request.
 */
export function fakeServer(routes: Record<string, Route>) {
  const requests: { route: string; body: unknown }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn((path: string, init?: RequestInit) => {
      const route = `${init?.method ?? 'GET'} ${path}`;
      const body = typeof init?.body === 'string' ? parseBody(init.body) : undefined;
      requests.push({ route, body });
      const handler = routes[route];
      if (!handler) {
        return Promise.resolve(new Response(null, { status: 404 }));
      }
      const reply = handler(body);
      const payload = reply.body === undefined ? null : JSON.stringify(reply.body);
      return Promise.resolve(new Response(payload, { status: reply.status }));
    }),
  );
  return requests;
}

/** jsdom has no matchMedia; this one reports every query as matching or not. */
export function stubMatchMedia(matches: boolean) {
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches,
    media: query,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
  }));
}

/** A stream the test pushes updates into by hand. */
export function fakeStream() {
  const listeners = new Map<string, (data: unknown) => void>();
  const stream: Stream = {
    subscribe(topic, listener) {
      listeners.set(topic, listener);
      return () => listeners.delete(topic);
    },
  };
  return {
    push(topic: string, data: unknown) {
      act(() => {
        listeners.get(topic)?.(data);
      });
    },
    render(ui: ReactNode) {
      return renderWithQuery(<StreamProvider value={stream}>{ui}</StreamProvider>);
    },
  };
}

/** Request bodies are JSON, except file content, which is kept as text. */
function parseBody(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}
