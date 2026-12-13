import { ApiError, isRecord, request } from '../../lib/api';

export type TargetKind = 'local' | 's3' | 'sftp';
export type Schedule = 'manual' | 'hourly' | 'daily' | 'weekly';

export interface Target {
  kind: TargetKind;
  path: string;
  endpoint: string;
  bucket: string;
  access_key: string;
  secret_key?: string;
  host: string;
  port: number;
  user: string;
}

export interface Plan {
  name: string;
  paths: string[];
  databases: boolean;
  target: Target;
  schedule: Schedule;
  at: string;
  weekday: number;
  keepDaily: number;
  keepWeekly: number;
  keepMonthly: number;
  lastRunAt: Date | null;
  lastSnapshot: string;
  lastError: string;
  hasSecret: boolean;
  nextRun: Date | null;
}

export interface Snapshot {
  id: string;
  time: Date;
  paths: string[];
  size: number;
}

function malformed(): ApiError {
  return new ApiError(200, 'unexpected_response', 'The server sent a response this page does not understand.');
}

function str(value: unknown): string {
  if (typeof value !== 'string') {
    throw malformed();
  }
  return value;
}

function num(value: unknown): number {
  if (typeof value !== 'number') {
    throw malformed();
  }
  return value;
}

function date(value: unknown): Date | null {
  if (typeof value !== 'string') {
    return null;
  }
  const d = new Date(value);
  return d.getUTCFullYear() > 1970 ? d : null;
}

function strings(value: unknown): string[] {
  if (!Array.isArray(value)) {
    throw malformed();
  }
  return value.map(str);
}

function target(v: unknown): Target {
  if (!isRecord(v)) {
    throw malformed();
  }
  return {
    kind: str(v.kind) as TargetKind,
    path: str(v.path),
    endpoint: str(v.endpoint),
    bucket: str(v.bucket),
    access_key: str(v.access_key),
    host: str(v.host),
    port: num(v.port),
    user: str(v.user),
  };
}

export async function fetchPlans(): Promise<{ restic: string; plans: Plan[] }> {
  const body = await request('GET', '/api/backups');
  if (!isRecord(body) || !Array.isArray(body.plans)) {
    throw malformed();
  }
  return {
    restic: str(body.restic),
    plans: body.plans.map((v: unknown) => {
      if (!isRecord(v)) {
        throw malformed();
      }
      return {
        name: str(v.name),
        paths: strings(v.paths),
        databases: v.databases === true,
        target: target(v.target),
        schedule: str(v.schedule) as Schedule,
        at: str(v.at),
        weekday: num(v.weekday),
        keepDaily: num(v.keep_daily),
        keepWeekly: num(v.keep_weekly),
        keepMonthly: num(v.keep_monthly),
        lastRunAt: date(v.last_run_at),
        lastSnapshot: str(v.last_snapshot),
        lastError: str(v.last_error),
        hasSecret: v.has_secret === true,
        nextRun: date(v.next_run),
      };
    }),
  };
}

export interface PlanInput {
  name: string;
  paths: string[];
  databases: boolean;
  target: Target;
  schedule: Schedule;
  at: string;
  weekday: number;
  keep_daily: number;
  keep_weekly: number;
  keep_monthly: number;
}

/** Saves a plan; creating returns the repository password, shown once. */
export async function savePlan(plan: PlanInput, create: boolean): Promise<string> {
  const body = create
    ? await request('POST', '/api/backups', plan)
    : await request('PUT', `/api/backups/${encodeURIComponent(plan.name)}`, plan);
  return isRecord(body) && typeof body.password === 'string' ? body.password : '';
}

export async function deletePlan(name: string): Promise<void> {
  await request('DELETE', `/api/backups/${encodeURIComponent(name)}`);
}

function jobOf(body: unknown): string {
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.job);
}

export async function runPlan(name: string): Promise<string> {
  return jobOf(await request('POST', `/api/backups/${encodeURIComponent(name)}/run`));
}

export async function installRestic(): Promise<string> {
  return jobOf(await request('POST', '/api/backups/install'));
}

export async function fetchSnapshots(name: string): Promise<Snapshot[]> {
  const body = await request('GET', `/api/backups/${encodeURIComponent(name)}/snapshots`);
  if (!Array.isArray(body)) {
    throw malformed();
  }
  return body.map((v: unknown) => {
    if (!isRecord(v)) {
      throw malformed();
    }
    return { id: str(v.id), time: new Date(str(v.time)), paths: strings(v.paths), size: num(v.size) };
  });
}

export async function restoreSnapshot(name: string, snapshot: string, path: string): Promise<string> {
  return jobOf(await request('POST', `/api/backups/${encodeURIComponent(name)}/restore`, { snapshot, path }));
}

export async function fetchPassword(name: string): Promise<string> {
  const body = await request('POST', `/api/backups/${encodeURIComponent(name)}/password`);
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.password);
}

export async function fetchPublicKey(): Promise<string> {
  const body = await request('GET', '/api/backups/ssh-key');
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.public_key);
}
