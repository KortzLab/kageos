import { ArrowClockwiseIcon } from '@phosphor-icons/react';
import { useInfiniteQuery } from '@tanstack/react-query';
import { useState } from 'react';

import { ApiError } from '../../lib/api';
import { formatRelative } from '../../lib/time';
import { Button } from '../../ui/Button';
import { FormError } from '../../ui/FormError';
import { fetchAudit, pageSize, type AuditEntry } from './api';
import styles from './AuditLog.module.css';

/** The modules that record actions, as the filter offers them. */
const modules = [
  { value: '', label: 'All modules' },
  { value: 'auth', label: 'Sign-in and accounts' },
  { value: 'files', label: 'Files' },
  { value: 'processes', label: 'Processes' },
  { value: 'terminal', label: 'Terminal' },
  { value: 'packages', label: 'Packages' },
  { value: 'services', label: 'Services' },
  { value: 'jobs', label: 'Jobs' },
];

const resultLabels: Record<AuditEntry['result'], string> = { ok: 'Done', failed: 'Failed', denied: 'Denied' };

/** Every state-changing action on this server, newest first. */
export function AuditLog() {
  const [module, setModule] = useState('');
  const entries = useInfiniteQuery({
    queryKey: ['audit', module],
    queryFn: ({ pageParam }) => fetchAudit(module, pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.length === pageSize ? last[last.length - 1]?.id : undefined),
  });
  const list = entries.data?.pages.flat() ?? [];
  const now = new Date();

  return (
    <div className={styles.audit}>
      <div className={styles.toolbar}>
        <label className={styles.filter}>
          <span className={styles.hidden}>Module</span>
          <select
            value={module}
            onChange={(event) => {
              setModule(event.target.value);
            }}
          >
            {modules.map((m) => (
              <option key={m.value} value={m.value}>
                {m.label}
              </option>
            ))}
          </select>
        </label>
        <p className={styles.note}>Every change made through KageOS. Entries cannot be edited or removed.</p>
        <Button
          variant="ghost"
          aria-label="Refresh"
          title="Refresh"
          disabled={entries.isFetching}
          onClick={() => void entries.refetch()}
        >
          <ArrowClockwiseIcon size={16} />
        </Button>
      </div>
      <FormError message={entries.error ? errorText(entries.error) : undefined} />
      <div className={styles.scroll}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th className={styles.time}>Time</th>
              <th className={styles.actor}>Account</th>
              <th>Action</th>
              <th>Target</th>
              <th className={styles.result}>Result</th>
              <th className={styles.ip}>Address</th>
            </tr>
          </thead>
          <tbody>
            {list.map((e) => (
              <tr key={e.id}>
                <td className={styles.time} title={e.time.toLocaleString()}>
                  {formatRelative(e.time, now)}
                </td>
                <td className={styles.actor} title={e.actor}>
                  {e.actor}
                  {e.via === 'cli' && <span className={styles.via}> (kage)</span>}
                </td>
                <td title={e.detail ? `${e.action}: ${e.detail}` : e.action}>
                  <span className={styles.module}>{e.module}</span> {e.action}
                  {e.detail && <span className={styles.detail}>{e.detail}</span>}
                </td>
                <td className={styles.target} title={e.target}>
                  {e.target}
                </td>
                <td className={styles.result}>
                  <span className={styles.badge} data-result={e.result}>
                    {resultLabels[e.result]}
                  </span>
                </td>
                <td className={styles.ip}>{e.ip}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {entries.isSuccess && list.length === 0 && <p className={styles.empty}>No entries yet.</p>}
        {entries.hasNextPage && (
          <div className={styles.more}>
            <Button disabled={entries.isFetchingNextPage} onClick={() => void entries.fetchNextPage()}>
              {entries.isFetchingNextPage ? 'Loading' : 'Load older entries'}
            </Button>
          </div>
        )}
      </div>
    </div>
  );
}

function errorText(error: Error): string {
  return error instanceof ApiError ? error.message : 'The audit log could not be loaded.';
}
