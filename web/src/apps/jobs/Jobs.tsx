import { useEffect, useRef, useState } from 'react';

import { ApiError } from '../../lib/api';
import { useStream } from '../../lib/stream';
import { formatRelative } from '../../lib/time';
import { Button } from '../../ui/Button';
import { FormError } from '../../ui/FormError';
import { cancelJob, fetchJobOutput, parseJobs, type Job } from './api';
import styles from './Jobs.module.css';

const stateLabels: Record<Job['state'], string> = {
  queued: 'Waiting',
  running: 'Running',
  succeeded: 'Done',
  failed: 'Failed',
  cancelled: 'Cancelled',
};

/** Long operations on the server, such as installing a package, with their output. */
export function Jobs() {
  const jobs = useStream('jobs', parseJobs);
  const [selected, setSelected] = useState<string | null>(null);
  const list = jobs ?? [];
  const current = list.find((j) => j.id === selected) ?? list[0];
  const now = new Date();

  return (
    <div className={styles.jobs}>
      <ul className={styles.list} aria-label="Jobs">
        {list.map((job) => (
          <li key={job.id}>
            <button
              type="button"
              className={styles.item}
              aria-current={job.id === current?.id}
              onClick={() => {
                setSelected(job.id);
              }}
            >
              <span className={styles.title}>{job.title}</span>
              <span className={styles.meta}>
                <span className={styles.state} data-state={job.state}>
                  {stateLabels[job.state]}
                </span>{' '}
                {formatRelative(job.created, now)} by {job.actor}
              </span>
              {job.lastLine && !['succeeded', 'cancelled'].includes(job.state) && (
                <span className={styles.last}>{job.lastLine}</span>
              )}
            </button>
          </li>
        ))}
        {jobs && list.length === 0 && (
          <li className={styles.empty}>No jobs yet. Installing software and similar work shows up here.</li>
        )}
      </ul>
      {current && <JobDetail key={current.id} job={current} />}
    </div>
  );
}

function JobDetail({ job }: { job: Job }) {
  const [output, setOutput] = useState('');
  const [dropped, setDropped] = useState(false);
  const [error, setError] = useState<string>();
  const next = useRef(0);
  const pre = useRef<HTMLPreElement>(null);
  const done = job.state !== 'queued' && job.state !== 'running';

  // Fetch what is new every second while the job runs, and once at the end.
  useEffect(() => {
    let stopped = false;
    async function poll() {
      try {
        const part = await fetchJobOutput(job.id, next.current);
        if (stopped) {
          return;
        }
        next.current = part.next;
        if (part.dropped) {
          setDropped(true);
        }
        if (part.output) {
          setOutput((text) => text + part.output);
        }
      } catch (err) {
        if (!stopped) {
          setError(err instanceof ApiError ? err.message : 'The output could not be loaded.');
        }
      }
    }
    void poll();
    if (done) {
      return () => {
        stopped = true;
      };
    }
    const timer = setInterval(() => void poll(), 1000);
    return () => {
      stopped = true;
      clearInterval(timer);
    };
  }, [job.id, done]);

  // Follow new output, unless the reader scrolled up.
  useEffect(() => {
    const el = pre.current;
    if (el && el.scrollHeight - el.scrollTop - el.clientHeight < 48) {
      el.scrollTop = el.scrollHeight;
    }
  }, [output]);

  return (
    <section className={styles.detail} aria-label={job.title}>
      <header className={styles.header}>
        <h2 className={styles.heading}>{job.title}</h2>
        <span className={styles.state} data-state={job.state}>
          {stateLabels[job.state]}
        </span>
        {!done && (
          <Button
            variant="danger"
            onClick={() => {
              cancelJob(job.id).catch((err: unknown) => {
                setError(err instanceof ApiError ? err.message : 'The job could not be cancelled.');
              });
            }}
          >
            Cancel
          </Button>
        )}
      </header>
      {job.error && job.state === 'failed' && <p className={styles.error}>{job.error}</p>}
      <FormError message={error} />
      <pre ref={pre} className={styles.output} aria-label="Output">
        {dropped && <span className={styles.note}>Earlier output was dropped to save space.{'\n'}</span>}
        {output || (done ? 'No output.' : 'Waiting for output')}
      </pre>
    </section>
  );
}
