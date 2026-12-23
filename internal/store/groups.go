package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Group struct {
	DeviceID     string             `json:"device_id"`
	JID          string             `json:"jid"`
	Name         string             `json:"name"`
	NameSetAt    time.Time          `json:"name_set_at"`
	Topic        string             `json:"topic"`
	TopicSetAt   time.Time          `json:"topic_set_at"`
	OwnerJID     string             `json:"owner_jid"`
	InviteCode   string             `json:"invite_code"`
	CreatedAt    time.Time          `json:"created_at"`
	Participants []GroupParticipant `json:"participants"`
}

type GroupParticipant struct {
	JID          string    `json:"jid"`
	DisplayName  string    `json:"display_name"`
	IsAdmin      bool      `json:"is_admin"`
	IsSuperAdmin bool      `json:"is_super_admin"`
	CreatedAt    time.Time `json:"created_at"`
}

const groupColumns = "device_id, jid, name, name_set_at, topic, topic_set_at, owner_jid, invite_code, created_at"

func scanGroup(row scanner) (Group, error) {
	var g Group
	var nameSetAt, topicSetAt, createdAt int64
	if err := row.Scan(&g.DeviceID, &g.JID, &g.Name, &nameSetAt, &g.Topic, &topicSetAt, &g.OwnerJID, &g.InviteCode, &createdAt); err != nil {
		return g, err
	}
	g.NameSetAt = fromMillis(nameSetAt)
	if topicSetAt > 0 {
		g.TopicSetAt = fromMillis(topicSetAt)
	}
	g.CreatedAt = fromMillis(createdAt)
	g.Participants = []GroupParticipant{}

	return g, nil
}

func scanParticipant(row scanner) (GroupParticipant, error) {
	var p GroupParticipant
	var isAdmin, isSuperAdmin int
	var createdAt int64
	if err := row.Scan(&p.JID, &p.DisplayName, &isAdmin, &isSuperAdmin, &createdAt); err != nil {
		return p, err
	}
	p.IsAdmin, p.IsSuperAdmin = isAdmin != 0, isSuperAdmin != 0
	p.CreatedAt = fromMillis(createdAt)

	return p, nil
}

func (s *Store) Groups(ctx context.Context, deviceID string) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT "+groupColumns+" FROM groups WHERE (?1 = '' OR device_id = ?1) ORDER BY lower(name), jid", deviceID)
	groups, err := collect(rows, err, scanGroup)
	if err != nil || len(groups) == 0 {
		return groups, err
	}

	type key struct{ deviceID, jid string }
	index := make(map[key]int, len(groups))
	for i, g := range groups {
		index[key{g.DeviceID, g.JID}] = i
	}

	pRows, err := s.db.QueryContext(ctx, `
		SELECT device_id, group_jid, jid, display_name, is_admin, is_super_admin, created_at
		FROM group_participants
		WHERE (?1 = '' OR device_id = ?1)
		ORDER BY is_super_admin DESC, is_admin DESC, jid`, deviceID)
	if err != nil {
		return nil, err
	}
	defer pRows.Close()

	for pRows.Next() {
		var devID, groupJID string
		var p GroupParticipant
		var isAdmin, isSuperAdmin int
		var createdAt int64
		if err := pRows.Scan(&devID, &groupJID, &p.JID, &p.DisplayName, &isAdmin, &isSuperAdmin, &createdAt); err != nil {
			return nil, err
		}
		p.IsAdmin, p.IsSuperAdmin, p.CreatedAt = isAdmin != 0, isSuperAdmin != 0, fromMillis(createdAt)
		if idx, ok := index[key{devID, groupJID}]; ok {
			groups[idx].Participants = append(groups[idx].Participants, p)
		}
	}

	return groups, pRows.Err()
}

