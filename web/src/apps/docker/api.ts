import { ApiError, isRecord, request } from '../../lib/api';

function malformed(): ApiError {
  return new ApiError(200, 'unexpected_response', 'The server sent a response this page does not understand.');
}

function str(value: unknown): string {
  if (typeof value !== 'string') {
    throw malformed();
  }
  return value;
}

function num(value: unknown): number {
  if (typeof value !== 'number') {
    throw malformed();
  }
  return value;
}

function records(value: unknown): Record<string, unknown>[] {
  if (!Array.isArray(value) || !value.every(isRecord)) {
    throw malformed();
  }
  return value;
}

export interface DockerStatus {
  available: boolean;
  version: string;
}

export async function fetchStatus(): Promise<DockerStatus> {
  const body = await request('GET', '/api/docker');
  if (!isRecord(body) || typeof body.available !== 'boolean') {
    throw malformed();
  }
  return { available: body.available, version: str(body.version) };
}

export interface Port {
  ip: string;
  private: number;
  public: number;
  type: string;
}

export interface Container {
  id: string;
  name: string;
  image: string;
  state: string;
  status: string;
  created: Date;
  ports: Port[];
  project: string;
}

export async function fetchContainers(): Promise<Container[]> {
  return records(await request('GET', '/api/docker/containers')).map((c) => ({
    id: str(c.id),
    name: str(c.name),
    image: str(c.image),
    state: str(c.state),
    status: str(c.status),
    created: new Date(str(c.created)),
    ports: records(c.ports).map((p) => ({ ip: str(p.ip), private: num(p.private), public: num(p.public), type: str(p.type) })),
    project: str(c.project),
  }));
}

export interface Image {
  id: string;
  tags: string[];
  size: number;
  created: Date;
  containers: number;
}

export async function fetchImages(): Promise<Image[]> {
  return records(await request('GET', '/api/docker/images')).map((i) => ({
    id: str(i.id),
    tags: Array.isArray(i.tags) ? i.tags.map(str) : [],
    size: num(i.size),
    created: new Date(str(i.created)),
    containers: num(i.containers),
  }));
}

export interface Volume {
  name: string;
  driver: string;
  mountpoint: string;
  project: string;
}

export async function fetchVolumes(): Promise<Volume[]> {
  return records(await request('GET', '/api/docker/volumes')).map((v) => ({
    name: str(v.name),
    driver: str(v.driver),
    mountpoint: str(v.mountpoint),
    project: str(v.project),
  }));
}

export interface Network {
  id: string;
  name: string;
  driver: string;
  scope: string;
}

export async function fetchNetworks(): Promise<Network[]> {
  return records(await request('GET', '/api/docker/networks')).map((n) => ({
    id: str(n.id),
    name: str(n.name),
    driver: str(n.driver),
    scope: str(n.scope),
  }));
}

export async function fetchLogs(id: string, tail = 300): Promise<string> {
  const body = await request('GET', `/api/docker/containers/${encodeURIComponent(id)}/logs?tail=${String(tail)}`);
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.logs);
}

export interface Stats {
  cpuPercent: number;
  memory: number;
  memoryLimit: number;
  netRx: number;
  netTx: number;
}

export async function fetchStats(id: string): Promise<Stats> {
  const body = await request('GET', `/api/docker/containers/${encodeURIComponent(id)}/stats`);
  if (!isRecord(body)) {
    throw malformed();
  }
  return {
    cpuPercent: num(body.cpu_percent),
    memory: num(body.memory),
    memoryLimit: num(body.memory_limit),
    netRx: num(body.net_rx),
    netTx: num(body.net_tx),
  };
}

function jobOf(body: unknown): string {
  if (!isRecord(body)) {
    throw malformed();
  }
  return str(body.job);
}

export type ContainerAction = 'start' | 'stop' | 'restart' | 'remove';

/** Starts a job acting on a container; returns the job ID. */
export async function containerAction(id: string, action: ContainerAction): Promise<string> {
  return jobOf(await request('POST', `/api/docker/containers/${encodeURIComponent(id)}/${action}`));
}

export async function pullImage(image: string): Promise<string> {
  return jobOf(await request('POST', '/api/docker/images/pull', { image }));
}

export async function installDocker(): Promise<string> {
  return jobOf(await request('POST', '/api/docker/install'));
}

