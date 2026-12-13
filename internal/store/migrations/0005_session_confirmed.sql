-- When the session last confirmed the password and code again, for
-- destructive actions. 0 means never.
ALTER TABLE sessions ADD COLUMN confirmed_at INTEGER NOT NULL DEFAULT 0;
