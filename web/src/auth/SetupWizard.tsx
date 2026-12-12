import { useMutation, useQuery } from '@tanstack/react-query';
import { useState, type SubmitEvent } from 'react';

import { ApiError } from '../lib/api';
import { formText } from '../lib/form';
import { Button } from '../ui/Button';
import { SelectField, TextField } from '../ui/Field';
import { FormError } from '../ui/FormError';
import { completeSetup, startSetup, type Enrolment } from './api';
import { AuthLayout } from './AuthLayout';
import styles from './forms.module.css';
import { QrCode } from './QrCode';

const usernamePattern = /^[a-z][a-z0-9_-]{1,31}$/;
const minPasswordLength = 12;

interface Account {
  username: string;
  password: string;
  linuxUser: string;
}

type FieldErrors = Partial<Record<'username' | 'password' | 'confirm' | 'linux_user' | 'code', string>>;

interface Props {
  /** The setup token from the link kaged printed. */
  token: string;
  onDone: () => void;
}

export function SetupWizard({ token, onDone }: Props) {
  const enrolment = useQuery({
    queryKey: ['setup-start', token],
    queryFn: () => startSetup(token),
    enabled: token !== '',
    retry: false,
    staleTime: Infinity,
    gcTime: Infinity,
  });
  const [account, setAccount] = useState<Account>();
  const [step, setStep] = useState<'account' | 'authenticator'>('account');
  const [accountErrors, setAccountErrors] = useState<FieldErrors>({});
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>();

  if (token === '') {
    return (
      <AuthLayout
        title="Set up KageOS"
        description="Open the setup link that the installer printed. Run sudo kage setup-link on the server for a new one."
      >
        {null}
      </AuthLayout>
    );
  }
  if (enrolment.isPending) {
    return <AuthLayout title="Set up KageOS">{null}</AuthLayout>;
  }
  if (enrolment.isError) {
    return (
      <AuthLayout title="Set up KageOS">
        <FormError message={enrolment.error instanceof ApiError ? enrolment.error.message : 'Setup could not start.'} />
      </AuthLayout>
    );
  }
  if (recoveryCodes) {
    return <RecoveryCodes codes={recoveryCodes} onDone={onDone} />;
  }
  if (step === 'authenticator' && account) {
    return (
      <AuthenticatorStep
        token={token}
        account={account}
        enrolment={enrolment.data}
        onBack={(errors) => {
          setAccountErrors(errors);
          setStep('account');
        }}
        onDone={setRecoveryCodes}
      />
    );
  }
  return (
    <AccountStep
      linuxUsers={enrolment.data.linuxUsers}
      initial={account}
      errors={accountErrors}
      onNext={(next) => {
        setAccountErrors({});
        setAccount(next);
        setStep('authenticator');
      }}
    />
  );
}

