import { PlusIcon } from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type SubmitEvent } from 'react';

import { can, usePermissions } from '../../auth/permissions';
import { ApiError } from '../../lib/api';
import { formatRelative } from '../../lib/time';
import { Button } from '../../ui/Button';
import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { SelectField, TextField } from '../../ui/Field';
import { FormError } from '../../ui/FormError';
import type { AppProps } from '../registry';
import {
  appAction,
  deleteApp,
  deployApp,
  fetchAppLog,
  fetchApps,
  rotateSecret,
  saveApp,
  type AppInput,
  type DeployedApp,
  type Runtime,
} from './api';
import styles from './Deploys.module.css';

/** What each runtime usually needs; filled in when the runtime is chosen. */
const suggestions: Record<Runtime, { build: string; start: string }> = {
  node: { build: 'npm ci && npm run build --if-present', start: 'exec npm start' },
  python: { build: 'python3 -m venv .venv && .venv/bin/pip install -r requirements.txt', start: 'exec .venv/bin/python app.py' },
  php: { build: 'composer install --no-dev', start: 'exec php -S 127.0.0.1:$PORT -t public' },
  other: { build: '', start: '' },
};

function errorText(error: unknown): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}

function stateLabel(state: string): { text: string; kind: string } {
  if (state === 'active') return { text: 'Running', kind: 'running' };
  if (state === 'failed') return { text: 'Failed', kind: 'failed' };
  if (state === 'activating' || state === 'reloading') return { text: 'Starting', kind: 'other' };
  return { text: state === 'inactive' ? 'Stopped' : 'Not deployed', kind: 'stopped' };
}

