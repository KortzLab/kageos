import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import type { TerminalLayout } from './panes';
import { TerminalApp } from './TerminalApp';

const fakes = vi.hoisted(() => {
  class FakeTerminal {
    static instances: FakeTerminal[] = [];
    cols = 80;
    rows = 24;
    options: Record<string, unknown> = {};
    written: string[] = [];
    pasted: string[] = [];
    constructor() {
      FakeTerminal.instances.push(this);
    }
    loadAddon = () => undefined;
    open = () => undefined;
    attachCustomKeyEventHandler = () => undefined;
    onData = () => undefined;
    onResize = () => undefined;
    write(data: string | Uint8Array) {
      this.written.push(typeof data === 'string' ? data : new TextDecoder().decode(data));
    }
    paste(text: string) {
      this.pasted.push(text);
    }
    focus = () => undefined;
    clearSelection = () => undefined;
    getSelection() {
      return '';
    }
    dispose = () => undefined;
  }
  class Addon {
    fit = () => undefined;
    findNext() {
      return true;
    }
    findPrevious() {
      return true;
    }
    clearDecorations = () => undefined;
  }
  class FakeSocket {
    static instances: FakeSocket[] = [];
    static readonly OPEN = 1;
    readyState = 0;
    binaryType = 'blob';
    onopen: (() => void) | null = null;
    onmessage: ((event: { data: unknown }) => void) | null = null;
    onclose: ((event: { code: number }) => void) | null = null;
    constructor(readonly url: string) {
      FakeSocket.instances.push(this);
    }
    send = () => undefined;
    close = () => undefined;
  }
  return { FakeTerminal, Addon, FakeSocket };
});

vi.mock('@xterm/xterm', () => ({ Terminal: fakes.FakeTerminal }));
vi.mock('@xterm/addon-fit', () => ({ FitAddon: fakes.Addon }));
vi.mock('@xterm/addon-search', () => ({ SearchAddon: fakes.Addon }));
vi.mock('@xterm/addon-web-links', () => ({ WebLinksAddon: fakes.Addon }));

let nextSession = 0;

beforeEach(() => {
  fakes.FakeTerminal.instances = [];
  fakes.FakeSocket.instances = [];
  nextSession = 0;
  vi.stubGlobal('WebSocket', fakes.FakeSocket);
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = () => undefined;
      disconnect = () => undefined;
    },
  );
  Object.defineProperty(document, 'fonts', { value: { load: () => Promise.resolve([]) }, configurable: true });
});

/** As src/test/setup.ts does for Testing Library queries. */
const waitOptions = { timeout: 5000 };

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function server() {
  return fakeServer({
    'POST /api/terminal/sessions': () => ({ status: 201, body: { id: `s${String(++nextSession)}` } }),
    'DELETE /api/terminal/sessions/s1': () => ({ status: 204 }),
    'GET /api/terminal/snippets': () => ({ status: 200, body: [{ id: 1, name: 'Disk usage', command: 'df -h\n' }] }),
  });
}

describe('TerminalApp', () => {
  it('starts a shell and saves its session with the window', async () => {
    const requests = server();
    const onStateChange = vi.fn();
    renderWithQuery(<TerminalApp state={undefined} onStateChange={onStateChange} openWindow={vi.fn()} setUnsaved={vi.fn()} />);

    await vi.waitFor(() => {
      expect(fakes.FakeSocket.instances).toHaveLength(1);
    }, waitOptions);
    expect(requests).toContainEqual({ route: 'POST /api/terminal/sessions', body: { cols: 80, rows: 24 } });
    expect(fakes.FakeSocket.instances[0]?.url).toMatch(/\/api\/terminal\/sessions\/s1\/attach$/);

    // The window state is saved in an effect after React commits, which
    // can come just after the socket opens.
    await vi.waitFor(() => {
      expect(JSON.stringify(onStateChange.mock.lastCall?.[0])).toContain('"sessionId":"s1"');
    }, waitOptions);

    act(() => {
      fakes.FakeSocket.instances[0]?.onmessage?.({ data: new TextEncoder().encode('$ ').buffer });
    });
    expect(fakes.FakeTerminal.instances[0]?.written).toContain('$ ');
  });

  it('reattaches to the session it had before a reload', async () => {
    const requests = server();
    const state: TerminalLayout = {
      tabs: [{ id: 't1', activePaneId: 'p1', root: { kind: 'leaf', id: 'p1', sessionId: 'kept' } }],
      activeTabId: 't1',
    };
    renderWithQuery(<TerminalApp state={state} onStateChange={vi.fn()} openWindow={vi.fn()} setUnsaved={vi.fn()} />);

    await vi.waitFor(() => {
      expect(fakes.FakeSocket.instances).toHaveLength(1);
    }, waitOptions);
    expect(fakes.FakeSocket.instances[0]?.url).toMatch(/\/sessions\/kept\/attach$/);
    expect(requests.map((r) => r.route)).not.toContain('POST /api/terminal/sessions');
  });

  it('splits the active pane into a second shell', async () => {
    server();
    renderWithQuery(<TerminalApp state={undefined} onStateChange={vi.fn()} openWindow={vi.fn()} setUnsaved={vi.fn()} />);
    await vi.waitFor(() => {
      expect(fakes.FakeSocket.instances).toHaveLength(1);
    }, waitOptions);

    fireEvent.click(screen.getByRole('button', { name: 'Split right' }));
    await vi.waitFor(() => {
      expect(fakes.FakeSocket.instances).toHaveLength(2);
    }, waitOptions);
    expect(fakes.FakeTerminal.instances).toHaveLength(2);
  });

  it('ends the shell when its tab is closed', async () => {
    const requests = server();
    renderWithQuery(<TerminalApp state={undefined} onStateChange={vi.fn()} openWindow={vi.fn()} setUnsaved={vi.fn()} />);
    await vi.waitFor(() => {
      expect(fakes.FakeSocket.instances).toHaveLength(1);
    }, waitOptions);

    fireEvent.click(screen.getByRole('button', { name: 'Close shell 1' }));
    await vi.waitFor(() => {
      expect(requests.map((r) => r.route)).toContain('DELETE /api/terminal/sessions/s1');
    }, waitOptions);
    expect(screen.getByText('No shells are open in this window.')).toBeDefined();
  });

  it('pastes a snippet without running it', async () => {
    server();
    renderWithQuery(<TerminalApp state={undefined} onStateChange={vi.fn()} openWindow={vi.fn()} setUnsaved={vi.fn()} />);
    await vi.waitFor(() => {
      expect(fakes.FakeSocket.instances).toHaveLength(1);
    }, waitOptions);

    fireEvent.click(screen.getByRole('button', { name: 'Snippets' }));
    fireEvent.click(await screen.findByText('Disk usage'));

    expect(fakes.FakeTerminal.instances[0]?.pasted).toEqual(['df -h']);
  });
});
