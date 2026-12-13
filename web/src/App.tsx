import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';

import { fetchSession, fetchSetupComplete, type Account } from './auth/api';
import { AuthLayout } from './auth/AuthLayout';
import { ConfirmIdentity } from './auth/ConfirmIdentity';
import { EnrolWizard } from './auth/EnrolWizard';
import { Login } from './auth/Login';
import { PermissionsContext } from './auth/permissions';
import { SessionWatch, type EndReason } from './auth/SessionWatch';
import { formatMinutes } from './auth/sessionTimeout';
import { useSignOut } from './auth/useSignOut';
import { SetupWizard } from './auth/SetupWizard';
import { Desktop } from './desktop/Desktop';
import { ApiError } from './lib/api';
import { Button } from './ui/Button';
import { FormError } from './ui/FormError';

/** Shows setup until the first account exists, then sign-in, then the desktop. */
export function App() {
  const queryClient = useQueryClient();
  const [setupToken] = useState(() => takeToken('/setup'));
  const [inviteToken, setInviteToken] = useState(() => takeToken('/enrol'));
  const setup = useQuery({ queryKey: ['setup'], queryFn: fetchSetupComplete });
  const session = useQuery({ queryKey: ['session'], queryFn: fetchSession, enabled: setup.data === true });
  // Why the last session ended, shown on the sign-in screen.
  const [ended, setEnded] = useState<string | null>(null);
  const signOut = useSignOut();

  function end(account: Account, reason: EndReason) {
    if (signOut.isPending) {
      return;
    }
    setEnded(
      reason === 'idle'
        ? `You were signed out after ${formatMinutes(account.sessionTimeoutMinutes)} without activity.`
        : 'Sessions last at most 24 hours. Sign in again to continue.',
    );
    signOut.mutate();
  }

  const failed = setup.error ?? session.error;
  if (failed) {
    return (
      <AuthLayout title="KageOS is not reachable">
        <FormError message={failed instanceof ApiError ? failed.message : 'The server could not be reached.'} />
        <Button onClick={() => void queryClient.invalidateQueries()}>Try again</Button>
      </AuthLayout>
    );
  }
  if (setup.isPending) {
    return null;
  }
  if (!setup.data) {
    return (
      <SetupWizard token={setupToken} onDone={() => void queryClient.invalidateQueries({ queryKey: ['setup'] })} />
    );
  }
  if (inviteToken) {
    return (
      <EnrolWizard
        token={inviteToken}
        onDone={() => {
          setInviteToken('');
          void queryClient.invalidateQueries({ queryKey: ['session'] });
        }}
      />
    );
  }
  if (session.isPending) {
    return null;
  }
  if (!session.data) {
    return (
      <Login
        notice={ended}
        onSignedIn={() => {
          setEnded(null);
        }}
      />
    );
  }
  const account = session.data;
  return (
    <PermissionsContext value={account.permissions}>
      <Desktop username={account.username} />
      <ConfirmIdentity />
      <SessionWatch
        account={account}
        onEnd={(reason) => {
          end(account, reason);
        }}
      />
    </PermissionsContext>
  );
}

/**
 * Reads the token from a setup or invitation link (/setup#<token>,
 * /enrol#<token>) and removes it from the address bar and history, so it
 * is not left behind in the browser.
 */
function takeToken(path: string): string {
  if (window.location.pathname !== path) {
    return '';
  }
  const token = window.location.hash.slice(1);
  window.history.replaceState(null, '', '/');
  return token;
}
