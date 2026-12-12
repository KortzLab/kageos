import { useMutation, useQueryClient } from '@tanstack/react-query';
import type { SubmitEvent } from 'react';

import { ApiError } from '../lib/api';
import { formText } from '../lib/form';
import { Button } from '../ui/Button';
import { TextField } from '../ui/Field';
import { FormError } from '../ui/FormError';
import { login } from './api';
import { AuthLayout } from './AuthLayout';
import styles from './forms.module.css';

interface Props {
  /** Why the previous session ended, if it ended by itself. */
  notice?: string | null;
  onSignedIn?: () => void;
}

export function Login({ notice, onSignedIn }: Props) {
  const queryClient = useQueryClient();
  const signIn = useMutation({
    mutationFn: login,
    onSuccess: () => {
      onSignedIn?.();
      return queryClient.invalidateQueries({ queryKey: ['session'] });
    },
  });

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    signIn.mutate({
      username: formText(form, 'username').trim(),
      password: formText(form, 'password'),
      code: formText(form, 'code').trim(),
    });
  }

  return (
    <AuthLayout title="Sign in to KageOS">
      {notice && (
        <p className={styles.notice} role="status">
          {notice}
        </p>
      )}
      <form className={styles.form} onSubmit={submit}>
        <FormError message={errorMessage(signIn.error)} />
        <TextField label="Username" name="username" autoComplete="username" autoCapitalize="none" required autoFocus />
        <TextField label="Password" name="password" type="password" autoComplete="current-password" required />
        <TextField
          label="Authentication code"
          name="code"
          autoComplete="one-time-code"
          autoCapitalize="none"
          spellCheck={false}
          required
          hint="The 6-digit code from your authenticator app, or a recovery code."
        />
        <Button type="submit" variant="primary" disabled={signIn.isPending}>
          {signIn.isPending ? 'Signing in' : 'Sign in'}
        </Button>
      </form>
    </AuthLayout>
  );
}

function errorMessage(error: Error | null): string | undefined {
  if (!error) {
    return undefined;
  }
  return error instanceof ApiError ? error.message : 'Sign-in failed. Try again.';
}
