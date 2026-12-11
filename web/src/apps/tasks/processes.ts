import { isRecord } from '../../lib/api';

export interface Process {
  pid: number;
  ppid: number;
  user: string;
  name: string;
  command: string;
  state: string;
  cpu: number;
  rss: number;
  memory: number;
  nice: number;
}

function toProcess(value: unknown): Process | null {
  if (!isRecord(value)) {
    return null;
  }
  const { pid, ppid, user, name, command, state, cpu, rss, memory, nice } = value;
  const numbers = [pid, ppid, cpu, rss, memory, nice];
  if (
    !numbers.every((n) => typeof n === 'number' && Number.isFinite(n)) ||
    typeof user !== 'string' ||
    typeof name !== 'string' ||
    typeof command !== 'string' ||
    typeof state !== 'string'
  ) {
    return null;
  }
  return {
    pid: Number(pid),
    ppid: Number(ppid),
    user,
    name,
    command,
    state,
    cpu: Number(cpu),
    rss: Number(rss),
    memory: Number(memory),
    nice: Number(nice),
  };
}

/** Reads a process list update; malformed entries are left out. */
export function parseProcesses(data: unknown): Process[] | null {
  if (!Array.isArray(data)) {
    return null;
  }
  return data.flatMap((item: unknown) => {
    const p = toProcess(item);
    return p ? [p] : [];
  });
}

/** Keeps processes whose name, command, user or PID contains the query. */
export function filterProcesses(list: Process[], query: string): Process[] {
  const q = query.trim().toLowerCase();
  if (!q) {
    return list;
  }
  return list.filter(
    (p) => p.name.toLowerCase().includes(q) || p.command.toLowerCase().includes(q) || p.user.toLowerCase().includes(q) || String(p.pid) === q,
  );
}

export type SortKey = 'name' | 'pid' | 'user' | 'cpu' | 'memory' | 'nice';

export interface Sort {
  key: SortKey;
  descending: boolean;
}

export function compareProcesses(sort: Sort): (a: Process, b: Process) => number {
  return (a, b) => {
    const order =
      sort.key === 'name' || sort.key === 'user'
        ? a[sort.key].localeCompare(b[sort.key])
        : sort.key === 'memory'
          ? a.rss - b.rss
          : a[sort.key] - b[sort.key];
    // Ties fall back to PID, so rows do not swap places between updates.
    return (sort.descending ? -order : order) || a.pid - b.pid;
  };
}

export interface Row {
  process: Process;
  depth: number;
}

/**
 * Orders processes as a tree, each followed by its children, siblings
 * sorted as given. A process whose parent is not in the list is a root, so
 * a filtered list still shows every match.
 */
export function processTree(list: Process[], sort: Sort): Row[] {
  const pids = new Set(list.map((p) => p.pid));
  const children = new Map<number, Process[]>();
  const roots: Process[] = [];
  for (const p of list) {
    if (p.ppid !== p.pid && pids.has(p.ppid)) {
      const siblings = children.get(p.ppid) ?? [];
      siblings.push(p);
      children.set(p.ppid, siblings);
    } else {
      roots.push(p);
    }
  }
  const compare = compareProcesses(sort);
  const rows: Row[] = [];
  const shown = new Set<number>();
  const visit = (p: Process, depth: number) => {
    if (shown.has(p.pid)) {
      return;
    }
    shown.add(p.pid);
    rows.push({ process: p, depth });
    for (const child of (children.get(p.pid) ?? []).sort(compare)) {
      visit(child, depth + 1);
    }
  };
  for (const root of roots.sort(compare)) {
    visit(root, 0);
  }
  // Processes that name each other as parent, which a reused PID can
  // cause, have no root; show them at the top level rather than lose them.
  for (const p of list.filter((q) => !shown.has(q.pid)).sort(compare)) {
    visit(p, 0);
  }
  return rows;
}
