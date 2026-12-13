import { CopyIcon, PlusIcon } from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type SubmitEvent } from 'react';

import type { Level, Permissions } from '../../auth/permissions';
import { can, usePermissions } from '../../auth/permissions';
import { ApiError } from '../../lib/api';
import { formText } from '../../lib/form';
import { formatRelative } from '../../lib/time';
import { Button } from '../../ui/Button';
import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { SelectField, TextField } from '../../ui/Field';
import { FormError } from '../../ui/FormError';
import {
  cancelInvitation,
  changesFrom,
  deleteAccount,
  fetchAccounts,
  invite,
  roles,
  updateAccount,
  type AccountItem,
  type AccountsData,
  type InvitationItem,
  type Role,
} from './api';
import styles from './Accounts.module.css';

const roleLabels: Record<Role, string> = { admin: 'Admin', operator: 'Operator', viewer: 'Viewer' };
const roleHints: Record<Role, string> = {
  admin: 'Everything, including accounts and the audit log.',
  operator: 'Runs the server: files, terminal, services, packages and more. No account management.',
  viewer: 'Sees how the server runs; changes nothing, no terminal.',
};
const moduleLabels: Record<string, string> = {
  files: 'Files',
  terminal: 'Terminal',
  processes: 'Processes',
  packages: 'Packages',
  services: 'Services',
  docker: 'Docker',
  sites: 'Sites',
  databases: 'Databases',
  backups: 'Backups',
  assistant: 'Assistant',
  audit: 'Audit log',
  accounts: 'Accounts',
};
/** Modules with no read-only use. */
const writeOnly = ['terminal', 'assistant'];
/** What admins always keep, so the panel cannot lock everyone out. */
const adminFixed = ['accounts', 'audit'];

type Selection = { kind: 'account'; id: number } | { kind: 'invitation'; id: number } | { kind: 'invite' } | null;

/** Panel accounts: invite people, change what they can do, disable or remove them. */
export function Accounts() {
  const data = useQuery({ queryKey: ['accounts'], queryFn: fetchAccounts });
  const canChange = can(usePermissions(), 'accounts', 'write');
  const [selected, setSelected] = useState<Selection>(null);

  if (data.isError) {
    return <FormError message={errorText(data.error)} />;
  }
  if (!data.data) {
    return null;
  }
  const { accounts, invitations } = data.data;
  const account = selected?.kind === 'account' ? accounts.find((a) => a.id === selected.id) : undefined;
  const invitation = selected?.kind === 'invitation' ? invitations.find((i) => i.id === selected.id) : undefined;

  return (
    <div className={styles.accounts}>
      <nav className={styles.list} aria-label="Accounts">
        {canChange && (
          <Button
            variant="primary"
            onClick={() => {
              setSelected({ kind: 'invite' });
            }}
          >
            <PlusIcon size={14} /> Invite someone
          </Button>
        )}
        <ul>
          {accounts.map((a) => (
            <li key={a.id}>
              <button
                type="button"
                className={styles.item}
                aria-current={account?.id === a.id}
                onClick={() => {
                  setSelected({ kind: 'account', id: a.id });
                }}
              >
                <span className={styles.name}>{a.username}</span>
                <span className={styles.meta}>
                  {roleLabels[a.role]} · {a.linuxUser}
                  {a.disabled && <span className={styles.disabled}> · disabled</span>}
                </span>
              </button>
            </li>
          ))}
        </ul>
        {invitations.length > 0 && (
          <>
            <h2 className={styles.heading}>Invited</h2>
            <ul>
              {invitations.map((i) => (
                <li key={i.id}>
                  <button
                    type="button"
                    className={styles.item}
                    aria-current={invitation?.id === i.id}
                    onClick={() => {
                      setSelected({ kind: 'invitation', id: i.id });
                    }}
                  >
                    <span className={styles.name}>{i.username}</span>
                    <span className={styles.meta}>
                      {roleLabels[i.role]} · expires {formatRelative(i.expiresAt, new Date())}
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          </>
        )}
      </nav>
      <div className={styles.detail}>
        {selected?.kind === 'invite' && canChange && <InviteForm data={data.data} />}
        {account && <AccountEditor key={account.id} account={account} data={data.data} canChange={canChange} />}
        {invitation && <InvitationDetail invitation={invitation} canChange={canChange} />}
        {!selected && (
          <p className={styles.empty}>
            Choose an account to see what it can do
            {canChange ? ', or invite someone to create a new one.' : '.'}
          </p>
        )}
      </div>
    </div>
  );
}

function useRefresh() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: ['accounts'] });
}

