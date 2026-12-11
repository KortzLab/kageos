import { cleanup, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';

import { fakeStream } from '../../test/render';
import { addSample, emptyHistory, HISTORY } from './history';
import { parseMetrics } from './metrics';
import { Monitor } from './Monitor';

afterEach(cleanup);

const GiB = 1024 ** 3;

const update = {
  time: '2026-12-12T10:00:00Z',
  cpu: { percent: 25, cores: [10, 40] },
  memory: { total: 8 * GiB, used: 2 * GiB, available: 6 * GiB },
  swap: { total: 0, used: 0 },
  load: [0.5, 0.25, 0.1],
  uptime: 3 * 86_400 + 4 * 3600,
  disks: [{ mount: '/', device: '/dev/vda1', filesystem: 'ext4', total: 100 * GiB, used: 92 * GiB }],
  disk_io: { read: 2048, write: 0 },
  network: [{ name: 'eth0', rx: 1.5 * 1024 ** 2, tx: 300 * 1024 }],
  temperatures: null,
};

describe('parseMetrics', () => {
  it('reads an update, with null lists as empty', () => {
    const m = parseMetrics(update);
    expect(m?.load).toEqual([0.5, 0.25, 0.1]);
    expect(m?.temperatures).toEqual([]);
  });

  it.each([
    ['not an object', 7],
    ['no cpu', { ...update, cpu: undefined }],
    ['short load', { ...update, load: [1, 2] }],
    ['text memory', { ...update, memory: { total: 'lots', used: 1 } }],
  ])('rejects %s', (_, data) => {
    expect(parseMetrics(data)).toBeNull();
  });
});

describe('addSample', () => {
  it('keeps the most recent five minutes', () => {
    const m = parseMetrics(update);
    if (!m) {
      throw new Error('the update did not parse');
    }
    let history = emptyHistory;
    for (let i = 0; i < HISTORY + 10; i++) {
      history = addSample(history, m);
    }
    expect(history.cpu).toHaveLength(HISTORY);
    expect(history.memory.at(-1)).toBe(25);
    expect(history.rx.at(-1)).toBe(1.5 * 1024 ** 2);
  });
});

describe('Monitor', () => {
  it('shows current figures with their units', () => {
    const stream = fakeStream();
    stream.render(<Monitor />);
    expect(screen.getByText('Collecting metrics.')).toBeDefined();

    stream.push('metrics', update);

    expect(screen.getByText('3 d 4 h')).toBeDefined();
    expect(screen.getByText('0.50, 0.25, 0.10')).toBeDefined();
    expect(within(screen.getByRole('region', { name: 'Memory' })).getByText('2.0 GB of 8.0 GB')).toBeDefined();
    expect(screen.getByText('Received 1.5 MB/s')).toBeDefined();
    expect(screen.getByText('/dev/vda1')).toBeDefined();
    expect(screen.getByText('92%')).toBeDefined();
    expect(screen.queryByText('Temperatures')).toBeNull();
  });
});
