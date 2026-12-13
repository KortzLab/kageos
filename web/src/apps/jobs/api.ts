import { ApiError, isRecord, request } from '../../lib/api';

export type JobState = 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled';

export interface Job {
  id: string;
  title: string;
  module: string;
  actor: string;
  state: JobState;
  error: string;
  created: Date;
  started: Date | null;
  ended: Date | null;
  lastLine: string;
}

const states: readonly string[] = ['queued', 'running', 'succeeded', 'failed', 'cancelled'];

function malformed(): ApiError {
  return new ApiError(200, 'unexpected_response', 'The server sent a response this page does not understand.');
}

function str(value: unknown): string {
  if (typeof value !== 'string') {
    throw malformed();
  }
  return value;
}

/** Go sends the zero time for "not yet"; that becomes null. */
function time(value: unknown): Date | null {
  const date = new Date(str(value));
  if (Number.isNaN(date.getTime())) {
    throw malformed();
  }
  return date.getUTCFullYear() <= 1 ? null : date;
}

export function parseJob(value: unknown): Job {
  if (!isRecord(value) || !states.includes(str(value.state))) {
    throw malformed();
  }
  return {
    id: str(value.id),
    title: str(value.title),
    module: str(value.module),
    actor: str(value.actor),
    state: value.state as JobState,
    error: str(value.error),
    created: time(value.created) ?? new Date(0),
    started: time(value.started),
    ended: time(value.ended),
    lastLine: str(value.last_line),
  };
}

/** Parses the "jobs" stream topic; null when it is not a list. */
export function parseJobs(data: unknown): Job[] | null {
  return Array.isArray(data) ? data.map(parseJob) : null;
}

export interface JobOutput {
  job: Job;
  output: string;
  next: number;
  dropped: boolean;
}

export async function fetchJobOutput(id: string, from: number): Promise<JobOutput> {
  const body = await request('GET', `/api/jobs/${encodeURIComponent(id)}?from=${String(from)}`);
  if (!isRecord(body) || typeof body.next !== 'number' || typeof body.dropped !== 'boolean') {
    throw malformed();
  }
  return { job: parseJob(body.job), output: str(body.output), next: body.next, dropped: body.dropped };
}

export async function cancelJob(id: string): Promise<void> {
  await request('POST', `/api/jobs/${encodeURIComponent(id)}/cancel`);
}
