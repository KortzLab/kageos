-- Times are Unix seconds.

CREATE TABLE accounts (
    id             INTEGER PRIMARY KEY,
    username       TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    password_hash  TEXT    NOT NULL,
    linux_user     TEXT    NOT NULL,
    role           TEXT    NOT NULL,
    totp_secret    BLOB    NOT NULL, -- sealed with the secrets key
    totp_last_step INTEGER NOT NULL DEFAULT 0,
    failed_logins  INTEGER NOT NULL DEFAULT 0,
    locked_until   INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL
) STRICT;

CREATE TABLE recovery_codes (
    account_id INTEGER NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    code_hash  BLOB    NOT NULL,
    used_at    INTEGER,
    PRIMARY KEY (account_id, code_hash)
) STRICT;

CREATE TABLE sessions (
    id           TEXT    PRIMARY KEY, -- public, shown in the session list
    token_hash   BLOB    NOT NULL UNIQUE, -- SHA-256 of the cookie value
    account_id   INTEGER NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    created_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    ip           TEXT    NOT NULL,
    user_agent   TEXT    NOT NULL
) STRICT;

CREATE INDEX sessions_account_id ON sessions (account_id);

-- At most one setup token exists, until the first account is created.
CREATE TABLE setup_token (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    token_hash  BLOB    NOT NULL,
    expires_at  INTEGER NOT NULL,
    totp_secret BLOB -- sealed; set once the wizard reaches the authenticator step
) STRICT;
