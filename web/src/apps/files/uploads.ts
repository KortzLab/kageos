import { ApiError, isRecord, request } from '../../lib/api';

export const CHUNK_SIZE = 8 << 20;
const maxRetries = 5;

export type UploadState =
  | { status: 'uploading'; sent: number }
  | { status: 'paused'; sent: number; error: string }
  | { status: 'done' }
  | { status: 'failed'; error: string };

export interface UploadItem {
  key: string;
  name: string;
  dest: string;
  size: number;
  state: UploadState;
}

function offsetOf(value: unknown): number {
  if (!isRecord(value) || typeof value.offset !== 'number') {
    throw new ApiError(200, 'unexpected_response', 'The server sent a response this page does not understand.');
  }
  return value.offset;
}

async function putChunk(id: string, offset: number, chunk: Blob): Promise<number> {
  let response: Response;
  try {
    response = await fetch(`/api/files/uploads/${encodeURIComponent(id)}?offset=${String(offset)}`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/octet-stream' },
      body: chunk,
    });
  } catch {
    throw new ApiError(0, 'network', 'The connection dropped.');
  }
  const body: unknown = await response.json().catch(() => undefined);
  // A chunk at the wrong offset tells us where the server stands; that is
  // where the upload continues.
  if (response.status === 409 && isRecord(body) && typeof body.offset === 'number') {
    return body.offset;
  }
  if (!response.ok) {
    const detail = isRecord(body) && isRecord(body.error) ? body.error : undefined;
    throw new ApiError(
      response.status,
      typeof detail?.code === 'string' ? detail.code : 'failed',
      typeof detail?.message === 'string' ? detail.message : 'The upload failed.',
    );
  }
  return offsetOf(body);
}

const sleep = (ms: number) => new Promise((done) => setTimeout(done, ms));

/**
 * Sends a file in chunks. Network failures are retried with backoff; after
 * repeated failures the upload pauses, and resume() continues it from
 * wherever the server stands.
 */
export class Upload {
  private id: string | null = null;
  private sent = 0;
  private cancelled = false;

  constructor(
    readonly file: File,
    readonly dest: string,
    private readonly report: (state: UploadState) => void,
  ) {}

  async run(): Promise<void> {
    try {
      this.id ??= uploadIdOf(await request('POST', '/api/files/uploads', { path: this.dest, size: this.file.size }));
      let offset = offsetOf(await request('GET', `/api/files/uploads/${encodeURIComponent(this.id)}`));
      let failures = 0;
      while (offset < this.file.size && !this.cancelled) {
        this.sent = offset;
        this.report({ status: 'uploading', sent: offset });
        try {
          offset = await putChunk(this.id, offset, this.file.slice(offset, offset + CHUNK_SIZE));
          failures = 0;
        } catch (error) {
          if (!(error instanceof ApiError && error.status === 0) || ++failures > maxRetries) {
            throw error;
          }
          await sleep(1000 * 2 ** failures);
        }
      }
      if (this.cancelled) {
        return;
      }
      await request('POST', `/api/files/uploads/${encodeURIComponent(this.id)}/complete`);
      this.report({ status: 'done' });
    } catch (error) {
      const message = error instanceof ApiError ? error.message : 'The upload failed.';
      if (error instanceof ApiError && error.status === 0 && this.id) {
        this.report({ status: 'paused', sent: this.sent, error: message });
      } else {
        this.report({ status: 'failed', error: message });
      }
    }
  }

  /** Stops the upload and removes what was sent. */
  async cancel(): Promise<void> {
    this.cancelled = true;
    if (this.id) {
      await request('DELETE', `/api/files/uploads/${encodeURIComponent(this.id)}`).catch(() => undefined);
    }
  }
}

function uploadIdOf(value: unknown): string {
  if (!isRecord(value) || typeof value.id !== 'string') {
    throw new ApiError(200, 'unexpected_response', 'The server sent a response this page does not understand.');
  }
  return value.id;
}
