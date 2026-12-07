-- Tabs: a melody as note names for any instrument, with chords above it.
CREATE TABLE tabs (
    id          TEXT    PRIMARY KEY, -- a UUID (kept from the old MySQL app)
    title       TEXT    NOT NULL CHECK (title <> ''),
    -- Space-separated: "E3", "A3+C4" (together), "-" (a pause), "|" (new line).
    progression TEXT    NOT NULL,
    -- JSON object: position in the progression -> chord name, {"0":"Am"}.
    chords      TEXT    NOT NULL DEFAULT '{}',
    created_at  INTEGER NOT NULL, -- Unix seconds
    updated_at  INTEGER NOT NULL
) STRICT;

-- Logged-in editors.
CREATE TABLE sessions (
    token_hash TEXT    PRIMARY KEY, -- SHA-256 of the cookie value
    expires_at INTEGER NOT NULL
) STRICT;
