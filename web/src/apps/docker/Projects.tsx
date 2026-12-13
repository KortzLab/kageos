import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type SubmitEvent } from 'react';

import { ApiError } from '../../lib/api';
import { Button } from '../../ui/Button';
import { FormError } from '../../ui/FormError';
import {
  deleteProject,
  fetchCatalogue,
  fetchCatalogueApp,
  fetchProject,
  fetchProjects,
  installApp,
  runProject,
  saveProject,
  type CatalogueApp,
  type ProjectCommand,
  type ProjectItem,
} from './api';
import styles from './Docker.module.css';

const starter = `services:
  web:
    image: nginx:1.27
    restart: unless-stopped
    ports:
      - "\${PORT:-8080}:80"
`;

function errorText(error: unknown): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}

function stateOf(p: ProjectItem): string {
  if (p.containers.length === 0) {
    return 'stopped';
  }
  const running = p.containers.filter((c) => c.state === 'running').length;
  return running === p.containers.length ? 'running' : running === 0 ? 'stopped' : 'partly running';
}

interface Props {
  canChange: boolean;
  /** Runs something that starts a job, and shows the job. */
  runJob: (start: () => Promise<string>) => Promise<void>;
  /** Asks before something destructive. */
  confirm: (title: string, body: string, run: () => Promise<unknown>) => void;
}

/** Compose projects: KageOS's own, editable, and others Docker runs. */
export function Projects({ canChange, runJob, confirm }: Props) {
  const projects = useQuery({ queryKey: ['docker', 'projects'], queryFn: fetchProjects, refetchInterval: 5000 });
  const [selected, setSelected] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const list = projects.data ?? [];
  const current = list.find((p) => p.name === selected);

  return (
    <div className={styles.columns}>
      <div className={styles.side}>
        {canChange && (
          <Button
            onClick={() => {
              setCreating(true);
              setSelected(null);
            }}
          >
            New project
          </Button>
        )}
        <ul className={styles.sideList} aria-label="Projects">
          {list.map((p) => (
            <li key={p.name}>
              <button
                type="button"
                className={styles.sideItem}
                aria-current={p.name === selected}
                onClick={() => {
                  setSelected(p.name);
                  setCreating(false);
                }}
              >
                <span className={styles.sideName}>{p.name}</span>
                <span className={styles.muted}>
                  <span className={styles.state} data-state={stateOf(p) === 'running' ? 'running' : stateOf(p) === 'stopped' ? 'stopped' : 'other'}>
                    {stateOf(p)}
                  </span>
                  {!p.managed && ' · started outside KageOS'}
                </span>
              </button>
            </li>
          ))}
        </ul>
        {projects.isSuccess && list.length === 0 && <p className={styles.note}>No projects yet. Install an app, or create one.</p>}
      </div>
      <div className={styles.main}>
        {creating && (
          <ProjectEditor
            key="new"
            create
            canChange={canChange}
            onSaved={(name) => {
              setCreating(false);
              setSelected(name);
            }}
            runJob={runJob}
            confirm={confirm}
          />
        )}
        {current && !current.managed && (
          <div className={styles.panel}>
            <h2 className={styles.title}>{current.name}</h2>
            <p className={styles.note}>
              This project was started outside KageOS, so its files are not here to edit. Its containers are in the
              Containers tab.
            </p>
          </div>
        )}
        {current?.managed && <ProjectEditor key={current.name} name={current.name} canChange={canChange} runJob={runJob} confirm={confirm} />}
      </div>
    </div>
  );
}

