package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

var (
	ErrNotFound            = errors.New("not found")
	ErrRegistrationClosed  = errors.New("registrations are currently closed")
	ErrUserLimitReached    = errors.New("maximum user capacity reached")
	ErrEventQuotaExceeded  = errors.New("event quota exceeded")
	ErrPushQuotaExceeded   = errors.New("push subscription quota exceeded")
)

type User struct {
	ID          string `json:"id"`
	GoogleSub   string `json:"-"`
	Email       string `json:"email"`
	Name        string `json:"name"`
	AvatarURL   string `json:"avatar_url"`
	Timezone    string `json:"timezone"`
	CreatedAt   int64  `json:"created_at"`
	LastLoginAt int64  `json:"last_login_at"`
}

type Session struct {
	IDHash     string
	UserID     string
	CSRFToken  string
	UserAgent  string
	CreatedAt  int64
	ExpiresAt  int64
	LastSeenAt int64
}

const (
	RecurrenceNone    = "none"
	RecurrenceDaily   = "daily"
	RecurrenceWeekly  = "weekly"
	RecurrenceMonthly = "monthly"
	RecurrenceYearly  = "yearly"
)

func ValidRecurrence(r string) bool {
	switch r {
	case RecurrenceNone, RecurrenceDaily, RecurrenceWeekly, RecurrenceMonthly, RecurrenceYearly:
		return true
	default:
		return false
	}
}

type Event struct {
	ID                string `json:"id"`
	UserID            string `json:"-"`
	Title             string `json:"title"`
	StartsAt          int64  `json:"starts_at"`
	ReminderOffsetMin *int   `json:"reminder_offset_min"`
	ReminderAt        *int64 `json:"reminder_at,omitempty"`
	ReminderSentAt    *int64 `json:"-"`
	Recurrence        string `json:"recurrence"`
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
}

type PushSubscription struct {
	ID         string
	UserID     string
	Endpoint   string
	P256dh     string
	Auth       string
	UserAgent  string
	CreatedAt  int64
	LastUsedAt *int64
	FailCount  int
}

type DueReminder struct {
	Event         Event
	Timezone      string
	Subscriptions []PushSubscription
}

type UserQuotas struct {
	EventsCount int `json:"events_count"`
	PushCount   int `json:"push_count"`
}

func RandomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func HashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func computeReminderAt(startsAt int64, offsetMin *int) *int64 {
	if offsetMin == nil {
		return nil
	}
	v := startsAt - int64(*offsetMin)*60
	return &v
}

