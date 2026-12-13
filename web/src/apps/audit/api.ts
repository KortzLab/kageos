import { ApiError, isRecord, request } from '../../lib/api';

export type AuditResult = 'ok' | 'failed' | 'denied';

export interface AuditEntry {
  id: number;
  time: Date;
  actor: string;
  ip: string;
  module: string;
  action: string;
  target: string;
  result: AuditResult;
  detail: string;
  via: string;
}

/** Entries per page. */
export const pageSize = 100;

function malformed(): ApiError {
  return new ApiError(200, 'unexpected_response', 'The server sent a response this page does not understand.');
}

function str(value: unknown): string {
  if (typeof value !== 'string') {
    throw malformed();
  }
  return value;
}

function parseEntry(value: unknown): AuditEntry {
  if (!isRecord(value) || typeof value.id !== 'number') {
    throw malformed();
  }
  const result = str(value.result);
  if (result !== 'ok' && result !== 'failed' && result !== 'denied') {
    throw malformed();
  }
  const time = new Date(str(value.time));
  if (Number.isNaN(time.getTime())) {
    throw malformed();
  }
  return {
    id: value.id,
    time,
    actor: str(value.actor),
    ip: str(value.ip),
    module: str(value.module),
    action: str(value.action),
    target: str(value.target),
    result,
    detail: str(value.detail),
    via: str(value.via),
  };
}

/** Lists entries newest first, optionally of one module and older than an ID. */
export async function fetchAudit(module: string, before?: number): Promise<AuditEntry[]> {
  const params = new URLSearchParams({ limit: String(pageSize) });
  if (module) {
    params.set('module', module);
  }
  if (before) {
    params.set('before', String(before));
  }
  const body = await request('GET', `/api/audit?${params.toString()}`);
  if (!Array.isArray(body)) {
    throw malformed();
  }
  return body.map(parseEntry);
}
