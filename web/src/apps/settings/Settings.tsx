import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import { fetchSession, fetchSessions, revokeSession, setSessionTimeout } from '../../auth/api';
import { formatMinutes, timeoutOptions } from '../../auth/sessionTimeout';
import { useSignOut } from '../../auth/useSignOut';
import { ApiError } from '../../lib/api';
import { useTheme, type Theme } from '../../lib/theme';
import { formatRelative } from '../../lib/time';
import { Button } from '../../ui/Button';
import { SelectField } from '../../ui/Field';
import { FormError } from '../../ui/FormError';
import styles from './Settings.module.css';

export function Settings() {
  return (
    <div className={styles.settings}>
      <AccountSection />
      <SessionsSection />
      <AppearanceSection />
    </div>
  );
}

function AccountSection() {
  const queryClient = useQueryClient();
  const session = useQuery({ queryKey: ['session'], queryFn: fetchSession });
  const signOut = useSignOut();
  const changeTimeout = useMutation({
    mutationFn: setSessionTimeout,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['session'] }),
  });
  const account = session.data;

  return (
    <section className={styles.section} aria-labelledby="settings-account">
      <h2 id="settings-account" className={styles.heading}>
        Account
      </h2>
      {account && (
        <dl className={styles.details}>
          <dt>Username</dt>
          <dd>{account.username}</dd>
          <dt>Linux user</dt>
          <dd className={styles.mono}>{account.linuxUser}</dd>
          <dt>Role</dt>
          <dd>{account.role}</dd>
        </dl>
      )}
      {account && (
        <div className={styles.field}>
          <SelectField
            label="Sign out after inactivity"
            value={account.sessionTimeoutMinutes}
            disabled={changeTimeout.isPending}
            onChange={(event) => {
              changeTimeout.mutate(Number(event.target.value));
            }}
            hint="Applies to every session of this account. Sessions always end 24 hours after sign-in."
          >
            {timeoutOptions(account.sessionTimeoutMinutes).map((minutes) => (
              <option key={minutes} value={minutes}>
                {formatMinutes(minutes)}
              </option>
            ))}
          </SelectField>
        </div>
      )}
      <FormError message={changeTimeout.error ? errorText(changeTimeout.error) : undefined} />
      <FormError message={signOut.error ? errorText(signOut.error) : undefined} />
      <div>
        <Button
          disabled={signOut.isPending}
          onClick={() => {
            signOut.mutate();
          }}
        >
          Sign out
        </Button>
      </div>
    </section>
  );
}

function SessionsSection() {
  const queryClient = useQueryClient();
  const sessions = useQuery({ queryKey: ['sessions'], queryFn: fetchSessions, refetchInterval: 60_000 });
  const revoke = useMutation({
    mutationFn: revokeSession,
    onSettled: () => queryClient.invalidateQueries({ queryKey: ['sessions'] }),
  });
  const now = new Date();

  return (
    <section className={styles.section} aria-labelledby="settings-sessions">
      <h2 id="settings-sessions" className={styles.heading}>
        Sessions
      </h2>
      <p className={styles.note}>Browsers signed in to this account. Revoking a session signs that browser out.</p>
      <FormError message={(sessions.error ?? revoke.error) ? errorText(sessions.error ?? revoke.error) : undefined} />
      {sessions.data && (
        <table className={styles.table}>
          <thead>
            <tr>
              <th scope="col">Browser</th>
              <th scope="col">IP address</th>
              <th scope="col">Last active</th>
              <th scope="col">
                <span className={styles.hidden}>Action</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {sessions.data.map((s) => (
              <tr key={s.id}>
                <td className={styles.agent} title={s.userAgent}>
                  {s.userAgent || 'Unknown'}
                </td>
                <td className={styles.mono}>{s.ip}</td>
                <td title={s.lastSeenAt.toLocaleString()}>{formatRelative(s.lastSeenAt, now)}</td>
                <td className={styles.action}>
                  {s.current ? (
                    <span className={styles.current}>This browser</span>
                  ) : (
                    <Button
                      variant="ghost"
                      disabled={revoke.isPending}
                      onClick={() => {
                        revoke.mutate(s.id);
                      }}
                    >
                      Revoke
                    </Button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
}

const themes: { value: Theme; label: string }[] = [
  { value: 'dark', label: 'Dark' },
  { value: 'light', label: 'Light' },
];

function AppearanceSection() {
  const { theme, setTheme } = useTheme();
  return (
    <section className={styles.section} aria-labelledby="settings-appearance">
      <h2 id="settings-appearance" className={styles.heading}>
        Appearance
      </h2>
      <fieldset className={styles.choices}>
        <legend className={styles.note}>Theme</legend>
        {themes.map((t) => (
          <label key={t.value} className={styles.choice}>
            <input
              type="radio"
              name="theme"
              value={t.value}
              checked={theme === t.value}
              onChange={() => {
                setTheme(t.value);
              }}
            />
            {t.label}
          </label>
        ))}
      </fieldset>
    </section>
  );
}

function errorText(error: Error | null): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}
