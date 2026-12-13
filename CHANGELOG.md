# Changelog

All notable changes to KageOS are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.0.0] - 2026-12-13

### Added

- Audit log: every change made through KageOS is recorded with who, when, from where,
  what and the result, including failed sign-ins. The database refuses to change or
  delete entries. The Audit log app lists them with a module filter.
- Confirmation before actions that cannot be undone: emptying the trash, removing
  packages, and stopping or disabling services ask for the password and an
  authenticator code again, once per 5 minutes.
- Jobs: long operations that run as root, such as installing a package or restarting
  a service, run in the background with their output shown live in the Jobs app, and
  can be cancelled.
- Several panel accounts with roles: admin, operator and viewer, adjustable per module
  (none, read or change). Admins invite people with a one-time link; the invited person
  sets their own password and authenticator. The Accounts app changes roles,
  permissions and Linux users, and disables or deletes accounts. Every request is
  checked on the server, and the desktop shows only the apps an account can use.
- `kage accounts`, `kage set-linux-user` and `kage set-role`, for recovery from the
  server.
- Docker: the Docker app lists containers with their state, ports, Compose project,
  output and resource use; starts, stops, restarts and removes them; opens a shell
  inside one; pulls and removes images; and removes volumes and networks. Where Docker
  is missing, it installs Docker Engine with the Compose plugin from Docker's official
  repository.
- Compose projects and an app catalogue: the Docker app installs WordPress, Nextcloud,
  Gitea, n8n, Uptime Kuma, PostgreSQL and Redis with one click, generating their
  passwords, and edits, starts, stops, updates and deletes Compose projects. Files are
  checked with the Compose parser, and settings that give a container the server are
  pointed out.
- Sites: the Sites app serves reverse proxies, static folders and PHP sites through
  nginx, installing nginx if needed, and gets certificates from Let's Encrypt that renew
  automatically. Every change is checked with `nginx -t` and undone if nginx refuses it.
- Deploys: apps from Git repositories, built and run as systemd services under their own
  Linux user, with encrypted environment variables and access tokens. A signed webhook
  from GitHub, GitLab or anything else deploys on push, and a deploy only succeeds if
  the app stays up.
- Databases: install MariaDB, PostgreSQL, Redis and MongoDB (from MongoDB's official
  repository); create databases and users with generated passwords; run read-only
  queries as an account that can only read, or statements that change data after a
  confirmation; dump, download and restore databases.
- Backups: restic backup plans for folders and database dumps, to a local folder,
  S3-compatible storage or an SFTP server, hourly, daily, weekly or by hand, keeping
  daily, weekly and monthly snapshots; restores into a new folder, never over live
  files.
- Assistant: ask a language model from Anthropic, Google Gemini, any OpenAI-compatible
  API or a model on the server itself about the server. It uses read tools with the
  account's own permissions and asks for approval before restarting services or
  containers, deploying apps or running backups; approved actions are audited.
- Installing and removing packages with apt, dnf or pacman, and starting, stopping,
  restarting, enabling and disabling systemd services, through the API. The Docker,
  Sites, Databases and Backups apps use them to install what they need.

### Fixed

- Every desktop icon stays reachable: with many apps, icons wrap into further columns
  instead of running past the taskbar.

## [0.1.3] - 2026-12-12

### Added

- The installer installs the tools KageOS uses when they are missing: curl, tar,
  ssh-keygen and CA certificates, which it needs to download and verify a release, and
  7z and ripgrep for the file manager, which are skipped with a note where the
  distribution does not provide them. It uses the system's own package manager.
- The installer opens the port in ufw or firewalld when one is active, and
  `kage uninstall` closes it again if the installer opened it. `--no-firewall` skips
  this. A cloud provider's firewall is outside the server and still needs the port
  allowed there.
- Each account has an inactivity timeout, chosen at setup and changeable in Settings,
  from 5 minutes to 24 hours. A notice counts down the last minute with a button to
  stay signed in, and the sign-in screen says why a session ended.
- Setup is laid out in four numbered steps: account, access, two-factor
  authentication and recovery codes. It names the server being set up, explains each
  choice, sums up the account before creating it, and offers the recovery codes as a
  download.

### Changed

- Sessions end after 15 minutes without activity by default, instead of 2 hours, and
  never last more than 24 hours, whatever the configuration says. Only someone using
  the desktop keeps a session alive: keys, clicks, scrolling and touches in any tab,
  including typing in the terminal. Background updates no longer do. Accounts made
  before this change get 15 minutes.

## [0.1.2] - 2026-12-12

### Added

- Motion on the desktop: windows open, close and minimise with a short animation and
  glide when maximised, restored or snapped; menus, the command palette and dialogs
  fade in. Animations take at most 180 ms, never block input, never run while a window
  is dragged or resized, and are off when the system asks for reduced motion.
- `kage help` lists the commands.

### Changed

- Setup preselects `root` as the first admin's Linux user, so the panel has full
  control of the server out of the box. The setup screen says what that means, and a
  regular user is still one choice away.
- The installer's output is laid out as numbered steps with a summary and a framed
  setup link, in colour on terminals that support it. Every command is still shown
  before it runs, and the output stays plain text in logs and with `NO_COLOR`.
- When KageOS is already installed, the installer lists the commands to update it, get
  a new setup link or start over.

### Fixed

- `kage` accepts its commands written as flags, such as `kage --update` or
  `kage --help`, instead of failing with "flag provided but not defined".

## [0.1.1] - 2026-12-12

### Added

- `--host` option for the installer, to put a public address or domain in the setup
  link.

### Fixed

- The setup link no longer uses a private address when the server has a public one.
  On servers that only have private addresses, such as cloud servers behind NAT, the
  installer and `kage setup-link` now say so and explain how to pass the public
  address.

## [0.1.0] - 2026-12-12

The first release.

### Added

- Installer for Ubuntu 22.04+, Debian 12+, Fedora, Rocky Linux 9+, AlmaLinux 9+ and
  Arch Linux on x86_64 and arm64. It checks the release signature and checksums before
  installing, and prints every command it runs.
- First-run setup in the browser through a one-time link: admin account, mapped Linux
  user, mandatory two-factor authentication and recovery codes.
- Sign-in with TOTP or a recovery code, lockout after repeated failures, server-side
  sessions with idle and absolute timeouts, and a list of active sessions.
- Desktop with movable, resizable and snapping windows, taskbar, start menu, command
  palette, light and dark themes, a layout restored at the next visit, and a launcher
  for phones.
- Terminal with tabs, split panes, search, saved command snippets, and sessions that
  keep running when the browser closes. Shells run as the mapped Linux user.
- File manager with list and grid views, resumable chunked uploads, downloads, copy,
  move, rename, trash, archives, search and a permissions editor. File operations run
  as the mapped Linux user.
- Text editor with syntax highlighting and protection against overwriting changes made
  on disk, and a viewer for images, video, audio, PDFs and Markdown.
- System monitor with live CPU, memory, disk, network and load charts, and a task
  manager that sends signals and changes niceness within the user's own rights.
- `kage` command for status, a new setup link, password and two-factor resets, logs,
  updates and uninstalling.

[Unreleased]: https://github.com/KortzLab/kageos/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/KortzLab/kageos/compare/v0.1.3...v1.0.0
[0.1.3]: https://github.com/KortzLab/kageos/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/KortzLab/kageos/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/KortzLab/kageos/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/KortzLab/kageos/releases/tag/v0.1.0
