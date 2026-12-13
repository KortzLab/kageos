import { ApiError, isRecord, request } from '../../lib/api';

export type Kind = 'mariadb' | 'postgresql' | 'redis' | 'mongodb';

export const kindNames: Record<Kind, string> = {
  mariadb: 'MariaDB',
  postgresql: 'PostgreSQL',
  redis: 'Redis',
  mongodb: 'MongoDB',
};

export interface Server {
  kind: Kind;
  installed: boolean;
  running: boolean;
  version: string;
  service: string;
  note: string;
}

export interface Database {
  name: string;
  size: number;
}

export interface DatabaseUser {
  name: string;
  databases: string[];
}

export interface QueryResult {
  columns: string[];
  rows: string[][];
  truncated: boolean;
  message: string;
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

function strings(value: unknown): string[] {
  if (!Array.isArray(value)) {
    throw malformed();
  }
  return value.map(str);
}

function isKind(value: unknown): value is Kind {
  return value === 'mariadb' || value === 'postgresql' || value === 'redis' || value === 'mongodb';
}

export async function fetchServers(): Promise<{
  servers: Server[];
  dumps: string[];
}> {
  const body = await request('GET', '/api/databases');
  if (!isRecord(body) || !Array.isArray(body.servers)) {
    throw malformed();
  }
  return {
    dumps: strings(body.dumps),
    servers: body.servers.map((v: unknown) => {
      if (!isRecord(v) || !isKind(v.kind)) {
        throw malformed();
      }
      return {
        kind: v.kind,
        installed: v.installed === true,
        running: v.running === true,
        version: str(v.version),
        service: str(v.service),
        note: str(v.note),
      };
    }),
  };
}

function jobOf(body: unknown): string {
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.job);
}

export async function installServer(kind: Kind): Promise<string> {
  return jobOf(await request('POST', `/api/databases/${kind}/install`));
}

export async function fetchDatabases(kind: Kind): Promise<Database[]> {
  const body = await request('GET', `/api/databases/${kind}/databases`);
  if (!Array.isArray(body)) {
    throw malformed();
  }
  return body.map((v: unknown) => {
    if (!isRecord(v) || typeof v.size !== 'number') {
      throw malformed();
    }
    return { name: str(v.name), size: v.size };
  });
}

export async function createDatabase(kind: Kind, name: string): Promise<void> {
  await request('POST', `/api/databases/${kind}/databases`, { name });
}

export async function dropDatabase(kind: Kind, name: string): Promise<void> {
  await request('DELETE', `/api/databases/${kind}/databases/${encodeURIComponent(name)}`);
}

export async function dumpDatabase(kind: Kind, name: string): Promise<string> {
  return jobOf(await request('POST', `/api/databases/${kind}/databases/${encodeURIComponent(name)}/dump`));
}

export async function fetchUsers(kind: Kind): Promise<DatabaseUser[]> {
  const body = await request('GET', `/api/databases/${kind}/users`);
  if (!Array.isArray(body)) {
    throw malformed();
  }
  return body.map((v: unknown) => {
    if (!isRecord(v)) {
      throw malformed();
    }
    return { name: str(v.name), databases: strings(v.databases) };
  });
}

export async function createUser(kind: Kind, name: string, password: string, databases: string[]): Promise<void> {
  await request('POST', `/api/databases/${kind}/users`, {
    name,
    password,
    databases,
  });
}

export async function setUserPassword(kind: Kind, name: string, password: string): Promise<void> {
  await request('PUT', `/api/databases/${kind}/users/${encodeURIComponent(name)}/password`, { password });
}

export async function dropUser(kind: Kind, name: string): Promise<void> {
  await request('DELETE', `/api/databases/${kind}/users/${encodeURIComponent(name)}`);
}

export async function runQuery(kind: Kind, database: string, sql: string, readOnly: boolean): Promise<QueryResult> {
  const body = await request('POST', `/api/databases/${kind}/query`, {
    database,
    sql,
    read_only: readOnly,
  });
  if (!isRecord(body) || !Array.isArray(body.rows)) {
    throw malformed();
  }
  return {
    columns: strings(body.columns),
    rows: body.rows.map(strings),
    truncated: body.truncated === true,
    message: str(body.message),
  };
}

export function dumpURL(file: string): string {
  return `/api/database-dumps/${encodeURIComponent(file)}`;
}

export async function restoreDump(file: string): Promise<string> {
  return jobOf(await request('POST', `/api/database-dumps/${encodeURIComponent(file)}/restore`));
}

/** A password of 24 letters and digits, from the browser's random source. */
export function generatePassword(): string {
  const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789';
  // Bytes past the last whole multiple of the alphabet are skipped, so
  // every character is equally likely.
  const limit = 256 - (256 % alphabet.length);
  let out = '';
  while (out.length < 24) {
    for (const b of crypto.getRandomValues(new Uint8Array(32))) {
      if (b < limit && out.length < 24) {
        out += alphabet.charAt(b % alphabet.length);
      }
    }
  }
  return out;
}
