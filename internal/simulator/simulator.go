// Package simulator plays the part of WhatsApp: the phone that scans a code and the customer who
// receives, reads and answers messages.
package simulator

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"strings"
	"sync"
	"time"

	"wapit/internal/store"
	"wapit/internal/webhook"
)

var (
	ErrNotPaired    = errors.New("Belum ada nomor yang terpasang di device ini.")
	ErrInvalidPhone = errors.New("Nomor harus berupa 8–15 digit dalam format internasional, misalnya 6281234567890.")
)

type Options struct {
	// AutoPair pairs a number this long after a QR code was requested; 0 waits for the UI.
	AutoPair time.Duration
	// AutoAck is the receipt every sent message gets by itself: delivered, read, or empty for none.
	AutoAck string
}

type Simulator struct {
	store    *store.Store
	webhooks *webhook.Sender
	opts     Options

	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup
}

func New(st *store.Store, webhooks *webhook.Sender, opts Options) *Simulator {
	ctx, stop := context.WithCancel(context.Background())

	return &Simulator{store: st, webhooks: webhooks, opts: opts, ctx: ctx, stop: stop}
}

func (s *Simulator) Close() {
	s.stop()
	s.running.Wait()
}

func (s *Simulator) after(delay time.Duration, run func(context.Context) error) {
	s.running.Go(func() {
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(delay):
		}
		if err := run(context.WithoutCancel(s.ctx)); err != nil {
			slog.Error("simulate whatsapp", "error", err)
		}
	})
}

// QRRequested scans the code by itself when automatic pairing is on.
func (s *Simulator) QRRequested(deviceID string) {
	if s.opts.AutoPair <= 0 {
		return
	}
	s.after(s.opts.AutoPair, func(ctx context.Context) error {
		device, err := s.store.Device(ctx, deviceID)
		if errors.Is(err, store.ErrNotFound) || device.Paired() {
			return nil
		}
		if err != nil {
			return err
		}

		return s.Pair(ctx, deviceID, "")
	})
}

// Pair links a number to the device, as scanning its QR code would. Without a phone it makes one up
// that stays the same for the device.
func (s *Simulator) Pair(ctx context.Context, deviceID, phone string) error {
	if phone == "" {
		phone = DefaultPhone(deviceID)
	}
	phone, err := CleanPhone(phone)
	if err != nil {
		return err
	}
	if err := s.store.SetPhone(ctx, deviceID, phone); err != nil {
		return err
	}
	device, err := s.store.Device(ctx, deviceID)
	if err != nil {
		return err
	}

	// Deliveries run side by side, so the pause keeps these two in order.
	s.after(200*time.Millisecond, func(ctx context.Context) error {
		return s.webhooks.Send(ctx, device, webhook.EventDeviceConnected, map[string]any{})
	})

	return s.webhooks.Send(ctx, device, webhook.EventDevicePaired, map[string]any{"jid": device.JID()})
}

// LogOut unlinks the number as if its owner removed the device on the phone.
func (s *Simulator) LogOut(ctx context.Context, device store.Device) error {
	if !device.Paired() {
		return nil
	}
	if err := s.store.SetPhone(ctx, device.ID, ""); err != nil {
		return err
	}

	return s.webhooks.Send(ctx, device, webhook.EventDeviceLoggedOut, map[string]any{
		"code": 401, "reason": "logged out from another device", "on_connect": false,
	})
}

// Sent acknowledges a message by itself when automatic receipts are on.
func (s *Simulator) Sent(messageID string) {
	if s.opts.AutoAck == "" {
		return
	}
	s.after(500*time.Millisecond, func(ctx context.Context) error {
		err := s.Acknowledge(ctx, messageID, s.opts.AutoAck)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}

		return err
	})
}

var receipts = map[string]string{
	store.StatusDelivered: "means the message was delivered to the device (but the user might not have noticed).",
	store.StatusRead:      "the user opened the chat and saw the message.",
}

func (s *Simulator) Acknowledge(ctx context.Context, messageID, status string) error {
	message, err := s.store.Message(ctx, messageID)
	if err != nil {
		return err
	}
	moved, err := s.store.Acknowledge(ctx, messageID, status)
	if err != nil || !moved {
		return err
	}
	device, err := s.store.Device(ctx, message.DeviceID)
	if err != nil {
		return err
	}

	return s.webhooks.Send(ctx, device, webhook.EventMessageAck, map[string]any{
		"ids": []string{message.ID}, "chat_id": message.Chat, "from": message.Chat,
		"sender_display_name": user(message.Chat), "receipt_type": status, "receipt_type_description": receipts[status],
	})
}

