import { TreeStructureIcon } from '@phosphor-icons/react';
import { useMutation } from '@tanstack/react-query';
import { useState, type ReactNode } from 'react';

import { ApiError } from '../../lib/api';
import { formatBytes, formatPercent } from '../../lib/format';
import { useStream } from '../../lib/stream';
import { Button } from '../../ui/Button';
import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { TextField } from '../../ui/Field';
import { FormError } from '../../ui/FormError';
import { reniceProcess, signalProcess, type SignalName } from './api';
import { compareProcesses, filterProcesses, parseProcesses, processTree, type Process, type Row, type Sort, type SortKey } from './processes';
import styles from './TaskManager.module.css';

const columns: { key: SortKey; label: string; numeric: boolean }[] = [
  { key: 'name', label: 'Name', numeric: false },
  { key: 'pid', label: 'PID', numeric: true },
  { key: 'user', label: 'User', numeric: false },
  { key: 'cpu', label: 'CPU', numeric: true },
  { key: 'memory', label: 'Memory', numeric: true },
  { key: 'nice', label: 'Nice', numeric: true },
];

const signalActions: Record<SignalName, { verb: string; explain: string; danger: boolean }> = {
  TERM: { verb: 'End', explain: 'Sends SIGTERM, asking it to exit cleanly.', danger: true },
  KILL: { verb: 'Kill', explain: 'Sends SIGKILL, stopping it at once without a chance to save anything.', danger: true },
  HUP: { verb: 'Hang up', explain: 'Sends SIGHUP. Many services reload their configuration on it; others exit.', danger: false },
};

type Pending = { kind: 'signal'; signal: SignalName; process: Process } | { kind: 'nice'; process: Process } | null;

