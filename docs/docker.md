# Docker

The **Docker** app manages the server's Docker Engine: containers, images,
volumes and networks.

## Installing Docker

If Docker is not installed, the app offers to install it. KageOS installs
Docker Engine, its CLI, containerd and the Buildx and Compose plugins from
Docker's official package repository, as Docker documents, on Debian,
Ubuntu, Fedora, Rocky Linux and AlmaLinux; on Arch it uses the Arch
packages. It adds the repository and its signing key, then enables and
starts the `docker` service. Installing needs change access to Packages and
Docker, and a confirmation of your password and code. The progress shows in
the Jobs app.

## Containers

The list shows every container with its image, state, published ports and
the Compose project it belongs to. Selecting one shows its recent output and
its CPU, memory and network use, refreshed every few seconds.

- **Start**, **Restart**: run as jobs.
- **Stop**, **Remove**: ask first, then need your password and code;
  removing deletes the container and its anonymous volumes, never named
  volumes.
- **Shell**: opens a Terminal window inside the container, with `bash` if
  it has one, otherwise `sh`. It runs as your account's Linux user, which
  needs to be root or in the `docker` group.

## Images, volumes and networks

Pull an image by name, such as `nginx:1.27`; the download shows in the
Jobs app. Removing an image, a volume or a network, and removing unused
images, asks for your password and code. Removing a volume deletes its data
for good. Docker's built-in networks cannot be removed.

## Permissions

Viewers can see containers, their output and use, images, volumes and
networks. Changing anything needs change access to Docker.

## Apps

The **Apps** tab lists ready-made apps from the KageOS app catalogue:
WordPress, Nextcloud, Gitea, n8n, Uptime Kuma, PostgreSQL and Redis.
Choosing one shows its settings and the exact Compose file that will run.
Passwords and keys left empty are generated on the server and kept in the
project's `.env` file, readable by root only. Installing saves the app as a
project and starts it; the progress shows in the Jobs app.

The catalogue is read from
`https://raw.githubusercontent.com/KortzLab/kageos-catalogue/main`. To use a
mirror or your own, set `[catalogue] url` in `/etc/kageos/kageos.toml` or
`KAGEOS_CATALOGUE_URL`.

## Projects

The **Projects** tab lists Compose projects: the ones KageOS keeps, in
`/var/lib/kageos/compose/<name>`, which you can edit, and others Docker
runs, which are only shown. Saving checks the file with the Compose parser
and refuses it with the parser's message if it is not valid. It also
points out settings that give a container the server: privileged mode,
the host's network or processes, and mounts of system folders or the
Docker socket. These are allowed, since some tools need them, but worth a
second look.

- **Start** runs `docker compose up` and waits until the services are
  running or healthy.
- **Stop** runs `docker compose down`; volumes and files stay.
- **Update images** pulls newer images; **Start** then uses them.
- **Delete** stops the project and removes its files. Named volumes, which
  hold its data, stay until you remove them in the Volumes tab.
