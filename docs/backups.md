# Backups

The **Backups** app backs up folders and databases with
[restic](https://restic.net), which encrypts, compresses and deduplicates
every snapshot. restic is installed from the distribution's packages; the
app offers to install it.

## Plans

A plan says what to back up, where to and when.

- **Folders**: absolute paths, one per line.
- **Databases**: if chosen, every MariaDB and PostgreSQL database is dumped
  first and the dumps are backed up with the folders.
- **Where**:
  - a folder on this server, for a second disk;
  - S3-compatible storage, such as Amazon S3, Backblaze B2, Wasabi or MinIO:
    the endpoint host, the bucket (optionally `bucket/prefix`) and an access
    key that can read and write it;
  - an SFTP server: its host, port, user and folder. The app shows a public
    SSH key to add to that user's `~/.ssh/authorized_keys`. The server's
    host key is trusted the first time and checked after that.
- **When**: every hour, day or week at a time in the server's time zone, or
  only by hand. A server that was off runs each missed plan once when it
  starts again.
- **Keeps**: how many daily, weekly and monthly snapshots to keep. The
  newest snapshot is always kept. Older ones are removed after each run.

A plan reads any file as root and can send it to another server, so
creating or changing one needs change access to Backups and to the
terminal. A plan's destination cannot change, as its snapshots and password
belong to it; make a new plan instead.

## The repository password

Each plan has its own repository password, made when the plan is added and
shown once. Keep it somewhere other than this server: with it, restic opens
the snapshots even if the server is lost. **Show password** shows it again
after you confirm who you are. S3 secret keys and passwords are stored
encrypted and passed to restic in its environment, never on its command
line.

## Restoring

Each plan lists its snapshots. **Restore** restores a whole snapshot, or one
path in it, into a new folder under `/var/lib/kageos-restore`. Nothing on
the server is overwritten: copy back what you need with the Files app.
Database dumps restore from the Databases app.

Without KageOS, restore with restic itself:

```sh
export RESTIC_REPOSITORY=/var/backups/kageos/restic   # or s3:https://..., sftp:user@host:/path
export RESTIC_PASSWORD='the plan password'
restic snapshots
restic restore latest --target /tmp/restore
```

Deleting a plan stops it; its snapshots stay where they are.
