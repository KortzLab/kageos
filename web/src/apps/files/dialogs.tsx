import { useState } from 'react';

import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { SelectField, TextField } from '../../ui/Field';
import { FormError } from '../../ui/FormError';
import type { Entry } from './api';
import { archiveFormats, type ArchiveFormat } from './archive';
import { validName } from './paths';
import { bit, classes, octal, parseOctal, rights, toggle } from './permissions';
import styles from './FileManager.module.css';

interface NameDialogProps {
  title: string;
  label: string;
  initial: string;
  confirmLabel: string;
  busy: boolean;
  error: string | undefined;
  onSave: (name: string) => void;
  onCancel: () => void;
  /** Extra choices shown under the name, such as an archive format. */
  children?: React.ReactNode;
}

/** Asks for a file or folder name. */
export function NameDialog({ title, label, initial, confirmLabel, busy, error, onSave, onCancel, children }: NameDialogProps) {
  const [name, setName] = useState(initial);
  const problem = validName(name);
  return (
    <ConfirmDialog title={title} confirmLabel={confirmLabel} busy={busy || problem !== undefined} onConfirm={() => { onSave(name.trim()); }} onCancel={onCancel}>
      <TextField
        label={label}
        value={name}
        spellCheck={false}
        onChange={(event) => {
          setName(event.target.value);
        }}
        onKeyDown={(event) => {
          if (event.key === 'Enter' && !problem && !busy) {
            onSave(name.trim());
          }
        }}
        error={name === initial ? undefined : problem}
      />
      {children}
      <FormError message={error} />
    </ConfirmDialog>
  );
}

export function FormatField({ value, onChange }: { value: ArchiveFormat; onChange: (f: ArchiveFormat) => void }) {
  return (
    <SelectField
      label="Format"
      value={value}
      onChange={(event) => {
        const f = archiveFormats.find((x) => x === event.target.value);
        if (f) {
          onChange(f);
        }
      }}
    >
      {archiveFormats.map((f) => (
        <option key={f} value={f}>
          {f}
        </option>
      ))}
    </SelectField>
  );
}

function capitalize(word: string): string {
  return word.charAt(0).toUpperCase() + word.slice(1);
}

interface PermissionsProps {
  entry: Entry;
  busy: boolean;
  error: string | undefined;
  onSave: (change: { mode: number; owner: string; group: string; recursive: boolean }) => void;
  onCancel: () => void;
}

/** Edits a file's permission bits, owner and group. */
export function PermissionsDialog({ entry, busy, error, onSave, onCancel }: PermissionsProps) {
  const [mode, setMode] = useState(entry.mode);
  const [typed, setTyped] = useState(octal(entry.mode));
  const [owner, setOwner] = useState(entry.owner);
  const [group, setGroup] = useState(entry.group);
  const [recursive, setRecursive] = useState(false);
  const isDir = entry.type === 'dir';

  return (
    <ConfirmDialog
      title={`Permissions of ${entry.name}`}
      confirmLabel="Apply"
      busy={busy || parseOctal(typed) === null}
      onConfirm={() => {
        onSave({ mode, owner: owner === entry.owner ? '' : owner, group: group === entry.group ? '' : group, recursive });
      }}
      onCancel={onCancel}
    >
      <table className={styles.permissions}>
        <thead>
          <tr>
            <th scope="col" />
            {rights.map((r) => (
              <th key={r} scope="col">
                {r === 'execute' && isDir ? 'Enter' : capitalize(r)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {classes.map((c) => (
            <tr key={c}>
              <th scope="row">{capitalize(c)}</th>
              {rights.map((r) => (
                <td key={r}>
                  <input
                    type="checkbox"
                    aria-label={`${c} ${r}`}
                    checked={(mode & bit(c, r)) !== 0}
                    onChange={() => {
                      const next = toggle(mode, c, r);
                      setMode(next);
                      setTyped(octal(next));
                    }}
                  />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
      <TextField
        label="Mode"
        value={typed}
        className={styles.mono}
        onChange={(event) => {
          setTyped(event.target.value);
          const parsed = parseOctal(event.target.value);
          if (parsed !== null) {
            setMode(parsed);
          }
        }}
        error={parseOctal(typed) === null ? 'Use three or four octal digits, as 0755.' : undefined}
      />
      <div className={styles.ownerFields}>
        <TextField label="Owner" value={owner} spellCheck={false} onChange={(e) => { setOwner(e.target.value); }} />
        <TextField label="Group" value={group} spellCheck={false} onChange={(e) => { setGroup(e.target.value); }} />
      </div>
      {isDir && (
        <label className={styles.check}>
          <input type="checkbox" checked={recursive} onChange={(e) => { setRecursive(e.target.checked); }} />
          Apply to everything inside. Folders keep execute where they can be read.
        </label>
      )}
      <p className={styles.hint}>Only root can give files to another owner.</p>
      <FormError message={error} />
    </ConfirmDialog>
  );
}