export async function pruneImages(): Promise<number> {
  const body = await request('POST', '/api/docker/images/prune');
  if (!isRecord(body)) {
    throw malformed();
  }
  return num(body.freed);
}

export async function removeObject(kind: 'images' | 'volumes' | 'networks', id: string): Promise<void> {
  await request('DELETE', `/api/docker/${kind}/${encodeURIComponent(id)}`);
}

export interface ProjectItem {
  name: string;
  managed: boolean;
  containers: Container[];
}

function container(c: Record<string, unknown>): Container {
  return {
    id: str(c.id),
    name: str(c.name),
    image: str(c.image),
    state: str(c.state),
    status: str(c.status),
    created: new Date(str(c.created)),
    ports: records(c.ports).map((p) => ({ ip: str(p.ip), private: num(p.private), public: num(p.public), type: str(p.type) })),
    project: str(c.project),
  };
}

export async function fetchProjects(): Promise<ProjectItem[]> {
  return records(await request('GET', '/api/compose/projects')).map((p) => ({
    name: str(p.name),
    managed: p.managed === true,
    containers: records(p.containers).map(container),
  }));
}

export interface ProjectFiles {
  name: string;
  yaml: string;
  env: string;
  warnings: string[];
}

export async function fetchProject(name: string): Promise<ProjectFiles> {
  const body = await request('GET', `/api/compose/projects/${encodeURIComponent(name)}`);
  if (!isRecord(body) || !Array.isArray(body.warnings)) {
    throw malformed();
  }
  return { name: str(body.name), yaml: str(body.yaml), env: str(body.env), warnings: body.warnings.map(str) };
}

/** Saves a project; returns the warnings about its settings. */
export async function saveProject(p: { name: string; yaml: string; env: string }, create: boolean): Promise<string[]> {
  const body = create
    ? await request('POST', '/api/compose/projects', p)
    : await request('PUT', `/api/compose/projects/${encodeURIComponent(p.name)}`, { yaml: p.yaml, env: p.env });
  if (!isRecord(body) || !Array.isArray(body.warnings)) {
    throw malformed();
  }
  return body.warnings.map(str);
}

export type ProjectCommand = 'up' | 'down' | 'pull' | 'restart';

export async function runProject(name: string, command: ProjectCommand): Promise<string> {
  return jobOf(await request('POST', `/api/compose/projects/${encodeURIComponent(name)}/${command}`));
}

export async function deleteProject(name: string): Promise<string> {
  return jobOf(await request('DELETE', `/api/compose/projects/${encodeURIComponent(name)}`));
}

export interface CatalogueVariable {
  name: string;
  label: string;
  default: string;
  generate: string;
}

export interface CatalogueApp {
  id: string;
  name: string;
  description: string;
  website: string;
  category: string;
  port: { variable: string; default: number; label: string; local: boolean };
  variables: CatalogueVariable[];
  notes: string;
}

function catalogueApp(a: Record<string, unknown>): CatalogueApp {
  if (!isRecord(a.port)) {
    throw malformed();
  }
  return {
    id: str(a.id),
    name: str(a.name),
    description: str(a.description),
    website: str(a.website),
    category: str(a.category),
    port: { variable: str(a.port.variable), default: num(a.port.default), label: str(a.port.label), local: a.port.local === true },
    variables: records(a.variables).map((v) => ({
      name: str(v.name),
      label: str(v.label),
      default: typeof v.default === 'string' ? v.default : '',
      generate: typeof v.generate === 'string' ? v.generate : '',
    })),
    notes: str(a.notes),
  };
}

export async function fetchCatalogue(): Promise<CatalogueApp[]> {
  return records(await request('GET', '/api/catalogue')).map(catalogueApp);
}

export async function fetchCatalogueApp(id: string): Promise<{ app: CatalogueApp; yaml: string }> {
  const body = await request('GET', `/api/catalogue/${encodeURIComponent(id)}`);
  if (!isRecord(body) || !isRecord(body.app)) {
    throw malformed();
  }
  return { app: catalogueApp(body.app), yaml: str(body.yaml) };
}

export async function installApp(id: string, input: { name: string; port: number; values: Record<string, string> }): Promise<string> {
  return jobOf(await request('POST', `/api/catalogue/${encodeURIComponent(id)}/install`, input));
}
