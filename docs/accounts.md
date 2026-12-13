# Accounts and roles

KageOS can have several panel accounts. Each one signs in with its own
password and authenticator, runs terminals and file operations as its own
Linux user, and has a role.

## Roles

| Role | Can |
|---|---|
| Admin | Everything, including accounts and the audit log. |
| Operator | Run the server: files, terminal, processes, packages, services and the modules that follow. Read the audit log. Not manage accounts. |
| Viewer | See how the server runs: files, processes, packages, services. No terminal, no changes, no databases. |

An admin can change any account's level per module: none, read or change.
The terminal and the assistant have no read-only level. Admins always keep
account management and the audit log, so the panel cannot lock everyone
out, and the last admin who can sign in cannot be demoted, disabled or
deleted.

The server checks every request against these permissions. The desktop
also hides the apps an account cannot use.

## Inviting someone

In the **Accounts** app, choose **Invite someone**, then a username, a role
and the Linux user their terminals and files run as. KageOS makes a
one-time link that works for 24 hours. Send it privately; it is shown only
once. The invited person opens it, chooses a password and an inactivity
timeout, and sets up an authenticator; the admin never knows their
password.

## Changing an account

Changing an account's role, Linux user or permissions, disabling it or
deleting it asks the admin to confirm their password and code, and signs
the account out of every browser so the change applies at once. A disabled
account cannot sign in; enabling it again restores it. Deleting an account
keeps its entries in the audit log.

## From the command line

On the server, as root:

```sh
kage accounts                              # list accounts
kage set-linux-user <account> <linux user> # change the Linux user
kage set-role <account> <admin|operator|viewer>
```

These are for recovery, such as when no admin can sign in. They sign the
account out and are recorded in the audit log as made from the command
line.
