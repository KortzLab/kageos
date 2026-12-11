import { TrashIcon } from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { SubmitEvent } from 'react';

import { ApiError } from '../../lib/api';
import { formText } from '../../lib/form';
import { Button } from '../../ui/Button';
import { TextField } from '../../ui/Field';
import { FormError } from '../../ui/FormError';
import { addSnippet, deleteSnippet, listSnippets } from './api';
import styles from './Terminal.module.css';

interface Props {
  /** Pastes a command into the active pane. It is not run. */
  onInsert: (command: string) => void;
  onClose: () => void;
}

/** Saved commands for this account, kept on the server. */
export function SnippetsPanel({ onInsert, onClose }: Props) {
  const queryClient = useQueryClient();
  const snippets = useQuery({ queryKey: ['snippets'], queryFn: listSnippets });
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['snippets'] });
  const add = useMutation({ mutationFn: addSnippet, onSuccess: refresh });
  const remove = useMutation({ mutationFn: deleteSnippet, onSettled: refresh });

  const fieldError = (field: string) => (add.error instanceof ApiError && add.error.field === field ? add.error.message : undefined);
  const formError = add.error && !(add.error instanceof ApiError && add.error.field) ? messageOf(add.error) : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    add.mutate(
      { name: formText(data, 'name'), command: formText(data, 'command') },
      {
        onSuccess: () => {
          form.reset();
        },
      },
    );
  }

  return (
    <section className={styles.snippets} aria-label="Snippets" onKeyDown={(event) => {
        if (event.key === 'Escape') {
          onClose();
        }
      }}>
      <FormError message={snippets.error ? messageOf(snippets.error) : remove.error ? messageOf(remove.error) : undefined} />
      {snippets.data?.length === 0 && <p className={styles.menuNote}>No snippets yet. Save a command below to reuse it.</p>}
      {snippets.data && snippets.data.length > 0 && (
        <ul className={styles.snippetList}>
          {snippets.data.map((s) => (
            <li key={s.id} className={styles.snippet}>
              <button
                type="button"
                className={styles.snippetInsert}
                title="Paste into the terminal without running it"
                onClick={() => {
                  // Pasted, not run: a trailing newline would press Enter.
                  onInsert(s.command.replace(/[\r\n]+$/, ''));
                  onClose();
                }}
              >
                <span>{s.name}</span>
                <code>{s.command}</code>
              </button>
              <button
                type="button"
                className={styles.tool}
                aria-label={`Delete snippet ${s.name}`}
                disabled={remove.isPending}
                onClick={() => {
                  remove.mutate(s.id);
                }}
              >
                <TrashIcon size={16} aria-hidden />
              </button>
            </li>
          ))}
        </ul>
      )}
      <form className={styles.snippetForm} onSubmit={submit}>
        <FormError message={formError} />
        <TextField label="Name" name="name" required error={fieldError('name')} />
        <TextField label="Command" name="command" required spellCheck={false} autoCapitalize="none" error={fieldError('command')} />
        <div className={styles.snippetActions}>
          <Button variant="ghost" onClick={onClose}>
            Close
          </Button>
          <Button type="submit" variant="primary" disabled={add.isPending}>
            Save snippet
          </Button>
        </div>
      </form>
    </section>
  );
}

function messageOf(error: Error): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}
