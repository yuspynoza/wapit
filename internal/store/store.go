// Package store keeps everything Wapit captures in one SQLite file.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

var ErrNotFound = errors.New("not found")

// Topic names what changed, so that open pages know what to load again.
type Topic string

const (
	TopicDevices    Topic = "devices"
	TopicGroups     Topic = "groups"
	TopicMessages   Topic = "messages"
	TopicFaults     Topic = "faults"
	TopicRequests   Topic = "requests"
	TopicDeliveries Topic = "deliveries"
)

type Options struct {
	Path string
	// MaxMessages is how many messages to keep; 0 keeps all of them.
	MaxMessages int
}

type Store struct {
	db          *sql.DB
	mediaDir    string
	maxMessages int

	mu          sync.Mutex
	subscribers map[*Subscription]struct{}
}

// Subscription collects changes until they are read, so a slow reader never misses one.
type Subscription struct {
	store   *Store
	changed chan struct{}
	pending map[Topic]bool
}

func Open(opts Options) (*Store, error) {
	path, err := filepath.Abs(opts.Path)
	if err != nil {
		return nil, err
	}
	mediaDir := filepath.Join(filepath.Dir(path), "media")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data folder: %w", err)
	}

	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "_busy_timeout=5000&_journal_mode=WAL&_foreign_keys=1"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	// One connection makes every transaction run on its own, so checks such as the idempotency
	// lookup cannot race.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("prepare database %s: %w", path, err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate database %s: %w", path, err)
	}

	return &Store{db: db, mediaDir: mediaDir, maxMessages: opts.MaxMessages, subscribers: map[*Subscription]struct{}{}}, nil
}

// migrate adds columns introduced after the first release so existing databases upgrade in place.
func migrate(db *sql.DB) error {
	rows, err := db.Query("PRAGMA table_info(messages)")
	if err != nil {
		return err
	}
	defer rows.Close()

	columns := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, kind string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &kind, &notNull, &dflt, &pk); err != nil {
			return err
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, col := range []struct {
		name string
		ddl  string
	}{
		{"sender", "ALTER TABLE messages ADD COLUMN sender TEXT NOT NULL DEFAULT ''"},
		{"sender_name", "ALTER TABLE messages ADD COLUMN sender_name TEXT NOT NULL DEFAULT ''"},
	} {
		if !columns[col.name] {
			if _, err := db.Exec(col.ddl); err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Subscribe() *Subscription {
	sub := &Subscription{store: s, changed: make(chan struct{}, 1), pending: map[Topic]bool{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subscribers[sub] = struct{}{}

	return sub
}

// Changed receives a value when Take has something to return.
func (sub *Subscription) Changed() <-chan struct{} {
	return sub.changed
}

// Take returns what changed since the last call.
func (sub *Subscription) Take() []Topic {
	sub.store.mu.Lock()
	defer sub.store.mu.Unlock()
	topics := slices.Sorted(maps.Keys(sub.pending))
	clear(sub.pending)

	return topics
}

func (sub *Subscription) Close() {
	sub.store.mu.Lock()
	defer sub.store.mu.Unlock()
	delete(sub.store.subscribers, sub)
}

func (s *Store) notify(topics ...Topic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sub := range s.subscribers {
		for _, topic := range topics {
			sub.pending[topic] = true
		}
		select {
		case sub.changed <- struct{}{}:
		default:
		}
	}
}

func (s *Store) transaction(ctx context.Context, run func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := run(tx); err != nil {
		return err
	}

	return tx.Commit()
}

type scanner interface{ Scan(dest ...any) error }

func collect[T any](rows *sql.Rows, err error, scan func(scanner) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}

	return items, rows.Err()
}

func changed(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrNotFound)
	}

	return nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}

	return err
}

func millis(t time.Time) int64      { return t.UnixMilli() }
func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
