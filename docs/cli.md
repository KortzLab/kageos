# The kage command

`kage` is installed next to `kaged` in `/usr/local/bin`. It is for checking
on KageOS and for recovery when the web interface cannot be used. Commands
that change accounts or the installation need root.

```sh
kage status                 # is the service running and answering?
sudo kage setup-link        # a new link to create the first account
sudo kage reset-password admin
sudo kage reset-2fa admin
sudo kage accounts          # list panel accounts
sudo kage set-linux-user admin root
sudo kage set-role bob viewer
kage logs                   # follow the log; extra arguments go to journalctl
sudo kage update            # install the latest release
sudo kage uninstall
```

Every command reads `/etc/kageos/kageos.toml`; pass `-config <path>` before
the command to use another file.

## Locked out

`reset-password` asks for the new password twice when run in a terminal,
or reads one line from standard input otherwise. It also lifts a lockout
after failed sign-ins.

`reset-2fa` is for a lost authenticator. It prints a new key, a link to add
it to an authenticator app, and ten new recovery codes. The old key and
codes stop working.

Both end every session of the account, so anyone signed in with the old
details is signed out.

## Setup link

`kaged` prints a setup link to its log when it starts and no account exists
yet. The link works once and expires after 24 hours. `setup-link` makes a
new one, which replaces the old one. The address in the link is the
server's public IPv4 address, else its public IPv6 address. When the
server only has private addresses, as cloud servers behind NAT do, the
link uses a private one and `kage` prints a note. Use `-host` to put the
public address or a domain name in the link.

## Update

`update` downloads the installer of the latest release and runs it with
`--update`. The installer checks the release before replacing the binaries,
keeps the configuration and data, and restarts the service.

## Uninstall

`uninstall` lists what it will remove and asks you to type `uninstall`.
`-yes` skips the question. It removes:

- the `kaged` service and `/etc/systemd/system/kaged.service`
- `/usr/local/bin/kaged` and `/usr/local/bin/kage`
- the configuration in `/etc/kageos`
- the data directory, `/var/lib/kageos` unless configured otherwise,
  including every panel account
- the ufw or firewalld rule for the port, if the installer added it; a
  rule that was there before stays

Everything set up through KageOS stays: websites and their nginx files,
certificates (which stop renewing), containers,
installed packages, Linux users and their files.
