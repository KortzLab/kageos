import { ArrowClockwiseIcon } from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type SubmitEvent } from 'react';

import { can, usePermissions } from '../../auth/permissions';
import { ApiError } from '../../lib/api';
import { formatBytes, formatPercent } from '../../lib/format';
import { formatRelative } from '../../lib/time';
import { Button } from '../../ui/Button';
import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { FormError } from '../../ui/FormError';
import type { AppProps } from '../registry';
import { createSession } from '../terminal/api';
import { newLayout } from '../terminal/panes';
import {
  containerAction,
  fetchContainers,
  fetchImages,
  fetchLogs,
  fetchNetworks,
  fetchStats,
  fetchStatus,
  fetchVolumes,
  installDocker,
  pruneImages,
  pullImage,
  removeObject,
  type Container,
  type ContainerAction,
} from './api';
import styles from './Docker.module.css';
import { Apps, Projects } from './Projects';

type Tab = 'apps' | 'projects' | 'containers' | 'images' | 'volumes' | 'networks';
const tabs: { id: Tab; label: string }[] = [
  { id: 'apps', label: 'Apps' },
  { id: 'projects', label: 'Projects' },
  { id: 'containers', label: 'Containers' },
  { id: 'images', label: 'Images' },
  { id: 'volumes', label: 'Volumes' },
  { id: 'networks', label: 'Networks' },
];

/** What a removal is about to do, for the confirmation dialog. */
interface Pending {
  title: string;
  body: string;
  run: () => Promise<unknown>;
}

function errorText(error: unknown): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}

