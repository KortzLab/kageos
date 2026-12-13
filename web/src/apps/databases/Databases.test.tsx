import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { generatePassword } from './api';
import { Databases } from './Databases';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const props = { state: undefined, onStateChange: vi.fn(), setUnsaved: vi.fn() };
const servers = {
  servers: [
    {
      kind: 'mariadb',
      installed: true,
      running: true,
      version: 'mariadb 11.8',
      service: 'mariadb.service',
      note: '',
    },
    {
      kind: 'postgresql',
      installed: false,
      running: false,
      version: '',
      service: 'postgresql.service',
      note: '',
    },
    {
      kind: 'redis',
      installed: true,
      running: true,
      version: 'redis-cli 8.0',
      service: 'redis-server.service',
      note: '',
    },
    {
      kind: 'mongodb',
      installed: false,
      running: false,
      version: '',
      service: 'mongod.service',
      note: 'MongoDB publishes packages for Debian only.',
    },
  ],
  dumps: ['mariadb-shop-20261213-100000.sql.gz', 'postgresql-x-20261213-100000.sql.gz'],
};

describe('Databases', () => {
  it('manages databases and users, and runs read-only queries', async () => {
    const requests = fakeServer({
      'GET /api/databases': () => ({ status: 200, body: servers }),
      'GET /api/databases/mariadb/databases': () => ({
        status: 200,
        body: [{ name: 'shop', size: 3 << 20 }],
      }),
      'GET /api/databases/mariadb/users': () => ({
        status: 200,
        body: [{ name: 'shop_app', databases: ['shop'] }],
      }),
      'POST /api/databases/mariadb/databases': () => ({ status: 204 }),
      'POST /api/databases/mariadb/users': () => ({ status: 204 }),
      'POST /api/databases/mariadb/query': () => ({
        status: 200,
        body: {
          columns: ['id', 'name'],
          rows: [['1', 'tea']],
          truncated: false,
          message: '',
        },
      }),
    });
    renderWithQuery(<Databases {...props} openWindow={vi.fn()} />);

    const dbs = await screen.findByRole('region', { name: 'Databases' });
    expect(await within(dbs).findByText('shop')).toBeDefined();
    expect(within(dbs).getByText('3.0 MB')).toBeDefined();
    fireEvent.change(within(dbs).getByLabelText('New database'), {
      target: { value: 'blog' },
    });
    fireEvent.click(within(dbs).getByRole('button', { name: 'Create' }));
    await waitFor(() => {
      expect(requests.find((r) => r.route === 'POST /api/databases/mariadb/databases')?.body).toEqual({ name: 'blog' });
    });

    fireEvent.click(screen.getByRole('tab', { name: 'Users' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Add a user' }));
    const form = screen.getByRole('form', { name: 'Add a user' });
    fireEvent.change(within(form).getByLabelText('User name'), {
      target: { value: 'blog_app' },
    });
    fireEvent.click(within(form).getByLabelText('shop'));
    fireEvent.click(within(form).getByRole('button', { name: 'Add user' }));
    const shown = await screen.findByRole('status');
    const sent = requests.find((r) => r.route === 'POST /api/databases/mariadb/users')?.body as { password: string };
    expect(sent).toMatchObject({ name: 'blog_app', databases: ['shop'] });
    expect(within(shown).getByText(sent.password)).toBeDefined();

    fireEvent.click(screen.getByRole('tab', { name: 'Query' }));
    fireEvent.change(await screen.findByLabelText('Statement'), {
      target: { value: 'SELECT id, name FROM items' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Run' }));
    expect(await screen.findByText('tea')).toBeDefined();
    expect(requests.find((r) => r.route === 'POST /api/databases/mariadb/query')?.body).toEqual({
      database: 'shop',
      sql: 'SELECT id, name FROM items',
      read_only: true,
    });

    // Dumps show only this server's.
    fireEvent.click(screen.getByRole('tab', { name: 'Dumps' }));
    expect(screen.getByText('mariadb-shop-20261213-100000.sql.gz')).toBeDefined();
    expect(screen.queryByText('postgresql-x-20261213-100000.sql.gz')).toBeNull();
  });

  it('offers to install servers, and explains where it cannot', async () => {
    const requests = fakeServer({
      'GET /api/databases': () => ({ status: 200, body: servers }),
      'POST /api/databases/postgresql/install': () => ({
        status: 202,
        body: { job: 'j1' },
      }),
    });
    const openWindow = vi.fn();
    renderWithQuery(<Databases {...props} openWindow={openWindow} />);

    fireEvent.click(await screen.findByRole('button', { name: /PostgreSQL/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Install PostgreSQL' }));
    await waitFor(() => {
      expect(openWindow).toHaveBeenCalledWith('jobs');
    });
    expect(requests.map((r) => r.route)).toContain('POST /api/databases/postgresql/install');

    fireEvent.click(screen.getByRole('button', { name: /MongoDB/ }));
    expect(screen.getByText('MongoDB publishes packages for Debian only.')).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Install MongoDB' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /Redis/ }));
    expect(screen.getByText(/redis-cli in the terminal/)).toBeDefined();
  });

  it('keeps statements that change data from accounts without terminal access', async () => {
    fakeServer({
      'GET /api/databases': () => ({ status: 200, body: servers }),
      'GET /api/databases/mariadb/databases': () => ({
        status: 200,
        body: [{ name: 'shop', size: 0 }],
      }),
    });
    renderWithQuery(<Databases {...props} openWindow={vi.fn()} />, {
      databases: 'write',
    });
    fireEvent.click(await screen.findByRole('tab', { name: 'Query' }));
    expect((await screen.findByLabelText<HTMLInputElement>('Read only')).disabled).toBe(true);
  });
});

describe('generatePassword', () => {
  it('makes 24 characters without look-alikes', () => {
    const p = generatePassword();
    expect(p).toMatch(/^[A-HJ-NP-Za-km-z2-9]{24}$/);
    expect(generatePassword()).not.toBe(p);
  });
});
