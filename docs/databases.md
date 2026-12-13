# Databases

The **Databases** app installs database servers and manages MariaDB and
PostgreSQL: databases, users, queries, dumps and restores.

| Server | Installed from | Managed here |
|---|---|---|
| MariaDB (also for MySQL apps) | The distribution's packages | Databases, users, queries, dumps |
| PostgreSQL | The distribution's packages | Databases, users, queries, dumps |
| Redis | The distribution's packages (Valkey on Fedora and Arch) | Installing and status |
| MongoDB | MongoDB's official repository, with its signing key | Installing and status |

MongoDB publishes packages for Debian, Ubuntu, Rocky Linux and AlmaLinux
only. Elsewhere, run it as a Docker app instead.

Installing runs as a job you can follow in the Jobs app. Where the
distribution leaves it to the administrator, as Fedora and Arch do for
PostgreSQL, KageOS creates the data directory and starts the service.

## Databases and users

Names use letters, digits and underscores. The servers' own databases and
accounts, such as `mysql`, `postgres` and `root`, are not shown and cannot
be changed here.

A new user gets a strong password, shown once, and connects from this
server only. In MariaDB it gets all rights on the databases chosen; in
PostgreSQL it owns them. Deleting a PostgreSQL user passes the databases it
owned to `postgres`.

## Queries

The Query tab runs one statement against a database and shows up to 1,000
rows.

- **Read only** is the default. The statement runs as `kageos_reader`, an
  account that can only read: in MariaDB, the chosen database only; in
  PostgreSQL, inside a read-only transaction. It cannot contain a semicolon
  before its end. Accounts with read access to Databases can run these.
- **Changing data** runs as the server's administrator, which can also
  reach the system (PostgreSQL's `COPY ... TO PROGRAM` runs commands). It
  needs change access to Databases and to the terminal, and you confirm who
  you are first.

Client commands that start with a backslash, such as `\!`, are refused.
Every query is recorded in the audit log.

## Dumps and restores

**Dump** writes a compressed SQL dump to `/var/backups/kageos`, readable by
root only and kept if KageOS is uninstalled. From the Dumps tab you can
download a dump or restore it, which replaces the database it came from.
Only accounts that may change databases see dumps, as they hold all of a
database's data.
