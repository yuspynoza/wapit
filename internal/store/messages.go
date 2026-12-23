package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"uuid"
)

// ErrKeyReused reports an idempotency key that already belongs to a message for someone else.
var ErrKeyReused = errors.New("idempotency key reused")

const (
	DirectionOut = "out"
	DirectionIn  = "in"

	StatusSent      = "sent"
	StatusDelivered = "delivered"
	StatusRead      = "read"
)

type Message struct {
	Seq      int64  `json:"seq"`
	ID       string `json:"id"`
	DeviceID string `json:"device_id"`
	// Chat is the other side's JID (a user JID for 1-on-1 chats, or a @g.us JID for groups).
	Chat       string `json:"chat"`
	Sender     string `json:"sender"`
	SenderName string `json:"sender_name"`
	Direction  string `json:"direction"`
	Type       string `json:"type"`
	Body       string `json:"body"`
	Media      *Media `json:"media"`
	// ReplyTo is the id of the quoted message, if any.
	ReplyTo string `json:"reply_to"`
	Status  string `json:"status"`
	// Request and Headers are what the application sent; they are null for incoming messages.
	Request   json.RawMessage `json:"request"`
	Headers   json.RawMessage `json:"headers"`
	CreatedAt time.Time       `json:"created_at"`
}

type Media struct {
	// File is a name in the media folder. It is empty when the application only gave a URL.
	File string `json:"file,omitempty"`
	URL  string `json:"url,omitempty"`
	Name string `json:"name,omitempty"`
	Mime string `json:"mime,omitempty"`
	Size int64  `json:"size,omitempty"`
}

type Chat struct {
	DeviceID string  `json:"device_id"`
	Chat     string  `json:"chat"`
	Name     string  `json:"name,omitempty"`
	Count    int     `json:"count"`
	Unseen   int     `json:"unseen"`
	Last     Message `json:"last"`
}

const (
	messageColumns  = "seq, id, device_id, chat, sender, sender_name, direction, type, body, media, reply_to, status, request, headers, created_at"
	mMessageColumns = "m.seq, m.id, m.device_id, m.chat, m.sender, m.sender_name, m.direction, m.type, m.body, m.media, m.reply_to, m.status, m.request, m.headers, m.created_at"
)

func scanMessage(row scanner) (Message, error) {
	var m Message

	return m, scanMessageInto(row, &m)
}

func scanMessageInto(row scanner, m *Message, more ...any) error {
	var media, request, headers string
	var createdAt int64
	dest := []any{&m.Seq, &m.ID, &m.DeviceID, &m.Chat, &m.Sender, &m.SenderName, &m.Direction, &m.Type, &m.Body, &media, &m.ReplyTo, &m.Status, &request, &headers, &createdAt}
	if err := row.Scan(append(dest, more...)...); err != nil {
		return err
	}
	m.Request, m.Headers, m.CreatedAt = json.RawMessage(request), json.RawMessage(headers), fromMillis(createdAt)

	return json.Unmarshal([]byte(media), &m.Media)
}

