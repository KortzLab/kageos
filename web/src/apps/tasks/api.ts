import { request } from '../../lib/api';

export type SignalName = 'TERM' | 'KILL' | 'HUP';

export async function signalProcess(pid: number, signal: SignalName): Promise<void> {
  await request('POST', `/api/processes/${String(pid)}/signal`, { signal });
}

export async function reniceProcess(pid: number, nice: number): Promise<void> {
  await request('POST', `/api/processes/${String(pid)}/nice`, { nice });
}