function ProjectEditor({
  name,
  create = false,
  canChange,
  onSaved,
  runJob,
  confirm,
}: {
  name?: string;
  create?: boolean;
  canChange: boolean;
  onSaved?: (name: string) => void;
  runJob: Props['runJob'];
  confirm: Props['confirm'];
}) {
  const queryClient = useQueryClient();
  const files = useQuery({ queryKey: ['docker', 'project', name], queryFn: () => fetchProject(name ?? ''), enabled: !create });
  const [draft, setDraft] = useState<{ name: string; yaml: string; env: string } | null>(
    create ? { name: '', yaml: starter, env: 'PORT=8080\n' } : null,
  );
  const [warnings, setWarnings] = useState<string[] | null>(null);
  const save = useMutation({
    mutationFn: (p: { name: string; yaml: string; env: string }) => saveProject(p, create),
    onSuccess: (w, p) => {
      setWarnings(w);
      // Saved: show what is on the server, so it no longer counts as changed.
      if (!create) {
        queryClient.setQueryData(['docker', 'project', name], { name: p.name, yaml: p.yaml, env: p.env, warnings: w });
        setDraft(null);
      }
      void queryClient.invalidateQueries({ queryKey: ['docker', 'projects'] });
      onSaved?.(p.name);
    },
  });

  const loaded = files.data;
  const value = draft ?? (loaded ? { name: loaded.name, yaml: loaded.yaml, env: loaded.env } : null);
  if (files.isError) {
    return <FormError message={errorText(files.error)} />;
  }
  if (!value) {
    return null;
  }
  const shownWarnings = warnings ?? loaded?.warnings ?? [];
  const dirty = draft !== null && (create || draft.yaml !== loaded?.yaml || draft.env !== loaded.env);
  const command = (c: ProjectCommand) => () => void runJob(() => runProject(value.name, c));

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    if (value) {
      save.mutate(value);
    }
  }

  return (
    <form className={styles.panel} onSubmit={submit} aria-label={create ? 'New project' : `Project ${value.name}`}>
      <header className={styles.detailHeader}>
        {create ? (
          <input
            className={styles.input}
            aria-label="Project name"
            placeholder="Project name, such as site"
            value={value.name}
            onChange={(event) => {
              setDraft({ ...value, name: event.target.value });
            }}
          />
        ) : (
          <h2 className={styles.title}>{value.name}</h2>
        )}
        {canChange && !create && (
          <div className={styles.actions}>
            <Button onClick={command('up')} disabled={dirty} title={dirty ? 'Save first' : undefined}>
              Start
            </Button>
            <Button onClick={command('restart')}>Restart</Button>
            <Button onClick={command('pull')}>Update images</Button>
            <Button
              onClick={() => {
                confirm(`Stop ${value.name}?`, 'Its containers are stopped and removed. Volumes and files stay.', () =>
                  runJob(() => runProject(value.name, 'down')),
                );
              }}
            >
              Stop
            </Button>
            <Button
              variant="danger"
              onClick={() => {
                confirm(
                  `Delete ${value.name}?`,
                  'Its containers are stopped and its files removed. Named volumes, which hold its data, stay until you remove them.',
                  () => runJob(() => deleteProject(value.name)),
                );
              }}
            >
              Delete
            </Button>
          </div>
        )}
      </header>
      {shownWarnings.length > 0 && (
        <ul className={styles.warnings} aria-label="Warnings">
          {shownWarnings.map((w) => (
            <li key={w}>{w}</li>
          ))}
        </ul>
      )}
      <FormError message={save.error ? errorText(save.error) : undefined} />
      <label className={styles.fileLabel} htmlFor="compose-yaml">
        compose.yaml
      </label>
      <textarea
        id="compose-yaml"
        className={styles.code}
        spellCheck={false}
        readOnly={!canChange}
        value={value.yaml}
        rows={16}
        onChange={(event) => {
          setDraft({ ...value, yaml: event.target.value });
        }}
      />
      {canChange && (
        <>
          <label className={styles.fileLabel} htmlFor="compose-env">
            .env <span className={styles.muted}>(settings and passwords, readable by root only)</span>
          </label>
          <textarea
            id="compose-env"
            className={styles.code}
            spellCheck={false}
            value={value.env}
            rows={5}
            onChange={(event) => {
              setDraft({ ...value, env: event.target.value });
            }}
          />
          <div className={styles.actions}>
            <Button type="submit" variant="primary" disabled={!dirty || save.isPending}>
              {create ? 'Create project' : 'Save'}
            </Button>
          </div>
        </>
      )}
    </form>
  );
}

