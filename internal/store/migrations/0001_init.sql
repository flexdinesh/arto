-- Postgres baseline (ADR 0013, ADR 0028). Times are timestamptz (UTC,
-- microseconds); ids the app generates stay text; enums are text with a CHECK.

-- Search: English stemming with accents folded and no stop words.
-- unaccent is a trusted extension: the database owner may create it.
CREATE EXTENSION IF NOT EXISTS unaccent;
CREATE TEXT SEARCH DICTIONARY arto_stem (TEMPLATE = snowball, Language = english);
CREATE TEXT SEARCH CONFIGURATION arto_search (COPY = english);
ALTER TEXT SEARCH CONFIGURATION arto_search
  ALTER MAPPING FOR asciihword, asciiword, hword_asciipart, hword, hword_part, word
  WITH unaccent, arto_stem;

-- Users. A user without an email is a credential-free owner (the local
-- installation owner); accounts have both email columns. Passwords live in
-- their own table so accounts from other identity providers need no hash.
CREATE TABLE users (
  id                text PRIMARY KEY,
  email             text,
  email_normalized  text UNIQUE,
  email_verified_at timestamptz,
  display_name      text NOT NULL,
  role              text NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'admin')),
  disabled_at       timestamptz,
  created_at        timestamptz NOT NULL,
  updated_at        timestamptz NOT NULL,
  CONSTRAINT users_email_pair_check CHECK ((email IS NULL) = (email_normalized IS NULL))
);

CREATE TABLE password_credentials (
  user_id    text PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  hash       text NOT NULL, -- PHC-encoded argon2id
  updated_at timestamptz NOT NULL
);

-- Members sign in with Google, linked by Google's stable subject id.
CREATE TABLE google_identities (
  subject       text PRIMARY KEY,
  user_id       text NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
  email         text NOT NULL, -- as Google reported it at signup
  created_at    timestamptz NOT NULL,
  last_login_at timestamptz
);

-- Only the SHA-256 of a session token is stored.
CREATE TABLE sessions (
  token_hash   bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
  user_id      text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  user_agent   text NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL,
  last_seen_at timestamptz NOT NULL,
  expires_at   timestamptz NOT NULL
);
CREATE INDEX sessions_user_idx ON sessions (user_id);

-- Single-use links: email-locked signup invites and admin set-password links.
CREATE TABLE invites (
  id               text PRIMARY KEY,
  token_hash       bytea NOT NULL UNIQUE,
  kind             text NOT NULL CHECK (kind IN ('signup', 'set_password')),
  email_normalized text NOT NULL DEFAULT '',
  user_id          text REFERENCES users(id) ON DELETE CASCADE,
  created_by       text NOT NULL REFERENCES users(id),
  created_at       timestamptz NOT NULL,
  expires_at       timestamptz NOT NULL,
  used_at          timestamptz,
  revoked_at       timestamptz
);
CREATE INDEX invites_kind_created_idx ON invites (kind, created_at DESC);
CREATE INDEX invites_user_idx ON invites (user_id);
CREATE INDEX invites_created_by_idx ON invites (created_by);

-- Personal access tokens (only the SHA-256 is stored).
CREATE TABLE tokens (
  id           text PRIMARY KEY,
  user_id      text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind IN ('pat')),
  name         text NOT NULL,
  token_hash   bytea NOT NULL UNIQUE,
  scopes       text NOT NULL,
  created_at   timestamptz NOT NULL,
  expires_at   timestamptz,
  last_used_at timestamptz,
  revoked_at   timestamptz
);
CREATE INDEX tokens_user_idx ON tokens (user_id, created_at DESC);

-- Web signup policy (one row) and the hashed first-admin setup token, so
-- every replica and restart honours the same link.
CREATE TABLE instance_settings (
  singleton       boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  password_signup boolean NOT NULL DEFAULT true,
  signup_open     boolean NOT NULL DEFAULT true,
  updated_at      timestamptz,
  updated_by      text REFERENCES users(id) ON DELETE SET NULL
);
INSERT INTO instance_settings (singleton) VALUES (true);

