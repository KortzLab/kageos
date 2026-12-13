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
import { formatMinutes, timeoutOptions } from './sessionTimeout';

const usernamePattern = /^[a-z][a-z0-9_-]{1,31}$/;
const minPasswordLength = 12;
const totalSteps = 4;

interface Credentials {
  username: string;
  password: string;
}

interface Access {
  linuxUser: string;
  sessionTimeoutMinutes: number;
}

type Field = 'username' | 'password' | 'confirm' | 'linux_user' | 'session_timeout' | 'code';
type FieldErrors = Partial<Record<Field, string>>;
type Step = 'account' | 'access' | 'authenticator';

/** The step where the server's complaint about a field can be fixed. */
const stepOfField: Partial<Record<string, Step>> = {
  username: 'account',
  password: 'account',
  linux_user: 'access',
  session_timeout: 'access',
};

interface Props {
  /** The setup token from the link the installer printed. */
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
  const [credentials, setCredentials] = useState<Credentials>();
  const [access, setAccess] = useState<Access>();
  const [step, setStep] = useState<Step>('account');
  const [errors, setErrors] = useState<FieldErrors>({});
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
    return <RecoveryCodes codes={recoveryCodes} hostname={enrolment.data.hostname} onDone={onDone} />;
  }

  function goTo(to: Step, found: FieldErrors = {}) {
    setErrors(found);
    setStep(to);
  }

  if (step === 'authenticator' && credentials && access) {
    return (
      <AuthenticatorStep
        token={token}
        credentials={credentials}
        access={access}
        enrolment={enrolment.data}
        onBack={(field, message) => {
          const to = (field ? stepOfField[field] : undefined) ?? 'access';
          goTo(to, field && message ? { [field]: message } : {});
        }}
        onDone={setRecoveryCodes}
      />
    );
  }
  if (step === 'access' && credentials) {
    return (
      <AccessStep
        enrolment={enrolment.data}
        initial={access}
        errors={errors}
        onBack={() => {
          goTo('account');
        }}
        onNext={(next) => {
          setAccess(next);
          goTo('authenticator');
        }}
      />
    );
  }
  return (
    <AccountStep
      hostname={enrolment.data.hostname}
      initial={credentials}
      errors={errors}
      onNext={(next) => {
        setCredentials(next);
        goTo('access');
      }}
    />
  );
}

function AccountStep({
  hostname,
  initial,
  errors: serverErrors,
  onNext,
}: {
  hostname: string;
  initial: Credentials | undefined;
  errors: FieldErrors;
  onNext: (credentials: Credentials) => void;
}) {
  const [errors, setErrors] = useState<FieldErrors>(serverErrors);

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
      onNext({ username, password });
    }
  }

  return (
    <AuthLayout
      title="Create the admin account"
      step={{ number: 1, of: totalSteps, label: 'Account' }}
      description={
        <>
          You are setting up KageOS on <strong className={styles.host}>{hostname}</strong>. This account signs in to the
          panel and manages the server.
        </>
      }
    >
      <form className={styles.form} onSubmit={submit} noValidate>
        <TextField
          label="Username"
          name="username"
          autoComplete="username"
          autoCapitalize="none"
          defaultValue={initial?.username}
          error={errors.username}
          hint="Lower-case letters, digits, dashes or underscores, starting with a letter."
          autoFocus
        />
        <TextField
          label="Password"
          name="password"
          type="password"
          autoComplete="new-password"
          defaultValue={initial?.password}
          error={errors.password}
          hint={`At least ${String(minPasswordLength)} characters. A phrase of several unrelated words is easy to remember and hard to guess.`}
        />
        <TextField
          label="Confirm password"
          name="confirm"
          type="password"
          autoComplete="new-password"
          defaultValue={initial?.password}
          error={errors.confirm}
        />
        <div className={styles.actions}>
          <Button type="submit" variant="primary">
            Continue
          </Button>
        </div>
      </form>
    </AuthLayout>
  );
}

