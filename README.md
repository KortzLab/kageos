<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/kageos-lockup-dark-bg.svg">
    <img src="docs/assets/kageos-lockup-light-bg.svg" alt="KageOS" width="360">
  </picture>
</p>

KageOS is an open-source, self-hosted web OS for Linux servers. Install it once, then
manage the whole machine from a real-time desktop in your browser.

## Install

On Ubuntu 22.04+, Debian 12+, Fedora, Rocky Linux 9+, AlmaLinux 9+ or Arch Linux, as
root:

```sh
curl -fsSL https://github.com/KortzLab/kageos/releases/latest/download/install.sh | sudo sh
```

The installer checks the release signature, prints every command before running it and
ends with a one-time setup link. See [Installing KageOS](docs/install.md),
[First login](docs/first-login.md) and [the kage command](docs/cli.md).

## Status

v1.0 is the current release. It manages a server from the browser: its files,
processes, Docker, websites, apps, databases and backups, with roles for a team and an
audit log of every change. See the [changelog](CHANGELOG.md).

## Features

- Installer for Ubuntu 22.04+, Debian 12+, Fedora, Rocky and Alma Linux 9+, and Arch
- First-run setup in the browser, login with mandatory two-factor authentication for
  admins
- Window-based desktop with taskbar, start menu, command palette and session restore
- Terminal with tabs, split panes and sessions that survive a closed browser
- File manager with resumable uploads, an editor, previews and a permissions editor
- System monitor and task manager with live metrics and process signals
- Accounts with admin, operator and viewer roles and per-module permissions, invited
  with a one-time link
- An append-only audit log, background jobs with live output, and a second
  confirmation before actions that cannot be undone
- Docker containers, images, volumes and networks; Compose projects and a one-click
  app catalogue
- Sites on nginx: reverse proxies, static folders and PHP, with Let's Encrypt
  certificates that renew themselves
- Apps deployed from Git as systemd services, redeployed by a signed webhook on push
- MariaDB, PostgreSQL, Redis and MongoDB: install, databases, users, read-only
  queries, dumps and restores
- Backups with restic to a local folder, S3-compatible storage or SFTP, on a schedule
  with retention
- An optional assistant that uses the model provider you choose, and asks before it
  changes anything

Planned:

- Package and service apps, journal and log viewer, cron, users and groups
- Firewall, Fail2ban, SSH hardening and a security checklist
- Workspaces, metric history, alerts, passkeys, signed self-update

## Security

KageOS runs as root and is reachable over the network, so access to it is guarded:
TLS only, mandatory two-factor authentication for admins, lockout after failed
sign-ins and server-side sessions. Terminals and file operations run as the Linux user
mapped to each panel account. The first admin is mapped to root by default, for full
control of the server; setup offers a regular user instead. Report vulnerabilities
privately as described in [SECURITY.md](SECURITY.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup and how to run the
checks.

## Licence

KageOS is licensed under the GNU Affero General Public License v3.0 only
(`AGPL-3.0-only`). See [LICENSE](LICENSE).
