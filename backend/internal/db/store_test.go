package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	p := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(p, 64)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestRegistrationKillSwitchAndUserQuotas(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	// New user blocked when ALLOW_REGISTRATION=false and not admin
	if _, err := s.UpsertGoogleUser(ctx, "sub-1", "a@example.com", "A", "", false, false, 100); !errors.Is(err, ErrRegistrationClosed) {
		t.Fatalf("expected ErrRegistrationClosed, got %v", err)
	}

	// Admin allowed even when registration is closed
	admin, err := s.UpsertGoogleUser(ctx, "sub-admin", "admin@example.com", "Admin", "", false, true, 100)
	if err != nil {
		t.Fatalf("expected admin signup to succeed, got %v", err)
	}

	// Existing user can still log in when registration is closed
	again, err := s.UpsertGoogleUser(ctx, "sub-admin", "admin@example.com", "Admin Updated", "", false, false, 100)
	if err != nil || again.ID != admin.ID || again.Name != "Admin Updated" {
		t.Fatalf("expected existing user login to succeed: user=%+v err=%v", again, err)
	}

	// Event quota enforcement
	future := time.Now().Add(2 * time.Hour).Unix()
	if _, err := s.CreateEvent(ctx, admin.ID, "E1", future, nil, 2); err != nil {
		t.Fatalf("create E1: %v", err)
	}
	if _, err := s.CreateEvent(ctx, admin.ID, "E2", future+60, nil, 2); err != nil {
		t.Fatalf("create E2: %v", err)
	}
	if _, err := s.CreateEvent(ctx, admin.ID, "E3", future+120, nil, 2); !errors.Is(err, ErrEventQuotaExceeded) {
		t.Fatalf("expected ErrEventQuotaExceeded, got %v", err)
	}

	// Online backup works
	bkp := filepath.Join(t.TempDir(), "backup.db")
	if err := s.Backup(ctx, bkp); err != nil {
		t.Fatalf("Backup failed: %v", err)
	}
}

func TestTenantIsolationAndCascadeDelete(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	u1, _ := s.UpsertGoogleUser(ctx, "sub-1", "u1@example.com", "U1", "", true, false, 100)
	u2, _ := s.UpsertGoogleUser(ctx, "sub-2", "u2@example.com", "U2", "", true, false, 100)

	future := time.Now().Add(time.Hour).Unix()
	off := 15
	ev, err := s.CreateEvent(ctx, u1.ID, "Private", future, &off, 50)
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}

	// User 2 cannot update or delete User 1's event
	if _, err := s.UpdateEvent(ctx, u2.ID, ev.ID, "Hacked", future, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on cross-tenant update, got %v", err)
	}
	if err := s.DeleteEvent(ctx, u2.ID, ev.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on cross-tenant delete, got %v", err)
	}

	// Session cap eviction
	for i := 0; i < 4; i++ {
		if _, _, err := s.CreateSession(ctx, u1.ID, "ua", time.Hour, 2); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	var sessCount int
	_ = s.reader.QueryRow(`SELECT COUNT(1) FROM sessions WHERE user_id = ?`, u1.ID).Scan(&sessCount)
	if sessCount > 2 {
		t.Fatalf("expected at most 2 sessions after cap eviction, got %d", sessCount)
	}

	// Cascade delete removes user's events and sessions
	if err := s.DeleteUser(ctx, u1.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	evs, _ := s.ListEvents(ctx, u1.ID)
	if len(evs) != 0 {
		t.Fatalf("expected 0 events after cascade delete, got %d", len(evs))
	}
}
