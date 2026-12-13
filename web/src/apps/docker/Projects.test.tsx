import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { Apps, Projects } from './Projects';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const wordpress = {
  id: 'wordpress',
  name: 'WordPress',
  description: 'Websites and blogs.',
  website: 'https://wordpress.org',
  category: 'Websites',
  compose: 'apps/wordpress/compose.yaml',
  port: { variable: 'PORT', default: 8080, label: 'Web port' },
  variables: [{ name: 'DB_PASSWORD', label: 'Database password', generate: 'password' }],
  notes: 'Open the web port.',
};

describe('Projects', () => {
  it('edits a project and shows the warnings about it', async () => {
    const requests = fakeServer({
      'GET /api/compose/projects': () => ({ status: 200, body: [{ name: 'site', managed: true, containers: [] }, { name: 'other', managed: false, containers: [] }] }),
      'GET /api/compose/projects/site': () => ({
        status: 200,
        body: { name: 'site', yaml: 'services:\n  web:\n    image: nginx\n', env: 'PORT=8080\n', warnings: [] },
      }),
      'PUT /api/compose/projects/site': () => ({ status: 200, body: { warnings: ['web runs privileged, with full access to the server'] } }),
      'POST /api/compose/projects/site/up': () => ({ status: 202, body: { job: 'j1' } }),
    });
    const runJob = vi.fn(async (start: () => Promise<string>) => {
      await start();
    });
    renderWithQuery(<Projects canChange runJob={runJob} confirm={vi.fn()} />);

    fireEvent.click(await screen.findByText('site'));
    const form = await screen.findByRole('form', { name: 'Project site' });
    const yaml = await within(form).findByLabelText('compose.yaml');
    fireEvent.change(yaml, { target: { value: 'services:\n  web:\n    image: nginx\n    privileged: true\n' } });
    fireEvent.click(within(form).getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('web runs privileged, with full access to the server')).toBeDefined();
    expect(requests).toContainEqual({
      route: 'PUT /api/compose/projects/site',
      body: { yaml: 'services:\n  web:\n    image: nginx\n    privileged: true\n', env: 'PORT=8080\n' },
    });

    fireEvent.click(within(form).getByRole('button', { name: 'Start' }));
    await waitFor(() => {
      expect(requests.map((r) => r.route)).toContain('POST /api/compose/projects/site/up');
    });

    // A project started elsewhere is only shown.
    fireEvent.click(screen.getByText('other'));
    expect(screen.getByText(/started outside KageOS/, { selector: 'p' })).toBeDefined();
  });
});

describe('Apps', () => {
  it('shows an app with its Compose file and installs it', async () => {
    const requests = fakeServer({
      'GET /api/catalogue': () => ({ status: 200, body: [wordpress] }),
      'GET /api/catalogue/wordpress': () => ({ status: 200, body: { app: wordpress, yaml: 'services:\n  wordpress:\n    image: wordpress:7.2-apache\n' } }),
      'POST /api/catalogue/wordpress/install': () => ({ status: 202, body: { job: 'j2' } }),
    });
    const runJob = vi.fn(async (start: () => Promise<string>) => {
      await start();
    });
    renderWithQuery(<Apps canChange runJob={runJob} />);

    fireEvent.click(await screen.findByText('WordPress'));
    const form = screen.getByRole('form', { name: 'Install WordPress' });
    expect(await within(form).findByDisplayValue(/wordpress:7.2-apache/)).toBeDefined();
    fireEvent.change(within(form).getByLabelText('Web port'), { target: { value: '9000' } });
    fireEvent.click(within(form).getByRole('button', { name: 'Install WordPress' }));
    await waitFor(() => {
      expect(requests).toContainEqual({
        route: 'POST /api/catalogue/wordpress/install',
        body: { name: 'wordpress', port: 9000, values: { DB_PASSWORD: '' } },
      });
    });
  });
});
