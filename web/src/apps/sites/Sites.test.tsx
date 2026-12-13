import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { Sites } from './Sites';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const props = { state: undefined, onStateChange: vi.fn(), setUnsaved: vi.fn() };

const list = {
  nginx: true,
  sites: [
    { domain: 'app.example.com', kind: 'proxy', target: 'http://127.0.0.1:8080', tls: true, tls_error: '', expires: '2099-03-01T00:00:00Z' },
    { domain: 'blog.example.com', kind: 'static', target: '/var/www/blog', tls: false, tls_error: 'the domain does not point to this server yet', expires: null },
  ],
};

describe('Sites', () => {
  it('lists sites, adds one and requests a certificate', async () => {
    const requests = fakeServer({
      'GET /api/sites': () => ({ status: 200, body: list }),
      'POST /api/sites': (body) =>
        (body as { target: string }).target === '99999'
          ? { status: 422, body: { error: { code: 'invalid_input', message: 'Give a port from 1 to 65535.', field: 'target' } } }
          : { status: 200, body: { ...list.sites[0], domain: 'new.example.com', tls: false } },
      'POST /api/sites/blog.example.com/certificate': () => ({ status: 202, body: { job: 'j1' } }),
    });
    const openWindow = vi.fn();
    renderWithQuery(<Sites {...props} openWindow={openWindow} />);

    expect(await screen.findByText('app.example.com')).toBeDefined();
    expect(screen.getByText(/Certificate, renews before/)).toBeDefined();
    expect(screen.getByText(/does not point to this server yet/)).toBeDefined();

    fireEvent.click(screen.getByRole('button', { name: /Add a site/ }));
    const form = screen.getByRole('form', { name: 'Add a site' });
    fireEvent.change(within(form).getByLabelText('Domain'), { target: { value: 'new.example.com' } });
    fireEvent.change(within(form).getByLabelText('Forward to'), { target: { value: '99999' } });
    fireEvent.click(within(form).getByRole('button', { name: 'Add site' }));
    expect(await within(form).findByText('Give a port from 1 to 65535.')).toBeDefined();
    fireEvent.change(within(form).getByLabelText('Forward to'), { target: { value: '3000' } });
    fireEvent.click(within(form).getByRole('button', { name: 'Add site' }));
    await waitFor(() => {
      expect(screen.queryByRole('form', { name: 'Add a site' })).toBeNull();
    });
    expect(requests).toContainEqual({ route: 'POST /api/sites', body: { domain: 'new.example.com', kind: 'proxy', target: '3000' } });

    fireEvent.click(screen.getByRole('button', { name: 'Get certificate' }));
    expect(screen.getByText(/Subscriber Agreement/)).toBeDefined();
    fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Get certificate' }));
    await waitFor(() => {
      expect(openWindow).toHaveBeenCalledWith('jobs');
    });
  });

  it('offers to install nginx', async () => {
    fakeServer({
      'GET /api/sites': () => ({ status: 200, body: { nginx: false, sites: [] } }),
      'POST /api/sites/install-nginx': () => ({ status: 202, body: { job: 'j2' } }),
    });
    const openWindow = vi.fn();
    renderWithQuery(<Sites {...props} openWindow={openWindow} />);
    fireEvent.click(await screen.findByRole('button', { name: 'Install nginx' }));
    await waitFor(() => {
      expect(openWindow).toHaveBeenCalledWith('jobs');
    });
  });
});
