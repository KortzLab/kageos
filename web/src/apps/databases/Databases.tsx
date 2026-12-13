import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type SubmitEvent } from 'react';

import { can, usePermissions } from '../../auth/permissions';
import { ApiError } from '../../lib/api';
import { formatBytes } from '../../lib/format';
import { Button } from '../../ui/Button';
import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { SelectField, TextField } from '../../ui/Field';
import { FormError } from '../../ui/FormError';
import type { AppProps } from '../registry';
import {
  createDatabase,
  createUser,
  dropDatabase,
  dropUser,
  dumpDatabase,
  dumpURL,
  fetchDatabases,
  fetchServers,
  fetchUsers,
  generatePassword,
  installServer,
  kindNames,
  restoreDump,
  runQuery,
  setUserPassword,
  type Kind,
  type QueryResult,
  type Server,
} from './api';
import styles from './Databases.module.css';

type Tab = 'databases' | 'users' | 'query' | 'dumps';
const tabs: { id: Tab; label: string }[] = [
  { id: 'databases', label: 'Databases' },
  { id: 'users', label: 'Users' },
  { id: 'query', label: 'Query' },
  { id: 'dumps', label: 'Dumps' },
];

interface Pending {
  title: string;
  body: string;
  label: string;
  run: () => Promise<unknown>;
}

function errorText(error: unknown): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}

function serverState(s: Server): { text: string; kind: string } {
  if (s.running) return { text: 'Running', kind: 'running' };
  if (s.installed) return { text: 'Stopped', kind: 'failed' };
  return { text: 'Not installed', kind: 'stopped' };
}

