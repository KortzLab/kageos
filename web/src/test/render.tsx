import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render } from '@testing-library/react';
import type { ReactNode } from 'react';
import { vi } from 'vitest';

import { ThemeProvider } from '../lib/ThemeProvider';

/** Renders with a fresh query client that does not retry, as each test needs. */
export function renderWithQuery(ui: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <ThemeProvider>{ui}</ThemeProvider>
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
      const body: unknown = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined;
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
