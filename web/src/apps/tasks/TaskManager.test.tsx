import { cleanup, fireEvent, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, fakeStream } from '../../test/render';
import { TaskManager } from './TaskManager';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const waitOptions = { timeout: 5000 };

function proc(pid: number, ppid: number, name: string, cpu: number, rss = 1024) {
  return { pid, ppid, uid: 0, user: 'root', name, command: `/usr/sbin/${name}`, state: 'S', cpu, rss, memory: 1, nice: 0, started: '2026-12-12T08:00:00Z' };
}

const list = [proc(1, 0, 'systemd', 0.1), proc(812, 1, 'nginx', 4), proc(813, 812, 'nginx-worker', 12), proc(90, 1, 'sshd', 0)];

function names() {
  return within(screen.getByRole('table', { name: 'Processes' }))
    .getAllByRole('row')
    .slice(1)
    .map((row) => row.querySelector('td')?.textContent);
}

function setup() {
  const stream = fakeStream();
  stream.render(<TaskManager />);
  expect(screen.getByText('Reading the process list.')).toBeDefined();
  stream.push('processes', list);
  return stream;
}

describe('TaskManager', () => {
  it('lists processes by CPU use, highest first', () => {
    setup();
    expect(names()).toEqual(['nginx-worker', 'nginx', 'systemd', 'sshd']);
  });

  it('sorts by a column and filters', () => {
    setup();
    fireEvent.click(screen.getByRole('button', { name: 'Name' }));
    expect(names()).toEqual(['nginx', 'nginx-worker', 'sshd', 'systemd']);

    fireEvent.change(screen.getByLabelText('Filter processes'), { target: { value: 'ssh' } });
    expect(names()).toEqual(['sshd']);
  });

  it('shows the process tree', () => {
    setup();
    fireEvent.click(screen.getByRole('button', { name: 'Tree' }));
    expect(names()).toEqual(['systemd', 'nginx', 'nginx-worker', 'sshd']);
  });

  it('ends a process after asking', async () => {
    const requests = fakeServer({ 'POST /api/processes/812/signal': () => ({ status: 204 }) });
    setup();
    const end = screen.getByRole('button', { name: 'End' });
    expect((end as HTMLButtonElement).disabled).toBe(true);

    fireEvent.click(screen.getByText('nginx'));
    fireEvent.click(end);
    const dialog = screen.getByRole('alertdialog', { name: 'End nginx (PID 812)?' });
    fireEvent.click(within(dialog).getByRole('button', { name: 'End' }));

    await vi.waitFor(() => {
      expect(screen.queryByRole('alertdialog')).toBeNull();
    }, waitOptions);
    expect(requests).toContainEqual({ route: 'POST /api/processes/812/signal', body: { signal: 'TERM' } });
  });

  it('shows why the server refused', async () => {
    fakeServer({
      'POST /api/processes/1/signal': () => ({
        status: 403,
        body: { error: { code: 'protected', message: 'This process cannot be changed from the panel.' } },
      }),
    });
    setup();
    fireEvent.click(screen.getByText('systemd'));
    fireEvent.click(screen.getByRole('button', { name: 'Kill' }));
    fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Kill' }));

    expect(await screen.findByText('This process cannot be changed from the panel.')).toBeDefined();
  });

  it('changes the priority', async () => {
    const requests = fakeServer({ 'POST /api/processes/90/nice': () => ({ status: 204 }) });
    setup();
    fireEvent.click(screen.getByText('sshd'));
    fireEvent.click(screen.getByRole('button', { name: 'Priority' }));
    fireEvent.change(screen.getByLabelText('Niceness'), { target: { value: '10' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    await vi.waitFor(() => {
      expect(requests).toContainEqual({ route: 'POST /api/processes/90/nice', body: { nice: 10 } });
    }, waitOptions);
  });
});
