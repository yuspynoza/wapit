// Package webhook sends events to the application the way GoWA v10.7.0 does.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"wapit/internal/store"
)

const (
	EventMessage           = "message"
	EventMessageAck        = "message.ack"
	EventDevicePaired      = "device.paired"
	EventDeviceConnected   = "device.connected"
	EventDeviceLoggedOut   = "device.logged_out"
	EventGroupParticipants = "group.participants"
)

var ErrPending = errors.New("the delivery is still running")

type Options struct {
	// Global receives the events of devices that have no webhook of their own.
	Global store.Webhook
	// Attempts is how often to try each URL, the first time included.
	Attempts int
	// RetryDelay is the longest wait before the first retry; it doubles after each failure.
	RetryDelay time.Duration
	Timeout    time.Duration
}

type Sender struct {
	store *store.Store
	opts  Options

	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup

	mu       sync.Mutex
	inFlight map[string]bool
}

func NewSender(st *store.Store, opts Options) *Sender {
	if opts.Global.Secret == "" {
		// GoWA does the same, which leaves signatures impossible to verify.
		opts.Global.Secret = rand.Text()
		if opts.Global.URL != "" {
			slog.Warn("WHATSAPP_WEBHOOK_SECRET is empty: webhook signatures use a random key and cannot be verified")
		}
	}
	ctx, stop := context.WithCancel(context.Background())

	return &Sender{store: st, opts: opts, ctx: ctx, stop: stop, inFlight: map[string]bool{}}
}

func (s *Sender) GlobalURL() string {
	return s.opts.Global.URL
}

// Close stops retrying and waits for running requests to end.
func (s *Sender) Close() {
	s.stop()
	s.running.Wait()
}

type envelope struct {
	Event     string `json:"event"`
	DeviceID  string `json:"device_id"`
	DeviceJID string `json:"device_jid,omitempty"`
	Timestamp string `json:"timestamp"`
	Payload   any    `json:"payload"`
}

// Send delivers the event in the background to every URL that wants it.
func (s *Sender) Send(ctx context.Context, device store.Device, event string, payload any) error {
	target := s.opts.Global
	if device.Webhook.URL != "" {
		target = device.Webhook
	}
	if target.URL == "" || !wants(s.events(device), event) {
		return nil
	}

	body, err := json.Marshal(envelope{
		Event: event, DeviceID: device.ID, DeviceJID: device.JID(),
		Timestamp: time.Now().UTC().Format(time.RFC3339), Payload: payload,
	})
	if err != nil {
		return err
	}
	for _, address := range SplitURLs(target.URL) {
		delivery := store.Delivery{
			ID: uuid.New().String(), DeviceID: device.ID, Event: event, URL: address,
			Body: string(body), CreatedAt: time.Now(),
		}
		if err := s.start(ctx, delivery, s.configFor(device, address)); err != nil {
			return err
		}
	}

	return nil
}

// Resend repeats a delivery under its original request id, so a receiver can recognize it.
func (s *Sender) Resend(ctx context.Context, id string) error {
	delivery, err := s.store.Delivery(ctx, id)
	if err != nil {
		return err
	}
	device, err := s.store.Device(ctx, delivery.DeviceID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}

	return s.start(ctx, delivery, s.configFor(device, delivery.URL))
}

func (s *Sender) events(device store.Device) string {
	if device.Webhook.URL != "" && device.Webhook.Events != "" {
		return device.Webhook.Events
	}

	return s.opts.Global.Events
}

func (s *Sender) configFor(device store.Device, address string) store.Webhook {
	if !slices.Contains(SplitURLs(device.Webhook.URL), address) {
		return s.opts.Global
	}
	config := device.Webhook
	if config.Secret == "" {
		config.Secret = s.opts.Global.Secret
	}

	return config
}

