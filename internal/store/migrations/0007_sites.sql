-- Websites KageOS serves through nginx.
CREATE TABLE sites (
    domain     TEXT    PRIMARY KEY,
    kind       TEXT    NOT NULL CHECK (kind IN ('proxy', 'static', 'php')),
    target     TEXT    NOT NULL, -- an upstream URL, or a folder for static and PHP sites
    tls        INTEGER NOT NULL DEFAULT 0, -- 1 once a certificate is issued
    tls_error  TEXT    NOT NULL DEFAULT '', -- why the last certificate request failed
    created_at INTEGER NOT NULL
) STRICT;
