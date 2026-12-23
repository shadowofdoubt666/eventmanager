package push

import (
	"context"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/shadowofdoubt666/eventmanager/internal/db"
)

type mockSender struct {
	mu       sync.Mutex
	sent     []string
	statuses map[string]int
}

func (m *mockSender) Send(_ context.Context, sub db.PushSubscription, payload []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, sub.Endpoint+":"+string(payload))
	if st, ok := m.statuses[sub.Endpoint]; ok {
		return st, nil
	}
	return http.StatusCreated, nil
}

func TestSchedulerIdempotencyStaleSkipAnd410Cleanup(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(filepath.Join(t.TempDir(), "push.db"), 64)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	user, err := store.UpsertGoogleUser(ctx, "sub-p1", "p1@example.com", "P1", "", true, false, 100)
	if err != nil {
		t.Fatalf("upsert user: %v", err)
	}

	epOK := "https://fcm.googleapis.com/fcm/send/ok-device"
	epGone := "https://fcm.googleapis.com/fcm/send/gone-device"
	_, _ = store.UpsertPushSubscription(ctx, user.ID, epOK, "p256dh-1111111111111111", "auth-11111111", "ua", 5)
	_, _ = store.UpsertPushSubscription(ctx, user.ID, epGone, "p256dh-2222222222222222", "auth-22222222", "ua", 5)

	now := time.Now()
	off15 := 15
	// Due right now (starts in 15 min -> reminder_at == now)
	if _, err := store.CreateEvent(ctx, user.ID, "Standup", now.Add(15*time.Minute).Unix(), &off15, db.RecurrenceNone, 50); err != nil {
		t.Fatalf("create due event: %v", err)
	}
	// Future event (starts in 3 hours -> reminder not due yet)
	if _, err := store.CreateEvent(ctx, user.ID, "Dinner", now.Add(3*time.Hour).Unix(), &off15, db.RecurrenceNone, 50); err != nil {
		t.Fatalf("create future event: %v", err)
	}

	sender := &mockSender{
		statuses: map[string]int{
			epOK:   http.StatusCreated,
			epGone: http.StatusGone,
		},
	}
	svc := NewService(store, sender, "/eventmanager", nil)
	svc.now = func() time.Time { return now.Add(10 * time.Second) }

	// First tick delivers to both devices, deletes epGone on 410
	svc.ProcessDue(ctx)
	if len(sender.sent) != 2 {
		t.Fatalf("expected 2 push deliveries (2 devices for 1 due event), got %d", len(sender.sent))
	}

	// Second tick must NOT re-send the same event (idempotency)
	svc.ProcessDue(ctx)
	if len(sender.sent) != 2 {
		t.Fatalf("expected idempotent claim with still 2 sends, got %d", len(sender.sent))
	}

	// Dead 410 subscription must be removed automatically
	subs, _ := store.ListUserPushSubscriptions(ctx, user.ID)
	if len(subs) != 1 || subs[0].Endpoint != epOK {
		t.Fatalf("expected only epOK remaining after 410 cleanup, got %+v", subs)
	}

	// Fast-forward 6 hours: the "Dinner" event reminder is >2h stale and must be skipped silently
	svc.now = func() time.Time { return now.Add(6 * time.Hour) }
	svc.ProcessDue(ctx)
	if len(sender.sent) != 2 {
		t.Fatalf("expected stale reminder (>2h old) to be skipped, got %d sends", len(sender.sent))
	}
}