export function TaskManager() {
  const processes = useStream('processes', parseProcesses);
  const [query, setQuery] = useState('');
  const [tree, setTree] = useState(false);
  const [sort, setSort] = useState<Sort>({ key: 'cpu', descending: true });
  const [selectedPid, setSelectedPid] = useState<number | null>(null);
  const [pending, setPending] = useState<Pending>(null);

  const act = useMutation({
    mutationFn: async (action: NonNullable<Pending> & { nice?: number }) => {
      if (action.kind === 'signal') {
        await signalProcess(action.process.pid, action.signal);
      } else {
        await reniceProcess(action.process.pid, action.nice ?? action.process.nice);
      }
    },
    onSuccess: () => {
      setPending(null);
    },
  });

  const shown = filterProcesses(processes ?? [], query);
  const rows: Row[] = tree ? processTree(shown, sort) : shown.toSorted(compareProcesses(sort)).map((process) => ({ process, depth: 0 }));
  const selected = processes?.find((p) => p.pid === selectedPid);

  function sortBy(key: SortKey) {
    setSort((current) => ({ key, descending: current.key === key ? !current.descending : key !== 'name' && key !== 'user' }));
  }

  function ask(next: Pending) {
    act.reset();
    setPending(next);
  }

  return (
    <div className={styles.tasks}>
      <div className={styles.toolbar}>
        <input
          className={styles.filter}
          type="search"
          aria-label="Filter processes"
          placeholder="Filter by name, command, user or PID"
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
          }}
        />
        <button
          type="button"
          className={styles.toggle}
          aria-pressed={tree}
          title="Show as a tree"
          onClick={() => {
            setTree((t) => !t);
          }}
        >
          <TreeStructureIcon size={16} aria-hidden />
          Tree
        </button>
        <div className={styles.actions}>
          {(['TERM', 'KILL', 'HUP'] as const).map((signal) => (
            <Button
              key={signal}
              variant="ghost"
              disabled={!selected}
              onClick={() => {
                if (selected) {
                  ask({ kind: 'signal', signal, process: selected });
                }
              }}
            >
              {signalActions[signal].verb}
            </Button>
          ))}
          <Button
            variant="ghost"
            disabled={!selected}
            onClick={() => {
              if (selected) {
                ask({ kind: 'nice', process: selected });
              }
            }}
          >
            Priority
          </Button>
        </div>
      </div>

      {processes === null ? (
        <p className={styles.note}>Reading the process list.</p>
      ) : (
        <div className={styles.scroll}>
          <table className={styles.table} aria-label="Processes">
            <thead>
              <tr>
                {columns.map((c) => (
                  <th
                    key={c.key}
                    scope="col"
                    data-numeric={c.numeric}
                    aria-sort={sort.key === c.key ? (sort.descending ? 'descending' : 'ascending') : undefined}
                  >
                    <button
                      type="button"
                      onClick={() => {
                        sortBy(c.key);
                      }}
                    >
                      {c.label}
                    </button>
                  </th>
                ))}
                <th scope="col">Command</th>
              </tr>
            </thead>
            <tbody>
              {rows.map(({ process: p, depth }) => (
                <tr
                  key={p.pid}
                  aria-selected={p.pid === selectedPid}
                  onClick={() => {
                    setSelectedPid(p.pid);
                  }}
                >
                  <td className={styles.name} style={{ paddingLeft: 8 + depth * 16 }} title={p.name}>
                    {p.name}
                  </td>
                  <Cell numeric>{p.pid}</Cell>
                  <Cell>{p.user}</Cell>
                  <Cell numeric>{formatPercent(p.cpu)}</Cell>
                  <Cell numeric>{formatBytes(p.rss)}</Cell>
                  <Cell numeric>{p.nice}</Cell>
                  <td className={styles.command} title={p.command}>
                    {p.command}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {rows.length === 0 && <p className={styles.note}>No process matches "{query}".</p>}
        </div>
      )}

      {pending?.kind === 'signal' && (
        <ConfirmDialog
          title={`${signalActions[pending.signal].verb} ${pending.process.name} (PID ${String(pending.process.pid)})?`}
          confirmLabel={signalActions[pending.signal].verb}
          danger={signalActions[pending.signal].danger}
          busy={act.isPending}
          onConfirm={() => {
            act.mutate(pending);
          }}
          onCancel={() => {
            setPending(null);
          }}
        >
          <p className={styles.dialogText}>{signalActions[pending.signal].explain}</p>
          <FormError message={errorText(act.error)} />
        </ConfirmDialog>
      )}
      {pending?.kind === 'nice' && (
        <PriorityDialog
          process={pending.process}
          busy={act.isPending}
          error={errorText(act.error)}
          onSave={(nice) => {
            act.mutate({ ...pending, nice });
          }}
          onCancel={() => {
            setPending(null);
          }}
        />
      )}
    </div>
  );
}

function Cell({ numeric = false, children }: { numeric?: boolean; children: ReactNode }) {
  return <td data-numeric={numeric}>{children}</td>;
}

function PriorityDialog({
  process,
  busy,
  error,
  onSave,
  onCancel,
}: {
  process: Process;
  busy: boolean;
  error: string | undefined;
  onSave: (nice: number) => void;
  onCancel: () => void;
}) {
  const [value, setValue] = useState(String(process.nice));
  const nice = Number(value);
  const valid = value.trim() !== '' && Number.isInteger(nice) && nice >= -20 && nice <= 19;
  return (
    <ConfirmDialog
      title={`Change the priority of ${process.name} (PID ${String(process.pid)})`}
      confirmLabel="Save"
      busy={busy || !valid}
      onConfirm={() => {
        onSave(nice);
      }}
      onCancel={onCancel}
    >
      <TextField
        label="Niceness"
        type="number"
        min={-20}
        max={19}
        value={value}
        onChange={(event) => {
          setValue(event.target.value);
        }}
        hint="From -20, the highest priority, to 19, the lowest. Only root can raise a priority."
        error={valid ? undefined : 'Use a whole number from -20 to 19.'}
      />
      <FormError message={error} />
    </ConfirmDialog>
  );
}

function errorText(error: Error | null): string | undefined {
  if (!error) {
    return undefined;
  }
  return error instanceof ApiError ? error.message : 'The process could not be changed.';
}
