import { isRecord } from '../../lib/api';

/** The folder containing path; "/" for "/". */
export function parentOf(path: string): string {
  const i = path.lastIndexOf('/');
  return i <= 0 ? '/' : path.slice(0, i);
}

export function joinPath(dir: string, name: string): string {
  return dir === '/' ? `/${name}` : `${dir}/${name}`;
}

export function baseName(path: string): string {
  return path === '/' ? '/' : path.slice(path.lastIndexOf('/') + 1);
}

/** Each folder from the root down to path, for breadcrumbs. */
export function crumbs(path: string): { name: string; path: string }[] {
  const parts = path.split('/').filter(Boolean);
  return [{ name: '/', path: '/' }, ...parts.map((name, i) => ({ name, path: `/${parts.slice(0, i + 1).join('/')}` }))];
}

/** A name a user may give a new file or folder. */
export function validName(name: string): string | undefined {
  if (name.trim() === '' || name === '.' || name === '..') {
    return 'Enter a name.';
  }
  if (name.includes('/') || name.includes('\0')) {
    return 'Names cannot contain "/".';
  }
  return undefined;
}

export type Opener = 'viewer' | 'editor' | 'download';

const viewable = /\.(png|jpe?g|gif|webp|avif|bmp|ico|svg|mp4|webm|ogv|mp3|ogg|oga|wav|flac|m4a|pdf|md|markdown)$/i;
const archives = /\.(zip|tar|tar\.gz|tgz|tar\.xz|txz|7z)$/i;
const binary = /\.(gz|xz|bz2|zst|7z|zip|tar|iso|img|bin|exe|so|o|a|deb|rpm|class|jar|woff2?|ttf|otf|sqlite|db)$/i;

/** How to open a file: preview it, edit it, or offer it as a download. */
export function openerFor(name: string, size: number, maxEdit: number): Opener {
  if (viewable.test(name)) {
    return 'viewer';
  }
  if (binary.test(name) || size > maxEdit) {
    return 'download';
  }
  return 'editor';
}

export function isArchive(name: string): boolean {
  return archives.test(name);
}

/** Formats permission bits as ls does, as "rwxr-x---". */
export function modeString(mode: number): string {
  const bits = 'rwxrwxrwx';
  let out = '';
  for (let i = 0; i < 9; i++) {
    out += mode & (1 << (8 - i)) ? bits.charAt(i) : '-';
  }
  return out;
}

/** The file an editor or viewer window shows, from its saved state. */
export function pathFromState(state: unknown): string | null {
  return isRecord(state) && typeof state.path === 'string' && state.path.startsWith('/') ? state.path : null;
}
