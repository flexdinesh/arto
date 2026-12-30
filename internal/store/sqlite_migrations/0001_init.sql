-- SQLite baseline (ADR 0025, ADR 0028), for either mode. Tables take the
-- same shape as on Postgres (internal/store/migrations). Timestamps are
-- integer Unix microseconds, flags 0/1, bytea columns blobs and jsonb columns
-- JSON text.

-- Users. A user without an email is a credential-free owner (the local
-- installation owner); accounts have both email columns.
CREATE TABLE users (
  id                TEXT PRIMARY KEY,
  display_name      TEXT NOT NULL,
  created_at        INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL,
  email             TEXT,
  email_normalized  TEXT CHECK ((email IS NULL) = (email_normalized IS NULL)),
  email_verified_at INTEGER,
  role              TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'admin')),
  disabled_at       INTEGER
) STRICT;
CREATE UNIQUE INDEX users_email_normalized_key ON users (email_normalized);

-- The persisted mode is claimed on first start (ADR 0023): deployed by the
-- web app, local by the local service's bootstrap.
CREATE TABLE installation (
  id                 INTEGER PRIMARY KEY CHECK (id = 1),
  mode               TEXT CHECK (mode IN ('local', 'deployed')),
  owner_id           TEXT REFERENCES users(id),
  bootstrap_complete INTEGER NOT NULL DEFAULT 0 CHECK (bootstrap_complete IN (0, 1)),
  CHECK (owner_id IS NULL OR mode IS 'local'),
  CHECK (NOT bootstrap_complete OR mode IS NOT NULL),
  CHECK (mode IS NOT 'local' OR NOT bootstrap_complete OR owner_id IS NOT NULL)
) STRICT;
INSERT INTO installation (id) VALUES (1);

CREATE TABLE personas (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  handle      TEXT NOT NULL,
  name        TEXT NOT NULL,
  brief       TEXT NOT NULL DEFAULT '',
  archived_at INTEGER,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL,
  UNIQUE (user_id, handle),
  UNIQUE (user_id, id)
) STRICT;
CREATE INDEX personas_user_idx ON personas (user_id, archived_at);

CREATE TABLE post_preferences (
  user_id            TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  new_posts_unlisted INTEGER NOT NULL CHECK (new_posts_unlisted IN (0, 1)),
  updated_at         INTEGER NOT NULL
) STRICT;

