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
import { deleteSite, fetchSites, installNginx, requestCertificate, saveSite, type Site, type SiteKind } from './api';
import styles from './Sites.module.css';

const kindLabels: Record<SiteKind, string> = { proxy: 'Reverse proxy', static: 'Static files', php: 'PHP' };
const targetLabels: Record<SiteKind, { label: string; hint: string; placeholder: string }> = {
  proxy: {
    label: 'Forward to',
    hint: 'A local port, such as 8080 for an app installed from the Docker app, or an address such as http://10.0.0.5:3000.',
    placeholder: '8080',
  },
  static: { label: 'Folder', hint: 'The folder with the site’s files, such as /var/www/example.', placeholder: '/var/www/example' },
  php: { label: 'Folder', hint: 'The folder with the site’s PHP files. Needs php-fpm running.', placeholder: '/var/www/example' },
};

function errorText(error: unknown): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}

/** Websites served through nginx, with certificates from Let's Encrypt. */
export function Sites({ openWindow }: AppProps) {
  const permissions = usePermissions();
  const canChange = can(permissions, 'sites', 'write');
  const canInstall = canChange && can(permissions, 'packages', 'write');
  const queryClient = useQueryClient();
  const data = useQuery({ queryKey: ['sites'], queryFn: fetchSites, refetchInterval: 10_000 });
  const [editing, setEditing] = useState<Site | 'new' | null>(null);
  const [certifying, setCertifying] = useState<Site | null>(null);
  const [deleting, setDeleting] = useState<Site | null>(null);
  const [error, setError] = useState<string>();
  const refresh = () => void queryClient.invalidateQueries({ queryKey: ['sites'] });

  async function job(start: () => Promise<string>) {
    setError(undefined);
    try {
      await start();
      openWindow('jobs');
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
  if (!data.data.nginx) {
    return (
      <div className={styles.empty}>
        <h2 className={styles.title}>nginx is not installed</h2>
        <p className={styles.note}>
          KageOS serves websites through nginx.{' '}
          {canInstall ? 'It can install nginx with the system’s package manager.' : 'Ask an admin to install it.'}
        </p>
        <FormError message={error} />
        {canInstall && (
          <div>
            <Button variant="primary" onClick={() => void job(installNginx)}>
              Install nginx
            </Button>
          </div>
        )}
      </div>
    );
  }

  const now = new Date();
  return (
    <div className={styles.sites}>
      <div className={styles.toolbar}>
        <p className={styles.note}>Websites this server serves. Domains need to point to this server.</p>
        {canChange && (
          <Button
            variant="primary"
            onClick={() => {
              setEditing('new');
            }}
          >
            <PlusIcon size={14} /> Add a site
          </Button>
        )}
      </div>
      <FormError message={error} />
      <div className={styles.scroll}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th>Domain</th>
              <th>Kind</th>
              <th>Target</th>
              <th>HTTPS</th>
              {canChange && <th className={styles.actionCol}>Actions</th>}
            </tr>
          </thead>
          <tbody>
            {data.data.sites.map((s) => (
              <tr key={s.domain}>
                <td>
                  <a href={`${s.tls ? 'https' : 'http'}://${s.domain}`} target="_blank" rel="noreferrer noopener">
                    {s.domain}
                  </a>
                </td>
                <td>{kindLabels[s.kind]}</td>
                <td className={styles.mono}>{s.target}</td>
                <td>
                  {s.tls && s.expires ? (
                    <span className={styles.ok}>Certificate, renews before {formatRelative(s.expires, now)}</span>
                  ) : (
                    <span className={styles.muted}>Not yet</span>
                  )}
                  {s.tlsError && (
                    <span className={styles.error} title={s.tlsError}>
                      {' '}
                      · last request failed
                    </span>
                  )}
                </td>
                {canChange && (
                  <td className={styles.actionCol}>
                    {!s.tls && (
                      <Button
                        variant="ghost"
                        onClick={() => {
                          setCertifying(s);
                        }}
                      >
                        Get certificate
                      </Button>
                    )}
                    <Button
                      variant="ghost"
                      onClick={() => {
                        setEditing(s);
                      }}
                    >
                      Edit
                    </Button>
                    <Button
                      variant="ghost"
                      onClick={() => {
                        setDeleting(s);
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
        {data.data.sites.length === 0 && <p className={styles.note}>No sites yet.</p>}
        {data.data.sites
          .filter((s) => s.tlsError)
          .map((s) => (
            <p key={s.domain} className={styles.errorNote}>
              <strong>{s.domain}:</strong> {s.tlsError}
            </p>
          ))}
      </div>
      {editing && (
        <SiteForm
          site={editing === 'new' ? null : editing}
          onClose={() => {
            setEditing(null);
            refresh();
          }}
        />
      )}
      {certifying && (
        <ConfirmDialog
          title={`Get a certificate for ${certifying.domain}?`}
          confirmLabel="Get certificate"
          onConfirm={() => {
            const { domain } = certifying;
            setCertifying(null);
            void job(() => requestCertificate(domain));
          }}
          onCancel={() => {
            setCertifying(null);
          }}
        >
          <p>
            Let’s Encrypt checks that {certifying.domain} points to this server by fetching a file over port 80, so port 80
            must be open. Certificates renew automatically. Continuing agrees to the{' '}
            <a href="https://letsencrypt.org/repository/" target="_blank" rel="noreferrer noopener">
              Let’s Encrypt Subscriber Agreement
            </a>
            .
          </p>
        </ConfirmDialog>
      )}
      {deleting && (
        <ConfirmDialog
          title={`Delete ${deleting.domain}?`}
          confirmLabel="Delete site"
          danger
          onConfirm={() => {
            const { domain } = deleting;
            setDeleting(null);
            deleteSite(domain)
              .then(refresh)
              .catch((err: unknown) => {
                setError(errorText(err));
              });
          }}
          onCancel={() => {
            setDeleting(null);
          }}
        >
          <p>nginx stops serving it and its certificate is removed. The site’s files and the app behind it stay.</p>
        </ConfirmDialog>
      )}
    </div>
  );
}

function SiteForm({ site, onClose }: { site: Site | null; onClose: () => void }) {
  const [kind, setKind] = useState<SiteKind>(site?.kind ?? 'proxy');
  const save = useMutation({ mutationFn: (s: { domain: string; kind: SiteKind; target: string }) => saveSite(s, !site), onSuccess: onClose });
  const fieldError = (f: string) => (save.error instanceof ApiError && save.error.field === f ? save.error.message : undefined);
  const general = save.error && !(save.error instanceof ApiError && ['domain', 'target', 'kind'].includes(save.error.field ?? '')) ? errorText(save.error) : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const domain = form.get('domain');
    const target = form.get('target');
    save.mutate({
      domain: site?.domain ?? (typeof domain === 'string' ? domain : ''),
      kind,
      target: typeof target === 'string' ? target : '',
    });
  }

  const t = targetLabels[kind];
  return (
    <div className={styles.backdrop}>
      <form className={styles.dialog} onSubmit={submit} aria-label={site ? `Edit ${site.domain}` : 'Add a site'}>
        <h2 className={styles.title}>{site ? `Edit ${site.domain}` : 'Add a site'}</h2>
        <FormError message={general ?? fieldError('kind')} />
        {!site && <TextField label="Domain" name="domain" placeholder="app.example.com" required autoFocus error={fieldError('domain')} />}
        <SelectField
          label="Kind"
          value={kind}
          onChange={(event) => {
            setKind(event.target.value as SiteKind);
          }}
        >
          <option value="proxy">Reverse proxy to an app</option>
          <option value="static">Static files</option>
          <option value="php">PHP</option>
        </SelectField>
        <TextField
          key={kind}
          label={t.label}
          name="target"
          placeholder={t.placeholder}
          hint={t.hint}
          defaultValue={site?.kind === kind ? site.target : ''}
          required
          error={fieldError('target')}
        />
        <div className={styles.actions}>
          <Button onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" disabled={save.isPending}>
            {save.isPending ? 'Checking with nginx' : site ? 'Save' : 'Add site'}
          </Button>
        </div>
      </form>
    </div>
  );
}
