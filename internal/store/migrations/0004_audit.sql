-- Every state-changing action, newest last. Entries outlive the accounts
-- they name, so there is no foreign key.
CREATE TABLE audit (
    id         INTEGER PRIMARY KEY,
    at         INTEGER NOT NULL, -- Unix milliseconds
    account_id INTEGER,          -- NULL when no account acted, as in a failed sign-in
    actor      TEXT    NOT NULL, -- username, or what was typed for a failed sign-in
    ip         TEXT    NOT NULL, -- empty for the command line
    module     TEXT    NOT NULL,
    action     TEXT    NOT NULL,
    target     TEXT    NOT NULL,
    result     TEXT    NOT NULL CHECK (result IN ('ok', 'failed', 'denied')),
    detail     TEXT    NOT NULL, -- a short reason on failure; never a secret
    via        TEXT    NOT NULL  -- empty, "cli" or, later, "assistant"
) STRICT;

CREATE INDEX audit_module ON audit (module, id);
CREATE INDEX audit_account ON audit (account_id, id);

-- Append-only from the application's point of view.
CREATE TRIGGER audit_no_update BEFORE UPDATE ON audit
BEGIN
    SELECT RAISE(ABORT, 'the audit log is append-only');
END;

CREATE TRIGGER audit_no_delete BEFORE DELETE ON audit
BEGIN
    SELECT RAISE(ABORT, 'the audit log is append-only');
END;
