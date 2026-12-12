/** An error response from kaged, or a failure to reach it. */
export class ApiError extends Error {
  override name = 'ApiError';

  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    /** The form field at fault, for validation errors. */
    readonly field?: string,
  ) {
    super(message);
  }
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function toApiError(response: Response, body: unknown): ApiError {
  const detail = isRecord(body) ? body.error : undefined;
  if (isRecord(detail) && typeof detail.code === 'string' && typeof detail.message === 'string') {
    const field = typeof detail.field === 'string' ? detail.field : undefined;
    return new ApiError(response.status, detail.code, detail.message, field);
  }
  return new ApiError(
    response.status,
    'unexpected_response',
    `The server answered ${String(response.status)} ${response.statusText} without an error message.`,
  );
}

/**
 * Sends a request to the kaged API and returns the decoded JSON body, or
 * undefined for 204 No Content. The body is unknown: callers validate it.
 */
export async function request(method: 'GET' | 'POST' | 'PUT' | 'DELETE', path: string, body?: unknown): Promise<unknown> {
  let response: Response;
  try {
    response = await fetch(path, {
      method,
      credentials: 'same-origin',
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, 'network', 'Could not reach the server. Check the connection and try again.');
  }

  if (response.status === 204) {
    return undefined;
  }
  let data: unknown;
  try {
    data = await response.json();
  } catch {
    data = undefined;
  }
  if (!response.ok) {
    throw toApiError(response, data);
  }
  if (data === undefined) {
    throw new ApiError(response.status, 'unexpected_response', 'The server sent a response that is not valid JSON.');
  }
  return data;
}
