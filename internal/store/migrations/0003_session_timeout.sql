-- How long a session of the account may go without activity, in seconds.
-- Chosen at setup and in Settings; 15 minutes for accounts made before.
ALTER TABLE accounts ADD COLUMN session_idle_seconds INTEGER NOT NULL DEFAULT 900;
