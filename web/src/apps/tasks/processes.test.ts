import { describe, expect, it } from 'vitest';

import { compareProcesses, filterProcesses, parseProcesses, processTree, type Process } from './processes';

function proc(pid: number, ppid: number, name: string, extra: Partial<Process> = {}): Process {
  return { pid, ppid, user: 'root', name, command: name, state: 'S', cpu: 0, rss: 0, memory: 0, nice: 0, ...extra };
}

describe('parseProcesses', () => {
  it('keeps valid entries and drops the rest', () => {
    const good = proc(7, 1, 'sshd');
    expect(parseProcesses([good, { ...good, pid: 'seven' }, null, { ...good, cpu: Infinity }])).toEqual([good]);
    expect(parseProcesses({})).toBeNull();
  });
});

describe('filterProcesses', () => {
  const list = [proc(1, 0, 'systemd'), proc(812, 1, 'nginx', { user: 'www-data', command: 'nginx: master process' }), proc(90, 1, 'sshd')];

  it.each([
    ['', [1, 812, 90]],
    ['NGINX', [812]],
    ['www', [812]],
    ['master', [812]],
    ['90', [90]],
    ['9', []],
  ])('"%s" keeps %o', (query, pids) => {
    expect(filterProcesses(list, query).map((p) => p.pid)).toEqual(pids);
  });
});

describe('compareProcesses', () => {
  it('sorts by the chosen column, then by PID', () => {
    const list = [proc(3, 1, 'b', { cpu: 5 }), proc(2, 1, 'a', { cpu: 5 }), proc(1, 0, 'c', { cpu: 9 })];
    expect(list.toSorted(compareProcesses({ key: 'cpu', descending: true })).map((p) => p.pid)).toEqual([1, 2, 3]);
    expect(list.toSorted(compareProcesses({ key: 'name', descending: false })).map((p) => p.name)).toEqual(['a', 'b', 'c']);
  });

  it('sorts memory by resident bytes', () => {
    const list = [proc(1, 0, 'a', { rss: 10 }), proc(2, 0, 'b', { rss: 30 })];
    expect(list.toSorted(compareProcesses({ key: 'memory', descending: true }))[0]?.pid).toBe(2);
  });
});

describe('processTree', () => {
  it('places children under their parents', () => {
    const list = [proc(1, 0, 'systemd'), proc(812, 1, 'nginx'), proc(813, 812, 'nginx worker'), proc(90, 1, 'sshd')];
    const rows = processTree(list, { key: 'pid', descending: false });
    expect(rows.map((r) => [r.process.pid, r.depth])).toEqual([
      [1, 0],
      [90, 1],
      [812, 1],
      [813, 2],
    ]);
  });

  it('makes processes whose parent is missing into roots', () => {
    const rows = processTree([proc(813, 812, 'worker'), proc(5, 2, 'kthread')], { key: 'pid', descending: false });
    expect(rows.map((r) => [r.process.pid, r.depth])).toEqual([
      [5, 0],
      [813, 0],
    ]);
  });

  it('shows processes that name each other as parent', () => {
    const rows = processTree([proc(10, 11, 'a'), proc(11, 10, 'b')], { key: 'pid', descending: false });
    expect(rows.map((r) => r.process.pid).sort()).toEqual([10, 11]);
  });

  it('survives a process listed as its own parent', () => {
    expect(processTree([proc(1, 1, 'odd')], { key: 'pid', descending: false })).toHaveLength(1);
  });
});