CREATE TABLE setup_token (
  singleton  boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  token_hash bytea NOT NULL,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);

-- One installation record on both engines (SQLite has the same shape). The
-- persisted mode is claimed on first start (ADR 0023): deployed by the web
-- app, local by the local service's bootstrap.
CREATE TABLE installation (
  id                 integer PRIMARY KEY CHECK (id = 1),
  mode               text CHECK (mode IN ('local', 'deployed')),
  owner_id           text REFERENCES users(id),
  bootstrap_complete boolean NOT NULL DEFAULT false,
  CHECK (owner_id IS NULL OR mode IS NOT DISTINCT FROM 'local'),
  CHECK (NOT bootstrap_complete OR mode IS NOT NULL),
  CHECK (mode IS DISTINCT FROM 'local' OR NOT bootstrap_complete OR owner_id IS NOT NULL)
);
INSERT INTO installation (id) VALUES (1);

-- Personas belong to a user and carry a writing brief.
CREATE TABLE personas (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id     text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  handle      text NOT NULL,
  name        text NOT NULL,
  brief       text NOT NULL DEFAULT '',
  archived_at timestamptz,
  created_at  timestamptz NOT NULL,
  updated_at  timestamptz NOT NULL,
  UNIQUE (user_id, handle)
);
CREATE INDEX personas_user_idx ON personas (user_id, archived_at);

