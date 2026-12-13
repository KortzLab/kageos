import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, fakeStream } from '../../test/render';
import { Jobs } from './Jobs';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const zero = '0001-01-01T00:00:00Z';

function job(id: string, overrides: Record<string, unknown> = {}) {
  return {
    id,
    title: 'Install nginx',
    module: 'packages',
    action: 'install',
    target: 'nginx',
    actor: 'admin',
    state: 'running',
    error: '',
    created: new Date().toISOString(),
    started: new Date().toISOString(),
    ended: zero,
    last_line: 'Unpacking nginx',
    ...overrides,
  };
}

describe('Jobs', () => {
  it('lists jobs live and shows the output of the selected one', async () => {
    const requests = fakeServer({
      'GET /api/jobs/a?from=0': () => ({
        status: 200,
        body: { job: job('a'), output: 'Reading package lists\nUnpacking nginx\n', next: 38, dropped: false },
      }),
      'GET /api/jobs/b?from=0': () => ({
        status: 200,
        body: {
          job: job('b', { title: 'Restart ssh.service', state: 'failed', error: 'restart ssh.service failed; see its log' }),
          output: 'Restart ssh.service\n',
          next: 20,
          dropped: false,
        },
      }),
      'POST /api/jobs/a/cancel': () => ({ status: 204 }),
    });
    const stream = fakeStream();
    stream.render(<Jobs />);
    stream.push('jobs', [
      job('a'),
      job('b', { title: 'Restart ssh.service', state: 'failed', error: 'restart ssh.service failed; see its log', ended: new Date().toISOString(), last_line: 'Job for ssh.service failed' }),
    ]);

    const list = screen.getByRole('list', { name: 'Jobs' });
    expect(within(list).getByText('Running')).toBeDefined();
    expect(within(list).getByText('Unpacking nginx')).toBeDefined();
    expect(await screen.findByText(/Reading package lists/)).toBeDefined();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => {
      expect(requests.map((r) => r.route)).toContain('POST /api/jobs/a/cancel');
    });

    fireEvent.click(within(list).getByText('Restart ssh.service'));
    expect(await screen.findByText('restart ssh.service failed; see its log')).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
  });

  it('says when there are no jobs', () => {
    fakeServer({});
    const stream = fakeStream();
    stream.render(<Jobs />);
    stream.push('jobs', []);
    expect(screen.getByText(/No jobs yet/)).toBeDefined();
  });
});
