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

Setup has four steps:

1. **Account.** A username and a password of at least 12 characters.
2. **Access.**
   - *Linux user*: terminals and file operations of this account run as
     the Linux user you choose here. `root` is preselected: the account
     gets full control of the server, every file, process and setting,
     which is what managing a server usually needs. Choose a regular user
     instead to limit the account to that user's files; it can still use
     sudo in the terminal if the user has it. With root, the password,
     authenticator and recovery codes are the keys to the server, so keep
     them safe.
   - *Sign out after inactivity*: 15 minutes unless you choose otherwise,
     from 5 minutes to 24 hours. See [Sessions](#sessions).
3. **Two-factor authentication.** Scan the QR code with an authenticator
   app, or type the secret key into it, then enter the 6-digit code it
   shows. Admin accounts always use two-factor authentication. The step
   sums up the account before it is created.
4. **Recovery codes.** Ten codes, each of which signs you in once without
   the authenticator. Copy or download them and store them somewhere other
   than the phone; they are not shown again.

The desktop opens when you finish.

## Signing in

Sign in with the username, password and the current code from the
authenticator, or a recovery code in its place. After five failed attempts
the account is locked for a while, and the wait grows with each further
failure.

## Sessions

A session ends after the account's inactivity timeout, 15 minutes unless
chosen otherwise, and in any case 24 hours after sign-in.

Inactivity means nobody is using the desktop: no keys, clicks, scrolling
or touches in any of the browser's tabs with KageOS open. Typing in the
terminal counts. Open windows that update by themselves, such as the
system monitor, do not keep a session alive.

A minute before the inactivity timeout a notice counts down with a button
to stay signed in, and five minutes before the 24-hour limit a notice says
when the session ends. After either, the sign-in screen says why you were
signed out.

Settings changes the inactivity timeout for every session of the account,
lists the active sessions and can end them. Programs started in the
terminal keep running after a session ends; sign in again to reattach.

## Locked out

On the server, as root:

- `kage reset-password <username>` sets a new password and lifts a lockout.
- `kage reset-2fa <username>` replaces the authenticator key and the
  recovery codes.

Both end all sessions of the account. See [The kage command](cli.md).
