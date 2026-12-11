import { cleanup, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery, stubMatchMedia } from '../test/render';
import { Desktop } from './Desktop';
import { layoutKey } from './layout';

beforeEach(() => {
  localStorage.clear();
  stubMatchMedia(false);
  fakeServer({
    'GET /api/health': () => ({ status: 200, body: { status: 'ok' } }),
    'GET /api/auth/session': () => ({ status: 200, body: { username: 'admin', linux_user: 'alice', role: 'admin' } }),
    'GET /api/auth/sessions': () => ({ status: 200, body: [] }),
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function openSettings() {
  fireEvent.doubleClick(screen.getByRole('button', { name: 'Settings' }));
  return screen.getByRole('region', { name: 'Settings' });
}

function taskbarButton() {
  return within(screen.getByRole('navigation', { name: 'Open windows' })).getByRole('button', { name: 'Settings' });
}

describe('Desktop', () => {
  it('opens an app in a window with a taskbar button', () => {
    renderWithQuery(<Desktop username="admin" />);
    const win = openSettings();

    expect(within(win).getByRole('heading', { name: 'Account' })).toBeDefined();
    expect(taskbarButton().getAttribute('aria-pressed')).toBe('true');
  });

  it('minimises and restores a window from the taskbar', () => {
    renderWithQuery(<Desktop username="admin" />);
    const win = openSettings();

    fireEvent.click(taskbarButton());
    expect(win.hidden).toBe(true);
    fireEvent.click(taskbarButton());
    expect(win.hidden).toBe(false);
  });

  it('closes the focused window with Alt+Shift+W', () => {
    renderWithQuery(<Desktop username="admin" />);
    openSettings();

    fireEvent.keyDown(window, { code: 'KeyW', altKey: true, shiftKey: true });
    expect(screen.queryByRole('region', { name: 'Settings' })).toBeNull();
  });

  it('maximises from the title bar', () => {
    renderWithQuery(<Desktop username="admin" />);
    const win = openSettings();

    fireEvent.click(within(win).getByRole('button', { name: 'Maximise' }));
    expect(win.dataset.placement).toBe('maximized');
    expect(within(win).getByRole('button', { name: 'Restore' })).toBeDefined();
  });

  it('opens apps from the command palette', () => {
    renderWithQuery(<Desktop username="admin" />);

    fireEvent.keyDown(window, { code: 'KeyK', ctrlKey: true });
    const input = screen.getByRole('combobox', { name: 'Search commands' });
    fireEvent.change(input, { target: { value: 'open set' } });
    fireEvent.keyDown(input, { key: 'Enter' });

    expect(screen.getByRole('region', { name: 'Settings' })).toBeDefined();
    expect(screen.queryByRole('dialog', { name: 'Command palette' })).toBeNull();
  });

  it('restores the windows of the previous visit', () => {
    localStorage.setItem(
      layoutKey('admin'),
      JSON.stringify({
        version: 1,
        windows: [{ appId: 'settings', rect: { x: 40, y: 30, width: 600, height: 400 }, placement: 'normal', minimized: false }],
      }),
    );
    renderWithQuery(<Desktop username="admin" />);

    const win = screen.getByRole('region', { name: 'Settings' });
    expect(win.style.left).toBe('40px');
    expect(win.style.width).toBe('600px');
  });

  it('saves the layout straight away when the page is closed', () => {
    renderWithQuery(<Desktop username="admin" />);
    openSettings();

    window.dispatchEvent(new Event('pagehide'));
    expect(localStorage.getItem(layoutKey('admin'))).toContain('"appId":"settings"');
  });

  it('shows the launcher on a narrow screen', () => {
    stubMatchMedia(true);
    renderWithQuery(<Desktop username="admin" />);

    fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
    expect(screen.getByRole('heading', { name: 'Settings' })).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: 'Back to apps' }));
    expect(screen.getByRole('list', { name: 'Apps' })).toBeDefined();
  });
});
