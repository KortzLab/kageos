import { PlusIcon } from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type SubmitEvent } from 'react';

import { can, usePermissions } from '../../auth/permissions';
import { ApiError } from '../../lib/api';
import { formatBytes } from '../../lib/format';
import { formatRelative } from '../../lib/time';
import { Button } from '../../ui/Button';
import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { SelectField, TextField } from '../../ui/Field';
import { FormError } from '../../ui/FormError';
import type { AppProps } from '../registry';
import {
  deletePlan,
  fetchPassword,
  fetchPlans,
  fetchPublicKey,
  fetchSnapshots,
  installRestic,
  restoreSnapshot,
  runPlan,
  savePlan,
  type Plan,
  type PlanInput,
  type Schedule,
  type Snapshot,
  type TargetKind,
} from './api';
import styles from './Backups.module.css';

const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];

function errorText(error: unknown): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}

function describeTarget(p: Plan): string {
  const t = p.target;
  if (t.kind === 's3') return `S3: ${t.endpoint}/${t.bucket}`;
  if (t.kind === 'sftp') return `SFTP: ${t.user}@${t.host}:${t.path}${t.port === 22 ? '' : ` (port ${String(t.port)})`}`;
  return `This server: ${t.path}`;
}

function describeSchedule(p: Plan): string {
  if (p.schedule === 'hourly') return `Every hour at minute ${p.at.slice(3)}`;
  if (p.schedule === 'daily') return `Every day at ${p.at}`;
  if (p.schedule === 'weekly') return `Every ${weekdays[p.weekday] ?? ''} at ${p.at}`;
  return 'Only when run by hand';
}

function describeKeep(p: Plan): string {
  const parts = [
    p.keepDaily > 0 ? `${String(p.keepDaily)} daily` : '',
    p.keepWeekly > 0 ? `${String(p.keepWeekly)} weekly` : '',
    p.keepMonthly > 0 ? `${String(p.keepMonthly)} monthly` : '',
  ].filter(Boolean);
  return parts.length > 0 ? `${parts.join(', ')}, and always the newest` : 'Every snapshot';
}

