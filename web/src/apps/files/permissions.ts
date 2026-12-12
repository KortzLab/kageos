export const classes = ['owner', 'group', 'others'] as const;
export const rights = ['read', 'write', 'execute'] as const;

export type PermissionClass = (typeof classes)[number];
export type Right = (typeof rights)[number];

/** The bit for one right of one class, as in mode 0o754. */
export function bit(cls: PermissionClass, right: Right): number {
  return 1 << ((2 - classes.indexOf(cls)) * 3 + (2 - rights.indexOf(right)));
}

export function toggle(mode: number, cls: PermissionClass, right: Right): number {
  return mode ^ bit(cls, right);
}

/** Formats a mode as four octal digits, as "0755". */
export function octal(mode: number): string {
  return (mode & 0o7777).toString(8).padStart(4, '0');
}

/** Reads an octal mode as typed, "755" or "0755"; null if it is not one. */
export function parseOctal(text: string): number | null {
  return /^[0-7]{3,4}$/.test(text.trim()) ? parseInt(text.trim(), 8) : null;
}