function AccessStep({
  enrolment,
  initial,
  errors,
  onBack,
  onNext,
}: {
  enrolment: Enrolment;
  initial: Access | undefined;
  errors: FieldErrors;
  onBack: () => void;
  onNext: (access: Access) => void;
}) {
  const { linuxUsers } = enrolment;
  const [linuxUser, setLinuxUser] = useState(
    // Root by default, so the admin can manage the whole server; the note
    // below says so, and a regular user is one choice away.
    () => initial?.linuxUser ?? linuxUsers.find((u) => u.uid === 0)?.name ?? linuxUsers[0]?.name ?? 'root',
  );
  const [idleMinutes, setIdleMinutes] = useState(initial?.sessionTimeoutMinutes ?? enrolment.sessionTimeoutMinutes);

  return (
    <AuthLayout
      title="Server access and sessions"
      step={{ number: 2, of: totalSteps, label: 'Access' }}
      description="Choose what this account can do on the server, and when it is signed out."
    >
      <form
        className={styles.form}
        onSubmit={(event) => {
          event.preventDefault();
          onNext({ linuxUser, sessionTimeoutMinutes: idleMinutes });
        }}
      >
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
        <SelectField
          label="Sign out after inactivity"
          value={idleMinutes}
          onChange={(event) => {
            setIdleMinutes(Number(event.target.value));
          }}
          error={errors.session_timeout}
          hint={`You are signed out after this long without using the desktop, and asked a minute before whether to stay. Sessions always end ${String(enrolment.sessionMaxHours)} hours after sign-in. You can change this later in Settings.`}
        >
          {timeoutOptions(enrolment.sessionTimeoutMinutes).map((minutes) => (
            <option key={minutes} value={minutes}>
              {formatMinutes(minutes)}
            </option>
          ))}
        </SelectField>
        <div className={styles.actions}>
          <Button variant="ghost" onClick={onBack}>
            Back
          </Button>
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
  credentials,
  access,
  enrolment,
  onBack,
  onDone,
}: {
  token: string;
  credentials: Credentials;
  access: Access;
  enrolment: Enrolment;
  onBack: (field?: string, message?: string) => void;
  onDone: (codes: string[]) => void;
}) {
  const complete = useMutation({
    mutationFn: completeSetup,
    onSuccess: onDone,
    onError: (error) => {
      // A field the server rejected is fixed on the step that has it.
      if (error instanceof ApiError && error.field && error.field !== 'code') {
        onBack(error.field, error.message);
      }
    },
  });
  const codeError = complete.error instanceof ApiError && complete.error.field === 'code' ? complete.error.message : undefined;
  const formError = complete.error && !codeError ? messageOf(complete.error) : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const code = formText(new FormData(event.currentTarget), 'code').trim();
    complete.mutate({ token, ...credentials, ...access, code });
  }

  return (
    <AuthLayout
      title="Set up two-factor authentication"
      step={{ number: 3, of: totalSteps, label: 'Two-factor authentication' }}
      description="Every sign-in asks for a code from an authenticator app as well as the password."
    >
      <form className={styles.form} onSubmit={submit}>
        <FormError message={formError} />
        <ol className={styles.instructions}>
          <li>Open an authenticator app on your phone, or install one from its app store.</li>
          <li>Add an account by scanning this code, or by typing the key below it.</li>
          <li>Enter the 6-digit code the app shows.</li>
        </ol>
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
        <dl className={styles.summary} aria-label="Account to create">
          <dt>Username</dt>
          <dd>{credentials.username}</dd>
          <dt>Linux user</dt>
          <dd>{access.linuxUser}</dd>
          <dt>Signs out after</dt>
          <dd>{formatMinutes(access.sessionTimeoutMinutes)} without activity</dd>
        </dl>
        <div className={styles.actions}>
          <Button
            variant="ghost"
            onClick={() => {
              onBack();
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

/** The last step of setup and of accepting an invitation. */
export function RecoveryCodes({
  codes,
  hostname,
  step = { number: 4, of: totalSteps },
  onDone,
}: {
  codes: string[];
  hostname: string;
  step?: { number: number; of: number };
  onDone: () => void;
}) {
  const [stored, setStored] = useState(false);
  const [copied, setCopied] = useState(false);

  function download() {
    const text = `KageOS recovery codes for ${hostname}\nEach code signs in once in place of the authenticator.\n\n${codes.join('\n')}\n`;
    const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = `kageos-recovery-codes-${hostname}.txt`;
    link.click();
    URL.revokeObjectURL(url);
  }

  return (
    <AuthLayout
      title="Save your recovery codes"
      step={{ ...step, label: 'Recovery codes' }}
      description="If you lose your authenticator, each of these codes signs you in once in its place. They are not shown again; store them somewhere other than your phone."
    >
      <ul className={styles.codes} aria-label="Recovery codes">
        {codes.map((code) => (
          <li key={code}>{code}</li>
        ))}
      </ul>
      <div className={styles.row}>
        <Button
          onClick={() => {
            void navigator.clipboard.writeText(codes.join('\n')).then(() => {
              setCopied(true);
            });
          }}
        >
          {copied ? 'Copied' : 'Copy codes'}
        </Button>
        <Button onClick={download}>Download as text</Button>
      </div>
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
        <Button variant="primary" disabled={!stored} onClick={onDone}>
          Open the desktop
        </Button>
      </div>
    </AuthLayout>
  );
}

function messageOf(error: Error): string {
  return error instanceof ApiError ? error.message : 'Setup failed. Try again.';
}
