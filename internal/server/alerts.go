package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/amiraq1/botlink/internal/store"
)

const (
	defaultAlertMaxRetries  = 3
	defaultAlertTimeoutMs   = int64(5_000)
	defaultAlertBackoffBase = 250 * time.Millisecond
	alertQueueCapacity      = 64
)

// AlertDispatcher asynchronously delivers signed critical lifecycle alerts to
// an optional operator webhook URL with bounded retries and exponential backoff.
// When AlertWebhookURL is empty, no dispatcher is active and zero work occurs.
type AlertDispatcher struct {
	url         string
	secret      string
	maxRetries  int
	timeoutMs   int64
	backoffBase time.Duration
	client      *SafeWebhookClient
	log         *log.Logger

	queue chan store.AlertEvent
	wg    sync.WaitGroup
}

func newAlertDispatcher(ctx context.Context, cfg Config, logger *log.Logger) *AlertDispatcher {
	targetURL := strings.TrimSpace(cfg.AlertWebhookURL)
	if targetURL == "" {
		return nil
	}
	maxRetries := cfg.AlertMaxRetries
	if maxRetries == 0 {
		maxRetries = defaultAlertMaxRetries
	} else if maxRetries < 0 {
		maxRetries = 0
	} else if maxRetries > 10 {
		maxRetries = 10
	}
	timeoutMs := cfg.AlertTimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = defaultAlertTimeoutMs
	}
	backoff := cfg.AlertBackoffBase
	if backoff <= 0 {
		backoff = defaultAlertBackoffBase
	}

	allowPrivate := AllowPrivateHostsConfig() || (!cfg.Production && cfg.AlertAllowPrivateHosts)
	allowHTTP := AllowHTTPConfig(cfg.Production) || (!cfg.Production && strings.HasPrefix(strings.ToLower(targetURL), "http://"))
	client := NewSafeWebhookClient(allowPrivate, allowHTTP, time.Duration(timeoutMs)*time.Millisecond)

	d := &AlertDispatcher{
		url:         targetURL,
		secret:      cfg.AlertWebhookSecret,
		maxRetries:  maxRetries,
		timeoutMs:   timeoutMs,
		backoffBase: backoff,
		client:      client,
		log:         logger,
		queue:       make(chan store.AlertEvent, alertQueueCapacity),
	}
	d.wg.Add(1)
	go d.run(ctx)
	return d
}

// Enqueue schedules an alert for background delivery without ever blocking the
// caller or SQLite transaction commit path.
func (d *AlertDispatcher) Enqueue(ev store.AlertEvent) {
	if d == nil {
		return
	}
	select {
	case d.queue <- ev:
	default:
		if d.log != nil {
			d.log.Printf("alert webhook queue full; dropping %s event for group %d", ev.EventType, ev.GroupID)
		}
	}
}

func (d *AlertDispatcher) Wait() {
	if d == nil {
		return
	}
	d.wg.Wait()
}

func (d *AlertDispatcher) run(ctx context.Context) {
	defer d.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-d.queue:
			d.deliverWithRetry(ctx, ev)
		}
	}
}

func isRetryableAlertErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrWebhookCanceled) || errors.Is(err, ErrWebhookBlocked) {
		return false
	}
	var stErr *webhookStatusError
	if errors.As(err, &stErr) {
		return stErr.Status == 429 || stErr.Status >= 500
	}
	return true
}

func (d *AlertDispatcher) deliverWithRetry(ctx context.Context, ev store.AlertEvent) {
	payload, err := json.Marshal(ev)
	if err != nil {
		return
	}
	var lastErr error
	for attempt := 0; attempt <= d.maxRetries; attempt++ {
		if ctx.Err() != nil {
			return
		}
		_, lastErr = d.client.Execute(ctx, WebhookRequest{
			URL: d.url,
			Headers: map[string]string{
				"X-Botlink-Event": ev.EventType,
			},
			Secret:    d.secret,
			Payload:   payload,
			TimeoutMs: d.timeoutMs,
			GroupID:   ev.GroupID,
			BotID:     ev.BotID,
		})
		if lastErr == nil {
			return
		}
		if !isRetryableAlertErr(lastErr) || attempt == d.maxRetries {
			break
		}
		delay := d.backoffBase << attempt
		if delay > 5*time.Second {
			delay = 5 * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
	if lastErr != nil && d.log != nil && ctx.Err() == nil {
		d.log.Printf("alert webhook %s delivery failed after attempts: %v", ev.EventType, lastErr)
	}
}

// ParseAlertMaxRetriesEnv parses optional ALERT_WEBHOOK_MAX_RETRIES cleanly.
func ParseAlertMaxRetriesEnv() int {
	raw := strings.TrimSpace(os.Getenv("ALERT_WEBHOOK_MAX_RETRIES"))
	if raw == "" {
		return defaultAlertMaxRetries
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return defaultAlertMaxRetries
	}
	if n < 0 {
		return -1
	}
	return n
}