/** Ready-made apps from the catalogue. */
export function Apps({ canChange, runJob }: Pick<Props, 'canChange' | 'runJob'>) {
  const apps = useQuery({ queryKey: ['catalogue'], queryFn: fetchCatalogue, staleTime: 10 * 60_000 });
  const [chosen, setChosen] = useState<CatalogueApp | null>(null);

  if (apps.isError) {
    return <FormError message={errorText(apps.error)} />;
  }
  if (chosen) {
    return (
      <InstallForm
        key={chosen.id}
        app={chosen}
        canChange={canChange}
        runJob={runJob}
        onBack={() => {
          setChosen(null);
        }}
      />
    );
  }
  return (
    <div className={styles.scroll}>
      <ul className={styles.cards} aria-label="Apps">
        {(apps.data ?? []).map((a) => (
          <li key={a.id}>
            <button
              type="button"
              className={styles.card}
              onClick={() => {
                setChosen(a);
              }}
            >
              <span className={styles.sideName}>{a.name}</span>
              <span className={styles.muted}>{a.category}</span>
              <span className={styles.cardText}>{a.description}</span>
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}

function InstallForm({
  app,
  canChange,
  runJob,
  onBack,
}: {
  app: CatalogueApp;
  canChange: boolean;
  runJob: Props['runJob'];
  onBack: () => void;
}) {
  const details = useQuery({ queryKey: ['catalogue', app.id], queryFn: () => fetchCatalogueApp(app.id) });
  const [error, setError] = useState<string>();

  async function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const values: Record<string, string> = {};
    for (const v of app.variables) {
      const value = form.get(v.name);
      values[v.name] = typeof value === 'string' ? value : '';
    }
    const name = form.get('name');
    const port = form.get('port');
    setError(undefined);
    try {
      await runJob(() =>
        installApp(app.id, {
          name: typeof name === 'string' ? name.trim() : '',
          port: typeof port === 'string' ? Number(port) : 0,
          values,
        }),
      );
    } catch (err) {
      setError(errorText(err));
    }
  }

  return (
    <form className={styles.panel} onSubmit={(event) => void submit(event)} aria-label={`Install ${app.name}`}>
      <header className={styles.detailHeader}>
        <h2 className={styles.title}>{app.name}</h2>
        <Button variant="ghost" onClick={onBack}>
          Back to apps
        </Button>
      </header>
      <p className={styles.note}>
        {app.description} <a href={app.website} target="_blank" rel="noreferrer noopener">{app.website}</a>
      </p>
      <FormError message={error} />
      {canChange && (
        <div className={styles.fields}>
          <label>
            <span className={styles.fileLabel}>Project name</span>
            <input name="name" className={styles.input} defaultValue={app.id} required />
          </label>
          <label>
            <span className={styles.fileLabel}>
              {app.port.label}
              {app.port.local && <span className={styles.muted}> (this server only)</span>}
            </span>
            <input name="port" type="number" min={1} max={65535} className={styles.input} defaultValue={app.port.default} required />
          </label>
          {app.variables.map((v) => (
            <label key={v.name}>
              <span className={styles.fileLabel}>{v.label}</span>
              <input
                name={v.name}
                className={styles.input}
                defaultValue={v.default}
                placeholder={v.generate ? 'Leave empty to generate one' : undefined}
              />
            </label>
          ))}
        </div>
      )}
      <p className={styles.note}>{app.notes} Generated passwords are kept in the project&apos;s .env file.</p>
      <label className={styles.fileLabel} htmlFor="app-yaml">
        compose.yaml, as it will be installed
      </label>
      <textarea id="app-yaml" className={styles.code} readOnly rows={14} value={details.data?.yaml ?? 'Loading'} />
      {canChange && (
        <div className={styles.actions}>
          <Button type="submit" variant="primary">
            Install {app.name}
          </Button>
        </div>
      )}
    </form>
  );
}
