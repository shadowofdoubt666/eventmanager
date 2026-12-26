package db

import "fmt"

type migration struct {
	version int
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		sql: `
CREATE TABLE IF NOT EXISTS users (
	id            TEXT PRIMARY KEY,
	google_sub    TEXT NOT NULL UNIQUE,
	email         TEXT NOT NULL,
	name          TEXT NOT NULL DEFAULT '',
	avatar_url    TEXT NOT NULL DEFAULT '',
	timezone      TEXT NOT NULL DEFAULT 'UTC',
	created_at    INTEGER NOT NULL,
	last_login_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
	id_hash       TEXT PRIMARY KEY,
	user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	csrf_token    TEXT NOT NULL,
	user_agent    TEXT NOT NULL DEFAULT '',
	created_at    INTEGER NOT NULL,
	expires_at    INTEGER NOT NULL,
	last_seen_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS events (
	id                  TEXT PRIMARY KEY,
	user_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	title               TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 140),
	starts_at           INTEGER NOT NULL,
	reminder_offset_min INTEGER CHECK (reminder_offset_min IS NULL OR reminder_offset_min IN (0, 15, 60, 1440)),
	reminder_at         INTEGER,
	reminder_sent_at    INTEGER,
	created_at          INTEGER NOT NULL,
	updated_at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_events_user_starts ON events(user_id, starts_at);
CREATE INDEX IF NOT EXISTS idx_events_reminder_due ON events(reminder_at)
	WHERE reminder_at IS NOT NULL AND reminder_sent_at IS NULL;

CREATE TABLE IF NOT EXISTS push_subscriptions (
	id           TEXT PRIMARY KEY,
	user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	endpoint     TEXT NOT NULL UNIQUE,
	p256dh       TEXT NOT NULL,
	auth         TEXT NOT NULL,
	user_agent   TEXT NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	last_used_at INTEGER,
	fail_count   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_push_user ON push_subscriptions(user_id);
`,
	},
	{
		version: 2,
		sql: `
ALTER TABLE events ADD COLUMN recurrence TEXT NOT NULL DEFAULT 'none'
	CHECK (recurrence IN ('none', 'daily', 'weekly', 'monthly', 'yearly'));
CREATE INDEX IF NOT EXISTS idx_events_recurrence_starts ON events(recurrence, starts_at)
	WHERE recurrence != 'none';
`,
	},
	{
		version: 3,
		sql: `
CREATE TABLE events_new (
	id                  TEXT PRIMARY KEY,
	user_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	title               TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 140),
	starts_at           INTEGER NOT NULL,
	reminder_offset_min INTEGER CHECK (reminder_offset_min IS NULL OR reminder_offset_min IN (0, 15, 60, 1440, 43200)),
	reminder_at         INTEGER,
	reminder_sent_at    INTEGER,
	created_at          INTEGER NOT NULL,
	updated_at          INTEGER NOT NULL,
	recurrence          TEXT NOT NULL DEFAULT 'none' CHECK (recurrence IN ('none', 'daily', 'weekly', 'monthly', 'yearly'))
);
INSERT INTO events_new (id, user_id, title, starts_at, reminder_offset_min, reminder_at, reminder_sent_at, created_at, updated_at, recurrence)
SELECT id, user_id, title, starts_at, reminder_offset_min, reminder_at, reminder_sent_at, created_at, updated_at, recurrence
FROM events;
DROP TABLE events;
ALTER TABLE events_new RENAME TO events;
CREATE INDEX IF NOT EXISTS idx_events_user_starts ON events(user_id, starts_at);
CREATE INDEX IF NOT EXISTS idx_events_reminder_due ON events(reminder_at)
	WHERE reminder_at IS NOT NULL AND reminder_sent_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_events_recurrence_starts ON events(recurrence, starts_at)
	WHERE recurrence != 'none';
`,
	},
}

func (s *Store) migrate() error {
	if _, err := s.writer.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			applied_at INTEGER NOT NULL
		);
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	for _, m := range migrations {
		var exists int
		err := s.writer.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, m.version).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check migration %d: %w", m.version, err)
		}
		if exists > 0 {
			continue
		}

		tx, err := s.writer.Begin()
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", m.version, err)
		}
		if _, err := tx.Exec(m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("exec migration %d: %w", m.version, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, unixepoch())`, m.version); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", m.version, err)
		}
	}
	return nil
}
