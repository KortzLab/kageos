-- Per-account changes to the role's permissions. A module without a row
-- has the role's level.
CREATE TABLE account_permissions (
    account_id INTEGER NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    module     TEXT    NOT NULL,
    level      TEXT    NOT NULL CHECK (level IN ('none', 'read', 'write')),
    PRIMARY KEY (account_id, module)
) STRICT;

-- A disabled account cannot sign in; its history stays.
ALTER TABLE accounts ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;

-- Invitations to create an account: the invited person opens the link,
-- sets a password and an authenticator, and the account exists from then.
CREATE TABLE invitations (
    id          INTEGER PRIMARY KEY,
    token_hash  BLOB    NOT NULL UNIQUE,
    username    TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    linux_user  TEXT    NOT NULL,
    role        TEXT    NOT NULL,
    permissions TEXT    NOT NULL, -- JSON of per-module changes
    created_by  INTEGER NOT NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    totp_secret BLOB -- sealed; set once the invited person reaches the authenticator step
) STRICT;
