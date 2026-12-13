import { useEffect, useId, useRef, useState, type SubmitEvent } from 'react';

import { ApiError, request, setConfirmer } from '../lib/api';
import { formText } from '../lib/form';
import { Button } from '../ui/Button';
import { TextField } from '../ui/Field';
import { FormError } from '../ui/FormError';
import styles from './ConfirmIdentity.module.css';

/**
 * Asks for the password and an authenticator code when a destructive
 * action needs a fresh confirmation, then lets the action go ahead. Every
 * request waiting meanwhile shares the one dialog.
 */
export function ConfirmIdentity() {
  const [open, setOpen] = useState(false);
  const waiting = useRef<((confirmed: boolean) => void)[]>([]);

  useEffect(() => {
    setConfirmer(
      () =>
        new Promise<boolean>((resolve) => {
          waiting.current.push(resolve);
          setOpen(true);
        }),
    );
    return () => {
      setConfirmer(null);
    };
  }, []);

  function finish(confirmed: boolean) {
    for (const resolve of waiting.current.splice(0)) {
      resolve(confirmed);
    }
    setOpen(false);
  }

  return open ? <Dialog onDone={finish} /> : null;
}

function Dialog({ onDone }: { onDone: (confirmed: boolean) => void }) {
  const id = useId();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    setBusy(true);
    try {
      await request('POST', '/api/auth/confirm', {
        password: formText(form, 'password'),
        code: formText(form, 'code').trim(),
      });
      onDone(true);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Confirmation failed. Try again.');
      setBusy(false);
    }
  }

  return (
    <div className={styles.backdrop}>
      <form
        role="dialog"
        aria-modal="true"
        aria-labelledby={`${id}-title`}
        className={styles.dialog}
        onSubmit={(event) => void submit(event)}
        onKeyDown={(event) => {
          if (event.key === 'Escape') {
            event.stopPropagation();
            onDone(false);
          }
        }}
      >
        <h2 id={`${id}-title`} className={styles.title}>
          Confirm it is you
        </h2>
        <p className={styles.body}>
          This action cannot be undone. Enter your password and a code from your authenticator; you will not be asked
          again for 5 minutes.
        </p>
        <FormError message={error} />
        <TextField label="Password" name="password" type="password" autoComplete="current-password" required autoFocus />
        <TextField
          label="Authentication code"
          name="code"
          inputMode="numeric"
          autoComplete="one-time-code"
          maxLength={6}
          required
        />
        <div className={styles.actions}>
          <Button
            onClick={() => {
              onDone(false);
            }}
          >
            Cancel
          </Button>
          <Button type="submit" variant="primary" disabled={busy}>
            {busy ? 'Checking' : 'Confirm'}
          </Button>
        </div>
      </form>
    </div>
  );
}
