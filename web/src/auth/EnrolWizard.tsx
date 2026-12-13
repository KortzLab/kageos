import { useMutation, useQuery } from '@tanstack/react-query';
import { useState, type SubmitEvent } from 'react';

import { ApiError } from '../lib/api';
import { formText } from '../lib/form';
import { Button } from '../ui/Button';
import { SelectField, TextField } from '../ui/Field';
import { FormError } from '../ui/FormError';
import { completeEnrolment, startEnrolment, type InvitationEnrolment } from './api';
import { AuthLayout } from './AuthLayout';
import styles from './forms.module.css';
import { QrCode } from './QrCode';
import { formatMinutes, timeoutOptions } from './sessionTimeout';
import { RecoveryCodes } from './SetupWizard';

const minPasswordLength = 12;
const totalSteps = 3;
const roleNames: Record<string, string> = { admin: 'an admin', operator: 'an operator', viewer: 'a viewer' };

interface Choices {
  password: string;
  sessionTimeoutMinutes: number;
}

/** Accepting an invitation: a password, an authenticator, recovery codes. */
export function EnrolWizard({ token, onDone }: { token: string; onDone: () => void }) {
  const enrolment = useQuery({
    queryKey: ['enrol-start', token],
    queryFn: () => startEnrolment(token),
    retry: false,
    staleTime: Infinity,
    gcTime: Infinity,
  });
  const [choices, setChoices] = useState<Choices>();
  const [codes, setCodes] = useState<string[]>();

  if (enrolment.isPending) {
    return <AuthLayout title="Accept your invitation">{null}</AuthLayout>;
  }
  if (enrolment.isError) {
    return (
      <AuthLayout title="Accept your invitation">
        <FormError message={enrolment.error instanceof ApiError ? enrolment.error.message : 'The invitation could not be opened.'} />
      </AuthLayout>
    );
  }
  const e = enrolment.data;
  if (codes) {
    return <RecoveryCodes codes={codes} hostname={e.hostname} step={{ number: 3, of: totalSteps }} onDone={onDone} />;
  }
  if (choices) {
    return (
      <Authenticator
        token={token}
        enrolment={e}
        choices={choices}
        onBack={() => {
          setChoices(undefined);
        }}
        onDone={setCodes}
      />
    );
  }
  return <Account enrolment={e} onNext={setChoices} />;
}

function Account({ enrolment: e, onNext }: { enrolment: InvitationEnrolment; onNext: (c: Choices) => void }) {
  const [errors, setErrors] = useState<{ password?: string; confirm?: string }>({});
  const [idle, setIdle] = useState(e.sessionTimeoutMinutes);

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const password = formText(form, 'password');
    const found: typeof errors = {};
    if (Array.from(password).length < minPasswordLength) {
      found.password = `Use at least ${String(minPasswordLength)} characters.`;
    }
    if (password !== formText(form, 'confirm')) {
      found.confirm = 'The passwords do not match.';
    }
    setErrors(found);
    if (!found.password && !found.confirm) {
      onNext({ password, sessionTimeoutMinutes: idle });
    }
  }

  return (
    <AuthLayout
      title={`Welcome, ${e.username}`}
      step={{ number: 1, of: totalSteps, label: 'Account' }}
      description={
        <>
          You were invited to KageOS on <strong className={styles.host}>{e.hostname}</strong> as {roleNames[e.role] ?? e.role}.
          Terminals and file operations run as the Linux user <strong className={styles.host}>{e.linuxUser}</strong>.
        </>
      }
    >
      <form className={styles.form} onSubmit={submit} noValidate>
        <TextField label="Username" name="username" autoComplete="username" value={e.username} readOnly />
        <TextField
          label="Password"
          name="password"
          type="password"
          autoComplete="new-password"
          error={errors.password}
          hint={`At least ${String(minPasswordLength)} characters. A phrase of several unrelated words is easy to remember and hard to guess.`}
          autoFocus
        />
        <TextField label="Confirm password" name="confirm" type="password" autoComplete="new-password" error={errors.confirm} />
        <SelectField
          label="Sign out after inactivity"
          value={idle}
          onChange={(event) => {
            setIdle(Number(event.target.value));
          }}
          hint={`Sessions always end ${String(e.sessionMaxHours)} hours after sign-in. You can change this later in Settings.`}
        >
          {timeoutOptions(e.sessionTimeoutMinutes).map((m) => (
            <option key={m} value={m}>
              {formatMinutes(m)}
            </option>
          ))}
        </SelectField>
        <div className={styles.actions}>
          <Button type="submit" variant="primary">
            Continue
          </Button>
        </div>
      </form>
    </AuthLayout>
  );
}

function Authenticator({
  token,
  enrolment: e,
  choices,
  onBack,
  onDone,
}: {
  token: string;
  enrolment: InvitationEnrolment;
  choices: Choices;
  onBack: () => void;
  onDone: (codes: string[]) => void;
}) {
  const complete = useMutation({ mutationFn: completeEnrolment, onSuccess: onDone });
  const codeError = complete.error instanceof ApiError && complete.error.field === 'code' ? complete.error.message : undefined;
  const formError =
    complete.error && !codeError ? (complete.error instanceof ApiError ? complete.error.message : 'Something went wrong. Try again.') : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    complete.mutate({ token, ...choices, code: formText(new FormData(event.currentTarget), 'code').trim() });
  }

  return (
    <AuthLayout
      title="Set up two-factor authentication"
      step={{ number: 2, of: totalSteps, label: 'Two-factor authentication' }}
      description="Every sign-in asks for a code from an authenticator app as well as the password."
    >
      <form className={styles.form} onSubmit={submit}>
        <FormError message={formError} />
        <ol className={styles.instructions}>
          <li>Open an authenticator app on your phone, or install one from its app store.</li>
          <li>Add an account by scanning this code, or by typing the key below it.</li>
          <li>Enter the 6-digit code the app shows.</li>
        </ol>
        <QrCode value={e.totpUrl} label="QR code for your authenticator app" />
        <p className={styles.secret} aria-label="Secret key">
          {e.totpSecret.match(/.{1,4}/g)?.join(' ')}
        </p>
        <TextField
          label="Authentication code"
          name="code"
          inputMode="numeric"
          autoComplete="one-time-code"
          pattern="[0-9]{6}"
          maxLength={6}
          required
          autoFocus
          error={codeError}
        />
        <dl className={styles.summary} aria-label="Account to create">
          <dt>Username</dt>
          <dd>{e.username}</dd>
          <dt>Role</dt>
          <dd>{e.role}</dd>
          <dt>Signs out after</dt>
          <dd>{formatMinutes(choices.sessionTimeoutMinutes)} without activity</dd>
        </dl>
        <div className={styles.actions}>
          <Button variant="ghost" onClick={onBack}>
            Back
          </Button>
          <Button type="submit" variant="primary" disabled={complete.isPending}>
            {complete.isPending ? 'Creating account' : 'Create account'}
          </Button>
        </div>
      </form>
    </AuthLayout>
  );
}
