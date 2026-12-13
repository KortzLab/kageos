import { createContext, useContext } from 'react';

export type Level = 'none' | 'read' | 'write';

/** An account's level in every module, as the server reports it. */
export type Permissions = Readonly<Record<string, Level>>;

const rank: Record<Level, number> = { none: 0, read: 1, write: 2 };

export function isLevel(value: unknown): value is Level {
  return value === 'none' || value === 'read' || value === 'write';
}

/** Whether p allows at least level in module. */
export function can(p: Permissions, module: string, level: 'read' | 'write'): boolean {
  return rank[p[module] ?? 'none'] >= rank[level];
}

/** The modules whose work runs as jobs; seeing jobs needs read access to one. */
export const jobModules = ['packages', 'services', 'docker', 'sites', 'databases', 'backups'];

export const PermissionsContext = createContext<Permissions>({});

/** The signed-in account's permissions. The server enforces them; the desktop only hides what cannot be used. */
export function usePermissions(): Permissions {
  return useContext(PermissionsContext);
}
