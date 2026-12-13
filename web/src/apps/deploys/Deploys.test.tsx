import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { Deploys } from './Deploys';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const props = { state: undefined, onStateChange: vi.fn(), setUnsaved: vi.fn() };
const shop = {
  name: 'shop',
  repo: 'https://github.com/owner/shop.git',
  branch: 'main',
  runtime: 'node',
  build: 'npm ci',
  start: 'exec npm start',
  port: 3000,
  run_user: 'alice',
  env: 'NODE_ENV=production\n',
  has_token: false,
  last_deploy_at: '2026-12-13T10:00:00Z',
  last_commit: 'b785ced',
  last_error: 'the build failed: exit status 1',
  state: 'active',
};

describe('Deploys', () => {
  it('shows apps and adds one, showing its webhook once', async () => {
    const requests = fakeServer({
      'GET /api/apps': () => ({ status: 200, body: { apps: [shop], linux_users: ['root', 'alice'] } }),
      'GET /api/apps/shop/log': () => ({ status: 200, body: { log: 'listening on 3000\n' } }),
      'POST /api/apps': () => ({ status: 200, body: { webhook_secret: 'a'.repeat(64) } }),
      'POST /api/apps/shop/stop': () => ({ status: 204 }),
    });
    renderWithQuery(<Deploys {...props} openWindow={vi.fn()} />);

    fireEvent.click(await screen.findByText('shop'));
    const detail = screen.getByRole('region', { name: 'App shop' });
    expect(within(detail).getByText(/commit b785ced/)).toBeDefined();
    expect(within(detail).getByText(/The last deploy failed/)).toBeDefined();
    expect(await within(detail).findByText(/listening on 3000/)).toBeDefined();

    // Stopping asks first.
    fireEvent.click(within(detail).getByRole('button', { name: 'Stop' }));
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    await waitFor(() => {
      expect(requests.map((r) => r.route)).toContain('POST /api/apps/shop/stop');
    });

    fireEvent.click(screen.getByRole('button', { name: /Add an app/ }));
    const form = screen.getByRole('form', { name: 'Add an app' });
    fireEvent.change(within(form).getByLabelText('Runtime'), { target: { value: 'python' } });
    expect(within(form).getByLabelText<HTMLInputElement>('Start command').value).toBe('exec .venv/bin/python app.py');
    fireEvent.change(within(form).getByLabelText('Name'), { target: { value: 'api' } });
    fireEvent.change(within(form).getByLabelText('Repository'), { target: { value: 'https://github.com/owner/api.git' } });
    fireEvent.click(within(form).getByRole('button', { name: 'Add app' }));

    const webhook = await screen.findByRole('region', { name: 'Webhook' });
    expect(within(webhook).getByText(`${window.location.origin}/api/hooks/apps/api`)).toBeDefined();
    expect(within(webhook).getByText('a'.repeat(64))).toBeDefined();
    const sent = requests.find((r) => r.route === 'POST /api/apps')?.body as Record<string, unknown>;
    expect(sent).toMatchObject({ name: 'api', runtime: 'python', run_user: 'alice', port: 3000, branch: 'main' });
  });

  it('hides editing from accounts without terminal access', async () => {
    fakeServer({ 'GET /api/apps': () => ({ status: 200, body: { apps: [shop], linux_users: [] } }), 'GET /api/apps/shop/log': () => ({ status: 200, body: { log: '' } }) });
    renderWithQuery(<Deploys {...props} openWindow={vi.fn()} />, { sites: 'write' });
    fireEvent.click(await screen.findByText('shop'));
    expect(screen.queryByRole('button', { name: /Add an app/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Deploy' })).toBeDefined();
  });
});