/** Backup plans run with restic, their snapshots and restores. */
export function Backups({ openWindow }: AppProps) {
  const permissions = usePermissions();
  const canChange = can(permissions, 'backups', 'write');
  const canEdit = canChange && can(permissions, 'terminal', 'write');
  const queryClient = useQueryClient();
  const data = useQuery({ queryKey: ['backups'], queryFn: fetchPlans, refetchInterval: 10000 });
  const [selected, setSelected] = useState<string | null>(null);
  const [editing, setEditing] = useState<Plan | 'new' | null>(null);
  const [password, setPassword] = useState<{ name: string; password: string } | null>(null);
  const [pending, setPending] = useState<{ title: string; body: string; run: () => Promise<unknown> } | null>(null);
  const [error, setError] = useState<string>();

  async function act(run: () => Promise<unknown>, showJobs = false) {
    setError(undefined);
    try {
      await run();
      if (showJobs) {
        openWindow('jobs');
      }
      await queryClient.invalidateQueries({ queryKey: ['backups'] });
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
  const { plans, restic } = data.data;
  const current = plans.find((p) => p.name === selected);
  const now = new Date();

  return (
    <div className={styles.backups}>
      <nav className={styles.side} aria-label="Backup plans">
        {canEdit && (
          <Button
            variant="primary"
            onClick={() => {
              setEditing('new');
            }}
          >
            <PlusIcon size={14} /> Add a plan
          </Button>
        )}
        <ul className={styles.list}>
          {plans.map((p) => (
            <li key={p.name}>
              <button
                type="button"
                className={styles.item}
                aria-current={p.name === selected}
                onClick={() => {
                  setSelected(p.name);
                  setPassword(null);
                }}
              >
                <span className={styles.name}>{p.name}</span>
                <span className={styles.meta}>
                  {p.lastError ? (
                    <span className={styles.state} data-state="failed">
                      Last run failed
                    </span>
                  ) : p.lastRunAt ? (
                    `Backed up ${formatRelative(p.lastRunAt, now)}`
                  ) : (
                    'Not run yet'
                  )}
                </span>
              </button>
            </li>
          ))}
        </ul>
        {plans.length === 0 && <p className={styles.note}>No backup plans yet.</p>}
      </nav>
      <div className={styles.main}>
        {!restic && (
          <section className={styles.banner} aria-label="restic">
            <p className={styles.note}>
              Backups run with restic, which is not installed. It comes from this distribution&apos;s packages.
            </p>
            {canChange && (
              <Button variant="primary" onClick={() => void act(installRestic, true)}>
                Install restic
              </Button>
            )}
          </section>
        )}
        <FormError message={error} />
        {password && (
          <section className={styles.panel} aria-label="Repository password">
            <h2 className={styles.title}>Repository password</h2>
            <p className={styles.note}>
              Keep this password somewhere other than this server. With it, restic opens the snapshots of {password.name} even if
              this server is lost; without it, no one can.
            </p>
            <code className={styles.secret}>{password.password}</code>
            <div>
              <Button
                onClick={() => {
                  setPassword(null);
                }}
              >
                Done
              </Button>
            </div>
          </section>
        )}
        {current && !password && (
          <PlanDetail
            key={current.name}
            plan={current}
            now={now}
            canChange={canChange}
            canEdit={canEdit}
            onRun={() => void act(() => runPlan(current.name), true)}
            onRestore={(snapshot, path) => void act(() => restoreSnapshot(current.name, snapshot, path), true)}
            onEdit={() => {
              setEditing(current);
            }}
            onPassword={() =>
              void act(async () => {
                setPassword({ name: current.name, password: await fetchPassword(current.name) });
              })
            }
            onDelete={() => {
              setPending({
                title: `Delete the plan ${current.name}?`,
                body: 'It stops running. Its snapshots stay where they are, and the password shown here still opens them.',
                run: () =>
                  deletePlan(current.name).then(() => {
                    setSelected(null);
                  }),
              });
            }}
          />
        )}
        {!current && !password && plans.length > 0 && <p className={styles.note}>Choose a plan to see its snapshots.</p>}
      </div>
      {editing && (
        <PlanForm
          plan={editing === 'new' ? null : editing}
          onClose={(created) => {
            setEditing(null);
            void queryClient.invalidateQueries({ queryKey: ['backups'] });
            if (created) {
              setPassword(created);
              setSelected(created.name);
            }
          }}
        />
      )}
      {pending && (
        <ConfirmDialog
          title={pending.title}
          confirmLabel="Delete"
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

function PlanDetail(props: {
  plan: Plan;
  now: Date;
  canChange: boolean;
  canEdit: boolean;
  onRun: () => void;
  onRestore: (snapshot: string, path: string) => void;
  onEdit: () => void;
  onPassword: () => void;
  onDelete: () => void;
}) {
  const { plan, now } = props;
  const snapshots = useQuery({ queryKey: ['backups', plan.name, 'snapshots'], queryFn: () => fetchSnapshots(plan.name) });
  const [restoring, setRestoring] = useState<Snapshot | null>(null);
  return (
    <section className={styles.panel} aria-label={`Plan ${plan.name}`}>
      <header className={styles.header}>
        <h2 className={styles.title}>{plan.name}</h2>
        {props.canChange && (
          <div className={styles.actions}>
            <Button variant="primary" onClick={props.onRun}>
              Back up now
            </Button>
            {props.canEdit && <Button onClick={props.onEdit}>Edit</Button>}
            <Button onClick={props.onPassword}>Show password</Button>
            <Button variant="danger" onClick={props.onDelete}>
              Delete
            </Button>
          </div>
        )}
      </header>
      <dl className={styles.details}>
        <dt>Backs up</dt>
        <dd className={styles.mono}>
          {[...plan.paths, ...(plan.databases ? ['all MariaDB and PostgreSQL databases'] : [])].join(', ')}
        </dd>
        <dt>To</dt>
        <dd className={styles.mono}>{describeTarget(plan)}</dd>
        <dt>When</dt>
        <dd>
          {describeSchedule(plan)}
          {plan.nextRun ? `; next ${formatRelative(plan.nextRun, now)}` : ''}
        </dd>
        <dt>Keeps</dt>
        <dd>{describeKeep(plan)}</dd>
      </dl>
      {plan.lastError && <p className={styles.error}>The last run failed: {plan.lastError}</p>}
      <h3 className={styles.subtitle}>Snapshots</h3>
      {snapshots.isError && <FormError message={errorText(snapshots.error)} />}
      {snapshots.data?.length === 0 && <p className={styles.note}>No snapshots yet. Back up to make the first one.</p>}
      {snapshots.data && snapshots.data.length > 0 && (
        <table className={styles.table}>
          <thead>
            <tr>
              <th>Made</th>
              <th>ID</th>
              <th className={styles.num}>Added</th>
              {props.canChange && <th aria-label="Actions" />}
            </tr>
          </thead>
          <tbody>
            {snapshots.data.map((s) => (
              <tr key={s.id}>
                <td title={s.time.toLocaleString()}>{formatRelative(s.time, now)}</td>
                <td className={styles.mono}>{s.id.slice(0, 8)}</td>
                <td className={styles.num}>{s.size > 0 ? formatBytes(s.size) : '-'}</td>
                {props.canChange && (
                  <td className={styles.rowActions}>
                    <Button
                      onClick={() => {
                        setRestoring(s);
                      }}
                    >
                      Restore
                    </Button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {restoring && (
        <RestoreDialog
          plan={plan}
          snapshot={restoring}
          onClose={() => {
            setRestoring(null);
          }}
          onRestore={(path) => {
            setRestoring(null);
            props.onRestore(restoring.id, path);
          }}
        />
      )}
    </section>
  );
}

function RestoreDialog({
  plan,
  snapshot,
  onClose,
  onRestore,
}: {
  plan: Plan;
  snapshot: Snapshot;
  onClose: () => void;
  onRestore: (path: string) => void;
}) {
  const [path, setPath] = useState('');
  return (
    <div className={styles.backdrop}>
      <form
        className={styles.dialog}
        aria-label="Restore a snapshot"
        onSubmit={(event) => {
          event.preventDefault();
          onRestore(path.trim());
        }}
      >
        <h2 className={styles.title}>Restore snapshot {snapshot.id.slice(0, 8)}</h2>
        <p className={styles.note}>
          Files are restored into a new folder under /var/lib/kageos-restore, named after {plan.name} and the snapshot. Nothing on
          the server is overwritten: copy back what you need with the Files app.
        </p>
        <TextField
          label="Only this path"
          value={path}
          placeholder={snapshot.paths[0] ?? '/var/www'}
          hint="Leave empty to restore the whole snapshot."
          onChange={(event) => {
            setPath(event.target.value);
          }}
        />
        <div className={styles.actions}>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary">
            Restore
          </Button>
        </div>
      </form>
    </div>
  );
}

function PlanForm({ plan, onClose }: { plan: Plan | null; onClose: (created?: { name: string; password: string }) => void }) {
  const [kind, setKind] = useState<TargetKind>(plan?.target.kind ?? 'local');
  const [schedule, setSchedule] = useState<Schedule>(plan?.schedule ?? 'daily');
  const publicKey = useQuery({ queryKey: ['backups', 'ssh-key'], queryFn: fetchPublicKey, enabled: kind === 'sftp' });
  const save = useMutation({
    mutationFn: (input: PlanInput) => savePlan(input, !plan),
    onSuccess: (password, input) => {
      onClose(plan ? undefined : { name: input.name, password });
    },
  });
  const fieldError = (f: string) => (save.error instanceof ApiError && save.error.field === f ? save.error.message : undefined);
  const fixed = plan !== null;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const text = (k: string) => {
      const v = form.get(k);
      return typeof v === 'string' ? v.trim() : '';
    };
    save.mutate({
      name: plan?.name ?? text('name'),
      paths: text('paths')
        .split('\n')
        .map((p) => p.trim())
        .filter(Boolean),
      databases: form.get('databases') === 'on',
      target: {
        kind,
        path: text('target_path'),
        endpoint: text('endpoint'),
        bucket: text('bucket'),
        access_key: text('access_key'),
        secret_key: text('secret_key'),
        host: text('host'),
        port: Number(text('port') || '22'),
        user: text('user'),
      },
      schedule,
      at: text('at') || '03:00',
      weekday: Number(text('weekday') || '0'),
      keep_daily: Number(text('keep_daily')),
      keep_weekly: Number(text('keep_weekly')),
      keep_monthly: Number(text('keep_monthly')),
    });
  }

  const t = plan?.target;
  return (
    <div className={styles.backdrop}>
      <form className={styles.dialog} onSubmit={submit} aria-label={plan ? `Edit ${plan.name}` : 'Add a plan'}>
        <h2 className={styles.title}>{plan ? `Edit ${plan.name}` : 'Add a backup plan'}</h2>
        <FormError
          message={save.error && !(save.error instanceof ApiError && save.error.field) ? errorText(save.error) : undefined}
        />
        {!plan && <TextField label="Name" name="name" placeholder="nightly" required autoFocus error={fieldError('name')} />}
        <label className={styles.label} htmlFor="backup-paths">
          Folders <span className={styles.meta}>(one absolute path per line)</span>
        </label>
        <textarea
          id="backup-paths"
          name="paths"
          className={styles.code}
          rows={3}
          spellCheck={false}
          defaultValue={plan?.paths.join('\n') ?? '/etc\n/var/www'}
        />
        {fieldError('paths') && <p className={styles.error}>{fieldError('paths')}</p>}
        <label className={styles.choice}>
          <input type="checkbox" name="databases" defaultChecked={plan?.databases ?? true} />
          Dump all MariaDB and PostgreSQL databases first, and back the dumps up too
        </label>

        <SelectField
          label="Back up to"
          value={kind}
          disabled={fixed}
          hint={fixed ? 'A plan keeps its place; make a new plan to back up somewhere else.' : undefined}
          onChange={(event) => {
            setKind(event.target.value as TargetKind);
          }}
        >
          <option value="local">A folder on this server</option>
          <option value="s3">S3-compatible storage</option>
          <option value="sftp">An SFTP server</option>
        </SelectField>
        <div className={styles.grid}>
          {kind === 'local' && (
            <TextField
              label="Folder"
              name="target_path"
              defaultValue={t?.path ?? '/var/backups/kageos/restic'}
              readOnly={fixed}
              required
              error={fieldError('target.path')}
            />
          )}
          {kind === 's3' && (
            <>
              <TextField
                label="Endpoint"
                name="endpoint"
                defaultValue={t?.endpoint}
                placeholder="s3.eu-central-1.amazonaws.com"
                readOnly={fixed}
                required
                error={fieldError('target.endpoint')}
              />
              <TextField
                label="Bucket"
                name="bucket"
                defaultValue={t?.bucket}
                placeholder="my-backups/server-1"
                readOnly={fixed}
                required
                error={fieldError('target.bucket')}
              />
              <TextField
                label="Access key"
                name="access_key"
                defaultValue={t?.access_key}
                autoComplete="off"
                required
                error={fieldError('target.access_key')}
              />
              <TextField
                label="Secret key"
                name="secret_key"
                type="password"
                autoComplete="off"
                required={!plan}
                hint={plan?.hasSecret ? 'Stored; leave empty to keep it.' : undefined}
                error={fieldError('target.secret_key')}
              />
            </>
          )}
          {kind === 'sftp' && (
            <>
              <TextField
                label="Host"
                name="host"
                defaultValue={t?.host}
                placeholder="backup.example.com"
                readOnly={fixed}
                required
                error={fieldError('target.host')}
              />
              <TextField
                label="Port"
                name="port"
                type="number"
                defaultValue={t?.port ?? 22}
                readOnly={fixed}
                error={fieldError('target.port')}
              />
              <TextField
                label="User"
                name="user"
                defaultValue={t?.user}
                readOnly={fixed}
                required
                error={fieldError('target.user')}
              />
              <TextField
                label="Folder"
                name="target_path"
                defaultValue={t?.path ?? '/srv/backups/kageos'}
                readOnly={fixed}
                required
                error={fieldError('target.path')}
              />
            </>
          )}
        </div>
        {kind === 'sftp' && (
          <div className={styles.keyBox}>
            <p className={styles.note}>Add this key to ~/.ssh/authorized_keys of that user on the SFTP server:</p>
            <code className={styles.secret}>
              {publicKey.data ?? (publicKey.isError ? errorText(publicKey.error) : 'Loading…')}
            </code>
          </div>
        )}

        <div className={styles.grid}>
          <SelectField
            label="Runs"
            value={schedule}
            onChange={(event) => {
              setSchedule(event.target.value as Schedule);
            }}
          >
            <option value="daily">Every day</option>
            <option value="weekly">Every week</option>
            <option value="hourly">Every hour</option>
            <option value="manual">Only by hand</option>
          </SelectField>
          {schedule === 'weekly' && (
            <SelectField label="On" name="weekday" defaultValue={plan?.weekday ?? 0}>
              {weekdays.map((d, i) => (
                <option key={d} value={i}>
                  {d}
                </option>
              ))}
            </SelectField>
          )}
          {schedule !== 'manual' && (
            <TextField
              label={schedule === 'hourly' ? 'At (minute used)' : 'At (server time)'}
              name="at"
              type="time"
              defaultValue={plan?.at ?? '03:00'}
              error={fieldError('at')}
            />
          )}
        </div>
        <div className={styles.grid}>
          <TextField
            label="Keep daily"
            name="keep_daily"
            type="number"
            min={0}
            max={1000}
            defaultValue={plan?.keepDaily ?? 7}
            hint="Snapshots, one per day."
          />
          <TextField
            label="Keep weekly"
            name="keep_weekly"
            type="number"
            min={0}
            max={1000}
            defaultValue={plan?.keepWeekly ?? 4}
          />
          <TextField
            label="Keep monthly"
            name="keep_monthly"
            type="number"
            min={0}
            max={1000}
            defaultValue={plan?.keepMonthly ?? 6}
          />
        </div>
        <div className={styles.actions}>
          <Button
            onClick={() => {
              onClose();
            }}
          >
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {plan ? 'Save' : 'Add plan'}
          </Button>
        </div>
      </form>
    </div>
  );
}
