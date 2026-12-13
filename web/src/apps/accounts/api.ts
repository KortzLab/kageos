import { parsePermissions } from '../../auth/api';
import type { Level, Permissions } from '../../auth/permissions';
import { ApiError, isRecord, request } from '../../lib/api';

export type Role = 'admin' | 'operator' | 'viewer';
export const roles: readonly Role[] = ['admin', 'operator', 'viewer'];

export interface AccountItem {
  id: number;
  username: string;
  linuxUser: string;
  role: Role;
  /** The account's own changes to its role's permissions. */
  changes: Permissions;
  permissions: Permissions;
  disabled: boolean;
  createdAt: Date;
  lastSeen: Date | null;
}

export interface InvitationItem {
  id: number;
  username: string;
  linuxUser: string;
  role: Role;
  expiresAt: Date;
}

export interface AccountsData {
  accounts: AccountItem[];
  invitations: InvitationItem[];
  /** Each role's permissions before changes. */
  roles: Record<Role, Permissions>;
  modules: string[];
  linuxUsers: string[];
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

function role(value: unknown): Role {
  const r = str(value);
  if (!(roles as readonly string[]).includes(r)) {
    throw malformed();
  }
  return r as Role;
}

function list(value: unknown): unknown[] {
  if (!Array.isArray(value)) {
    throw malformed();
  }
  return value;
}

export async function fetchAccounts(): Promise<AccountsData> {
  const body = await request('GET', '/api/accounts');
  if (!isRecord(body) || !isRecord(body.roles)) {
    throw malformed();
  }
  const roleDefaults = body.roles;
  return {
    accounts: list(body.accounts).map((item) => {
      if (!isRecord(item)) {
        throw malformed();
      }
      return {
        id: num(item.id),
        username: str(item.username),
        linuxUser: str(item.linux_user),
        role: role(item.role),
        changes: parsePermissions(item.changes),
        permissions: parsePermissions(item.permissions),
        disabled: item.disabled === true,
        createdAt: new Date(str(item.created_at)),
        lastSeen: typeof item.last_seen === 'string' ? new Date(item.last_seen) : null,
      };
    }),
    invitations: list(body.invitations).map((item) => {
      if (!isRecord(item)) {
        throw malformed();
      }
      return {
        id: num(item.id),
        username: str(item.username),
        linuxUser: str(item.linux_user),
        role: role(item.role),
        expiresAt: new Date(str(item.expires_at)),
      };
    }),
    roles: {
      admin: parsePermissions(roleDefaults.admin),
      operator: parsePermissions(roleDefaults.operator),
      viewer: parsePermissions(roleDefaults.viewer),
    },
    modules: list(body.modules).map(str),
    linuxUsers: list(body.linux_users).map(str),
  };
}

export interface InviteInput {
  username: string;
  linuxUser: string;
  role: Role;
  permissions: Record<string, Level>;
}

/** Creates an invitation and returns its one-time token and expiry. */
export async function invite(input: InviteInput): Promise<{ token: string; expiresAt: Date }> {
  const body = await request('POST', '/api/accounts/invitations', {
    username: input.username,
    linux_user: input.linuxUser,
    role: input.role,
    permissions: input.permissions,
  });
  if (!isRecord(body)) {
    throw malformed();
  }
  return { token: str(body.token), expiresAt: new Date(str(body.expires_at)) };
}

export async function cancelInvitation(id: number): Promise<void> {
  await request('DELETE', `/api/accounts/invitations/${String(id)}`);
}

export interface AccountPatch {
  role?: Role;
  linux_user?: string;
  permissions?: Record<string, Level>;
  disabled?: boolean;
}

export async function updateAccount(id: number, patch: AccountPatch): Promise<void> {
  await request('PATCH', `/api/accounts/${String(id)}`, patch);
}

export async function deleteAccount(id: number): Promise<void> {
  await request('DELETE', `/api/accounts/${String(id)}`);
}

/** The levels that differ from a role's defaults. */
export function changesFrom(levels: Permissions, defaults: Permissions, modules: string[]): Record<string, Level> {
  const out: Record<string, Level> = {};
  for (const m of modules) {
    const level = levels[m] ?? 'none';
    if (level !== (defaults[m] ?? 'none')) {
      out[m] = level;
    }
  }
  return out;
}