// UpsertGoogleUser logs in an existing user by immutable google_sub or registers a new one
// subject to allowRegistration / isAdmin and maxTotalUsers.
func (s *Store) UpsertGoogleUser(
	ctx context.Context,
	googleSub, email, name, avatarURL string,
	allowRegistration, isAdmin bool,
	maxTotalUsers int,
) (*User, error) {
	now := time.Now().Unix()

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var u User
	err = tx.QueryRowContext(ctx, `
		SELECT id, google_sub, email, name, avatar_url, timezone, created_at, last_login_at
		FROM users WHERE google_sub = ?
	`, googleSub).Scan(&u.ID, &u.GoogleSub, &u.Email, &u.Name, &u.AvatarURL, &u.Timezone, &u.CreatedAt, &u.LastLoginAt)

	if err == nil {
		_, err = tx.ExecContext(ctx, `
			UPDATE users SET email = ?, name = ?, avatar_url = ?, last_login_at = ?
			WHERE id = ?
		`, email, name, avatarURL, now, u.ID)
		if err != nil {
			return nil, err
		}
		u.Email = email
		u.Name = name
		u.AvatarURL = avatarURL
		u.LastLoginAt = now
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &u, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	if !allowRegistration && !isAdmin {
		return nil, ErrRegistrationClosed
	}

	var total int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&total); err != nil {
		return nil, err
	}
	if total >= maxTotalUsers && !isAdmin {
		return nil, ErrUserLimitReached
	}

	id, err := RandomHex(16)
	if err != nil {
		return nil, err
	}
	u = User{
		ID:          id,
		GoogleSub:   googleSub,
		Email:       email,
		Name:        name,
		AvatarURL:   avatarURL,
		Timezone:    "UTC",
		CreatedAt:   now,
		LastLoginAt: now,
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO users (id, google_sub, email, name, avatar_url, timezone, created_at, last_login_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, u.ID, u.GoogleSub, u.Email, u.Name, u.AvatarURL, u.Timezone, u.CreatedAt, u.LastLoginAt)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	var u User
	err := s.reader.QueryRowContext(ctx, `
		SELECT id, google_sub, email, name, avatar_url, timezone, created_at, last_login_at
		FROM users WHERE lower(email) = lower(?) LIMIT 1
	`, email).Scan(&u.ID, &u.GoogleSub, &u.Email, &u.Name, &u.AvatarURL, &u.Timezone, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) UpdateUserTimezone(ctx context.Context, userID, tz string) error {
	res, err := s.writer.ExecContext(ctx, `UPDATE users SET timezone = ? WHERE id = ?`, tz, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	res, err := s.writer.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateSession(ctx context.Context, userID, userAgent string, ttl time.Duration, maxPerUser int) (rawToken string, sess *Session, err error) {
	rawToken, err = RandomHex(32)
	if err != nil {
		return "", nil, err
	}
	csrfToken, err := RandomHex(32)
	if err != nil {
		return "", nil, err
	}

	now := time.Now().Unix()
	exp := now + int64(ttl.Seconds())
	idHash := HashSessionToken(rawToken)

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now)
	if err != nil {
		return "", nil, err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO sessions (id_hash, user_id, csrf_token, user_agent, created_at, expires_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, idHash, userID, csrfToken, truncateStr(userAgent, 256), now, exp, now)
	if err != nil {
		return "", nil, err
	}

	// Evict oldest sessions beyond per-user cap.
	if maxPerUser > 0 {
		_, err = tx.ExecContext(ctx, `
			DELETE FROM sessions
			WHERE user_id = ? AND id_hash NOT IN (
				SELECT id_hash FROM sessions WHERE user_id = ? ORDER BY last_seen_at DESC LIMIT ?
			)
		`, userID, userID, maxPerUser)
		if err != nil {
			return "", nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return "", nil, err
	}

	return rawToken, &Session{
		IDHash:     idHash,
		UserID:     userID,
		CSRFToken:  csrfToken,
		UserAgent:  userAgent,
		CreatedAt:  now,
		ExpiresAt:  exp,
		LastSeenAt: now,
	}, nil
}

func (s *Store) GetSessionWithUser(ctx context.Context, rawToken string) (*Session, *User, error) {
	if rawToken == "" {
		return nil, nil, ErrNotFound
	}
	idHash := HashSessionToken(rawToken)
	now := time.Now().Unix()

	var sess Session
	var u User
	err := s.reader.QueryRowContext(ctx, `
		SELECT
			s.id_hash, s.user_id, s.csrf_token, s.user_agent, s.created_at, s.expires_at, s.last_seen_at,
			u.id, u.google_sub, u.email, u.name, u.avatar_url, u.timezone, u.created_at, u.last_login_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.id_hash = ? AND s.expires_at > ?
	`, idHash, now).Scan(
		&sess.IDHash, &sess.UserID, &sess.CSRFToken, &sess.UserAgent, &sess.CreatedAt, &sess.ExpiresAt, &sess.LastSeenAt,
		&u.ID, &u.GoogleSub, &u.Email, &u.Name, &u.AvatarURL, &u.Timezone, &u.CreatedAt, &u.LastLoginAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	return &sess, &u, nil
}

func (s *Store) TouchSession(ctx context.Context, idHash string) {
	now := time.Now().Unix()
	_, _ = s.writer.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id_hash = ?`, now, idHash)
}

func (s *Store) DeleteSession(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	_, err := s.writer.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, HashSessionToken(rawToken))
	return err
}

func (s *Store) DeleteAllUserSessions(ctx context.Context, userID string) error {
	_, err := s.writer.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

func (s *Store) PruneExpiredSessions(ctx context.Context) error {
	_, err := s.writer.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, time.Now().Unix())
	return err
}

func (s *Store) CountUserResources(ctx context.Context, userID string) (UserQuotas, error) {
	var q UserQuotas
	err := s.reader.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(1) FROM events WHERE user_id = ?),
			(SELECT COUNT(1) FROM push_subscriptions WHERE user_id = ?)
	`, userID, userID).Scan(&q.EventsCount, &q.PushCount)
	return q, err
}

func (s *Store) ListEvents(ctx context.Context, userID string) ([]Event, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT id, user_id, title, starts_at, reminder_offset_min, reminder_at, reminder_sent_at, recurrence, created_at, updated_at
		FROM events
		WHERE user_id = ?
		ORDER BY starts_at ASC, created_at ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Event, 0, 32)
	for rows.Next() {
		var ev Event
		if err := rows.Scan(
			&ev.ID, &ev.UserID, &ev.Title, &ev.StartsAt,
			&ev.ReminderOffsetMin, &ev.ReminderAt, &ev.ReminderSentAt,
			&ev.Recurrence, &ev.CreatedAt, &ev.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) CreateEvent(ctx context.Context, userID, title string, startsAt int64, reminderOffset *int, recurrence string, maxEvents int) (*Event, error) {
	if recurrence == "" {
		recurrence = RecurrenceNone
	}
	id, err := RandomHex(16)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	remAt := computeReminderAt(startsAt, reminderOffset)

	// If the computed reminder time is already in the past, do not trigger a stale immediate alert
	// unless it's within 60 seconds of now (e.g. user selected "At time" for the current minute).
	var sentAt *int64
	if remAt != nil && *remAt < now-60 {
		skipped := int64(-1)
		sentAt = &skipped
	}

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var cnt int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM events WHERE user_id = ?`, userID).Scan(&cnt); err != nil {
		return nil, err
	}
	if cnt >= maxEvents {
		return nil, ErrEventQuotaExceeded
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO events (id, user_id, title, starts_at, reminder_offset_min, reminder_at, reminder_sent_at, recurrence, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, userID, title, startsAt, reminderOffset, remAt, sentAt, recurrence, now, now)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &Event{
		ID:                id,
		UserID:            userID,
		Title:             title,
		StartsAt:          startsAt,
		ReminderOffsetMin: reminderOffset,
		ReminderAt:        remAt,
		ReminderSentAt:    sentAt,
		Recurrence:        recurrence,
		CreatedAt:         now,
		UpdatedAt:         now,
	}, nil
}

func (s *Store) UpdateEvent(ctx context.Context, userID, eventID, title string, startsAt int64, reminderOffset *int, recurrence string) (*Event, error) {
	if recurrence == "" {
		recurrence = RecurrenceNone
	}
	now := time.Now().Unix()

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var existing Event
	err = tx.QueryRowContext(ctx, `
		SELECT id, user_id, title, starts_at, reminder_offset_min, reminder_at, reminder_sent_at, recurrence, created_at, updated_at
		FROM events
		WHERE id = ? AND user_id = ?
	`, eventID, userID).Scan(
		&existing.ID, &existing.UserID, &existing.Title, &existing.StartsAt,
		&existing.ReminderOffsetMin, &existing.ReminderAt, &existing.ReminderSentAt,
		&existing.Recurrence, &existing.CreatedAt, &existing.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	remAt := computeReminderAt(startsAt, reminderOffset)
	sentAt := existing.ReminderSentAt

	scheduleChanged := existing.StartsAt != startsAt || !equalIntPtr(existing.ReminderOffsetMin, reminderOffset)
	if scheduleChanged {
		if remAt == nil {
			sentAt = nil
		} else if *remAt >= now-60 {
			sentAt = nil
		} else {
			skipped := int64(-1)
			sentAt = &skipped
		}
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE events
		SET title = ?, starts_at = ?, reminder_offset_min = ?, reminder_at = ?, reminder_sent_at = ?, recurrence = ?, updated_at = ?
		WHERE id = ? AND user_id = ?
	`, title, startsAt, reminderOffset, remAt, sentAt, recurrence, now, eventID, userID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	existing.Title = title
	existing.StartsAt = startsAt
	existing.ReminderOffsetMin = reminderOffset
	existing.ReminderAt = remAt
	existing.ReminderSentAt = sentAt
	existing.Recurrence = recurrence
	existing.UpdatedAt = now
	return &existing, nil
}

func (s *Store) DeleteEvent(ctx context.Context, userID, eventID string) error {
	res, err := s.writer.ExecContext(ctx, `DELETE FROM events WHERE id = ? AND user_id = ?`, eventID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeletePastEvents(ctx context.Context, userID string, nowUnix int64) (int64, error) {
	res, err := s.writer.ExecContext(ctx, `DELETE FROM events WHERE user_id = ? AND recurrence = 'none' AND starts_at < ?`, userID, nowUnix)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func nextOccurrenceUnix(startsAt int64, recurrence, tzName string) (int64, bool) {
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.UTC
	}
	t := time.Unix(startsAt, 0).In(loc)
	switch recurrence {
	case RecurrenceDaily:
		return t.AddDate(0, 0, 1).Unix(), true
	case RecurrenceWeekly:
		return t.AddDate(0, 0, 7).Unix(), true
	case RecurrenceMonthly:
		year, month, day := t.Date()
		nextMonth := month + 1
		nextYear := year
		if nextMonth > time.December {
			nextMonth = time.January
			nextYear++
		}
		if maxDay := daysInMonth(nextYear, nextMonth); day > maxDay {
			day = maxDay
		}
		return time.Date(nextYear, nextMonth, day, t.Hour(), t.Minute(), t.Second(), 0, loc).Unix(), true
	case RecurrenceYearly:
		year, month, day := t.Date()
		nextYear := year + 1
		if maxDay := daysInMonth(nextYear, month); day > maxDay {
			day = maxDay
		}
		return time.Date(nextYear, month, day, t.Hour(), t.Minute(), t.Second(), 0, loc).Unix(), true
	default:
		return startsAt, false
	}
}

// AdvanceDueRecurringEvents rolls forward any recurring events whose starts_at is in the past.
func (s *Store) AdvanceDueRecurringEvents(ctx context.Context, nowUnix int64) (int, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
		SELECT e.id, e.starts_at, e.reminder_offset_min, e.recurrence, u.timezone
		FROM events e
		JOIN users u ON u.id = e.user_id
		WHERE e.recurrence != 'none' AND e.starts_at < ?
	`, nowUnix)
	if err != nil {
		return 0, err
	}

	type recurringRow struct {
		id         string
		startsAt   int64
		offsetMin  *int
		recurrence string
		timezone   string
	}
	var items []recurringRow
	for rows.Next() {
		var r recurringRow
		if err := rows.Scan(&r.id, &r.startsAt, &r.offsetMin, &r.recurrence, &r.timezone); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, r)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}

	updated := 0
	for _, it := range items {
		nextStarts := it.startsAt
		for i := 0; i < 1200 && nextStarts < nowUnix; i++ {
			cand, ok := nextOccurrenceUnix(nextStarts, it.recurrence, it.timezone)
			if !ok || cand <= nextStarts {
				break
			}
			nextStarts = cand
		}
		if nextStarts <= it.startsAt {
			continue
		}
		remAt := computeReminderAt(nextStarts, it.offsetMin)
		var sentAt *int64
		if remAt != nil && *remAt < nowUnix-60 {
			skipped := int64(-1)
			sentAt = &skipped
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE events
			SET starts_at = ?, reminder_at = ?, reminder_sent_at = ?, updated_at = ?
			WHERE id = ?
		`, nextStarts, remAt, sentAt, nowUnix, it.id); err != nil {
			return 0, err
		}
		updated++
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}

func (s *Store) UpsertPushSubscription(ctx context.Context, userID, endpoint, p256dh, auth, userAgent string, maxPerUser int) (*PushSubscription, error) {
	now := time.Now().Unix()

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var existingID, existingUserID string
	err = tx.QueryRowContext(ctx, `SELECT id, user_id FROM push_subscriptions WHERE endpoint = ?`, endpoint).Scan(&existingID, &existingUserID)
	if err == nil {
		if existingUserID != userID {
			var cnt int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM push_subscriptions WHERE user_id = ?`, userID).Scan(&cnt); err != nil {
				return nil, err
			}
			if cnt >= maxPerUser {
				return nil, ErrPushQuotaExceeded
			}
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE push_subscriptions
			SET user_id = ?, p256dh = ?, auth = ?, user_agent = ?, fail_count = 0
			WHERE id = ?
		`, userID, p256dh, auth, truncateStr(userAgent, 256), existingID)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &PushSubscription{
			ID:        existingID,
			UserID:    userID,
			Endpoint:  endpoint,
			P256dh:    p256dh,
			Auth:      auth,
			UserAgent: userAgent,
		}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	var cnt int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM push_subscriptions WHERE user_id = ?`, userID).Scan(&cnt); err != nil {
		return nil, err
	}
	if cnt >= maxPerUser {
		return nil, ErrPushQuotaExceeded
	}

	id, err := RandomHex(16)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO push_subscriptions (id, user_id, endpoint, p256dh, auth, user_agent, created_at, fail_count)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0)
	`, id, userID, endpoint, p256dh, auth, truncateStr(userAgent, 256), now)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &PushSubscription{
		ID:        id,
		UserID:    userID,
		Endpoint:  endpoint,
		P256dh:    p256dh,
		Auth:      auth,
		UserAgent: userAgent,
		CreatedAt: now,
	}, nil
}

func (s *Store) DeletePushSubscription(ctx context.Context, userID, endpoint string) error {
	_, err := s.writer.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE user_id = ? AND endpoint = ?`, userID, endpoint)
	return err
}

func (s *Store) ListUserPushSubscriptions(ctx context.Context, userID string) ([]PushSubscription, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT id, user_id, endpoint, p256dh, auth, user_agent, created_at, last_used_at, fail_count
		FROM push_subscriptions
		WHERE user_id = ?
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var subs []PushSubscription
	for rows.Next() {
		var sub PushSubscription
		if err := rows.Scan(
			&sub.ID, &sub.UserID, &sub.Endpoint, &sub.P256dh, &sub.Auth,
			&sub.UserAgent, &sub.CreatedAt, &sub.LastUsedAt, &sub.FailCount,
		); err != nil {
			return nil, err
		}
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}

// ClaimDueReminders atomically skips stale reminders older than staleCutoffUnix and claims
// up to batchLimit due reminders so duplicate notifications are never dispatched.
func (s *Store) ClaimDueReminders(ctx context.Context, nowUnix, staleCutoffUnix int64, batchLimit int) ([]DueReminder, error) {
	if batchLimit <= 0 {
		batchLimit = 50
	}

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Skip stale reminders (e.g. after prolonged downtime) so users aren't spammed hours late.
	if _, err := tx.ExecContext(ctx, `
		UPDATE events
		SET reminder_sent_at = -1
		WHERE reminder_at IS NOT NULL AND reminder_sent_at IS NULL AND reminder_at < ?
	`, staleCutoffUnix); err != nil {
		return nil, err
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT e.id, e.user_id, e.title, e.starts_at, e.reminder_offset_min, e.reminder_at, e.created_at, e.updated_at, u.timezone
		FROM events e
		JOIN users u ON u.id = e.user_id
		WHERE e.reminder_at IS NOT NULL AND e.reminder_sent_at IS NULL AND e.reminder_at <= ?
		ORDER BY e.reminder_at ASC
		LIMIT ?
	`, nowUnix, batchLimit)
	if err != nil {
		return nil, err
	}

	var due []DueReminder
	for rows.Next() {
		var d DueReminder
		if err := rows.Scan(
			&d.Event.ID, &d.Event.UserID, &d.Event.Title, &d.Event.StartsAt,
			&d.Event.ReminderOffsetMin, &d.Event.ReminderAt, &d.Event.CreatedAt, &d.Event.UpdatedAt,
			&d.Timezone,
		); err != nil {
			rows.Close()
			return nil, err
		}
		due = append(due, d)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(due) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}

	for i := range due {
		if _, err := tx.ExecContext(ctx, `UPDATE events SET reminder_sent_at = ? WHERE id = ?`, nowUnix, due[i].Event.ID); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	// Hydrate push subscriptions for each claimed event.
	for i := range due {
		subs, err := s.ListUserPushSubscriptions(ctx, due[i].Event.UserID)
		if err != nil {
			return nil, fmt.Errorf("list subs for user %s: %w", due[i].Event.UserID, err)
		}
		due[i].Subscriptions = subs
	}
	return due, nil
}

func (s *Store) RecordPushSuccess(ctx context.Context, subID string, nowUnix int64) {
	_, _ = s.writer.ExecContext(ctx, `UPDATE push_subscriptions SET last_used_at = ?, fail_count = 0 WHERE id = ?`, nowUnix, subID)
}

func (s *Store) RecordPushFailure(ctx context.Context, subID string, permanent bool) {
	if permanent {
		_, _ = s.writer.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = ?`, subID)
		return
	}
	_, _ = s.writer.ExecContext(ctx, `UPDATE push_subscriptions SET fail_count = fail_count + 1 WHERE id = ?`, subID)
	_, _ = s.writer.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = ? AND fail_count >= 5`, subID)
}

func equalIntPtr(a, b *int) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