/** Radio buttons for every module's level, marking the role's default. */
function PermissionGrid({
  modules,
  levels,
  defaults,
  role,
  disabled,
  onChange,
}: {
  modules: string[];
  levels: Permissions;
  defaults: Permissions;
  role: Role;
  disabled: boolean;
  onChange: (module: string, level: Level) => void;
}) {
  return (
    <table className={styles.grid}>
      <thead>
        <tr>
          <th>Module</th>
          <th>None</th>
          <th>Read</th>
          <th>Change</th>
        </tr>
      </thead>
      <tbody>
        {modules.map((m) => {
          const fixed = role === 'admin' && adminFixed.includes(m);
          return (
            <tr key={m}>
              <th scope="row">
                {moduleLabels[m] ?? m}
                {levels[m] !== defaults[m] && <span className={styles.changed}> (changed)</span>}
              </th>
              {(['none', 'read', 'write'] as const).map((level) => (
                <td key={level}>
                  <input
                    type="radio"
                    name={`perm-${m}`}
                    aria-label={`${moduleLabels[m] ?? m}: ${level}`}
                    checked={(levels[m] ?? 'none') === level}
                    disabled={disabled || fixed || (level === 'read' && writeOnly.includes(m))}
                    onChange={() => {
                      onChange(m, level);
                    }}
                  />
                </td>
              ))}
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

function InviteForm({ data }: { data: AccountsData }) {
  const refresh = useRefresh();
  const [role, setRole] = useState<Role>('operator');
  const [levels, setLevels] = useState<Permissions>(data.roles.operator);
  const [linuxUser, setLinuxUser] = useState(data.linuxUsers.find((u) => u !== 'root') ?? data.linuxUsers[0] ?? 'root');
  const [link, setLink] = useState<{ url: string; expiresAt: Date } | null>(null);
  const [copied, setCopied] = useState(false);
  const create = useMutation({
    mutationFn: invite,
    onSuccess: (result) => {
      setLink({ url: `${window.location.origin}/enrol#${result.token}`, expiresAt: result.expiresAt });
      void refresh();
    },
  });

  if (link) {
    return (
      <section className={styles.panel} aria-label="Invitation link">
        <h2 className={styles.title}>Invitation created</h2>
        <p className={styles.note}>
          Send this link to the person privately. It works once and expires {formatRelative(link.expiresAt, new Date())};
          they choose their own password and set up an authenticator. It is not shown again.
        </p>
        <div className={styles.link}>
          <code>{link.url}</code>
          <Button
            onClick={() => {
              void navigator.clipboard.writeText(link.url).then(() => {
                setCopied(true);
              });
            }}
          >
            <CopyIcon size={14} /> {copied ? 'Copied' : 'Copy'}
          </Button>
        </div>
      </section>
    );
  }

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const username = formText(new FormData(event.currentTarget), 'username').trim();
    create.mutate({ username, linuxUser, role, permissions: changesFrom(levels, data.roles[role], data.modules) });
  }

  const fieldError = (field: string) =>
    create.error instanceof ApiError && create.error.field === field ? create.error.message : undefined;

  return (
    <form className={styles.panel} onSubmit={submit} aria-label="Invite someone">
      <h2 className={styles.title}>Invite someone</h2>
      <p className={styles.note}>
        KageOS makes a one-time link. The person opens it to choose a password and set up two-factor authentication.
      </p>
      {/* Field errors show under their field; anything else shows here. */}
      <FormError message={create.error && !(create.error instanceof ApiError && create.error.field) ? errorText(create.error) : undefined} />
      <TextField label="Username" name="username" autoCapitalize="none" required autoFocus error={fieldError('username')} />
      <SelectField
        label="Role"
        value={role}
        hint={roleHints[role]}
        onChange={(event) => {
          const next = event.target.value as Role;
          setRole(next);
          setLevels(data.roles[next]);
        }}
      >
        {roles.map((r) => (
          <option key={r} value={r}>
            {roleLabels[r]}
          </option>
        ))}
      </SelectField>
      <SelectField
        label="Linux user"
        value={linuxUser}
        hint="Their terminals and file operations run as this user."
        error={fieldError('linux_user')}
        onChange={(event) => {
          setLinuxUser(event.target.value);
        }}
      >
        {data.linuxUsers.map((u) => (
          <option key={u} value={u}>
            {u}
          </option>
        ))}
      </SelectField>
      <details className={styles.adjust}>
        <summary>Adjust permissions</summary>
        <PermissionGrid
          modules={data.modules}
          levels={levels}
          defaults={data.roles[role]}
          role={role}
          disabled={false}
          onChange={(m, l) => {
            setLevels({ ...levels, [m]: l });
          }}
        />
      </details>
      <div className={styles.actions}>
        <Button type="submit" variant="primary" disabled={create.isPending}>
          {create.isPending ? 'Creating' : 'Create invitation'}
        </Button>
      </div>
    </form>
  );
}

function AccountEditor({ account, data, canChange }: { account: AccountItem; data: AccountsData; canChange: boolean }) {
  const refresh = useRefresh();
  const [role, setRole] = useState<Role>(account.role);
  const [linuxUser, setLinuxUser] = useState(account.linuxUser);
  const [levels, setLevels] = useState<Permissions>(account.permissions);
  const [deleting, setDeleting] = useState(false);
  const save = useMutation({
    mutationFn: (patch: Parameters<typeof updateAccount>[1]) => updateAccount(account.id, patch),
    onSuccess: () => void refresh(),
  });
  const remove = useMutation({ mutationFn: () => deleteAccount(account.id), onSuccess: () => void refresh() });
  const changes = changesFrom(levels, data.roles[role], data.modules);
  const dirty =
    role !== account.role ||
    linuxUser !== account.linuxUser ||
    JSON.stringify(changes) !== JSON.stringify(changesFrom(account.permissions, data.roles[account.role], data.modules));
  const now = new Date();

  return (
    <section className={styles.panel} aria-label={account.username}>
      <h2 className={styles.title}>
        {account.username}
        {account.disabled && <span className={styles.disabled}> (disabled)</span>}
      </h2>
      <p className={styles.note}>
        Created {formatRelative(account.createdAt, now)}; last active{' '}
        {account.lastSeen ? formatRelative(account.lastSeen, now) : 'never'}. Changes sign the account out of every
        browser.
      </p>
      <FormError message={save.error ? errorText(save.error) : remove.error ? errorText(remove.error) : undefined} />
      <SelectField
        label="Role"
        value={role}
        hint={roleHints[role]}
        disabled={!canChange}
        onChange={(event) => {
          const next = event.target.value as Role;
          setRole(next);
          setLevels(data.roles[next]);
        }}
      >
        {roles.map((r) => (
          <option key={r} value={r}>
            {roleLabels[r]}
          </option>
        ))}
      </SelectField>
      <SelectField
        label="Linux user"
        value={linuxUser}
        disabled={!canChange}
        hint="Terminals and file operations run as this user."
        onChange={(event) => {
          setLinuxUser(event.target.value);
        }}
      >
        {[...new Set([...data.linuxUsers, account.linuxUser])].map((u) => (
          <option key={u} value={u}>
            {u}
          </option>
        ))}
      </SelectField>
      <PermissionGrid
        modules={data.modules}
        levels={levels}
        defaults={data.roles[role]}
        role={role}
        disabled={!canChange}
        onChange={(m, l) => {
          setLevels({ ...levels, [m]: l });
        }}
      />
      {canChange && (
        <div className={styles.actions}>
          <Button
            variant="danger"
            onClick={() => {
              setDeleting(true);
            }}
          >
            Delete
          </Button>
          <Button
            onClick={() => {
              save.mutate({ disabled: !account.disabled });
            }}
          >
            {account.disabled ? 'Enable' : 'Disable'}
          </Button>
          <Button
            variant="primary"
            disabled={!dirty || save.isPending}
            onClick={() => {
              save.mutate({ role, linux_user: linuxUser, permissions: changes });
            }}
          >
            Save changes
          </Button>
        </div>
      )}
      {deleting && (
        <ConfirmDialog
          title={`Delete ${account.username}?`}
          confirmLabel="Delete account"
          danger
          busy={remove.isPending}
          onConfirm={() => {
            setDeleting(false);
            remove.mutate();
          }}
          onCancel={() => {
            setDeleting(false);
          }}
        >
          <p>The account can no longer sign in. Its entries in the audit log stay.</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

function InvitationDetail({ invitation, canChange }: { invitation: InvitationItem; canChange: boolean }) {
  const refresh = useRefresh();
  const cancel = useMutation({ mutationFn: () => cancelInvitation(invitation.id), onSuccess: () => void refresh() });
  return (
    <section className={styles.panel} aria-label={`Invitation for ${invitation.username}`}>
      <h2 className={styles.title}>Invitation for {invitation.username}</h2>
      <p className={styles.note}>
        {roleLabels[invitation.role]}, Linux user {invitation.linuxUser}. The link expires{' '}
        {formatRelative(invitation.expiresAt, new Date())}. It was shown once when it was made; cancel this invitation and
        create a new one if it was lost.
      </p>
      <FormError message={cancel.error ? errorText(cancel.error) : undefined} />
      {canChange && (
        <div className={styles.actions}>
          <Button
            variant="danger"
            disabled={cancel.isPending}
            onClick={() => {
              cancel.mutate();
            }}
          >
            Cancel invitation
          </Button>
        </div>
      )}
    </section>
  );
}

function errorText(error: Error): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}
