import { ApiError, isRecord, request } from '../../lib/api';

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

/**
 * Starts a shell on the server and returns its session ID. With a
 * container, the shell runs inside that container.
 */
export async function createSession(cols: number, rows: number, container?: string): Promise<string> {
  return text(record(await request('POST', '/api/terminal/sessions', { cols, rows, container })).id);
}

export interface SessionSummary {
  id: string;
  createdAt: Date;
  attached: boolean;
}

export async function listSessions(): Promise<SessionSummary[]> {
  return list(await request('GET', '/api/terminal/sessions')).map((item) => {
    const s = record(item);
    if (typeof s.attached !== 'boolean') {
      throw malformed();
    }
    return { id: text(s.id), createdAt: new Date(text(s.created_at)), attached: s.attached };
  });
}

export async function closeSession(id: string): Promise<void> {
  await request('DELETE', `/api/terminal/sessions/${encodeURIComponent(id)}`);
}

export interface Snippet {
  id: number;
  name: string;
  command: string;
}

function snippet(value: unknown): Snippet {
  const s = record(value);
  if (typeof s.id !== 'number') {
    throw malformed();
  }
  return { id: s.id, name: text(s.name), command: text(s.command) };
}

export async function listSnippets(): Promise<Snippet[]> {
  return list(await request('GET', '/api/terminal/snippets')).map(snippet);
}

export async function addSnippet(input: { name: string; command: string }): Promise<Snippet> {
  return snippet(await request('POST', '/api/terminal/snippets', input));
}

export async function deleteSnippet(id: number): Promise<void> {
  await request('DELETE', `/api/terminal/snippets/${String(id)}`);
}
