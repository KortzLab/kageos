# First login

The installer ends with a setup link such as
`https://203.0.113.10:7443/setup#...`. The part after `#` is a one-time
token; anyone who has the link can create the first account, so do not
share it. It expires after 24 hours. On the server, `sudo kage setup-link`
makes a new one and `-host` puts a domain name in it.

## Certificate warning

Until a domain is set, KageOS uses a self-signed certificate, and the
browser warns about it on the first visit. Compare the address with the
one the installer printed, then continue to the site.

## Create the admin account

1. **Username and password.** The password needs at least 12 characters.
2. **Linux user.** Terminals and file operations of this account run as the
   Linux user you choose here. `root` is preselected: the account gets full
   control of the server, every file, process and setting, which is what
   managing a server usually needs. Choose a regular user instead to limit
   the account to that user's files; it can still use sudo in the terminal
   if the user has it. With root, the password, authenticator and recovery
   codes are the keys to the server, so keep them safe.
3. **Two-factor authentication.** Scan the QR code with an authenticator
   app, or type the secret key into it, then enter the 6-digit code it
   shows. Admin accounts always use two-factor authentication.
4. **Recovery codes.** Ten codes, each of which signs you in once without
   the authenticator. Store them somewhere other than the phone; they are
   not shown again.

The desktop opens when you finish.

## Signing in

Sign in with the username, password and the current code from the
authenticator, or a recovery code in its place. After five failed attempts
the account is locked for a while, and the wait grows with each further
failure.

Sessions end after a period without activity and after a fixed maximum,
whichever comes first. Settings lists your active sessions and can end
them.

## Locked out

On the server, as root:

- `kage reset-password <username>` sets a new password and lifts a lockout.
- `kage reset-2fa <username>` replaces the authenticator key and the
  recovery codes.

Both end all sessions of the account. See [The kage command](cli.md).
