package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type FaultKind string

const (
	FaultUnauthorized FaultKind = "unauthorized"
	FaultServerError  FaultKind = "server_error"
	FaultLoggedOut    FaultKind = "logged_out"
	FaultTimeout      FaultKind = "timeout"
	FaultSlow         FaultKind = "slow"
)

func (k FaultKind) Valid() bool {
	switch k {
	case FaultUnauthorized, FaultServerError, FaultLoggedOut, FaultTimeout, FaultSlow:
		return true
	}

	return false
}

// Fault makes the next sends fail on purpose.
type Fault struct {
	ID int64 `json:"id"`
	// DeviceID is empty when the fault applies to every device.
	DeviceID     string    `json:"device_id"`
	Kind         FaultKind `json:"kind"`
	DelaySeconds int       `json:"delay_seconds"`
	// Remaining counts the sends still to affect; it is nil until the fault is turned off by hand.
	Remaining *int      `json:"remaining"`
	CreatedAt time.Time `json:"created_at"`
}

const faultColumns = "id, device_id, kind, delay_seconds, remaining, created_at"

func scanFault(row scanner) (Fault, error) {
	var f Fault
	var createdAt int64
	err := row.Scan(&f.ID, &f.DeviceID, &f.Kind, &f.DelaySeconds, &f.Remaining, &createdAt)
	f.CreatedAt = fromMillis(createdAt)

	return f, err
}

func (s *Store) Faults(ctx context.Context) ([]Fault, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+faultColumns+" FROM faults ORDER BY id")

	return collect(rows, err, scanFault)
}

func (s *Store) AddFault(ctx context.Context, fault Fault) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO faults (device_id, kind, delay_seconds, remaining, created_at) VALUES (?, ?, ?, ?, ?)",
		fault.DeviceID, fault.Kind, fault.DelaySeconds, fault.Remaining, millis(time.Now()))
	if err == nil {
		s.notify(TopicFaults)
	}

	return err
}

func (s *Store) DeleteFault(ctx context.Context, id int64) error {
	err := changed(s.db.ExecContext(ctx, "DELETE FROM faults WHERE id = ?", id))
	if err == nil {
		s.notify(TopicFaults)
	}

	return err
}

// TakeFault uses up one turn of the oldest fault for the device. It returns nil when there is none.
func (s *Store) TakeFault(ctx context.Context, deviceID string) (*Fault, error) {
	var fault Fault
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		var err error
		fault, err = scanFault(tx.QueryRowContext(ctx, "SELECT "+faultColumns+" FROM faults WHERE device_id IN ('', ?) ORDER BY id LIMIT 1", deviceID))
		if err != nil || fault.Remaining == nil {
			return err
		}
		if *fault.Remaining <= 1 {
			_, err = tx.ExecContext(ctx, "DELETE FROM faults WHERE id = ?", fault.ID)
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE faults SET remaining = remaining - 1 WHERE id = ?", fault.ID)
		}

		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if fault.Remaining != nil {
		s.notify(TopicFaults)
	}

	return &fault, nil
}
