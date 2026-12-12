import { cleanup, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { FileManager } from './FileManager';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const waitOptions = { timeout: 5000 };

function entry(name: string, type: 'file' | 'dir', dir = '/home/alice') {
  return { name, path: `${dir}/${name}`, type, size: 2048, mode: 0o644, owner: 'alice', group: 'alice', modified: '2026-12-12T10:00:00Z' };
}

function setup(state: unknown = { path: '/home/alice' }) {
  const requests = fakeServer({
    'GET /api/auth/session': () => ({ status: 200, body: { username: 'admin', linux_user: 'alice', role: 'admin', home: '/home/alice', session_timeout_minutes: 15, session_expires_at: '2026-12-13T10:00:00Z' } }),
    'GET /api/files/list?path=%2Fhome%2Falice': () => ({
      status: 200,
      body: { path: '/home/alice', entries: [entry('site', 'dir'), entry('notes.txt', 'file'), entry('photo.png', 'file')], truncated: false },
    }),
    'GET /api/files/list?path=%2Fhome%2Falice%2Fsite': () => ({ status: 200, body: { path: '/home/alice/site', entries: [], truncated: false } }),
    'GET /api/files/list?path=%2F': () => ({ status: 200, body: { path: '/', entries: [entry('home', 'dir', '')], truncated: false } }),
    'POST /api/files/trash': () => ({ status: 204 }),
    'POST /api/files/mkdir': () => ({ status: 204 }),
  });
  const openWindow = vi.fn();
  renderWithQuery(<FileManager state={state} onStateChange={vi.fn()} openWindow={openWindow} setUnsaved={vi.fn()} />);
  return { requests, openWindow };
}

function table() {
  return screen.findByRole('table', { name: 'Files' });
}

describe('FileManager', () => {
  it('lists the folder and opens subfolders', async () => {
    const { requests } = setup();
    const files = await table();
    expect(within(files).getByText('notes.txt')).toBeDefined();
    expect(within(files).getAllByText('rw-r--r--')).toHaveLength(3);

    fireEvent.doubleClick(within(files).getByText('site'));
    expect(await screen.findByText('This folder is empty. Drop files here to upload them.')).toBeDefined();
    expect(requests.map((r) => r.route)).toContain('GET /api/files/list?path=%2Fhome%2Falice%2Fsite');
  });

  it('goes up to the parent folder', async () => {
    const { requests } = setup({ path: '/home/alice/site' });
    expect(await screen.findByText('This folder is empty. Drop files here to upload them.')).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: 'Parent folder' }));
    expect(within(await table()).getByText('notes.txt')).toBeDefined();
    expect(requests.map((r) => r.route)).toContain('GET /api/files/list?path=%2Fhome%2Falice');
  });

  it('opens text in the editor and media in the viewer', async () => {
    const { openWindow } = setup();
    const files = await table();
    fireEvent.doubleClick(within(files).getByText('notes.txt'));
    fireEvent.doubleClick(within(files).getByText('photo.png'));
    expect(openWindow.mock.calls).toEqual([
      ['editor', { path: '/home/alice/notes.txt' }],
      ['viewer', { path: '/home/alice/photo.png' }],
    ]);
  });

  it('moves the selection to the trash from the context menu', async () => {
    const { requests } = setup();
    const files = await table();
    fireEvent.contextMenu(within(files).getByText('notes.txt'));
    fireEvent.click(screen.getByRole('menuitem', { name: /Move to trash/ }));
    await vi.waitFor(() => {
      expect(requests).toContainEqual({ route: 'POST /api/files/trash', body: { paths: ['/home/alice/notes.txt'] } });
    }, waitOptions);
  });

  it('creates a folder', async () => {
    const { requests } = setup();
    await table();
    fireEvent.click(screen.getByRole('button', { name: 'New folder' }));
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'backups' } });
    fireEvent.click(screen.getByRole('button', { name: 'Create' }));
    await vi.waitFor(() => {
      expect(requests).toContainEqual({ route: 'POST /api/files/mkdir', body: { path: '/home/alice/backups' } });
    }, waitOptions);
  });

  it('starts in the home folder when nothing was saved', async () => {
    setup(undefined);
    const files = await table();
    expect(within(files).getByText('notes.txt')).toBeDefined();
  });
});
