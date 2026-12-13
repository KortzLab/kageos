import { ApiError, isRecord, request } from '../../lib/api';

export type SiteKind = 'proxy' | 'static' | 'php';

export interface Site {
  domain: string;
  kind: SiteKind;
  target: string;
  tls: boolean;
  tlsError: string;
  expires: Date | null;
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

function site(v: unknown): Site {
  if (!isRecord(v)) {
    throw malformed();
  }
  const kind = str(v.kind);
  if (kind !== 'proxy' && kind !== 'static' && kind !== 'php') {
    throw malformed();
  }
  return {
    domain: str(v.domain),
    kind,
    target: str(v.target),
    tls: v.tls === true,
    tlsError: typeof v.tls_error === 'string' ? v.tls_error : '',
    expires: typeof v.expires === 'string' ? new Date(v.expires) : null,
  };
}

export async function fetchSites(): Promise<{ nginx: boolean; sites: Site[] }> {
  const body = await request('GET', '/api/sites');
  if (!isRecord(body) || !Array.isArray(body.sites)) {
    throw malformed();
  }
  return { nginx: body.nginx === true, sites: body.sites.map(site) };
}

export async function saveSite(s: { domain: string; kind: SiteKind; target: string }, create: boolean): Promise<Site> {
  return site(
    create
      ? await request('POST', '/api/sites', s)
      : await request('PUT', `/api/sites/${encodeURIComponent(s.domain)}`, { kind: s.kind, target: s.target }),
  );
}

export async function deleteSite(domain: string): Promise<void> {
  await request('DELETE', `/api/sites/${encodeURIComponent(domain)}`);
}

function jobOf(body: unknown): string {
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.job);
}

export async function requestCertificate(domain: string): Promise<string> {
  return jobOf(await request('POST', `/api/sites/${encodeURIComponent(domain)}/certificate`));
}

export async function installNginx(): Promise<string> {
  return jobOf(await request('POST', '/api/sites/install-nginx'));
}
