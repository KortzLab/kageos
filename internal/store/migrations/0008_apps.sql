-- Apps deployed from Git and run as systemd services.
CREATE TABLE apps (
    name           TEXT    PRIMARY KEY,
    repo           TEXT    NOT NULL,
    branch         TEXT    NOT NULL,
    runtime        TEXT    NOT NULL,
    build          TEXT    NOT NULL, -- shell command, run as run_user
    start          TEXT    NOT NULL, -- shell command, run as run_user
    port           INTEGER NOT NULL,
    run_user       TEXT    NOT NULL,
    env            BLOB    NOT NULL, -- sealed KEY=value lines
    token          BLOB,             -- sealed access token for a private repository
    webhook_secret BLOB    NOT NULL, -- sealed
    last_deploy_at INTEGER NOT NULL DEFAULT 0,
    last_commit    TEXT    NOT NULL DEFAULT '',
    last_error     TEXT    NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL
) STRICT;
