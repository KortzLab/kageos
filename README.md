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

v0.1 is the first release and covers the desktop, terminal, file manager, system
monitor and task manager. Server management modules follow in v0.5 and v1.0.

## Features

v0.1:

- Installer for Ubuntu 22.04+, Debian 12+, Fedora, Rocky and Alma Linux 9+, and Arch
- First-run setup in the browser, login with mandatory two-factor authentication for
  admins
- Window-based desktop with taskbar, start menu, command palette and session restore
- Terminal with tabs, split panes and sessions that survive a closed browser
- File manager with resumable uploads, an editor, previews and a permissions editor
- System monitor and task manager with live metrics and process signals

Planned for v0.5:

- Package manager over apt, dnf, pacman and zypper, plus Snap and Flatpak
- systemd services, journal and log viewer, cron, users and groups
- Firewall, Fail2ban, SSH hardening and a security checklist
- Audit log, workspaces, metric history, alerts, passkeys, signed self-update

Planned for v1.0:

- Docker containers, Compose projects and an app catalogue
- Sites, domains and TLS on nginx with Let's Encrypt, app deploys
- MariaDB, MySQL, PostgreSQL, Redis and MongoDB management
- Backups with restic to local disk, S3-compatible storage or SFTP
- An optional assistant that uses the model provider you configure
- Roles with per-module permissions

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
