import { isRecord } from '../../lib/api';

export interface Metrics {
  cpu: { percent: number; cores: number[] };
  memory: { total: number; used: number };
  swap: { total: number; used: number };
  load: [number, number, number];
  uptime: number;
  disks: { mount: string; device: string; filesystem: string; total: number; used: number }[];
  diskIO: { read: number; write: number };
  network: { name: string; rx: number; tx: number }[];
  temperatures: { sensor: string; celsius: number }[];
}

const isNumber = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v);

/** A list of records, or an empty list for null (Go encodes empty slices so). */
function records(value: unknown): Record<string, unknown>[] | null {
  if (value === null) {
    return [];
  }
  return Array.isArray(value) && value.every(isRecord) ? value : null;
}

/** Reads a metrics update; anything malformed gives null. */
export function parseMetrics(data: unknown): Metrics | null {
  if (!isRecord(data)) {
    return null;
  }
  const { cpu, memory, swap, load, uptime } = data;
  if (!isRecord(cpu) || !isRecord(memory) || !isRecord(swap) || !Array.isArray(load) || !isNumber(uptime)) {
    return null;
  }
  const cores = cpu.cores === null ? [] : cpu.cores;
  const disks = records(data.disks);
  const network = records(data.network);
  const temperatures = records(data.temperatures);
  const diskIO = data.disk_io;
  if (
    !isNumber(cpu.percent) ||
    !Array.isArray(cores) ||
    !cores.every(isNumber) ||
    !isNumber(memory.total) ||
    !isNumber(memory.used) ||
    !isNumber(swap.total) ||
    !isNumber(swap.used) ||
    load.length !== 3 ||
    !load.every(isNumber) ||
    !isRecord(diskIO) ||
    !isNumber(diskIO.read) ||
    !isNumber(diskIO.write) ||
    !disks ||
    !network ||
    !temperatures
  ) {
    return null;
  }
  // The length is checked above; the defaults only satisfy the type checker.
  const [load1 = 0, load5 = 0, load15 = 0] = load;
  return {
    cpu: { percent: cpu.percent, cores },
    memory: { total: memory.total, used: memory.used },
    swap: { total: swap.total, used: swap.used },
    load: [load1, load5, load15],
    uptime,
    disks: disks.flatMap((d) =>
      typeof d.mount === 'string' && typeof d.device === 'string' && typeof d.filesystem === 'string' && isNumber(d.total) && isNumber(d.used)
        ? [{ mount: d.mount, device: d.device, filesystem: d.filesystem, total: d.total, used: d.used }]
        : [],
    ),
    diskIO: { read: diskIO.read, write: diskIO.write },
    network: network.flatMap((n) =>
      typeof n.name === 'string' && isNumber(n.rx) && isNumber(n.tx) ? [{ name: n.name, rx: n.rx, tx: n.tx }] : [],
    ),
    temperatures: temperatures.flatMap((t) =>
      typeof t.sensor === 'string' && isNumber(t.celsius) ? [{ sensor: t.sensor, celsius: t.celsius }] : [],
    ),
  };
}
