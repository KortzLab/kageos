import type { Metrics } from './metrics';

/** Five minutes of one-second samples. */
export const HISTORY = 300;

export interface History {
  cpu: number[];
  memory: number[];
  rx: number[];
  tx: number[];
  read: number[];
  write: number[];
}

export const emptyHistory: History = { cpu: [], memory: [], rx: [], tx: [], read: [], write: [] };

function push(values: number[], value: number): number[] {
  const next = values.length >= HISTORY ? values.slice(values.length - HISTORY + 1) : values.slice();
  next.push(value);
  return next;
}

/** Adds a sample to the history, keeping the last HISTORY values. */
export function addSample(history: History, m: Metrics): History {
  return {
    cpu: push(history.cpu, m.cpu.percent),
    memory: push(history.memory, m.memory.total > 0 ? (m.memory.used / m.memory.total) * 100 : 0),
    rx: push(history.rx, m.network.reduce((sum, n) => sum + n.rx, 0)),
    tx: push(history.tx, m.network.reduce((sum, n) => sum + n.tx, 0)),
    read: push(history.read, m.diskIO.read),
    write: push(history.write, m.diskIO.write),
  };
}