// AddMessage stores a message. When the sender already used key for the same chat, it returns the
// first message's id and replayed is true.
func (s *Store) AddMessage(ctx context.Context, message Message, sender, key string) (id string, replayed bool, err error) {
	media, err := json.Marshal(message.Media)
	if err != nil {
		return "", false, err
	}
	now := time.Now()
	var pruned []string

	err = s.transaction(ctx, func(tx *sql.Tx) error {
		if key != "" {
			var chat string
			err := tx.QueryRowContext(ctx, "SELECT chat, message_id FROM idempotency_keys WHERE sender = ? AND key = ?", sender, key).Scan(&chat, &id)
			switch {
			case err == nil && chat != message.Chat:
				return ErrKeyReused
			case err == nil:
				replayed = true
				return nil
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO idempotency_keys (sender, key, chat, message_id, created_at) VALUES (?, ?, ?, ?, ?)",
				sender, key, message.Chat, message.ID, millis(now)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM idempotency_keys WHERE created_at < ?", millis(now.Add(-7*24*time.Hour))); err != nil {
				return err
			}
		}

		id = message.ID
		_, err := tx.ExecContext(ctx, `INSERT INTO messages (id, device_id, chat, sender, sender_name, direction, type, body, media, reply_to, status, seen, request, headers, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			message.ID, message.DeviceID, message.Chat, message.Sender, message.SenderName, message.Direction, message.Type, message.Body, string(media), message.ReplyTo, message.Status,
			message.Direction == DirectionIn, orNull(message.Request), orNull(message.Headers), millis(now))
		if err != nil || s.maxMessages <= 0 {
			return err
		}
		pruned, err = deleteMessages(ctx, tx, "seq <= (SELECT seq FROM messages ORDER BY seq DESC LIMIT 1 OFFSET ?)", s.maxMessages)

		return err
	})
	if err != nil || replayed {
		return id, replayed, err
	}
	s.removeMedia(pruned)
	s.notify(TopicMessages)

	return id, false, nil
}

func orNull(value json.RawMessage) string {
	if len(value) == 0 {
		return "null"
	}

	return string(value)
}

func (s *Store) Message(ctx context.Context, id string) (Message, error) {
	message, err := scanMessage(s.db.QueryRowContext(ctx, "SELECT "+messageColumns+" FROM messages WHERE id = ?", id))

	return message, notFound(err)
}

func (s *Store) Messages(ctx context.Context, deviceID, chat string) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+messageColumns+" FROM messages WHERE device_id = ? AND chat = ? ORDER BY seq", deviceID, chat)

	return collect(rows, err, scanMessage)
}

// Chats lists conversations, newest first. With search, Last is the newest message that matches the
// text or the number.
func (s *Store) Chats(ctx context.Context, deviceID, search string) ([]Chat, error) {
	like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(search) + "%"
	// Numbers are stored as bare digits, but people type them as "+62 812-3456" or "0812-3456".
	digits := regexp.MustCompile(`[\s+()-]`).ReplaceAllString(search, "")
	if strings.HasPrefix(digits, "0") {
		digits = "62" + digits[1:]
	}
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		digits = "\x00"
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT `+mMessageColumns+`,
			coalesce(g.name, ''),
			(SELECT count(*) FROM messages c WHERE c.device_id = m.device_id AND c.chat = m.chat),
			(SELECT count(*) FROM messages c WHERE c.device_id = m.device_id AND c.chat = m.chat AND c.seen = 0)
		FROM messages m
		LEFT JOIN groups g ON g.device_id = m.device_id AND g.jid = m.chat
		WHERE m.seq IN (
			SELECT max(ms.seq) FROM messages ms
			LEFT JOIN groups gs ON gs.device_id = ms.device_id AND gs.jid = ms.chat
			WHERE (?1 = '' OR ms.device_id = ?1)
				AND (?2 = '%%' OR ms.body LIKE ?2 ESCAPE '\' OR instr(ms.chat, ?3) > 0 OR coalesce(gs.name, '') LIKE ?2 ESCAPE '\')
			GROUP BY ms.device_id, ms.chat
		)
		ORDER BY m.seq DESC`, deviceID, like, digits)

	return collect(rows, err, func(row scanner) (Chat, error) {
		var c Chat
		err := scanMessageInto(row, &c.Last, &c.Name, &c.Count, &c.Unseen)
		c.DeviceID, c.Chat = c.Last.DeviceID, c.Last.Chat

		return c, err
	})
}

func (s *Store) MarkSeen(ctx context.Context, deviceID, chat string) error {
	err := changed(s.db.ExecContext(ctx, "UPDATE messages SET seen = 1 WHERE device_id = ? AND chat = ? AND seen = 0", deviceID, chat))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err == nil {
		s.notify(TopicMessages)
	}

	return err
}

// Acknowledge moves outgoing messages forward to delivered or read; it never moves one back.
func (s *Store) Acknowledge(ctx context.Context, id, status string) (moved bool, err error) {
	from := "'" + StatusSent + "'"
	if status == StatusRead {
		from += ", '" + StatusDelivered + "'"
	}
	err = changed(s.db.ExecContext(ctx, "UPDATE messages SET status = ? WHERE id = ? AND direction = 'out' AND status IN ("+from+")", status, id))
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err == nil {
		s.notify(TopicMessages)
	}

	return err == nil, err
}

// Clear empties the inbox and forgets idempotency keys, so that the same test can run again.
// An empty deviceID clears every device; an empty chat clears the whole device.
func (s *Store) Clear(ctx context.Context, deviceID, chat string) error {
	var files []string
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		// Clearing everything also forgets the keys of messages that were pruned before.
		if _, err := tx.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE (?1 = '' AND ?2 = '') OR message_id IN
			(SELECT id FROM messages WHERE (?1 = '' OR device_id = ?1) AND (?2 = '' OR chat = ?2))`, deviceID, chat); err != nil {
			return err
		}
		var err error
		files, err = deleteMessages(ctx, tx, "(?1 = '' OR device_id = ?1) AND (?2 = '' OR chat = ?2)", deviceID, chat)

		return err
	})
	if err != nil {
		return err
	}
	s.removeMedia(files)
	s.notify(TopicMessages)

	return nil
}

func deleteMessages(ctx context.Context, tx *sql.Tx, where string, args ...any) (files []string, err error) {
	rows, err := tx.QueryContext(ctx, "DELETE FROM messages WHERE "+where+" RETURNING coalesce(json_extract(media, '$.file'), '')", args...)

	return collect(rows, err, func(row scanner) (string, error) {
		var file string

		return file, row.Scan(&file)
	})
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (s *Store) SaveMedia(name, mime string, content io.Reader) (*Media, error) {
	clean := strings.Trim(unsafeName.ReplaceAllString(filepath.Base(name), "_"), "._")
	if len(clean) > 80 {
		clean = clean[len(clean)-80:]
	}
	file := fmt.Sprintf("%d-%s-%s", time.Now().Unix(), uuid.New(), clean)

	out, err := os.Create(filepath.Join(s.mediaDir, file))
	if err != nil {
		return nil, err
	}
	size, err := io.Copy(out, content)
	if err = errors.Join(err, out.Close()); err != nil {
		s.removeMedia([]string{file})
		return nil, err
	}

	return &Media{File: file, Name: name, Mime: mime, Size: size}, nil
}

func (s *Store) MediaPath(file string) string {
	return filepath.Join(s.mediaDir, filepath.Base(file))
}

// DiscardMedia removes a file whose message was never stored.
func (s *Store) DiscardMedia(media *Media) {
	if media != nil {
		s.removeMedia([]string{media.File})
	}
}

func (s *Store) removeMedia(files []string) {
	for _, file := range files {
		if file != "" {
			_ = os.Remove(s.MediaPath(file))
		}
	}
}
