import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { Docker } from './Docker';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const web = {
  id: 'abc123',
  name: 'web',
  image: 'nginx:1.27',
  state: 'running',
  status: 'Up 2 hours',
  created: '2026-12-13T08:00:00Z',
  ports: [{ ip: '0.0.0.0', private: 80, public: 8080, type: 'tcp' }],
  project: 'site',
};

function server() {
  return fakeServer({
    'GET /api/docker': () => ({ status: 200, body: { available: true, version: '29.1.0' } }),
    'GET /api/docker/containers': () => ({ status: 200, body: [web] }),
    'GET /api/docker/containers/abc123/logs?tail=300': () => ({ status: 200, body: { logs: 'GET / 200\n' } }),
    'GET /api/docker/containers/abc123/stats': () => ({
      status: 200,
      body: { cpu_percent: 2.5, memory: 52428800, memory_limit: 0, net_rx: 1024, net_tx: 2048 },
    }),
    'POST /api/docker/containers/web/restart': () => ({ status: 202, body: { job: 'j1' } }),
    'POST /api/docker/containers/web/stop': () => ({ status: 202, body: { job: 'j2' } }),
  });
}

const props = { state: undefined, onStateChange: vi.fn(), setUnsaved: vi.fn() };

describe('Docker', () => {
  it('lists containers and acts on them', async () => {
    const requests = server();
    const openWindow = vi.fn();
    renderWithQuery(<Docker {...props} openWindow={openWindow} />);

    fireEvent.click(await screen.findByRole('button', { name: 'web' }));
    const detail = screen.getByRole('region', { name: 'Container web' });
    expect(await within(detail).findByText(/GET \/ 200/)).toBeDefined();
    expect(await within(detail).findByText('2.5%')).toBeDefined();
    expect(screen.getByText('8080→80')).toBeDefined();

    fireEvent.click(within(detail).getByRole('button', { name: 'Restart' }));
    await waitFor(() => {
      expect(openWindow).toHaveBeenCalledWith('jobs');
    });

    // Stopping asks first.
    fireEvent.click(within(detail).getByRole('button', { name: 'Stop' }));
    expect(requests.map((r) => r.route)).not.toContain('POST /api/docker/containers/web/stop');
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    await waitFor(() => {
      expect(requests.map((r) => r.route)).toContain('POST /api/docker/containers/web/stop');
    });
  });

  it('offers to install Docker when it is not running', async () => {
    fakeServer({
      'GET /api/docker': () => ({ status: 200, body: { available: false, version: '' } }),
      'POST /api/docker/install': () => ({ status: 202, body: { job: 'j3' } }),
    });
    const openWindow = vi.fn();
    renderWithQuery(<Docker {...props} openWindow={openWindow} />);
    fireEvent.click(await screen.findByRole('button', { name: 'Install Docker' }));
    await waitFor(() => {
      expect(openWindow).toHaveBeenCalledWith('jobs');
    });
  });

  it('shows a viewer no controls', async () => {
    server();
    renderWithQuery(<Docker {...props} openWindow={vi.fn()} />, { docker: 'read' });
    fireEvent.click(await screen.findByRole('button', { name: 'web' }));
    expect(screen.queryByRole('button', { name: 'Restart' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Shell' })).toBeNull();
  });
});