func (s *Store) Group(ctx context.Context, deviceID, jid string) (Group, error) {
	group, err := scanGroup(s.db.QueryRowContext(ctx,
		"SELECT "+groupColumns+" FROM groups WHERE device_id = ? AND jid = ?", deviceID, jid))
	if err != nil {
		return group, notFound(err)
	}
	group.Participants, err = s.groupParticipants(ctx, deviceID, jid)

	return group, err
}

func (s *Store) GroupByInviteCode(ctx context.Context, code string) (Group, error) {
	if code == "" {
		return Group{}, ErrNotFound
	}
	group, err := scanGroup(s.db.QueryRowContext(ctx,
		"SELECT "+groupColumns+" FROM groups WHERE invite_code = ? ORDER BY created_at LIMIT 1", code))
	if err != nil {
		return group, notFound(err)
	}
	group.Participants, err = s.groupParticipants(ctx, group.DeviceID, group.JID)

	return group, err
}

func (s *Store) groupParticipants(ctx context.Context, deviceID, groupJID string) ([]GroupParticipant, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT jid, display_name, is_admin, is_super_admin, created_at
		FROM group_participants
		WHERE device_id = ? AND group_jid = ?
		ORDER BY is_super_admin DESC, is_admin DESC, jid`, deviceID, groupJID)

	return collect(rows, err, scanParticipant)
}

func (s *Store) GroupParticipant(ctx context.Context, deviceID, groupJID, jid string) (GroupParticipant, error) {
	p, err := scanParticipant(s.db.QueryRowContext(ctx, `
		SELECT jid, display_name, is_admin, is_super_admin, created_at
		FROM group_participants
		WHERE device_id = ? AND group_jid = ? AND jid = ?`, deviceID, groupJID, jid))

	return p, notFound(err)
}

func (s *Store) CreateGroup(ctx context.Context, group Group) (Group, error) {
	now := time.Now().UTC()
	if group.CreatedAt.IsZero() {
		group.CreatedAt = now
	}
	if group.NameSetAt.IsZero() {
		group.NameSetAt = now
	}
	var topicSetAt int64
	if group.Topic != "" {
		if group.TopicSetAt.IsZero() {
			group.TopicSetAt = now
		}
		topicSetAt = millis(group.TopicSetAt)
	}

	err := s.transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO groups (`+groupColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			group.DeviceID, group.JID, group.Name, millis(group.NameSetAt), group.Topic, topicSetAt,
			group.OwnerJID, group.InviteCode, millis(group.CreatedAt))
		if err != nil {
			return err
		}
		for _, p := range group.Participants {
			createdAt := p.CreatedAt
			if createdAt.IsZero() {
				createdAt = now
			}
			_, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO group_participants (device_id, group_jid, jid, display_name, is_admin, is_super_admin, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				group.DeviceID, group.JID, p.JID, p.DisplayName, boolInt(p.IsAdmin || p.IsSuperAdmin), boolInt(p.IsSuperAdmin), millis(createdAt))
			if err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return group, err
	}
	s.notify(TopicGroups)

	return s.Group(ctx, group.DeviceID, group.JID)
}

func (s *Store) UpdateGroupName(ctx context.Context, deviceID, jid, name string) error {
	err := changed(s.db.ExecContext(ctx,
		"UPDATE groups SET name = ?, name_set_at = ? WHERE device_id = ? AND jid = ?",
		name, millis(time.Now().UTC()), deviceID, jid))
	if err == nil {
		s.notify(TopicGroups)
	}

	return err
}

func (s *Store) UpdateGroupTopic(ctx context.Context, deviceID, jid, topic string) error {
	err := changed(s.db.ExecContext(ctx,
		"UPDATE groups SET topic = ?, topic_set_at = ? WHERE device_id = ? AND jid = ?",
		topic, millis(time.Now().UTC()), deviceID, jid))
	if err == nil {
		s.notify(TopicGroups)
	}

	return err
}

func (s *Store) SetGroupInviteCode(ctx context.Context, deviceID, jid, code string) error {
	err := changed(s.db.ExecContext(ctx,
		"UPDATE groups SET invite_code = ? WHERE device_id = ? AND jid = ?",
		code, deviceID, jid))
	if err == nil {
		s.notify(TopicGroups)
	}

	return err
}