/** Containers, images, volumes and networks of the server's Docker. */
export function Docker({ openWindow }: AppProps) {
  const permissions = usePermissions();
  const canChange = can(permissions, 'docker', 'write');
  const status = useQuery({ queryKey: ['docker', 'status'], queryFn: fetchStatus, refetchInterval: 10_000 });
  const [tab, setTab] = useState<Tab>('containers');
  const queryClient = useQueryClient();
  const [pending, setPending] = useState<Pending | null>(null);
  const [error, setError] = useState<string>();

  const refresh = () => void queryClient.invalidateQueries({ queryKey: ['docker'] });
  /** Runs an action that starts a job, then shows the job. */
  async function runJob(start: () => Promise<string>) {
    setError(undefined);
    try {
      await start();
      openWindow('jobs');
      setTimeout(refresh, 1500);
    } catch (err) {
      setError(errorText(err));
    }
  }

  if (status.isError) {
    return <FormError message={errorText(status.error)} />;
  }
  if (!status.data) {
    return null;
  }
  if (!status.data.available) {
    const canInstall = canChange && can(permissions, 'packages', 'write');
    return (
      <div className={styles.empty}>
        <h2 className={styles.title}>Docker is not running</h2>
        <p className={styles.note}>
          Docker is not installed on this server, or its service is stopped.
          {canInstall
            ? ' KageOS can install Docker Engine and the Compose plugin from Docker’s official package repository.'
            : ' Ask an admin to install it.'}
        </p>
        <FormError message={error} />
        {canInstall && (
          <div>
            <Button variant="primary" onClick={() => void runJob(installDocker)}>
              Install Docker
            </Button>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className={styles.docker}>
      <div className={styles.toolbar}>
        <div role="tablist" aria-label="Docker" className={styles.tabs}>
          {tabs.map((t) => (
            <button
              key={t.id}
              type="button"
              role="tab"
              aria-selected={tab === t.id}
              className={styles.tab}
              onClick={() => {
                setTab(t.id);
              }}
            >
              {t.label}
            </button>
          ))}
        </div>
        <span className={styles.version}>Docker {status.data.version}</span>
        <Button variant="ghost" aria-label="Refresh" title="Refresh" onClick={refresh}>
          <ArrowClockwiseIcon size={16} />
        </Button>
      </div>
      <FormError message={error} />
      <div className={styles.body}>
        {tab === 'apps' && <Apps canChange={canChange} runJob={runJob} />}
        {tab === 'projects' && (
          <Projects
            canChange={canChange}
            runJob={runJob}
            confirm={(title, body, run) => {
              setPending({ title, body, run });
            }}
          />
        )}
        {tab === 'containers' && (
          <Containers
            canChange={canChange}
            onAction={(c, action) => {
              if (action === 'stop' || action === 'remove') {
                setPending({
                  title: `${action === 'stop' ? 'Stop' : 'Remove'} ${c.name}?`,
                  body:
                    action === 'stop'
                      ? 'What it serves stops answering until it is started again.'
                      : 'The container and its anonymous volumes are deleted. Named volumes stay.',
                  run: () => runJob(() => containerAction(c.name, action)),
                });
              } else {
                void runJob(() => containerAction(c.name, action));
              }
            }}
            onShell={async (c) => {
              setError(undefined);
              try {
                const session = await createSession(100, 30, c.name);
                openWindow('terminal', newLayout(`t-${session}`, `p-${session}`, session));
              } catch (err) {
                setError(errorText(err));
              }
            }}
          />
        )}
        {tab === 'images' && <Images canChange={canChange} onPull={(ref) => void runJob(() => pullImage(ref))} onRemove={setPending} onError={setError} />}
        {tab === 'volumes' && <Volumes canChange={canChange} onRemove={setPending} />}
        {tab === 'networks' && <Networks canChange={canChange} onRemove={setPending} />}
      </div>
      {pending && (
        <ConfirmDialog
          title={pending.title}
          confirmLabel="Continue"
          danger
          onConfirm={() => {
            const { run } = pending;
            setPending(null);
            void run()
              .then(refresh)
              .catch((err: unknown) => {
                setError(errorText(err));
              });
          }}
          onCancel={() => {
            setPending(null);
          }}
        >
          <p>{pending.body}</p>
        </ConfirmDialog>
      )}
    </div>
  );
}

function stateClass(state: string): string {
  return state === 'running' ? 'running' : state === 'exited' || state === 'dead' ? 'stopped' : 'other';
}

function Containers({
  canChange,
  onAction,
  onShell,
}: {
  canChange: boolean;
  onAction: (c: Container, action: ContainerAction) => void;
  onShell: (c: Container) => Promise<void>;
}) {
  const containers = useQuery({ queryKey: ['docker', 'containers'], queryFn: fetchContainers, refetchInterval: 5000 });
  const [selected, setSelected] = useState<string | null>(null);
  const list = containers.data ?? [];
  const current = list.find((c) => c.id === selected);

  if (containers.isError) {
    return <FormError message={errorText(containers.error)} />;
  }
  return (
    <div className={styles.split}>
      <div className={styles.scroll}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th>Name</th>
              <th>Image</th>
              <th>State</th>
              <th>Ports</th>
              <th className={styles.hideNarrow}>Project</th>
            </tr>
          </thead>
          <tbody>
            {list.map((c) => (
              <tr
                key={c.id}
                aria-selected={c.id === selected}
                className={styles.row}
                onClick={() => {
                  setSelected(c.id);
                }}
              >
                <td>
                  <button type="button" className={styles.link}>
                    {c.name}
                  </button>
                </td>
                <td className={styles.mono} title={c.image}>
                  {c.image}
                </td>
                <td>
                  <span className={styles.state} data-state={stateClass(c.state)}>
                    {c.state}
                  </span>{' '}
                  <span className={styles.muted}>{c.status}</span>
                </td>
                <td className={styles.mono}>
                  {c.ports
                    .filter((p) => p.public)
                    .map((p) => `${String(p.public)}→${String(p.private)}`)
                    .join(', ')}
                </td>
                <td className={styles.hideNarrow}>{c.project}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {containers.isSuccess && list.length === 0 && (
          <p className={styles.note}>No containers yet. Apps from the catalogue and Compose projects create them.</p>
        )}
      </div>
      {current && <ContainerDetail key={current.id} container={current} canChange={canChange} onAction={onAction} onShell={onShell} />}
    </div>
  );
}

function ContainerDetail({
  container: c,
  canChange,
  onAction,
  onShell,
}: {
  container: Container;
  canChange: boolean;
  onAction: (c: Container, action: ContainerAction) => void;
  onShell: (c: Container) => Promise<void>;
}) {
  const running = c.state === 'running';
  const logs = useQuery({ queryKey: ['docker', 'logs', c.id], queryFn: () => fetchLogs(c.id), refetchInterval: running ? 5000 : false });
  const stats = useQuery({
    queryKey: ['docker', 'stats', c.id],
    queryFn: () => fetchStats(c.id),
    enabled: running,
    refetchInterval: 4000,
  });
  return (
    <section className={styles.detail} aria-label={`Container ${c.name}`}>
      <header className={styles.detailHeader}>
        <h2 className={styles.title}>{c.name}</h2>
        {canChange && (
          <div className={styles.actions}>
            {running ? (
              <>
                <Button onClick={() => void onShell(c)}>Shell</Button>
                <Button
                  onClick={() => {
                    onAction(c, 'restart');
                  }}
                >
                  Restart
                </Button>
                <Button
                  onClick={() => {
                    onAction(c, 'stop');
                  }}
                >
                  Stop
                </Button>
              </>
            ) : (
              <Button
                variant="primary"
                onClick={() => {
                  onAction(c, 'start');
                }}
              >
                Start
              </Button>
            )}
            <Button
              variant="danger"
              onClick={() => {
                onAction(c, 'remove');
              }}
            >
              Remove
            </Button>
          </div>
        )}
      </header>
      {running && stats.data && (
        <dl className={styles.stats}>
          <dt>CPU</dt>
          <dd>{formatPercent(stats.data.cpuPercent)}</dd>
          <dt>Memory</dt>
          <dd>
            {formatBytes(stats.data.memory)}
            {stats.data.memoryLimit > 0 && ` of ${formatBytes(stats.data.memoryLimit)}`}
          </dd>
          <dt>Network</dt>
          <dd>
            {formatBytes(stats.data.netRx)} in, {formatBytes(stats.data.netTx)} out
          </dd>
        </dl>
      )}
      <pre className={styles.logs} aria-label="Logs">
        {logs.data ?? (logs.isError ? errorText(logs.error) : 'Loading logs')}
        {logs.data === '' && 'No output yet.'}
      </pre>
    </section>
  );
}

function Images({
  canChange,
  onPull,
  onRemove,
  onError,
}: {
  canChange: boolean;
  onPull: (ref: string) => void;
  onRemove: (p: Pending) => void;
  onError: (message: string) => void;
}) {
  const images = useQuery({ queryKey: ['docker', 'images'], queryFn: fetchImages });
  const prune = useMutation({ mutationFn: pruneImages, onError: (err) => { onError(errorText(err)); } });
  const now = new Date();
  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const ref = new FormData(event.currentTarget).get('image');
    if (typeof ref === 'string' && ref.trim()) {
      onPull(ref.trim());
    }
  }
  return (
    <div className={styles.scroll}>
      {canChange && (
        <form className={styles.pull} onSubmit={submit} aria-label="Pull an image">
          <input name="image" className={styles.input} placeholder="Image, such as nginx:1.27" aria-label="Image" />
          <Button type="submit">Pull</Button>
          <Button
            variant="ghost"
            onClick={() => {
              onRemove({
                title: 'Remove unused images?',
                body: 'Images no container uses and no tag names are deleted.',
                run: () => prune.mutateAsync(),
              });
            }}
          >
            Remove unused
          </Button>
        </form>
      )}
      {prune.data !== undefined && <p className={styles.note}>Freed {formatBytes(prune.data)}.</p>}
      <table className={styles.table}>
        <thead>
          <tr>
            <th>Image</th>
            <th>Size</th>
            <th>Created</th>
            <th>Used by</th>
            {canChange && <th className={styles.actionCol}>Action</th>}
          </tr>
        </thead>
        <tbody>
          {(images.data ?? []).map((i) => {
            const name = i.tags[0] ?? i.id.replace('sha256:', '').slice(0, 12);
            return (
              <tr key={i.id}>
                <td className={styles.mono} title={i.tags.join(', ')}>
                  {name}
                </td>
                <td>{formatBytes(i.size)}</td>
                <td>{formatRelative(i.created, now)}</td>
                <td>{i.containers < 0 ? '' : `${String(i.containers)} containers`}</td>
                {canChange && (
                  <td className={styles.actionCol}>
                    <Button
                      variant="ghost"
                      onClick={() => {
                        onRemove({ title: `Remove ${name}?`, body: 'The image is deleted from this server.', run: () => removeObject('images', i.id) });
                      }}
                    >
                      Remove
                    </Button>
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function Volumes({ canChange, onRemove }: { canChange: boolean; onRemove: (p: Pending) => void }) {
  const volumes = useQuery({ queryKey: ['docker', 'volumes'], queryFn: fetchVolumes });
  return (
    <div className={styles.scroll}>
      <table className={styles.table}>
        <thead>
          <tr>
            <th>Volume</th>
            <th>Project</th>
            <th className={styles.hideNarrow}>Stored at</th>
            {canChange && <th className={styles.actionCol}>Action</th>}
          </tr>
        </thead>
        <tbody>
          {(volumes.data ?? []).map((v) => (
            <tr key={v.name}>
              <td className={styles.mono}>{v.name}</td>
              <td>{v.project}</td>
              <td className={[styles.mono, styles.hideNarrow].join(' ')}>{v.mountpoint}</td>
              {canChange && (
                <td className={styles.actionCol}>
                  <Button
                    variant="ghost"
                    onClick={() => {
                      onRemove({
                        title: `Remove volume ${v.name}?`,
                        body: 'Everything stored in it is deleted and cannot be recovered.',
                        run: () => removeObject('volumes', v.name),
                      });
                    }}
                  >
                    Remove
                  </Button>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Networks({ canChange, onRemove }: { canChange: boolean; onRemove: (p: Pending) => void }) {
  const networks = useQuery({ queryKey: ['docker', 'networks'], queryFn: fetchNetworks });
  const builtIn = ['bridge', 'host', 'none'];
  return (
    <div className={styles.scroll}>
      <table className={styles.table}>
        <thead>
          <tr>
            <th>Network</th>
            <th>Driver</th>
            <th>Scope</th>
            {canChange && <th className={styles.actionCol}>Action</th>}
          </tr>
        </thead>
        <tbody>
          {(networks.data ?? []).map((n) => (
            <tr key={n.id}>
              <td className={styles.mono}>{n.name}</td>
              <td>{n.driver}</td>
              <td>{n.scope}</td>
              {canChange && (
                <td className={styles.actionCol}>
                  {!builtIn.includes(n.name) && (
                    <Button
                      variant="ghost"
                      onClick={() => {
                        onRemove({ title: `Remove network ${n.name}?`, body: 'Containers can no longer join it.', run: () => removeObject('networks', n.id) });
                      }}
                    >
                      Remove
                    </Button>
                  )}
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