func (s *Sender) start(ctx context.Context, delivery store.Delivery, config store.Webhook) error {
	s.mu.Lock()
	busy := s.inFlight[delivery.ID]
	s.inFlight[delivery.ID] = true
	s.mu.Unlock()
	if busy {
		return ErrPending
	}

	delivery.Status, delivery.Attempts, delivery.ResponseStatus, delivery.Error = store.DeliveryPending, 0, 0, ""
	if err := s.store.SaveDelivery(ctx, delivery); err != nil {
		s.finished(delivery.ID)
		return err
	}
	s.running.Go(func() {
		defer s.finished(delivery.ID)
		s.deliver(delivery, config)
	})

	return nil
}

func (s *Sender) finished(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.inFlight, id)
}

func (s *Sender) deliver(delivery store.Delivery, config store.Webhook) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: config.InsecureSkipVerify}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: s.opts.Timeout, Transport: transport}

	for attempt := 1; ; attempt++ {
		status, err := s.post(client, delivery, config, attempt)
		delivery.Attempts, delivery.ResponseStatus, delivery.Error = attempt, status, ""
		switch {
		case err == nil:
			delivery.Status = store.DeliverySuccess
		case attempt >= s.opts.Attempts || s.ctx.Err() != nil:
			delivery.Status, delivery.Error = store.DeliveryFailed, err.Error()
		default:
			delivery.Error = err.Error()
		}
		if err := s.store.SaveDelivery(context.WithoutCancel(s.ctx), delivery); err != nil {
			slog.Error("save webhook delivery", "error", err)
		}
		if delivery.Status != store.DeliveryPending {
			return
		}

		select {
		case <-s.ctx.Done():
			return
		case <-time.After(retryDelay(s.opts.RetryDelay, attempt)):
		}
	}
}

func (s *Sender) post(client *http.Client, delivery store.Delivery, config store.Webhook, attempt int) (status int, err error) {
	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, delivery.URL, strings.NewReader(delivery.Body))
	if err != nil {
		return 0, err
	}
	for name, value := range config.Headers {
		req.Header.Set(name, value)
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hub-Signature-256", sign(config.Secret, delivery.Body))
	req.Header.Set("X-Webhook-Request-Id", delivery.ID)
	req.Header.Set("X-Webhook-Attempt", strconv.Itoa(attempt))
	req.Header.Set("X-Webhook-Timestamp", timestamp)
	req.Header.Set("X-Webhook-Signature-256", sign(config.Secret, timestamp+"."+delivery.Body))

	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 300))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return res.StatusCode, fmt.Errorf("HTTP %d: %s", res.StatusCode, bytes.TrimSpace(answer))
	}

	return res.StatusCode, nil
}

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))

	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// retryDelay waits between half and all of a delay that doubles up to a minute.
func retryDelay(base time.Duration, attempt int) time.Duration {
	delay := min(base<<min(attempt-1, 10), time.Minute)
	if delay <= 1 {
		return delay
	}

	return delay/2 + mathrand.N(delay/2)
}

func wants(filter, event string) bool {
	if strings.TrimSpace(filter) == "" {
		return true
	}

	return slices.ContainsFunc(strings.Split(filter, ","), func(name string) bool {
		return strings.EqualFold(strings.TrimSpace(name), event)
	})
}

func SplitURLs(value string) []string {
	var urls []string
	for address := range strings.SplitSeq(value, ",") {
		if address = strings.TrimSpace(address); address != "" {
			urls = append(urls, address)
		}
	}

	return urls
}

func ValidateURLs(value string) error {
	for _, address := range SplitURLs(value) {
		parsed, err := url.Parse(address)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return fmt.Errorf("webhook_url: %q must be an http or https URL", address)
		}
	}

	return nil
}

func ValidateHeaders(headers map[string]string) error {
	refused := []string{"Content-Type", "Content-Length", "Host", "Transfer-Encoding", "Connection", "X-Hub-Signature-256"}
	for name := range headers {
		canonical := http.CanonicalHeaderKey(name)
		if slices.Contains(refused, canonical) || strings.HasPrefix(canonical, "X-Webhook-") {
			return fmt.Errorf("webhook_headers: %s is not allowed", name)
		}
	}

	return nil
}
