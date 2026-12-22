package store

import (
	"context"
	"time"
)

const (
	DeliveryPending = "pending"
	DeliverySuccess = "success"
	DeliveryFailed  = "failed"
)

// Delivery is one webhook event on its way to one URL.
type Delivery struct {
	ID       string `json:"id"`
	DeviceID string `json:"device_id"`
	Event    string `json:"event"`
	URL      string `json:"url"`
	Body     string `json:"body"`
	Status   string `json:"status"`
	Attempts int    `json:"attempts"`
	// ResponseStatus is 0 when the receiver never answered.
	ResponseStatus int       `json:"response_status"`
	Error          string    `json:"error"`
	CreatedAt      time.Time `json:"created_at"`
}

const deliveryColumns = "id, device_id, event, url, body, status, attempts, response_status, error, created_at"

func scanDelivery(row scanner) (Delivery, error) {
	var d Delivery
	var createdAt int64
	err := row.Scan(&d.ID, &d.DeviceID, &d.Event, &d.URL, &d.Body, &d.Status, &d.Attempts, &d.ResponseStatus, &d.Error, &createdAt)
	d.CreatedAt = fromMillis(createdAt)

	return d, err
}

func (s *Store) Deliveries(ctx context.Context) ([]Delivery, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+deliveryColumns+" FROM deliveries ORDER BY rowid DESC")

	return collect(rows, err, scanDelivery)
}

func (s *Store) Delivery(ctx context.Context, id string) (Delivery, error) {
	delivery, err := scanDelivery(s.db.QueryRowContext(ctx, "SELECT "+deliveryColumns+" FROM deliveries WHERE id = ?", id))

	return delivery, notFound(err)
}

// SaveDelivery adds the delivery, or updates its outcome when it exists.
func (s *Store) SaveDelivery(ctx context.Context, d Delivery) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO deliveries (`+deliveryColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET status = excluded.status, attempts = excluded.attempts,
			response_status = excluded.response_status, error = excluded.error`,
		d.ID, d.DeviceID, d.Event, d.URL, d.Body, d.Status, d.Attempts, d.ResponseStatus, d.Error, millis(d.CreatedAt))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM deliveries WHERE rowid <= (SELECT max(rowid) FROM deliveries) - ?", maxLogEntries)
	s.notify(TopicDeliveries)

	return err
}

func (s *Store) ClearDeliveries(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM deliveries WHERE status != 'pending'")
	s.notify(TopicDeliveries)

	return err
}

// AbandonDeliveries fails what was still pending when Wapit stopped, since retries live in memory.
func (s *Store) AbandonDeliveries(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE deliveries SET status = 'failed', error = 'Wapit berhenti sebelum webhook terkirim.' WHERE status = 'pending'")

	return err
}