type Incoming struct {
	Device store.Device
	Chat   string
	// Sender is the participant's JID in a group chat; when empty it defaults to Chat.
	Sender string
	Name   string
	Body   string
	Type   string
	Media  *store.Media
	// ReplyTo is the id of the message that the customer quotes.
	ReplyTo string
}

// Receive makes the customer or group member write to the device.
func (s *Simulator) Receive(ctx context.Context, in Incoming) error {
	if !in.Device.Paired() {
		return ErrNotPaired
	}
	var quoted store.Message
	if in.ReplyTo != "" {
		var err error
		if quoted, err = s.store.Message(ctx, in.ReplyTo); err != nil {
			return err
		}
	}

	sender := cmp.Or(in.Sender, in.Chat)
	message := store.Message{
		ID: NewMessageID(), DeviceID: in.Device.ID, Chat: in.Chat, Sender: sender, SenderName: in.Name,
		Direction: store.DirectionIn, Type: in.Type, Body: in.Body, Media: in.Media, ReplyTo: in.ReplyTo, Status: store.StatusRead,
	}
	if _, _, err := s.store.AddMessage(ctx, message, "", ""); err != nil {
		return err
	}

	name := in.Name
	if name == "" {
		name = user(sender)
	}
	payload := map[string]any{
		"id": message.ID, "chat_id": in.Chat, "from": sender, "sender_display_name": name, "from_name": name,
		"timestamp": time.Now().UTC().Format(time.RFC3339), "is_from_me": false,
	}
	if in.Body != "" {
		payload["body"] = in.Body
	}
	if in.Media != nil {
		path := "statics/media/" + in.Media.File
		payload[in.Type] = path
		if in.Body != "" {
			payload[in.Type] = map[string]string{"path": path, "caption": in.Body}
		}
	}
	if in.ReplyTo != "" {
		payload["replied_to_id"], payload["quoted_body"], payload["replied_to_sender"] = quoted.ID, quoted.Body, in.Device.JID()
		if quoted.Direction == store.DirectionIn {
			payload["replied_to_sender"] = cmp.Or(quoted.Sender, quoted.Chat)
		}
	}

	return s.webhooks.Send(ctx, in.Device, webhook.EventMessage, payload)
}

// GroupParticipants sends a group.participants webhook (join, leave, promote, or demote) matching GoWA v10.7.0.
func (s *Simulator) GroupParticipants(ctx context.Context, device store.Device, groupJID, action string, jids []string) error {
	if !device.Paired() || len(jids) == 0 {
		return nil
	}

	return s.webhooks.Send(ctx, device, webhook.EventGroupParticipants, map[string]any{
		"chat_id": groupJID,
		"type":    action,
		"jids":    jids,
	})
}

// NewMessageID looks like the ids that WhatsApp Web makes.
func NewMessageID() string {
	var id [14]byte
	_, _ = rand.Read(id[:])

	return fmt.Sprintf("3EB0%X", id)
}

// NewGroupJID looks like the @g.us ids that WhatsApp makes.
func NewGroupJID() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	var digits [12]byte
	for i, b := range raw {
		digits[i] = '0' + b%10
	}

	return "120363" + string(digits[:]) + "@g.us"
}

const inviteAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// NewInviteCode generates a 22-character code like WhatsApp's chat.whatsapp.com invite links.
func NewInviteCode() string {
	var raw [22]byte
	_, _ = rand.Read(raw[:])
	for i, b := range raw {
		raw[i] = inviteAlphabet[int(b)%len(inviteAlphabet)]
	}

	return string(raw[:])
}

func InviteLink(code string) string {
	if code == "" {
		return ""
	}

	return "https://chat.whatsapp.com/" + code
}

func DefaultPhone(deviceID string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(deviceID))

	return fmt.Sprintf("6281200%06d", hash.Sum32()%1_000_000)
}

// CleanPhone turns "+62 812-3456-7890" into bare digits.
func CleanPhone(phone string) (string, error) {
	digits := strings.NewReplacer("+", "", " ", "", "-", "", "(", "", ")", "").Replace(phone)
	if len(digits) < 8 || len(digits) > 15 || strings.Trim(digits, "0123456789") != "" || digits[0] == '0' {
		return "", ErrInvalidPhone
	}

	return digits, nil
}

func user(jid string) string {
	name, _, _ := strings.Cut(jid, "@")

	return name
}
