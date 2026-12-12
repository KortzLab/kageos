# Installing KageOS

KageOS runs on a Linux server with systemd, on x86_64 or arm64:

- Ubuntu 22.04 or later
- Debian 12 or later
- Fedora, the two current releases
- Rocky Linux 9 or later and AlmaLinux 9 or later
- Arch Linux

The installer needs `curl`, `tar`, `sha256sum` and `ssh-keygen`, which most
servers have. Install it as root:

```sh
curl -fsSL https://github.com/KortzLab/kageos/releases/latest/download/install.sh | sudo sh
```

To read the script before running it, download it first:

```sh
curl -fsSLO https://github.com/KortzLab/kageos/releases/latest/download/install.sh
less install.sh
sudo sh install.sh
```

## What the installer does

It prints every command before running it. In order, it:

1. Checks the distribution, processor architecture and systemd, and stops
   before changing anything if one is not supported.
2. Downloads the release archive, `checksums.txt` and its signature.
3. Checks that `checksums.txt` is signed by the KageOS release key, whose
   public half is in the installer, and that the archive matches its
   checksum. A release that fails either check is not installed.
4. Installs `kaged` and `kage` to `/usr/local/bin`.
5. Creates `/etc/kageos/kageos.toml` (readable by root only) and the data
   directory `/var/lib/kageos`.
6. Opens the port in the server's firewall when ufw or firewalld is
   active, unless `--no-firewall` is given. A rule that already allows the
   port is left as it is.
7. Installs `/etc/systemd/system/kaged.service`, then enables and starts it.
8. Waits for the service to answer and prints the setup link.

The output is plain text when it is not a terminal or `NO_COLOR` is set.

The installer cannot reach a firewall outside the server. On cloud servers
the provider's firewall (security groups, VPC firewall rules) usually
blocks new ports by default; allow TCP 7443, or the port you chose,
there.

## Cloud servers behind NAT

Many cloud servers only have a private address, such as `10.x.x.x`, on
their network interface; the public address belongs to the provider's
NAT. The installer cannot see the public address without asking an
outside service, so it puts the private one in the setup link and says
so. Pass the public address or a domain instead:

```sh
curl -fsSL https://github.com/KortzLab/kageos/releases/latest/download/install.sh | sudo sh -s -- --host 203.0.113.10
```

or, after installing, `sudo kage setup-link -host 203.0.113.10`.

## Options

Options go after `sh -s --` when the script is piped:

```sh
curl -fsSL https://github.com/KortzLab/kageos/releases/latest/download/install.sh | sudo sh -s -- --port 8443
```

| Option | Effect |
|---|---|
| `--port N` | Listen on port N instead of 7443. New installs only. |
| `--host NAME` | Put this public address or domain in the setup link. |
| `--version vX.Y.Z` | Install that release instead of the latest. |
| `--no-firewall` | Leave ufw and firewalld alone. |
| `--update` | Replace the binaries and restart, keeping settings and data. |
| `--dry-run` | Download and check the release, print every step, change nothing. |

## After installing

Open the setup link the installer printed and follow
[First login](first-login.md). The link works once and expires after 24
hours. Run `sudo kage setup-link` for a new one.

## Updating

```sh
sudo kage update
```

This runs the latest installer with `--update`, which checks the release
the same way as a new install.

## Uninstalling

```sh
sudo kage uninstall
```

This removes the service, the binaries, the configuration and the data,
and leaves everything set up through KageOS in place. See
[The kage command](cli.md#uninstall) for the list.
