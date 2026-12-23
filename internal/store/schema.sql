CREATE TABLE IF NOT EXISTS devices (
  id TEXT PRIMARY KEY,
  phone TEXT NOT NULL DEFAULT '',
  webhook TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS messages (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  id TEXT NOT NULL UNIQUE,
  device_id TEXT NOT NULL,
  chat TEXT NOT NULL,
  sender TEXT NOT NULL DEFAULT '',
  sender_name TEXT NOT NULL DEFAULT '',
  direction TEXT NOT NULL,
  type TEXT NOT NULL,
  body TEXT NOT NULL,
  media TEXT NOT NULL DEFAULT 'null',
  reply_to TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  seen INTEGER NOT NULL DEFAULT 0,
  request TEXT NOT NULL DEFAULT 'null',
  headers TEXT NOT NULL DEFAULT 'null',
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS messages_chat ON messages (device_id, chat, seq);

CREATE TABLE IF NOT EXISTS groups (
  device_id TEXT NOT NULL,
  jid TEXT NOT NULL,
  name TEXT NOT NULL,
  name_set_at INTEGER NOT NULL,
  topic TEXT NOT NULL DEFAULT '',
  topic_set_at INTEGER NOT NULL DEFAULT 0,
  owner_jid TEXT NOT NULL DEFAULT '',
  invite_code TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  PRIMARY KEY (device_id, jid)
);

CREATE TABLE IF NOT EXISTS group_participants (
  device_id TEXT NOT NULL,
  group_jid TEXT NOT NULL,
  jid TEXT NOT NULL,
  display_name TEXT NOT NULL DEFAULT '',
  is_admin INTEGER NOT NULL DEFAULT 0,
  is_super_admin INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (device_id, group_jid, jid),
  FOREIGN KEY (device_id, group_jid) REFERENCES groups (device_id, jid) ON DELETE CASCADE
);

-- Kept apart from messages so that a retry is still recognized after its message was pruned.
CREATE TABLE IF NOT EXISTS idempotency_keys (
  sender TEXT NOT NULL,
  key TEXT NOT NULL,
  chat TEXT NOT NULL,
  message_id TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (sender, key)
);

CREATE TABLE IF NOT EXISTS faults (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  device_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  delay_seconds INTEGER NOT NULL DEFAULT 0,
  remaining INTEGER,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS requests (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  method TEXT NOT NULL,
  path TEXT NOT NULL,
  device_id TEXT NOT NULL,
  status INTEGER NOT NULL,
  code TEXT NOT NULL,
  message TEXT NOT NULL,
  fault TEXT NOT NULL,
  body TEXT NOT NULL,
  duration_ms INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS deliveries (
  id TEXT PRIMARY KEY,
  device_id TEXT NOT NULL,
  event TEXT NOT NULL,
  url TEXT NOT NULL,
  body TEXT NOT NULL,
  status TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  response_status INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
