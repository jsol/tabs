-- Tabs ------------------------------------------------------------------------

-- name: ListTitles :many
SELECT id, title FROM tabs ORDER BY title COLLATE NOCASE, id;

-- name: ListTabs :many
SELECT * FROM tabs ORDER BY title COLLATE NOCASE, id;

-- name: GetTab :one
SELECT * FROM tabs WHERE id = ?;

-- name: CreateTab :exec
INSERT INTO tabs (id, title, progression, chords, created_at, updated_at)
VALUES (@id, @title, @progression, @chords, @now, @now);

-- name: UpdateTab :execrows
UPDATE tabs SET title = @title, progression = @progression, chords = @chords, updated_at = @now
WHERE id = @id;

-- name: UpsertTab :exec
INSERT INTO tabs (id, title, progression, chords, created_at, updated_at)
VALUES (@id, @title, @progression, @chords, @now, @now)
ON CONFLICT (id) DO UPDATE SET
    title = excluded.title, progression = excluded.progression,
    chords = excluded.chords, updated_at = excluded.updated_at;

-- name: DeleteTab :execrows
DELETE FROM tabs WHERE id = ?;

-- Sessions --------------------------------------------------------------------

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, expires_at) VALUES (@token_hash, @expires_at);

-- name: SessionValid :one
SELECT COUNT(*) FROM sessions WHERE token_hash = @token_hash AND expires_at > @now;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = ?;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE expires_at <= ?;
