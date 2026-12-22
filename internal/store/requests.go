package store

import (
	"context"
	"time"
)

const maxLogEntries = 500

// Request is one call that the application made to the GoWA API.
type Request struct {
	ID         int64     `json:"id"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	DeviceID   string    `json:"device_id"`
	Status     int       `json:"status"`
	Code       string    `json:"code"`
	Message    string    `json:"message"`
	Fault      FaultKind `json:"fault"`
	Body       string    `json:"body"`
	DurationMS int64     `json:"duration_ms"`
	CreatedAt  time.Time `json:"created_at"`
}

func (s *Store) Requests(ctx context.Context) ([]Request, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, method, path, device_id, status, code, message, fault, body, duration_ms, created_at
		FROM requests ORDER BY id DESC`)

	return collect(rows, err, func(row scanner) (Request, error) {
		var r Request
		var createdAt int64
		err := row.Scan(&r.ID, &r.Method, &r.Path, &r.DeviceID, &r.Status, &r.Code, &r.Message, &r.Fault, &r.Body, &r.DurationMS, &createdAt)
		r.CreatedAt = fromMillis(createdAt)

		return r, err
	})
}

func (s *Store) LogRequest(ctx context.Context, r Request) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO requests (method, path, device_id, status, code, message, fault, body, duration_ms, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Method, r.Path, r.DeviceID, r.Status, r.Code, r.Message, r.Fault, r.Body, r.DurationMS, millis(time.Now()))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "DELETE FROM requests WHERE id <= (SELECT max(id) FROM requests) - ?", maxLogEntries)
	s.notify(TopicRequests)

	return err
}

func (s *Store) ClearRequests(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM requests")
	s.notify(TopicRequests)

	return err
}
