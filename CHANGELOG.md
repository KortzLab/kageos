# Changelog

All notable changes to KageOS are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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

[Unreleased]: https://github.com/KortzLab/kageos/compare/v0.1.1...HEAD
[0.1.1]: https://github.com/KortzLab/kageos/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/KortzLab/kageos/releases/tag/v0.1.0
