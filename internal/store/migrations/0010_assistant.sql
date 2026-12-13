-- The assistant's provider. One row; the API key is sealed.
CREATE TABLE assistant_settings (
    id       INTEGER PRIMARY KEY CHECK (id = 1),
    provider TEXT    NOT NULL, -- anthropic, openai or gemini
    base_url TEXT    NOT NULL, -- for OpenAI-compatible providers
    model    TEXT    NOT NULL,
    api_key  BLOB             -- sealed; empty for local providers
) STRICT;
