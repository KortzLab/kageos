# Audit log, confirmations and jobs

## Audit log

The **Audit log** app lists every change made through KageOS, newest
first: who made it, when, from which address, what changed and whether it
worked. Failed attempts are listed too, such as a sign-in with a wrong
password, which names what was typed but never the password.

Recorded today:

- setup, sign-in and sign-out, revoked sessions, inactivity timeout changes,
  confirmations, and password or two-factor resets made with `kage`
- file changes: saving, uploads, new folders, renames, copies, moves, the
  trash, permissions, owners and archives
- process signals and priority changes
- terminals opened and closed
- package installs and removals, and service actions

The log is append-only: the database refuses to change or delete an entry.
`kage uninstall` removes it with the rest of the data. Only admins can read
it.

## Confirming it is you

Actions that cannot be undone, or that can cut off access to the server,
ask for the password and a code from the authenticator again before they
run: emptying the trash, removing packages, and stopping or disabling a
service. After confirming, the desktop does not ask again for 5 minutes.
Wrong attempts count towards the same lockout as signing in.

## Jobs

Work that takes a while and runs as root, such as installing a package or
restarting a service, runs as a job. The **Jobs** app lists the jobs of the
last while with their state, and shows the output of the selected one as it
arrives. A job that is waiting or running can be cancelled. Package jobs
run one at a time, as package managers require.

Every job's result goes to the audit log.
