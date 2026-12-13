-- Backup plans: what restic backs up, where to, and when.
CREATE TABLE backup_plans (
    name          TEXT    PRIMARY KEY,
    paths         TEXT    NOT NULL, -- JSON array of absolute paths
    databases     INTEGER NOT NULL, -- 1 to dump MariaDB and PostgreSQL first
    target        TEXT    NOT NULL, -- JSON target without its secret
    target_secret BLOB,             -- sealed S3 secret key
    password      BLOB    NOT NULL, -- sealed restic repository password
    schedule      TEXT    NOT NULL, -- manual, hourly, daily or weekly
    at_time       TEXT    NOT NULL, -- HH:MM, server time
    weekday       INTEGER NOT NULL, -- 0 is Sunday, for weekly plans
    keep_daily    INTEGER NOT NULL,
    keep_weekly   INTEGER NOT NULL,
    keep_monthly  INTEGER NOT NULL,
    last_run_at   INTEGER NOT NULL DEFAULT 0,
    last_snapshot TEXT    NOT NULL DEFAULT '',
    last_error    TEXT    NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL
) STRICT;