func (s *Store) DeleteGroup(ctx context.Context, deviceID, jid string) error {
	err := changed(s.db.ExecContext(ctx, "DELETE FROM groups WHERE device_id = ? AND jid = ?", deviceID, jid))
	if err == nil {
		s.notify(TopicGroups)
	}

	return err
}

func groupExistsTx(ctx context.Context, tx *sql.Tx, deviceID, groupJID string) error {
	var exists int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM groups WHERE device_id = ? AND jid = ?", deviceID, groupJID).Scan(&exists)

	return notFound(err)
}

// AddGroupParticipants inserts new members and returns the JIDs that were actually added.
func (s *Store) AddGroupParticipants(ctx context.Context, deviceID, groupJID string, participants []GroupParticipant) ([]string, error) {
	now := millis(time.Now().UTC())
	var added []string
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		if err := groupExistsTx(ctx, tx, deviceID, groupJID); err != nil {
			return err
		}
		for _, p := range participants {
			res, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO group_participants (device_id, group_jid, jid, display_name, is_admin, is_super_admin, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				deviceID, groupJID, p.JID, p.DisplayName, boolInt(p.IsAdmin || p.IsSuperAdmin), boolInt(p.IsSuperAdmin), now)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				added = append(added, p.JID)
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(added) > 0 {
		s.notify(TopicGroups)
	}

	return added, nil
}

// RemoveGroupParticipants removes members and returns the JIDs that were actually removed.
func (s *Store) RemoveGroupParticipants(ctx context.Context, deviceID, groupJID string, jids []string) ([]string, error) {
	var removed []string
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		if err := groupExistsTx(ctx, tx, deviceID, groupJID); err != nil {
			return err
		}
		for _, jid := range jids {
			res, err := tx.ExecContext(ctx,
				"DELETE FROM group_participants WHERE device_id = ? AND group_jid = ? AND jid = ?",
				deviceID, groupJID, jid)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				removed = append(removed, jid)
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(removed) > 0 {
		s.notify(TopicGroups)
	}

	return removed, nil
}

// SetGroupParticipantsAdmin updates admin flags for existing members.
// It returns matched (members present in the group) and updated (members whose admin status changed).
func (s *Store) SetGroupParticipantsAdmin(ctx context.Context, deviceID, groupJID string, jids []string, admin bool) (matched, updated []string, err error) {
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		if err := groupExistsTx(ctx, tx, deviceID, groupJID); err != nil {
			return err
		}
		for _, jid := range jids {
			var current int
			err := tx.QueryRowContext(ctx,
				"SELECT is_admin FROM group_participants WHERE device_id = ? AND group_jid = ? AND jid = ?",
				deviceID, groupJID, jid).Scan(&current)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			matched = append(matched, jid)
			if (current != 0) == admin {
				continue
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE group_participants
				SET is_admin = ?, is_super_admin = CASE WHEN ? = 0 THEN 0 ELSE is_super_admin END
				WHERE device_id = ? AND group_jid = ? AND jid = ?`,
				boolInt(admin), boolInt(admin), deviceID, groupJID, jid); err != nil {
				return err
			}
			updated = append(updated, jid)
		}

		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(updated) > 0 {
		s.notify(TopicGroups)
	}

	return matched, updated, nil
}

func (s *Store) UpdateGroupParticipantName(ctx context.Context, deviceID, groupJID, jid, displayName string) error {
	err := changed(s.db.ExecContext(ctx,
		"UPDATE group_participants SET display_name = ? WHERE device_id = ? AND group_jid = ? AND jid = ?",
		displayName, deviceID, groupJID, jid))
	if err == nil {
		s.notify(TopicGroups)
	}

	return err
}

func boolInt(v bool) int {
	if v {
		return 1
	}

	return 0
}
