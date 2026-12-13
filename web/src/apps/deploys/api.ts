import { ApiError, isRecord, request } from '../../lib/api';

export type Runtime = 'node' | 'python' | 'php' | 'other';

export interface DeployedApp {
  name: string;
  repo: string;
  branch: string;
  runtime: Runtime;
  build: string;
  start: string;
  port: number;
  runUser: string;
  env: string;
  hasToken: boolean;
  lastDeployAt: Date | null;
  lastCommit: string;
  lastError: string;
  state: string;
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

export async function fetchApps(): Promise<{ apps: DeployedApp[]; linuxUsers: string[] }> {
  const body = await request('GET', '/api/apps');
  if (!isRecord(body) || !Array.isArray(body.apps) || !Array.isArray(body.linux_users)) {
    throw malformed();
  }
  return {
    linuxUsers: body.linux_users.map(str),
    apps: body.apps.map((v: unknown) => {
      if (!isRecord(v) || typeof v.port !== 'number') {
        throw malformed();
      }
      const deployed = new Date(str(v.last_deploy_at));
      return {
        name: str(v.name),
        repo: str(v.repo),
        branch: str(v.branch),
        runtime: str(v.runtime) as Runtime,
        build: str(v.build),
        start: str(v.start),
        port: v.port,
        runUser: str(v.run_user),
        env: str(v.env),
        hasToken: v.has_token === true,
        lastDeployAt: deployed.getUTCFullYear() > 1 ? deployed : null,
        lastCommit: str(v.last_commit),
        lastError: str(v.last_error),
        state: str(v.state),
      };
    }),
  };
}

export interface AppInput {
  name: string;
  repo: string;
  branch: string;
  runtime: Runtime;
  build: string;
  start: string;
  port: number;
  run_user: string;
  env: string;
  token: string;
}

/** Saves an app; creating returns its webhook secret, shown once. */
export async function saveApp(app: AppInput, create: boolean): Promise<string> {
  const body = create ? await request('POST', '/api/apps', app) : await request('PUT', `/api/apps/${encodeURIComponent(app.name)}`, app);
  if (!isRecord(body)) {
    throw malformed();
  }
  return typeof body.webhook_secret === 'string' ? body.webhook_secret : '';
}

function jobOf(body: unknown): string {
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.job);
}

export async function deployApp(name: string): Promise<string> {
  return jobOf(await request('POST', `/api/apps/${encodeURIComponent(name)}/deploy`));
}

export async function deleteApp(name: string): Promise<string> {
  return jobOf(await request('DELETE', `/api/apps/${encodeURIComponent(name)}`));
}

export async function appAction(name: string, action: 'start' | 'stop' | 'restart'): Promise<void> {
  await request('POST', `/api/apps/${encodeURIComponent(name)}/${action}`);
}

export async function rotateSecret(name: string): Promise<string> {
  const body = await request('POST', `/api/apps/${encodeURIComponent(name)}/secret`);
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.webhook_secret);
}

export async function fetchAppLog(name: string): Promise<string> {
  const body = await request('GET', `/api/apps/${encodeURIComponent(name)}/log`);
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.log);
}
