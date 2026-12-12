import { ApiError, isRecord, request } from '../../lib/api';

export interface Entry {
  name: string;
  path: string;
  type: 'file' | 'dir' | 'symlink' | 'other';
  targetType: string;
  target: string;
  size: number;
  mode: number;
  owner: string;
  group: string;
  modified: string;
}

export interface Listing {
  path: string;
  entries: Entry[];
  truncated: boolean;
}

function malformed(): ApiError {
  return new ApiError(200, 'unexpected_response', 'The server sent a response this page does not understand.');
}

const types = ['file', 'dir', 'symlink', 'other'] as const;

function isType(value: unknown): value is Entry['type'] {
  return types.some((t) => t === value);
}

export function parseEntry(value: unknown): Entry {
  if (!isRecord(value)) {
    throw malformed();
  }
  const { name, path, type, size, mode, owner, group, modified } = value;
  if (
    typeof name !== 'string' ||
    typeof path !== 'string' ||
    !isType(type) ||
    typeof size !== 'number' ||
    typeof mode !== 'number' ||
    typeof owner !== 'string' ||
    typeof group !== 'string' ||
    typeof modified !== 'string'
  ) {
    throw malformed();
  }
  return {
    name,
    path,
    type,
    size,
    mode,
    owner,
    group,
    modified,
    targetType: typeof value.target_type === 'string' ? value.target_type : '',
    target: typeof value.target === 'string' ? value.target : '',
  };
}

function parseListing(value: unknown): Listing {
  if (!isRecord(value) || typeof value.path !== 'string' || !Array.isArray(value.entries)) {
    throw malformed();
  }
  return { path: value.path, entries: value.entries.map(parseEntry), truncated: value.truncated === true };
}

const q = (path: string) => encodeURIComponent(path);

export async function listDir(path: string, hidden: boolean): Promise<Listing> {
  return parseListing(await request('GET', `/api/files/list?path=${q(path)}${hidden ? '&hidden=1' : ''}`));
}

export async function statPath(path: string): Promise<Entry> {
  return parseEntry(await request('GET', `/api/files/stat?path=${q(path)}`));
}

export async function search(path: string, query: string, content: boolean): Promise<Listing> {
  return parseListing(await request('GET', `/api/files/search?path=${q(path)}&query=${encodeURIComponent(query)}${content ? '&content=1' : ''}`));
}

/** The URL of a file's content, shown inline or as a download. */
export function rawUrl(path: string, download = false): string {
  return `/api/files/raw?path=${q(path)}${download ? '&download=1' : ''}`;
}

export function downloadUrl(paths: string[], format: 'zip' | 'tar.gz'): string {
  return `/api/files/download?format=${encodeURIComponent(format)}&${paths.map((p) => `path=${q(p)}`).join('&')}`;
}

/** Reads a text file for the editor; the editor needs the exact bytes as text. */
export async function readText(path: string): Promise<string> {
  let response: Response;
  try {
    response = await fetch(rawUrl(path), { credentials: 'same-origin' });
  } catch {
    throw new ApiError(0, 'network', 'Could not reach the server. Check the connection and try again.');
  }
  if (!response.ok) {
    const body: unknown = await response.json().catch(() => undefined);
    const detail = isRecord(body) && isRecord(body.error) ? body.error : undefined;
    throw new ApiError(
      response.status,
      typeof detail?.code === 'string' ? detail.code : 'unexpected_response',
      typeof detail?.message === 'string' ? detail.message : `The file could not be read (${String(response.status)}).`,
    );
  }
  return response.text();
}

/**
 * Saves text. modified is the file's time when it was opened, so the
 * server can refuse to overwrite changes made since; null creates a file.
 */
export async function saveText(path: string, text: string, modified: string | null): Promise<Entry> {
  let response: Response;
  try {
    response = await fetch(`/api/files/content?path=${q(path)}${modified ? `&modified=${encodeURIComponent(modified)}` : ''}`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'text/plain; charset=utf-8' },
      body: text,
    });
  } catch {
    throw new ApiError(0, 'network', 'Could not reach the server. Check the connection and try again.');
  }
  const body: unknown = await response.json().catch(() => undefined);
  if (!response.ok) {
    const detail = isRecord(body) && isRecord(body.error) ? body.error : undefined;
    throw new ApiError(
      response.status,
      typeof detail?.code === 'string' ? detail.code : 'unexpected_response',
      typeof detail?.message === 'string' ? detail.message : 'The file could not be saved.',
    );
  }
  return parseEntry(body);
}

export const mkdir = (path: string) => request('POST', '/api/files/mkdir', { path });
export const rename = (from: string, to: string) => request('POST', '/api/files/rename', { from, to });
export const copy = (paths: string[], dir: string) => request('POST', '/api/files/copy', { paths, dir });
export const move = (paths: string[], dir: string) => request('POST', '/api/files/move', { paths, dir });
export const trash = (paths: string[]) => request('POST', '/api/files/trash', { paths });
export const emptyTrash = () => request('POST', '/api/files/empty-trash', {});
export const chmod = (path: string, mode: number, recursive: boolean) => request('POST', '/api/files/chmod', { path, mode, recursive });
export const chown = (path: string, owner: string, group: string, recursive: boolean) =>
  request('POST', '/api/files/chown', { path, owner, group, recursive });
export const compress = (paths: string[], dest: string, format: string) => request('POST', '/api/files/archive', { paths, dest, format });
export const extract = (path: string, dir: string) => request('POST', '/api/files/extract', { path, dir });
