import { ApiError, isRecord, request } from '../lib/api';
import { isLevel, type Level, type Permissions } from './permissions';

export interface Account {
  username: string;
  linuxUser: string;
  role: string;
  /** The mapped Linux user's home folder; "" if unknown. */
  home: string;
  /** Minutes without activity that end the session. */
  sessionTimeoutMinutes: number;
  /** When the session ends however active it is. */
  sessionExpiresAt: Date;
  /** The account's level in every module. */
  permissions: Permissions;
}

export interface LinuxUser {
  name: string;
  uid: number;
  home: string;
}

export interface Enrolment {
  totpSecret: string;
  totpUrl: string;
  linuxUsers: LinuxUser[];
  /** The server's host name, to show what is being set up. */
  hostname: string;
  /** The idle timeout to preselect, in minutes. */
  sessionTimeoutMinutes: number;
  /** The most a session lasts, in hours. */
  sessionMaxHours: number;
}

function malformed(): ApiError {
  return new ApiError(200, 'unexpected_response', 'The server sent a response this page does not understand.');
}

function record(value: unknown): Record<string, unknown> {
  if (!isRecord(value)) {
    throw malformed();
  }
  return value;
}

function text(value: unknown): string {
  if (typeof value !== 'string') {
    throw malformed();
  }
  return value;
}

function count(value: unknown): number {
  if (typeof value !== 'number' || !Number.isInteger(value)) {
    throw malformed();
  }
  return value;
}

function list(value: unknown): unknown[] {
  if (!Array.isArray(value)) {
    throw malformed();
  }
  return value;
}

export async function fetchSetupComplete(): Promise<boolean> {
  const body = record(await request('GET', '/api/setup'));
  if (typeof body.complete !== 'boolean') {
    throw malformed();
  }
  return body.complete;
}

export async function startSetup(token: string): Promise<Enrolment> {
  const body = record(await request('POST', '/api/setup/start', { token }));
  return {
    totpSecret: text(body.totp_secret),
    totpUrl: text(body.totp_url),
    linuxUsers: list(body.linux_users).map((item) => {
      const user = record(item);
      if (typeof user.uid !== 'number') {
        throw malformed();
      }
      return { name: text(user.name), uid: user.uid, home: text(user.home) };
    }),
    hostname: text(body.hostname),
    sessionTimeoutMinutes: count(body.session_timeout_minutes),
    sessionMaxHours: count(body.session_max_hours),
  };
}

export interface SetupInput {
  token: string;
  username: string;
  password: string;
  linuxUser: string;
  code: string;
  sessionTimeoutMinutes: number;
}

/** Creates the first account and returns its recovery codes. */
export async function completeSetup(input: SetupInput): Promise<string[]> {
  const body = record(
    await request('POST', '/api/setup/complete', {
      token: input.token,
      username: input.username,
      password: input.password,
      linux_user: input.linuxUser,
      code: input.code,
      session_timeout_minutes: input.sessionTimeoutMinutes,
    }),
  );
  return list(body.recovery_codes).map(text);
}

export interface Credentials {
  username: string;
  password: string;
  code: string;
}

export async function login(credentials: Credentials): Promise<void> {
  await request('POST', '/api/auth/login', credentials);
}

/** Returns the signed-in account, or null when there is no valid session. */
export async function fetchSession(): Promise<Account | null> {
  let response: unknown;
  try {
    response = await request('GET', '/api/auth/session');
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) {
      return null;
    }
    throw error;
  }
  const body = record(response);
  return {
    username: text(body.username),
    linuxUser: text(body.linux_user),
    role: text(body.role),
    home: typeof body.home === 'string' ? body.home : '',
    sessionTimeoutMinutes: count(body.session_timeout_minutes),
    sessionExpiresAt: date(body.session_expires_at),
    permissions: parsePermissions(body.permissions),
  };
}

/** Tells the server the person is using the desktop, keeping the session alive. */
export async function reportActivity(): Promise<void> {
  await request('POST', '/api/auth/activity');
}

/** Changes how many minutes without activity end this account's sessions. */
export async function setSessionTimeout(minutes: number): Promise<void> {
  await request('PUT', '/api/auth/session-timeout', { minutes });
}

export async function logout(): Promise<void> {
  await request('POST', '/api/auth/logout');
}

export interface SessionInfo {
  id: string;
  createdAt: Date;
  lastSeenAt: Date;
  ip: string;
  userAgent: string;
  current: boolean;
}

function date(value: unknown): Date {
  const parsed = new Date(text(value));
  if (Number.isNaN(parsed.getTime())) {
    throw malformed();
  }
  return parsed;
}

export async function fetchSessions(): Promise<SessionInfo[]> {
  return list(await request('GET', '/api/auth/sessions')).map((item) => {
    const session = record(item);
    if (typeof session.current !== 'boolean') {
      throw malformed();
    }
    return {
      id: text(session.id),
      createdAt: date(session.created_at),
      lastSeenAt: date(session.last_seen_at),
      ip: text(session.ip),
      userAgent: text(session.user_agent),
      current: session.current,
    };
  });
}

export async function revokeSession(id: string): Promise<void> {
  await request('DELETE', `/api/auth/sessions/${encodeURIComponent(id)}`);
}

/** Reads per-module levels; a missing or malformed map grants nothing. */
export function parsePermissions(value: unknown): Permissions {
  const out: Record<string, Level> = {};
  if (isRecord(value)) {
    for (const [module, level] of Object.entries(value)) {
      if (isLevel(level)) {
        out[module] = level;
      }
    }
  }
  return out;
}

export interface InvitationEnrolment {
  username: string;
  linuxUser: string;
  role: string;
  totpSecret: string;
  totpUrl: string;
  hostname: string;
  sessionTimeoutMinutes: number;
  sessionMaxHours: number;
}

export async function startEnrolment(token: string): Promise<InvitationEnrolment> {
  const body = record(await request('POST', '/api/enrol/start', { token }));
  return {
    username: text(body.username),
    linuxUser: text(body.linux_user),
    role: text(body.role),
    totpSecret: text(body.totp_secret),
    totpUrl: text(body.totp_url),
    hostname: text(body.hostname),
    sessionTimeoutMinutes: count(body.session_timeout_minutes),
    sessionMaxHours: count(body.session_max_hours),
  };
}

export interface EnrolInput {
  token: string;
  password: string;
  code: string;
  sessionTimeoutMinutes: number;
}

/** Creates the invited account, signs it in and returns its recovery codes. */
export async function completeEnrolment(input: EnrolInput): Promise<string[]> {
  const body = record(
    await request('POST', '/api/enrol/complete', {
      token: input.token,
      password: input.password,
      code: input.code,
      session_timeout_minutes: input.sessionTimeoutMinutes,
    }),
  );
  return list(body.recovery_codes).map(text);
}