-- seq is the internal key search rows hang off; id is the public identity.
-- A post is an article, a slide deck (the same markdown body split at
-- top-level ---) or an HTML artifact. HTML source is executable data,
-- separate from the sanitized Markdown explanation.
CREATE TABLE posts (
  seq             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  id              text NOT NULL UNIQUE,
  user_id         text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  persona_id      bigint NOT NULL REFERENCES personas(id),
  slug            text NOT NULL,
  title           text NOT NULL DEFAULT '',
  summary         text NOT NULL DEFAULT '',
  body_markdown   text NOT NULL,
  body_html       text NOT NULL,
  body_text       text NOT NULL,
  render_version  integer NOT NULL,
  cover_image_url text NOT NULL DEFAULT '',
  canonical_url   text NOT NULL DEFAULT '',
  status          text NOT NULL CHECK (status IN ('draft', 'published')),
  visibility      text NOT NULL CHECK (visibility IN ('private', 'unlisted')),
  version         integer NOT NULL DEFAULT 1,
  word_count      integer NOT NULL DEFAULT 0,
  created_at      timestamptz NOT NULL,
  updated_at      timestamptz NOT NULL,
  published_at    timestamptz,
  format          text NOT NULL DEFAULT 'article' CHECK (format IN ('article', 'slides', 'html')),
  artifact_html   text NOT NULL DEFAULT '',
  CONSTRAINT posts_artifact_html_check CHECK (
    octet_length(artifact_html) <= 1048576 AND
    ((format = 'html' AND length(btrim(artifact_html)) > 0) OR
     (format <> 'html' AND artifact_html = ''))
  )
);
CREATE INDEX posts_user_feed_idx ON posts (user_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_persona_feed_idx ON posts (user_id, persona_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_updated_idx ON posts (user_id, updated_at DESC, id DESC);
CREATE INDEX posts_user_created_idx ON posts (user_id, created_at DESC, id DESC);
CREATE INDEX posts_user_published_idx ON posts (user_id, published_at DESC, id DESC);
CREATE INDEX posts_user_title_idx ON posts (user_id, lower(title), id);
CREATE INDEX posts_persona_idx ON posts (persona_id);
CREATE INDEX posts_render_version_idx ON posts (render_version);

-- Revisions retain exactly the source and format each version used.
CREATE TABLE post_revisions (
  post_id       text NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  version       integer NOT NULL,
  title         text NOT NULL,
  summary       text NOT NULL,
  body_markdown text NOT NULL,
  status        text NOT NULL,
  visibility    text NOT NULL CHECK (visibility IN ('private', 'unlisted')),
  edit_note     text NOT NULL DEFAULT '',
  via           text NOT NULL DEFAULT '',
  created_at    timestamptz NOT NULL,
  format        text NOT NULL DEFAULT 'article' CHECK (format IN ('article', 'slides', 'html')),
  artifact_html text NOT NULL DEFAULT '',
  PRIMARY KEY (post_id, version),
  CONSTRAINT post_revisions_artifact_html_check CHECK (
    octet_length(artifact_html) <= 1048576 AND
    ((format = 'html' AND length(btrim(artifact_html)) > 0) OR
     (format <> 'html' AND artifact_html = ''))
  )
);

-- One weighted search document per post, written with the post
-- (posts.NewPostgresIndex): title A, summary B, persona handle and name C,
-- body D.
CREATE TABLE post_search (
  post_seq bigint PRIMARY KEY REFERENCES posts(seq) ON DELETE CASCADE,
  document tsvector NOT NULL
);
CREATE INDEX post_search_document_idx ON post_search USING gin (document);

-- Per-user post preferences; no row means the defaults.
CREATE TABLE post_preferences (
  user_id            text PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  new_posts_unlisted boolean NOT NULL,
  updated_at         timestamptz NOT NULL
);

-- Images are deduplicated by content (id = sha256 prefix); each user who
-- uploads one owns it, with their own alt text. The bytes live in the blob
-- store (ADR 0025): storage_key names the one stored copy, random and never
-- reused.
CREATE TABLE images (
  id           text PRIMARY KEY,
  content_type text NOT NULL,
  ext          text NOT NULL,
  width        integer NOT NULL,
  height       integer NOT NULL,
  size         integer NOT NULL,
  storage_key  text NOT NULL,
  created_at   timestamptz NOT NULL
);
CREATE INDEX images_created_idx ON images (created_at DESC, id DESC);
CREATE UNIQUE INDEX images_storage_key_idx ON images (storage_key);

CREATE TABLE image_owners (
  image_id   text NOT NULL REFERENCES images(id) ON DELETE CASCADE,
  user_id    text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  alt        text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL,
  PRIMARY KEY (image_id, user_id)
);
CREATE INDEX image_owners_user_idx ON image_owners (user_id, created_at DESC);

-- OAuth (ADR 0007). Public-client registrations and Client ID Metadata
-- Document cache entries.
CREATE TABLE oauth_clients (
  id            text PRIMARY KEY,
  name          text NOT NULL,
  metadata_url  text NOT NULL,
  redirect_uris jsonb NOT NULL CHECK (jsonb_typeof(redirect_uris) = 'array'),
  grant_types   jsonb NOT NULL CHECK (jsonb_typeof(grant_types) = 'array'),
  created_at    timestamptz NOT NULL,
  expires_at    timestamptz NOT NULL
);
CREATE INDEX oauth_clients_expiry_idx ON oauth_clients (expires_at);

-- Kept separately from cache entries so metadata expiration cannot end grants.
CREATE TABLE oauth_connections (
  id                  text PRIMARY KEY,
  user_id             text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id           text NOT NULL,
  client_name         text NOT NULL,
  resource            text NOT NULL,
  scopes              text NOT NULL CHECK (scopes = 'mcp'),
  created_at          timestamptz NOT NULL,
  last_used_at        timestamptz,
  expires_at          timestamptz NOT NULL,
  absolute_expires_at timestamptz NOT NULL,
  revoked_at          timestamptz
);
CREATE INDEX oauth_connections_user_idx ON oauth_connections (user_id, created_at DESC, id DESC);
CREATE INDEX oauth_connections_expiry_idx ON oauth_connections (absolute_expires_at);

CREATE TABLE oauth_consents (
  user_id    text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id  text NOT NULL,
  scopes     text NOT NULL CHECK (scopes = 'mcp'),
  expires_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, client_id, scopes)
);

-- Only the hash of a Fosite credential signature, never the bearer token.
-- Code/refresh rows survive consumption until the family's absolute expiry.
CREATE TABLE oauth_sessions (
  kind           text NOT NULL CHECK (kind IN ('code', 'access', 'refresh', 'pkce')),
  signature_hash bytea NOT NULL CHECK (octet_length(signature_hash) = 32),
  request_id     text NOT NULL,
  connection_id  text NOT NULL REFERENCES oauth_connections(id) ON DELETE CASCADE,
  user_id        text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id      text NOT NULL,
  data           bytea NOT NULL CHECK (octet_length(data) <= 32768),
  created_at     timestamptz NOT NULL,
  expires_at     timestamptz NOT NULL,
  retain_until   timestamptz NOT NULL,
  used_at        timestamptz,
  PRIMARY KEY (kind, signature_hash)
);
CREATE INDEX oauth_sessions_request_idx ON oauth_sessions (kind, request_id);
CREATE INDEX oauth_sessions_connection_idx ON oauth_sessions (connection_id);
CREATE INDEX oauth_sessions_user_idx ON oauth_sessions (user_id);
CREATE INDEX oauth_sessions_cleanup_idx ON oauth_sessions (retain_until);

CREATE TABLE oauth_pending (
  id           text PRIMARY KEY,
  client_id    text NOT NULL,
  browser_hash bytea NOT NULL CHECK (octet_length(browser_hash) = 32),
  data         bytea NOT NULL CHECK (octet_length(data) <= 32768),
  created_at   timestamptz NOT NULL,
  expires_at   timestamptz NOT NULL
);
CREATE INDEX oauth_pending_expiry_idx ON oauth_pending (expires_at);

-- One persistent signing key shared across restarts and instances.
CREATE TABLE oauth_keys (
  id       integer PRIMARY KEY CHECK (id = 1),
  hmac_key bytea NOT NULL CHECK (octet_length(hmac_key) = 32)
);

-- Web Push (ADR 0012). One VAPID key pair, never rotated: subscriptions are
-- bound to the public key. Deliveries are River jobs (0002_river).
CREATE TABLE push_keys (
  id          integer PRIMARY KEY CHECK (id = 1),
  public_key  text NOT NULL, -- base64url, uncompressed P-256 point
  private_key text NOT NULL, -- base64url
  created_at  timestamptz NOT NULL
);

-- A browser's push subscription, bound to the session that turned it on:
-- signing out, a password change or account removal deletes it.
CREATE TABLE push_subscriptions (
  id              text PRIMARY KEY,
  user_id         text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  session_hash    bytea NOT NULL REFERENCES sessions(token_hash) ON DELETE CASCADE,
  endpoint        text NOT NULL UNIQUE,
  p256dh          text NOT NULL,
  auth            text NOT NULL,
  label           text NOT NULL DEFAULT '',
  created_at      timestamptz NOT NULL,
  last_success_at timestamptz
);
CREATE INDEX push_subscriptions_user_idx ON push_subscriptions (user_id, created_at);
CREATE INDEX push_subscriptions_session_idx ON push_subscriptions (session_hash);

-- Desktop first-publish notices (local mode on either engine).
CREATE TABLE native_publish_preferences (
  id      integer PRIMARY KEY CHECK (id = 1),
  enabled boolean NOT NULL
);
INSERT INTO native_publish_preferences (id, enabled) VALUES (1, false);

CREATE TABLE native_publish_outbox (
  post_id      text PRIMARY KEY REFERENCES posts(id) ON DELETE CASCADE,
  title        text NOT NULL,
  published_at bigint NOT NULL -- Unix microseconds
);
CREATE INDEX native_publish_outbox_order ON native_publish_outbox (published_at, post_id);
