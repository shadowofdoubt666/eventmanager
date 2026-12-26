package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/shadowofdoubt666/eventmanager/internal/db"
	"github.com/shadowofdoubt666/eventmanager/internal/security"
)

const (
	workerInterval    = 15 * time.Second
	staleReminderAge  = 2 * time.Hour
	claimBatchLimit   = 50
	maxConcurrentPush = 8
)

type Sender interface {
	Send(ctx context.Context, sub db.PushSubscription, payload []byte) (statusCode int, err error)
}

type VAPIDSender struct {
	PublicKey  string
	PrivateKey string
	Subject    string
	HTTPClient *http.Client
}

func NewVAPIDSender(publicKey, privateKey, subject string) *VAPIDSender {
	return &VAPIDSender{
		PublicKey:  publicKey,
		PrivateKey: privateKey,
		Subject:    subject,
		HTTPClient: security.NewSafePushHTTPClient(),
	}
}

func (v *VAPIDSender) Send(ctx context.Context, sub db.PushSubscription, payload []byte) (int, error) {
	if _, err := security.ValidatePushEndpoint(sub.Endpoint); err != nil {
		return 0, err
	}

	s := &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys: webpush.Keys{
			P256dh: sub.P256dh,
			Auth:   sub.Auth,
		},
	}

	resp, err := webpush.SendNotificationWithContext(ctx, payload, s, &webpush.Options{
		Subscriber:      strings.TrimPrefix(v.Subject, "mailto:"),
		VAPIDPublicKey:  v.PublicKey,
		VAPIDPrivateKey: v.PrivateKey,
		TTL:             3600,
		Urgency:         webpush.UrgencyHigh,
		HTTPClient:      v.HTTPClient,
	})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}

type NotificationPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Tag   string `json:"tag"`
	URL   string `json:"url"`
}

type Service struct {
	store    *db.Store
	sender   Sender
	basePath string
	logger   *slog.Logger
	now      func() time.Time
}

func NewService(store *db.Store, sender Sender, basePath string, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:    store,
		sender:   sender,
		basePath: basePath,
		logger:   logger,
		now:      time.Now,
	}
}

func (s *Service) Enabled() bool {
	return s.sender != nil
}

// RunWorker periodically claims due reminders and dispatches Web Push notifications.
func (s *Service) RunWorker(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	ticker := time.NewTicker(workerInterval)
	defer ticker.Stop()

	// Run one initial tick on startup after a short delay.
	select {
	case <-ctx.Done():
		return
	case <-time.After(3 * time.Second):
		s.ProcessDue(ctx)
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ProcessDue(ctx)
		}
	}
}

func (s *Service) ProcessDue(ctx context.Context) {
	now := s.now().Unix()
	if _, err := s.store.AdvanceDueRecurringEvents(ctx, now); err != nil {
		s.logger.Error("advance recurring events failed", "err", err)
	}
	if !s.Enabled() {
		return
	}
	staleCutoff := now - int64(staleReminderAge.Seconds())

	due, err := s.store.ClaimDueReminders(ctx, now, staleCutoff, claimBatchLimit)
	if err != nil {
		s.logger.Error("claim due reminders failed", "err", err)
		return
	}
	if len(due) == 0 {
		return
	}

	sem := make(chan struct{}, maxConcurrentPush)
	var wg sync.WaitGroup

	for _, item := range due {
		if len(item.Subscriptions) == 0 {
			continue
		}
		payloadBytes, err := json.Marshal(NotificationPayload{
			Title: item.Event.Title,
			Body:  formatReminderBody(item.Event.StartsAt, item.Event.ReminderOffsetMin, item.Timezone),
			Tag:   "event-" + item.Event.ID,
			URL:   s.appURL(),
		})
		if err != nil {
			continue
		}

		for _, sub := range item.Subscriptions {
			sub := sub
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				s.deliverOne(ctx, sub, payloadBytes)
			}()
		}
	}

	wg.Wait()
}

func (s *Service) SendTest(ctx context.Context, userID string) (delivered int, err error) {
	if !s.Enabled() {
		return 0, errors.New("web push is not configured")
	}
	subs, err := s.store.ListUserPushSubscriptions(ctx, userID)
	if err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, db.ErrNotFound
	}
	payloadBytes, _ := json.Marshal(NotificationPayload{
		Title: "EventManager",
		Body:  "Notifications are active on this device.",
		Tag:   "em-test",
		URL:   s.appURL(),
	})

	for _, sub := range subs {
		if s.deliverOne(ctx, sub, payloadBytes) {
			delivered++
		}
	}
	return delivered, nil
}

func (s *Service) deliverOne(ctx context.Context, sub db.PushSubscription, payload []byte) bool {
	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	status, err := s.sender.Send(sendCtx, sub, payload)
	if err != nil {
		s.logger.Warn("web push transport error", "sub_id", sub.ID, "err", err)
		s.store.RecordPushFailure(ctx, sub.ID, errors.Is(err, security.ErrInvalidPushEndpoint))
		return false
	}

	switch {
	case status >= 200 && status < 300:
		s.store.RecordPushSuccess(ctx, sub.ID, s.now().Unix())
		return true
	case status == http.StatusGone || status == http.StatusNotFound:
		s.store.RecordPushFailure(ctx, sub.ID, true)
		return false
	default:
		s.logger.Warn("web push unexpected status", "sub_id", sub.ID, "status", status)
		s.store.RecordPushFailure(ctx, sub.ID, false)
		return false
	}
}

func (s *Service) appURL() string {
	if s.basePath == "" {
		return "/"
	}
	return s.basePath + "/"
}

func formatReminderBody(startsAt int64, offsetMin *int, tzName string) string {
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.UTC
	}
	t := time.Unix(startsAt, 0).In(loc)
	clock := t.Format("15:04")

	if offsetMin == nil || *offsetMin == 0 {
		return fmt.Sprintf("Starting now · %s", clock)
	}
	switch *offsetMin {
	case 15:
		return fmt.Sprintf("In 15 min · %s", clock)
	case 60:
		return fmt.Sprintf("In 1 hour · %s", clock)
	case 1440:
		return fmt.Sprintf("Tomorrow · %s", clock)
	case 43200:
		return fmt.Sprintf("In 30 days · %s", clock)
	default:
		return fmt.Sprintf("Starts at %s", clock)
	}
}

func GenerateVAPIDKeys() (publicKey, privateKey string, err error) {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return "", "", err
	}
	return pub, priv, nil
}