-- seq is the stable rowid used by FTS. id is the public identity.
CREATE TABLE posts (
  seq             INTEGER PRIMARY KEY AUTOINCREMENT,
  id              TEXT NOT NULL UNIQUE,
  user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  persona_id      INTEGER NOT NULL,
  slug            TEXT NOT NULL,
  title           TEXT NOT NULL DEFAULT '',
  summary         TEXT NOT NULL DEFAULT '',
  body_markdown   TEXT NOT NULL,
  body_html       TEXT NOT NULL,
  body_text       TEXT NOT NULL,
  render_version  INTEGER NOT NULL,
  cover_image_url TEXT NOT NULL DEFAULT '',
  canonical_url   TEXT NOT NULL DEFAULT '',
  status          TEXT NOT NULL CHECK (status IN ('draft', 'published')),
  visibility      TEXT NOT NULL CHECK (visibility IN ('private', 'unlisted')),
  version         INTEGER NOT NULL DEFAULT 1,
  word_count      INTEGER NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL,
  published_at    INTEGER,
  format          TEXT NOT NULL DEFAULT 'article' CHECK (format IN ('article', 'slides', 'html')),
  artifact_html   TEXT NOT NULL DEFAULT '',
  FOREIGN KEY (user_id, persona_id) REFERENCES personas(user_id, id),
  CHECK (length(CAST(artifact_html AS BLOB)) <= 1048576 AND
         ((format = 'html' AND length(trim(artifact_html)) > 0) OR
          (format <> 'html' AND artifact_html = '')))
) STRICT;
CREATE INDEX posts_user_feed_idx ON posts (user_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_persona_feed_idx ON posts (user_id, persona_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_updated_idx ON posts (user_id, updated_at DESC, id DESC);
CREATE INDEX posts_user_created_idx ON posts (user_id, created_at DESC, id DESC);
CREATE INDEX posts_user_published_idx ON posts (user_id, published_at DESC, id DESC);
CREATE INDEX posts_user_title_idx ON posts (user_id, lower(title), id);
CREATE INDEX posts_render_version_idx ON posts (render_version);

CREATE TABLE post_revisions (
  post_id       TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  version       INTEGER NOT NULL,
  title         TEXT NOT NULL,
  summary       TEXT NOT NULL,
  body_markdown TEXT NOT NULL,
  status        TEXT NOT NULL CHECK (status IN ('draft', 'published')),
  visibility    TEXT NOT NULL CHECK (visibility IN ('private', 'unlisted')),
  edit_note     TEXT NOT NULL DEFAULT '',
  via           TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  format        TEXT NOT NULL DEFAULT 'article' CHECK (format IN ('article', 'slides', 'html')),
  artifact_html TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (post_id, version),
  CHECK (length(CAST(artifact_html AS BLOB)) <= 1048576 AND
         ((format = 'html' AND length(trim(artifact_html)) > 0) OR
          (format <> 'html' AND artifact_html = '')))
) STRICT;

-- Search the rendered plain text. Callers join rowid to posts.seq and scope
-- results to the owner. The FTS column order supports weighted ranking.
CREATE VIRTUAL TABLE posts_fts USING fts5 (
  title,
  summary,
  persona,
  body_text,
  tokenize = 'porter unicode61 remove_diacritics 2',
  prefix = '2 3'
);

CREATE TRIGGER posts_fts_insert AFTER INSERT ON posts BEGIN
  INSERT INTO posts_fts (rowid, title, summary, persona, body_text)
  SELECT new.seq, new.title, new.summary, a.handle || ' ' || a.name, new.body_text
  FROM personas a WHERE a.id = new.persona_id;
END;

CREATE TRIGGER posts_fts_update AFTER UPDATE OF title, summary, persona_id, body_text ON posts BEGIN
  UPDATE posts_fts
  SET title = new.title, summary = new.summary, body_text = new.body_text,
      persona = (SELECT handle || ' ' || name FROM personas WHERE id = new.persona_id)
  WHERE rowid = new.seq;
END;

CREATE TRIGGER posts_fts_delete AFTER DELETE ON posts BEGIN
  DELETE FROM posts_fts WHERE rowid = old.seq;
END;

CREATE TRIGGER posts_fts_persona AFTER UPDATE OF handle, name ON personas BEGIN
  UPDATE posts_fts SET persona = new.handle || ' ' || new.name
  WHERE rowid IN (SELECT seq FROM posts WHERE user_id = new.user_id AND persona_id = new.id);
END;

-- Images are deduplicated by content; each user who uploads one owns it,
-- with their own alt text. The bytes live in the blob store (ADR 0025):
-- storage_key names the one stored copy, random and never reused.
CREATE TABLE images (
  id           TEXT PRIMARY KEY,
  content_type TEXT NOT NULL,
  ext          TEXT NOT NULL,
  width        INTEGER NOT NULL,
  height       INTEGER NOT NULL,
  size         INTEGER NOT NULL,
  storage_key  TEXT NOT NULL,
  created_at   INTEGER NOT NULL
) STRICT;
CREATE INDEX images_created_idx ON images (created_at DESC, id DESC);
CREATE UNIQUE INDEX images_storage_key_idx ON images (storage_key);

CREATE TABLE image_owners (
  image_id   TEXT NOT NULL REFERENCES images(id) ON DELETE CASCADE,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  alt        TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  PRIMARY KEY (image_id, user_id)
) STRICT;
CREATE INDEX image_owners_user_idx ON image_owners (user_id, created_at DESC);

-- Desktop first-publish notices (local mode).
CREATE TABLE native_publish_preferences (
  id      INTEGER PRIMARY KEY CHECK (id = 1),
  enabled INTEGER NOT NULL CHECK (enabled IN (0, 1))
) STRICT;
INSERT INTO native_publish_preferences (id, enabled) VALUES (1, 0);

CREATE TABLE native_publish_outbox (
  post_id      TEXT PRIMARY KEY REFERENCES posts(id) ON DELETE CASCADE,
  title        TEXT NOT NULL,
  published_at INTEGER NOT NULL
) STRICT;
CREATE INDEX native_publish_outbox_order ON native_publish_outbox (published_at, post_id);

-- Deployed mode: accounts, sessions, invites, tokens, instance settings,
-- OAuth and Web Push.

-- Passwords live in their own table so accounts from other identity
-- providers need no hash.
CREATE TABLE password_credentials (
  user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  hash       TEXT NOT NULL, -- PHC-encoded argon2id
  updated_at INTEGER NOT NULL
) STRICT;

-- Members sign in with Google, linked by Google's stable subject id.
CREATE TABLE google_identities (
  subject       TEXT PRIMARY KEY,
  user_id       TEXT NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
  email         TEXT NOT NULL, -- as Google reported it at signup
  created_at    INTEGER NOT NULL,
  last_login_at INTEGER
) STRICT;

-- Only the SHA-256 of a session token is stored.
CREATE TABLE sessions (
  token_hash   BLOB PRIMARY KEY CHECK (length(token_hash) = 32),
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  user_agent   TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL
) STRICT;
CREATE INDEX sessions_user_idx ON sessions (user_id);

-- Single-use links: email-locked signup invites and admin set-password links.
CREATE TABLE invites (
  id               TEXT PRIMARY KEY,
  token_hash       BLOB NOT NULL UNIQUE,
  kind             TEXT NOT NULL CHECK (kind IN ('signup', 'set_password')),
  email_normalized TEXT NOT NULL DEFAULT '',
  user_id          TEXT REFERENCES users(id) ON DELETE CASCADE,
  created_by       TEXT NOT NULL REFERENCES users(id),
  created_at       INTEGER NOT NULL,
  expires_at       INTEGER NOT NULL,
  used_at          INTEGER,
  revoked_at       INTEGER
) STRICT;
CREATE INDEX invites_kind_created_idx ON invites (kind, created_at DESC);
CREATE INDEX invites_user_idx ON invites (user_id);
CREATE INDEX invites_created_by_idx ON invites (created_by);

-- Personal access tokens (only the SHA-256 is stored).
CREATE TABLE tokens (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind         TEXT NOT NULL CHECK (kind IN ('pat')),
  name         TEXT NOT NULL,
  token_hash   BLOB NOT NULL UNIQUE,
  scopes       TEXT NOT NULL,
  created_at   INTEGER NOT NULL,
  expires_at   INTEGER,
  last_used_at INTEGER,
  revoked_at   INTEGER
) STRICT;
CREATE INDEX tokens_user_idx ON tokens (user_id, created_at DESC);

-- Web signup policy (one row) and the hashed first-admin setup token.
CREATE TABLE instance_settings (
  singleton       INTEGER PRIMARY KEY DEFAULT 1 CHECK (singleton = 1),
  password_signup INTEGER NOT NULL DEFAULT 1 CHECK (password_signup IN (0, 1)),
  signup_open     INTEGER NOT NULL DEFAULT 1 CHECK (signup_open IN (0, 1)),
  updated_at      INTEGER,
  updated_by      TEXT REFERENCES users(id) ON DELETE SET NULL
) STRICT;
INSERT INTO instance_settings (singleton) VALUES (1);

CREATE TABLE setup_token (
  singleton  INTEGER PRIMARY KEY DEFAULT 1 CHECK (singleton = 1),
  token_hash BLOB NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL
) STRICT;

-- OAuth (ADR 0007). Public-client registrations and Client ID Metadata
-- Document cache entries.
CREATE TABLE oauth_clients (
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  metadata_url  TEXT NOT NULL,
  redirect_uris TEXT NOT NULL CHECK (json_valid(redirect_uris) AND json_type(redirect_uris) = 'array'),
  grant_types   TEXT NOT NULL CHECK (json_valid(grant_types) AND json_type(grant_types) = 'array'),
  created_at    INTEGER NOT NULL,
  expires_at    INTEGER NOT NULL
) STRICT;
CREATE INDEX oauth_clients_expiry_idx ON oauth_clients (expires_at);

-- Kept separately from cache entries so metadata expiration cannot end grants.
CREATE TABLE oauth_connections (
  id                  TEXT PRIMARY KEY,
  user_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id           TEXT NOT NULL,
  client_name         TEXT NOT NULL,
  resource            TEXT NOT NULL,
  scopes              TEXT NOT NULL CHECK (scopes = 'mcp'),
  created_at          INTEGER NOT NULL,
  last_used_at        INTEGER,
  expires_at          INTEGER NOT NULL,
  absolute_expires_at INTEGER NOT NULL,
  revoked_at          INTEGER
) STRICT;
CREATE INDEX oauth_connections_user_idx ON oauth_connections (user_id, created_at DESC, id DESC);
CREATE INDEX oauth_connections_expiry_idx ON oauth_connections (absolute_expires_at);

CREATE TABLE oauth_consents (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id  TEXT NOT NULL,
  scopes     TEXT NOT NULL CHECK (scopes = 'mcp'),
  expires_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, client_id, scopes)
) STRICT;

-- Only the hash of a Fosite credential signature, never the bearer token.
-- Code/refresh rows survive consumption until the family's absolute expiry.
CREATE TABLE oauth_sessions (
  kind           TEXT NOT NULL CHECK (kind IN ('code', 'access', 'refresh', 'pkce')),
  signature_hash BLOB NOT NULL CHECK (length(signature_hash) = 32),
  request_id     TEXT NOT NULL,
  connection_id  TEXT NOT NULL REFERENCES oauth_connections(id) ON DELETE CASCADE,
  user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id      TEXT NOT NULL,
  data           BLOB NOT NULL CHECK (length(data) <= 32768),
  created_at     INTEGER NOT NULL,
  expires_at     INTEGER NOT NULL,
  retain_until   INTEGER NOT NULL,
  used_at        INTEGER,
  PRIMARY KEY (kind, signature_hash)
) STRICT;
CREATE INDEX oauth_sessions_request_idx ON oauth_sessions (kind, request_id);
CREATE INDEX oauth_sessions_connection_idx ON oauth_sessions (connection_id);
CREATE INDEX oauth_sessions_user_idx ON oauth_sessions (user_id);
CREATE INDEX oauth_sessions_cleanup_idx ON oauth_sessions (retain_until);

CREATE TABLE oauth_pending (
  id           TEXT PRIMARY KEY,
  client_id    TEXT NOT NULL,
  browser_hash BLOB NOT NULL CHECK (length(browser_hash) = 32),
  data         BLOB NOT NULL CHECK (length(data) <= 32768),
  created_at   INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL
) STRICT;
CREATE INDEX oauth_pending_expiry_idx ON oauth_pending (expires_at);

-- One persistent signing key shared across restarts.
CREATE TABLE oauth_keys (
  id       INTEGER PRIMARY KEY CHECK (id = 1),
  hmac_key BLOB NOT NULL CHECK (length(hmac_key) = 32)
) STRICT;

-- Web Push (ADR 0012). One VAPID key pair, never rotated: subscriptions are
-- bound to the public key. Deliveries are River jobs (0002_river).
CREATE TABLE push_keys (
  id          INTEGER PRIMARY KEY CHECK (id = 1),
  public_key  TEXT NOT NULL, -- base64url, uncompressed P-256 point
  private_key TEXT NOT NULL, -- base64url
  created_at  INTEGER NOT NULL
) STRICT;

-- A browser's push subscription, bound to the session that turned it on:
-- signing out, a password change or account removal deletes it.
CREATE TABLE push_subscriptions (
  id              TEXT PRIMARY KEY,
  user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  session_hash    BLOB NOT NULL REFERENCES sessions(token_hash) ON DELETE CASCADE,
  endpoint        TEXT NOT NULL UNIQUE,
  p256dh          TEXT NOT NULL,
  auth            TEXT NOT NULL,
  label           TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL,
  last_success_at INTEGER
) STRICT;
CREATE INDEX push_subscriptions_user_idx ON push_subscriptions (user_id, created_at);
CREATE INDEX push_subscriptions_session_idx ON push_subscriptions (session_hash);
