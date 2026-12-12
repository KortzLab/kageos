import { ApiError, isRecord, request } from '../lib/api';

export interface Account {
  username: string;
  linuxUser: string;
  role: string;
  /** The mapped Linux user's home folder; "" if unknown. */
  home: string;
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
  };
}

export interface SetupInput {
  token: string;
  username: string;
  password: string;
  linuxUser: string;
  code: string;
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
  };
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