/** Database servers: installing them, their databases and users, queries and dumps. */
export function Databases({ openWindow }: AppProps) {
  const permissions = usePermissions();
  const canChange = can(permissions, 'databases', 'write');
  const canRun = canChange && can(permissions, 'terminal', 'write');
  const queryClient = useQueryClient();
  const data = useQuery({
    queryKey: ['databases'],
    queryFn: fetchServers,
    refetchInterval: 10000,
  });
  const [kind, setKind] = useState<Kind>('mariadb');
  const [tab, setTab] = useState<Tab>('databases');
  const [pending, setPending] = useState<Pending | null>(null);
  const [error, setError] = useState<string>();

  async function act(run: () => Promise<unknown>, showJobs = false) {
    setError(undefined);
    try {
      await run();
      if (showJobs) {
        openWindow('jobs');
      }
      await queryClient.invalidateQueries({ queryKey: ['databases'] });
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
  const server = data.data.servers.find((s) => s.kind === kind);
  const managed = (kind === 'mariadb' || kind === 'postgresql') && server?.running === true;

  return (
    <div className={styles.databases}>
      <nav className={styles.side} aria-label="Database servers">
        <ul className={styles.list}>
          {data.data.servers.map((s) => {
            const st = serverState(s);
            return (
              <li key={s.kind}>
                <button
                  type="button"
                  className={styles.item}
                  aria-current={s.kind === kind}
                  onClick={() => {
                    setKind(s.kind);
                    setError(undefined);
                  }}
                >
                  <span className={styles.name}>{kindNames[s.kind]}</span>
                  <span className={styles.state} data-state={st.kind}>
                    {st.text}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
      </nav>
      <div className={styles.main}>
        <FormError message={error} />
        {server && !managed && (
          <ServerPanel server={server} canChange={canChange} onInstall={() => void act(() => installServer(server.kind), true)} />
        )}
        {server && managed && (
          <>
            <div className={styles.bar}>
              <div role="tablist" aria-label={kindNames[kind]} className={styles.tabs}>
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
              <span className={styles.version}>{server.version}</span>
            </div>
            {tab === 'databases' && <DatabasesTab key={kind} kind={kind} canChange={canChange} act={act} confirm={setPending} />}
            {tab === 'users' && <UsersTab key={kind} kind={kind} canChange={canChange} act={act} confirm={setPending} />}
            {tab === 'query' && <QueryTab key={kind} kind={kind} canRun={canRun} />}
            {tab === 'dumps' && (
              <DumpsTab
                dumps={data.data.dumps.filter((d) => d.startsWith(`${kind}-`))}
                canChange={canChange}
                onRestore={(file) => {
                  setPending({
                    title: `Restore ${file}?`,
                    body: 'The database it came from is replaced with the contents of the dump. Changes made since are lost.',
                    label: 'Restore',
                    run: () => act(() => restoreDump(file), true),
                  });
                }}
              />
            )}
          </>
        )}
      </div>
      {pending && (
        <ConfirmDialog
          title={pending.title}
          confirmLabel={pending.label}
          danger
          onConfirm={() => {
            const { run } = pending;
            setPending(null);
            void run();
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

function ServerPanel({ server, canChange, onInstall }: { server: Server; canChange: boolean; onInstall: () => void }) {
  const name = kindNames[server.kind];
  const source =
    server.kind === 'mongodb'
      ? "Installed from MongoDB's official package repository, with its signing key."
      : "Installed from this distribution's packages.";
  return (
    <section className={styles.panel} aria-label={name}>
      <h2 className={styles.title}>{name}</h2>
      {server.installed ? (
        <dl className={styles.details}>
          <dt>Version</dt>
          <dd>{server.version || 'Unknown'}</dd>
          <dt>Service</dt>
          <dd className={styles.mono}>
            {server.service}, {server.running ? 'running' : 'stopped'}
          </dd>
        </dl>
      ) : (
        <p className={styles.note}>{server.note || `${name} is not installed. ${source}`}</p>
      )}
      {server.installed && !server.running && (
        <p className={styles.note}>Start {server.service} in the Services app to manage it here.</p>
      )}
      {server.running && (server.kind === 'redis' || server.kind === 'mongodb') && (
        <p className={styles.note}>
          {name} listens on this server only. Manage its data with {server.kind === 'redis' ? 'redis-cli' : 'mongosh'} in the
          terminal.
        </p>
      )}
      {!server.installed && !server.note && canChange && (
        <div>
          <Button variant="primary" onClick={onInstall}>
            Install {name}
          </Button>
        </div>
      )}
    </section>
  );
}

interface TabProps {
  kind: Kind;
  canChange: boolean;
  act: (run: () => Promise<unknown>, showJobs?: boolean) => Promise<void>;
  confirm: (p: Pending) => void;
}

function DatabasesTab({ kind, canChange, act, confirm }: TabProps) {
  const queryClient = useQueryClient();
  const list = useQuery({
    queryKey: ['databases', kind, 'list'],
    queryFn: () => fetchDatabases(kind),
  });
  const create = useMutation({
    mutationFn: (name: string) => createDatabase(kind, name),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['databases', kind] }),
  });
  const fieldError = create.error instanceof ApiError && create.error.field ? create.error.message : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const name = new FormData(form).get('name');
    if (typeof name === 'string') {
      create.mutate(name.trim(), {
        onSuccess: () => {
          form.reset();
        },
      });
    }
  }

  return (
    <section className={styles.panel} aria-label="Databases">
      {canChange && (
        <form className={styles.inline} onSubmit={submit} aria-label="Create a database">
          <TextField label="New database" name="name" placeholder="shop" required error={fieldError} />
          <Button type="submit" disabled={create.isPending}>
            Create
          </Button>
        </form>
      )}
      <FormError message={create.error && !fieldError ? errorText(create.error) : undefined} />
      {list.isError && <FormError message={errorText(list.error)} />}
      {list.data?.length === 0 && <p className={styles.note}>No databases yet.</p>}
      {list.data && list.data.length > 0 && (
        <table className={styles.table}>
          <thead>
            <tr>
              <th>Name</th>
              <th className={styles.num}>Size</th>
              {canChange && <th aria-label="Actions" />}
            </tr>
          </thead>
          <tbody>
            {list.data.map((db) => (
              <tr key={db.name}>
                <td className={styles.mono}>{db.name}</td>
                <td className={styles.num}>{formatBytes(db.size)}</td>
                {canChange && (
                  <td className={styles.actions}>
                    <Button onClick={() => void act(() => dumpDatabase(kind, db.name), true)}>Dump</Button>
                    <Button
                      variant="danger"
                      onClick={() => {
                        confirm({
                          title: `Delete ${db.name}?`,
                          body: 'The database and everything in it is deleted. Make a dump first if you may need it.',
                          label: 'Delete',
                          run: () => act(() => dropDatabase(kind, db.name)),
                        });
                      }}
                    >
                      Delete
                    </Button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}

function UsersTab({ kind, canChange, act, confirm }: TabProps) {
  const queryClient = useQueryClient();
  const users = useQuery({
    queryKey: ['databases', kind, 'users'],
    queryFn: () => fetchUsers(kind),
  });
  const dbs = useQuery({
    queryKey: ['databases', kind, 'list'],
    queryFn: () => fetchDatabases(kind),
  });
  const [adding, setAdding] = useState(false);
  const [shown, setShown] = useState<{ user: string; password: string } | null>(null);
  const [chosen, setChosen] = useState<string[]>([]);
  const create = useMutation({
    mutationFn: (input: { name: string; password: string }) => createUser(kind, input.name, input.password, chosen),
    onSuccess: (_, input) => {
      setShown({ user: input.name, password: input.password });
      setAdding(false);
      setChosen([]);
      void queryClient.invalidateQueries({ queryKey: ['databases', kind] });
    },
  });
  const fieldError = (f: string) =>
    create.error instanceof ApiError && create.error.field === f ? create.error.message : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const name = new FormData(event.currentTarget).get('name');
    if (typeof name === 'string') {
      create.mutate({ name: name.trim(), password: generatePassword() });
    }
  }

  function newPassword(user: string) {
    const password = generatePassword();
    void act(async () => {
      await setUserPassword(kind, user, password);
      setShown({ user, password });
    });
  }

  return (
    <section className={styles.panel} aria-label="Users">
      {shown && (
        <div className={styles.secret} role="status">
          <p className={styles.note}>
            The password of <span className={styles.mono}>{shown.user}</span> is shown only now. It connects from this server
            only, on localhost.
          </p>
          <code className={styles.mono}>{shown.password}</code>
          <div>
            <Button
              onClick={() => {
                setShown(null);
              }}
            >
              Done
            </Button>
          </div>
        </div>
      )}
      {canChange && !adding && (
        <div>
          <Button
            onClick={() => {
              setAdding(true);
            }}
          >
            Add a user
          </Button>
        </div>
      )}
      {adding && (
        <form className={styles.form} onSubmit={submit} aria-label="Add a user">
          <TextField label="User name" name="name" placeholder="shop_app" required autoFocus error={fieldError('name')} />
          <fieldset className={styles.choices}>
            <legend>{kind === 'postgresql' ? 'Databases it owns' : 'Databases it may use'}</legend>
            {dbs.data?.length === 0 && <p className={styles.note}>Create a database first, or add the user without one.</p>}
            {dbs.data?.map((db) => (
              <label key={db.name} className={styles.choice}>
                <input
                  type="checkbox"
                  checked={chosen.includes(db.name)}
                  onChange={(event) => {
                    setChosen(event.target.checked ? [...chosen, db.name] : chosen.filter((n) => n !== db.name));
                  }}
                />
                <span className={styles.mono}>{db.name}</span>
              </label>
            ))}
          </fieldset>
          <p className={styles.note}>A strong password is made for it and shown once.</p>
          <FormError message={create.error && !fieldError('name') ? errorText(create.error) : undefined} />
          <div className={styles.actions}>
            <Button
              onClick={() => {
                setAdding(false);
              }}
            >
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={create.isPending}>
              Add user
            </Button>
          </div>
        </form>
      )}
      {users.isError && <FormError message={errorText(users.error)} />}
      {users.data?.length === 0 && <p className={styles.note}>No users yet, apart from the server&apos;s own.</p>}
      {users.data && users.data.length > 0 && (
        <table className={styles.table}>
          <thead>
            <tr>
              <th>User</th>
              <th>Databases</th>
              {canChange && <th aria-label="Actions" />}
            </tr>
          </thead>
          <tbody>
            {users.data.map((u) => (
              <tr key={u.name}>
                <td className={styles.mono}>{u.name}</td>
                <td className={styles.mono}>{u.databases.join(', ') || 'None'}</td>
                {canChange && (
                  <td className={styles.actions}>
                    <Button
                      onClick={() => {
                        newPassword(u.name);
                      }}
                    >
                      New password
                    </Button>
                    <Button
                      variant="danger"
                      onClick={() => {
                        confirm({
                          title: `Delete ${u.name}?`,
                          body:
                            kind === 'postgresql'
                              ? 'Apps that sign in as this user stop working. Databases it owns are kept and pass to postgres.'
                              : 'Apps that sign in as this user stop working. Its databases are kept.',
                          label: 'Delete',
                          run: () => act(() => dropUser(kind, u.name)),
                        });
                      }}
                    >
                      Delete
                    </Button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}

function QueryTab({ kind, canRun }: { kind: Kind; canRun: boolean }) {
  const dbs = useQuery({
    queryKey: ['databases', kind, 'list'],
    queryFn: () => fetchDatabases(kind),
  });
  const [database, setDatabase] = useState('');
  const [sql, setSql] = useState('');
  const [readOnly, setReadOnly] = useState(true);
  const run = useMutation({
    mutationFn: () => runQuery(kind, database || (dbs.data?.[0]?.name ?? ''), sql, readOnly),
  });
  const result: QueryResult | undefined = run.data;

  if (dbs.data?.length === 0) {
    return <p className={styles.note}>Create a database to query it.</p>;
  }
  return (
    <section className={styles.panel} aria-label="Query">
      <form
        className={styles.form}
        onSubmit={(event) => {
          event.preventDefault();
          run.mutate();
        }}
      >
        <SelectField
          label="Database"
          value={database || (dbs.data?.[0]?.name ?? '')}
          onChange={(event) => {
            setDatabase(event.target.value);
          }}
        >
          {dbs.data?.map((db) => (
            <option key={db.name} value={db.name}>
              {db.name}
            </option>
          ))}
        </SelectField>
        <label className={styles.label} htmlFor="database-sql">
          Statement
        </label>
        <textarea
          id="database-sql"
          className={styles.code}
          rows={5}
          spellCheck={false}
          value={sql}
          placeholder="SELECT * FROM orders ORDER BY id DESC LIMIT 20"
          onChange={(event) => {
            setSql(event.target.value);
          }}
          onKeyDown={(event) => {
            if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
              event.preventDefault();
              run.mutate();
            }
          }}
        />
        <div className={styles.row}>
          <label className={styles.choice}>
            <input
              type="checkbox"
              checked={readOnly}
              disabled={!canRun}
              onChange={(event) => {
                setReadOnly(event.target.checked);
              }}
            />
            Read only
          </label>
          <span className={styles.note}>
            {readOnly
              ? 'Runs one statement as an account that can only read.'
              : "Runs as the server's administrator, after you confirm who you are."}
          </span>
          <Button type="submit" variant="primary" disabled={run.isPending || sql.trim() === ''}>
            Run
          </Button>
        </div>
      </form>
      {run.isError && <FormError message={errorText(run.error)} />}
      {result?.message && <p className={styles.note}>{result.message}</p>}
      {result && result.columns.length > 0 && (
        <>
          <div className={styles.results}>
            <table className={styles.table}>
              <thead>
                <tr>
                  {result.columns.map((c, i) => (
                    <th key={i}>{c}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {result.rows.map((row, i) => (
                  <tr key={i}>
                    {row.map((cell, j) => (
                      <td key={j} className={styles.mono}>
                        {cell}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className={styles.note}>
            {result.rows.length} {result.rows.length === 1 ? 'row' : 'rows'}
            {result.truncated ? ', the first 1,000 of more' : ''}
          </p>
        </>
      )}
    </section>
  );
}

function DumpsTab({ dumps, canChange, onRestore }: { dumps: string[]; canChange: boolean; onRestore: (file: string) => void }) {
  if (!canChange) {
    return (
      <p className={styles.note}>
        Dumps hold all of a database&apos;s data, so they are shown to those who may change databases.
      </p>
    );
  }
  return (
    <section className={styles.panel} aria-label="Dumps">
      <p className={styles.note}>
        Dumps are kept in /var/backups/kageos, readable by root only. Make one from the Databases tab.
      </p>
      {dumps.length === 0 && <p className={styles.note}>No dumps yet.</p>}
      {dumps.length > 0 && (
        <table className={styles.table}>
          <tbody>
            {dumps.map((file) => (
              <tr key={file}>
                <td className={styles.mono}>{file}</td>
                <td className={styles.actions}>
                  <a className={styles.link} href={dumpURL(file)} download>
                    Download
                  </a>
                  <Button
                    variant="danger"
                    onClick={() => {
                      onRestore(file);
                    }}
                  >
                    Restore
                  </Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}