function AccountStep({
  linuxUsers,
  initial,
  errors: serverErrors,
  onNext,
}: {
  linuxUsers: Enrolment['linuxUsers'];
  initial: Account | undefined;
  errors: FieldErrors;
  onNext: (account: Account) => void;
}) {
  const [errors, setErrors] = useState<FieldErrors>(serverErrors);
  const [linuxUser, setLinuxUser] = useState(
    // Root by default, so the admin can manage the whole server; the
    // warning below says so, and a regular user is one choice away.
    () => initial?.linuxUser ?? linuxUsers.find((u) => u.uid === 0)?.name ?? linuxUsers[0]?.name ?? 'root',
  );

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const username = formText(form, 'username').trim();
    const password = formText(form, 'password');
    const found: FieldErrors = {};
    if (!usernamePattern.test(username)) {
      found.username = 'Use 2 to 32 lower-case letters, digits, dashes or underscores, starting with a letter.';
    }
    // Count code points, as the server does.
    if (Array.from(password).length < minPasswordLength) {
      found.password = `Use at least ${String(minPasswordLength)} characters.`;
    }
    if (password !== formText(form, 'confirm')) {
      found.confirm = 'The passwords do not match.';
    }
    setErrors(found);
    if (Object.keys(found).length === 0) {
      onNext({ username, password, linuxUser });
    }
  }

  return (
    <AuthLayout
      title="Create the admin account"
      description="This account manages the whole server. Two-factor authentication is set up in the next step."
    >
      <form className={styles.form} onSubmit={submit} noValidate>
        <TextField
          label="Username"
          name="username"
          autoComplete="username"
          autoCapitalize="none"
          defaultValue={initial?.username}
          error={errors.username}
          autoFocus
        />
        <TextField
          label="Password"
          name="password"
          type="password"
          autoComplete="new-password"
          defaultValue={initial?.password}
          error={errors.password}
        />
        <TextField
          label="Confirm password"
          name="confirm"
          type="password"
          autoComplete="new-password"
          defaultValue={initial?.password}
          error={errors.confirm}
        />
        <SelectField
          label="Linux user"
          value={linuxUser}
          onChange={(event) => {
            setLinuxUser(event.target.value);
          }}
          error={errors.linux_user}
          hint="Terminals and file operations run as this user."
        >
          {linuxUsers.map((user) => (
            <option key={user.name} value={user.name}>
              {user.name} ({user.home})
            </option>
          ))}
        </SelectField>
        {linuxUser === 'root' && (
          <p className={styles.warning}>
            Root gives this account full control: every file, process and setting on the server. Choose a regular user
            to limit it to that user&apos;s own files.
          </p>
        )}
        <div className={styles.actions}>
          <Button type="submit" variant="primary">
            Continue
          </Button>
        </div>
      </form>
    </AuthLayout>
  );
}

function AuthenticatorStep({
  token,
  account,
  enrolment,
  onBack,
  onDone,
}: {
  token: string;
  account: Account;
  enrolment: Enrolment;
  onBack: (errors: FieldErrors) => void;
  onDone: (codes: string[]) => void;
}) {
  const complete = useMutation({
    mutationFn: completeSetup,
    onSuccess: onDone,
    onError: (error) => {
      // An account field the server rejected is fixed on the previous step.
      if (error instanceof ApiError && error.field && error.field !== 'code') {
        onBack({ [error.field]: error.message });
      }
    },
  });
  const codeError = complete.error instanceof ApiError && complete.error.field === 'code' ? complete.error.message : undefined;
  const formError = complete.error && !codeError ? messageOf(complete.error) : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const code = formText(new FormData(event.currentTarget), 'code').trim();
    complete.mutate({ token, ...account, code });
  }

  return (
    <AuthLayout
      title="Set up two-factor authentication"
      description="Scan the code with an authenticator app, then enter the 6-digit code it shows."
    >
      <form className={styles.form} onSubmit={submit}>
        <FormError message={formError} />
        <QrCode value={enrolment.totpUrl} label="QR code for your authenticator app" />
        <p className={styles.secret} aria-label="Secret key">
          {enrolment.totpSecret.match(/.{1,4}/g)?.join(' ')}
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
        <div className={styles.actions}>
          <Button
            variant="ghost"
            onClick={() => {
              onBack({});
            }}
          >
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

function RecoveryCodes({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  const [stored, setStored] = useState(false);
  const [copied, setCopied] = useState(false);

  return (
    <AuthLayout
      title="Save your recovery codes"
      description="Each code signs you in once if you lose your authenticator. They are not shown again."
    >
      <ul className={styles.codes} aria-label="Recovery codes">
        {codes.map((code) => (
          <li key={code}>{code}</li>
        ))}
      </ul>
      <label className={styles.check}>
        <input
          type="checkbox"
          checked={stored}
          onChange={(event) => {
            setStored(event.target.checked);
          }}
        />
        I have stored these codes somewhere safe
      </label>
      <div className={styles.actions}>
        <Button
          onClick={() => {
            void navigator.clipboard.writeText(codes.join('\n')).then(() => {
              setCopied(true);
            });
          }}
        >
          {copied ? 'Copied' : 'Copy codes'}
        </Button>
        <Button variant="primary" disabled={!stored} onClick={onDone}>
          Continue
        </Button>
      </div>
    </AuthLayout>
  );
}

function messageOf(error: Error): string {
  return error instanceof ApiError ? error.message : 'Setup failed. Try again.';
}
