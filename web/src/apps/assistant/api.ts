import { ApiError, isRecord, request } from '../../lib/api';

export type ProviderKind = 'anthropic' | 'gemini' | 'openai';

export const providerNames: Record<ProviderKind, string> = {
  anthropic: 'Anthropic',
  gemini: 'Google Gemini',
  openai: 'OpenAI-compatible',
};

export interface Settings {
  provider: ProviderKind;
  baseURL: string;
  model: string;
  hasKey: boolean;
}

export interface AssistantEvent {
  kind: 'text' | 'tool' | 'approval';
  text: string;
  callID: string;
  tool: string;
  summary: string;
  result: string;
  error: boolean;
}

function malformed(): ApiError {
  return new ApiError(200, 'unexpected_response', 'The server sent a response this page does not understand.');
}

function str(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function isProvider(v: unknown): v is ProviderKind {
  return v === 'anthropic' || v === 'gemini' || v === 'openai';
}

export async function fetchSettings(): Promise<Settings | null> {
  const body = await request('GET', '/api/assistant/settings');
  if (!isRecord(body)) {
    throw malformed();
  }
  if (body.configured !== true) {
    return null;
  }
  const s = body.settings;
  if (!isRecord(s) || !isProvider(s.provider)) {
    throw malformed();
  }
  return { provider: s.provider, baseURL: str(s.base_url), model: str(s.model), hasKey: s.has_key === true };
}

export interface SettingsInput {
  provider: ProviderKind;
  base_url: string;
  model: string;
  api_key: string;
}

export async function saveSettings(input: SettingsInput): Promise<void> {
  await request('PUT', '/api/assistant/settings', input);
}

export async function turnOff(): Promise<void> {
  await request('DELETE', '/api/assistant/settings');
}

export async function fetchModels(input: SettingsInput): Promise<string[]> {
  const body = await request('POST', '/api/assistant/models', input);
  if (!isRecord(body) || !Array.isArray(body.models)) {
    throw malformed();
  }
  return body.models.map(str);
}

export async function startConversation(): Promise<string> {
  const body = await request('POST', '/api/assistant/conversations');
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.id);
}

function events(body: unknown): AssistantEvent[] {
  if (!isRecord(body) || !Array.isArray(body.events)) {
    throw malformed();
  }
  return body.events.map((v: unknown) => {
    if (!isRecord(v) || (v.kind !== 'text' && v.kind !== 'tool' && v.kind !== 'approval')) {
      throw malformed();
    }
    return {
      kind: v.kind,
      text: str(v.text),
      callID: str(v.call_id),
      tool: str(v.tool),
      summary: str(v.summary),
      result: str(v.result),
      error: v.error === true,
    };
  });
}

export async function sendMessage(id: string, text: string): Promise<AssistantEvent[]> {
  return events(await request('POST', `/api/assistant/conversations/${encodeURIComponent(id)}/messages`, { text }));
}

export async function resolveCall(id: string, callID: string, approve: boolean): Promise<AssistantEvent[]> {
  return events(
    await request('POST', `/api/assistant/conversations/${encodeURIComponent(id)}/calls/${encodeURIComponent(callID)}`, {
      approve,
    }),
  );
}

export async function endConversation(id: string): Promise<void> {
  await request('DELETE', `/api/assistant/conversations/${encodeURIComponent(id)}`);
}
