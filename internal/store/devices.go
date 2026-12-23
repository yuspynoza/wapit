package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

var ErrDeviceExists = errors.New("device already exists")

type Device struct {
	ID string `json:"id"`
	// Phone holds the paired number's digits; it is empty until a number is paired.
	Phone     string    `json:"phone"`
	Webhook   Webhook   `json:"-"`
	CreatedAt time.Time `json:"created_at"`
}

type Webhook struct {
	URL                string            `json:"url"`
	Secret             string            `json:"secret"`
	Events             string            `json:"events"`
	InsecureSkipVerify bool              `json:"insecure_skip_verify"`
	Headers            map[string]string `json:"headers"`
}

func (d Device) Paired() bool {
	return d.Phone != ""
}

func (d Device) JID() string {
	if !d.Paired() {
		return ""
	}

	return d.Phone + "@s.whatsapp.net"
}

const deviceColumns = "id, phone, webhook, created_at"

func scanDevice(row scanner) (Device, error) {
	var d Device
	var webhook string
	var createdAt int64
	if err := row.Scan(&d.ID, &d.Phone, &webhook, &createdAt); err != nil {
		return d, err
	}
	d.CreatedAt = fromMillis(createdAt)

	return d, json.Unmarshal([]byte(webhook), &d.Webhook)
}

func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+deviceColumns+" FROM devices ORDER BY created_at, id")

	return collect(rows, err, scanDevice)
}

func (s *Store) Device(ctx context.Context, id string) (Device, error) {
	device, err := scanDevice(s.db.QueryRowContext(ctx, "SELECT "+deviceColumns+" FROM devices WHERE id = ?", id))

	return device, notFound(err)
}

func (s *Store) CreateDevice(ctx context.Context, device Device) (Device, error) {
	device.CreatedAt = time.Now().UTC()
	webhook, err := json.Marshal(device.Webhook)
	if err != nil {
		return device, err
	}
	err = changed(s.db.ExecContext(ctx,
		"INSERT INTO devices (id, phone, webhook, created_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
		device.ID, device.Phone, string(webhook), millis(device.CreatedAt)))
	if errors.Is(err, ErrNotFound) {
		return device, ErrDeviceExists
	}
	if err != nil {
		return device, err
	}
	s.notify(TopicDevices)

	return device, nil
}

// SetPhone pairs a number, or unpairs it when phone is empty.
func (s *Store) SetPhone(ctx context.Context, id, phone string) error {
	if err := changed(s.db.ExecContext(ctx, "UPDATE devices SET phone = ? WHERE id = ?", phone, id)); err != nil {
		return err
	}
	s.notify(TopicDevices)

	return nil
}

func (s *Store) SetWebhook(ctx context.Context, id string, webhook Webhook) error {
	value, err := json.Marshal(webhook)
	if err != nil {
		return err
	}
	if err := changed(s.db.ExecContext(ctx, "UPDATE devices SET webhook = ? WHERE id = ?", string(value), id)); err != nil {
		return err
	}
	s.notify(TopicDevices)

	return nil
}

// DeleteDevice also removes the device's conversations, as GoWA does.
func (s *Store) DeleteDevice(ctx context.Context, id string) error {
	var files []string
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		if err := changed(tx.ExecContext(ctx, "DELETE FROM devices WHERE id = ?", id)); err != nil {
			return err
		}
		var err error
		if files, err = deleteMessages(ctx, tx, "device_id = ?", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM groups WHERE device_id = ?", id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM faults WHERE device_id = ?", id)

		return err
	})
	if err != nil {
		return err
	}
	s.removeMedia(files)
	s.notify(TopicDevices, TopicGroups, TopicMessages, TopicFaults)

	return nil
}