/** Apps deployed from Git repositories and run as services. */
export function Deploys({ openWindow }: AppProps) {
  const permissions = usePermissions();
  const canChange = can(permissions, 'sites', 'write');
  const canEdit = canChange && can(permissions, 'terminal', 'write');
  const queryClient = useQueryClient();
  const data = useQuery({ queryKey: ['apps'], queryFn: fetchApps, refetchInterval: 5000 });
  const [selected, setSelected] = useState<string | null>(null);
  const [editing, setEditing] = useState<DeployedApp | 'new' | null>(null);
  const [secret, setSecret] = useState<{ name: string; secret: string } | null>(null);
  const [pending, setPending] = useState<{ title: string; body: string; run: () => Promise<unknown> } | null>(null);
  const [error, setError] = useState<string>();
  const refresh = () => void queryClient.invalidateQueries({ queryKey: ['apps'] });

  async function act(run: () => Promise<unknown>, showJobs = false) {
    setError(undefined);
    try {
      await run();
      if (showJobs) {
        openWindow('jobs');
      }
      refresh();
    } catch (err) {
      setError(errorText(err));
    }
  }

  if (data.isError) {
    return <FormError message={errorText(data.error)} />;
  }
  if (!data.data) {
    return null;
  }
  const apps = data.data.apps;
  const current = apps.find((a) => a.name === selected);
  const now = new Date();

  return (
    <div className={styles.deploys}>
      <nav className={styles.side} aria-label="Apps">
        {canEdit && (
          <Button
            variant="primary"
            onClick={() => {
              setEditing('new');
            }}
          >
            <PlusIcon size={14} /> Add an app
          </Button>
        )}
        <ul className={styles.list}>
          {apps.map((a) => {
            const st = stateLabel(a.state);
            return (
              <li key={a.name}>
                <button
                  type="button"
                  className={styles.item}
                  aria-current={a.name === selected}
                  onClick={() => {
                    setSelected(a.name);
                  }}
                >
                  <span className={styles.name}>{a.name}</span>
                  <span className={styles.meta}>
                    <span className={styles.state} data-state={st.kind}>
                      {st.text}
                    </span>{' '}
                    · port {a.port}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
        {apps.length === 0 && <p className={styles.note}>No apps yet. Add one to deploy it from a Git repository.</p>}
      </nav>
      <div className={styles.main}>
        <FormError message={error} />
        {secret && (
          <section className={styles.panel} aria-label="Webhook">
            <h2 className={styles.title}>Deploy on push</h2>
            <p className={styles.note}>
              Add this webhook to the repository to deploy {secret.name} whenever its branch is pushed. On GitHub: Settings,
              Webhooks, Add webhook; content type application/json. The secret is shown only now.
            </p>
            <dl className={styles.details}>
              <dt>Payload URL</dt>
              <dd className={styles.mono}>{`${window.location.origin}/api/hooks/apps/${secret.name}`}</dd>
              <dt>Secret</dt>
              <dd className={styles.mono}>{secret.secret}</dd>
            </dl>
            <div>
              <Button
                onClick={() => {
                  setSecret(null);
                }}
              >
                Done
              </Button>
            </div>
          </section>
        )}
        {current && !secret && (
          <AppDetail
            key={current.name}
            app={current}
            now={now}
            canChange={canChange}
            canEdit={canEdit}
            onDeploy={() => void act(() => deployApp(current.name), true)}
            onRestart={() => void act(() => appAction(current.name, 'restart'))}
            onStart={() => void act(() => appAction(current.name, 'start'))}
            onStop={() => {
              setPending({ title: `Stop ${current.name}?`, body: 'It stops answering until it is started again.', run: () => appAction(current.name, 'stop') });
            }}
            onEdit={() => {
              setEditing(current);
            }}
            onSecret={() =>
              void act(async () => {
                setSecret({ name: current.name, secret: await rotateSecret(current.name) });
              })
            }
            onDelete={() => {
              setPending({
                title: `Delete ${current.name}?`,
                body: 'Its service is stopped and removed, with its checkout. Sites that point to its port stop working.',
                run: () => deleteApp(current.name).then(() => {
                  setSelected(null);
                  openWindow('jobs');
                }),
              });
            }}
          />
        )}
        {!current && !secret && <p className={styles.note}>Choose an app to see its state and log.</p>}
      </div>
      {editing && (
        <AppForm
          app={editing === 'new' ? null : editing}
          linuxUsers={data.data.linuxUsers}
          onClose={(created) => {
            setEditing(null);
            refresh();
            if (created) {
              setSecret(created);
              setSelected(created.name);
            }
          }}
        />
      )}
      {pending && (
        <ConfirmDialog
          title={pending.title}
          confirmLabel="Continue"
          danger
          onConfirm={() => {
            const { run } = pending;
            setPending(null);
            void act(run);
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

function AppDetail(props: {
  app: DeployedApp;
  now: Date;
  canChange: boolean;
  canEdit: boolean;
  onDeploy: () => void;
  onRestart: () => void;
  onStart: () => void;
  onStop: () => void;
  onEdit: () => void;
  onSecret: () => void;
  onDelete: () => void;
}) {
  const { app, now } = props;
  const log = useQuery({ queryKey: ['apps', 'log', app.name], queryFn: () => fetchAppLog(app.name), refetchInterval: 5000 });
  const running = app.state === 'active';
  return (
    <section className={styles.panel} aria-label={`App ${app.name}`}>
      <header className={styles.header}>
        <h2 className={styles.title}>{app.name}</h2>
        {props.canChange && (
          <div className={styles.actions}>
            <Button variant="primary" onClick={props.onDeploy}>
              Deploy
            </Button>
            {running ? (
              <>
                <Button onClick={props.onRestart}>Restart</Button>
                <Button onClick={props.onStop}>Stop</Button>
              </>
            ) : (
              app.lastDeployAt && <Button onClick={props.onStart}>Start</Button>
            )}
            {props.canEdit && <Button onClick={props.onEdit}>Edit</Button>}
            <Button onClick={props.onSecret}>New webhook secret</Button>
            <Button variant="danger" onClick={props.onDelete}>
              Delete
            </Button>
          </div>
        )}
      </header>
      <dl className={styles.details}>
        <dt>Repository</dt>
        <dd className={styles.mono}>
          {app.repo} ({app.branch})
        </dd>
        <dt>Runs as</dt>
        <dd>
          {app.runUser}, port {app.port}
        </dd>
        <dt>Last deploy</dt>
        <dd>{app.lastDeployAt ? `${formatRelative(app.lastDeployAt, now)}, commit ${app.lastCommit || 'unknown'}` : 'Never'}</dd>
      </dl>
      {app.lastError && <p className={styles.error}>The last deploy failed: {app.lastError}</p>}
      <pre className={styles.log} aria-label="Log">
        {logText(log.data, log.error)}
      </pre>
    </section>
  );
}

/** The log, or why there is none: an empty log is not an error. */
function logText(data: string | undefined, error: Error | null): string {
  if (error) {
    return errorText(error);
  }
  return data === undefined || data === '' ? 'No output yet.' : data;
}

function AppForm({
  app,
  linuxUsers,
  onClose,
}: {
  app: DeployedApp | null;
  linuxUsers: string[];
  onClose: (created?: { name: string; secret: string }) => void;
}) {
  const [runtime, setRuntime] = useState<Runtime>(app?.runtime ?? 'node');
  const [commands, setCommands] = useState(app ? { build: app.build, start: app.start } : suggestions.node);
  const save = useMutation({
    mutationFn: (input: AppInput) => saveApp(input, !app),
    onSuccess: (secret, input) => {
      onClose(app ? undefined : { name: input.name, secret });
    },
  });
  const fieldError = (f: string) => (save.error instanceof ApiError && save.error.field === f ? save.error.message : undefined);

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const text = (k: string) => {
      const v = form.get(k);
      return typeof v === 'string' ? v : '';
    };
    save.mutate({
      name: app?.name ?? text('name').trim(),
      repo: text('repo').trim(),
      branch: text('branch').trim(),
      runtime,
      build: commands.build,
      start: commands.start,
      port: Number(text('port')),
      run_user: text('run_user'),
      env: text('env'),
      token: text('token'),
    });
  }

  return (
    <div className={styles.backdrop}>
      <form className={styles.dialog} onSubmit={submit} aria-label={app ? `Edit ${app.name}` : 'Add an app'}>
        <h2 className={styles.title}>{app ? `Edit ${app.name}` : 'Add an app'}</h2>
        <FormError message={save.error && !(save.error instanceof ApiError && save.error.field) ? errorText(save.error) : undefined} />
        <div className={styles.grid}>
          {!app && <TextField label="Name" name="name" placeholder="shop" required autoFocus error={fieldError('name')} />}
          <TextField label="Repository" name="repo" defaultValue={app?.repo} placeholder="https://github.com/owner/shop.git" required error={fieldError('repo')} />
          <TextField label="Branch" name="branch" defaultValue={app?.branch ?? 'main'} required error={fieldError('branch')} />
          <TextField
            label="Access token"
            name="token"
            type="password"
            autoComplete="off"
            hint={app?.hasToken ? 'Stored; leave empty to keep it.' : 'Only for a private repository.'}
            error={fieldError('token')}
          />
          <SelectField
            label="Runtime"
            value={runtime}
            onChange={(event) => {
              const next = event.target.value as Runtime;
              setRuntime(next);
              setCommands(suggestions[next]);
            }}
          >
            <option value="node">Node.js</option>
            <option value="python">Python</option>
            <option value="php">PHP</option>
            <option value="other">Other</option>
          </SelectField>
          <TextField label="Port" name="port" type="number" defaultValue={app?.port ?? 3000} hint="Given to the app as PORT." required error={fieldError('port')} />
          <SelectField label="Run as" name="run_user" defaultValue={app?.runUser ?? linuxUsers.find((u) => u !== 'root') ?? 'root'} error={fieldError('run_user')}>
            {linuxUsers.map((u) => (
              <option key={u} value={u}>
                {u}
              </option>
            ))}
          </SelectField>
        </div>
        <TextField
          label="Build command"
          value={commands.build}
          onChange={(event) => {
            setCommands({ ...commands, build: event.target.value });
          }}
          hint="Runs in the checkout after each fetch, as the app's user."
        />
        <TextField
          label="Start command"
          value={commands.start}
          onChange={(event) => {
            setCommands({ ...commands, start: event.target.value });
          }}
          error={fieldError('start')}
          hint="Keeps running; systemd restarts it if it stops."
          required
        />
        <label className={styles.envLabel} htmlFor="app-env">
          Environment <span className={styles.meta}>(KEY=value lines, stored encrypted)</span>
        </label>
        <textarea id="app-env" name="env" className={styles.code} rows={4} defaultValue={app?.env} spellCheck={false} />
        {fieldError('env') && <p className={styles.error}>{fieldError('env')}</p>}
        <div className={styles.actions}>
          <Button
            onClick={() => {
              onClose();
            }}
          >
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {app ? 'Save' : 'Add app'}
          </Button>
        </div>
      </form>
    </div>
  );
}
