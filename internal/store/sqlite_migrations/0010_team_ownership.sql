-- Team-owned content (ADR 0042). Same shape and data rules as on Postgres:
-- personal teams are gone; when any account exists, one default team (id and
-- slug 'default') holds everything that had no team and every account joins
-- it, instance admins (and the local owner) as its admins. Artifacts shared
-- with a team (0009) move into that team with visibility 'team'; unlisted
-- becomes link (local installations: private). A fresh database gets no team
-- until /setup or the local bootstrap. Changing keys and checks rebuilds the
-- tables; the migration runner disables cascading foreign keys and checks
-- every reference before commit.

-- Teams.
CREATE TABLE teams_v10 (
  id                 TEXT PRIMARY KEY,
  slug               TEXT NOT NULL UNIQUE CHECK (length(slug) BETWEEN 2 AND 40),
  name               TEXT NOT NULL CHECK (length(name) > 0),
  default_visibility TEXT NOT NULL DEFAULT 'private' CHECK (default_visibility IN ('private', 'team')),
  created_at         INTEGER NOT NULL,
  updated_at         INTEGER NOT NULL
) STRICT;
INSERT INTO teams_v10 (id, slug, name, default_visibility, created_at, updated_at)
SELECT id, 'team-' || id, name, 'private', created_at, updated_at FROM teams WHERE kind = 'shared';
INSERT INTO teams_v10 (id, slug, name, default_visibility, created_at, updated_at)
SELECT 'default', 'default', 'Default team', 'private', created_at, created_at
FROM (SELECT min(created_at) AS created_at FROM users) WHERE created_at IS NOT NULL;
DROP TABLE teams;
ALTER TABLE teams_v10 RENAME TO teams;

CREATE TABLE team_members_v10 (
  team_id    TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role       TEXT NOT NULL CHECK (role IN ('admin', 'member')),
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (team_id, user_id)
) STRICT;
INSERT INTO team_members_v10 (team_id, user_id, role, created_at, updated_at)
SELECT team_id, user_id, CASE WHEN role = 'owner' THEN 'admin' ELSE role END, created_at, updated_at
FROM team_members;
INSERT INTO team_members_v10 (team_id, user_id, role, created_at, updated_at)
SELECT 'default', id, CASE WHEN role = 'admin' THEN 'admin' ELSE 'member' END, created_at, created_at
FROM users WHERE EXISTS (SELECT 1 FROM teams WHERE id = 'default');
DROP TABLE team_members;
ALTER TABLE team_members_v10 RENAME TO team_members;
CREATE INDEX team_members_user_idx ON team_members (user_id, team_id);

CREATE TABLE team_invites_v10 (
  id               TEXT PRIMARY KEY,
  token_hash       BLOB NOT NULL UNIQUE,
  team_id          TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  role             TEXT NOT NULL CHECK (role IN ('admin', 'member')),
  email_normalized TEXT NOT NULL CHECK (length(email_normalized) > 0),
  created_by       TEXT NOT NULL REFERENCES users(id),
  created_at       INTEGER NOT NULL,
  expires_at       INTEGER NOT NULL,
  used_at          INTEGER,
  revoked_at       INTEGER
) STRICT;
INSERT INTO team_invites_v10 (id, token_hash, team_id, role, email_normalized, created_by, created_at,
  expires_at, used_at, revoked_at)
SELECT id, token_hash, team_id, CASE WHEN role = 'owner' THEN 'admin' ELSE role END, email_normalized,
  created_by, created_at, expires_at, used_at, revoked_at
FROM team_invites;
DROP TABLE team_invites;
ALTER TABLE team_invites_v10 RENAME TO team_invites;
CREATE UNIQUE INDEX team_invites_live_idx ON team_invites (team_id, email_normalized)
  WHERE used_at IS NULL AND revoked_at IS NULL;
CREATE INDEX team_invites_created_by_idx ON team_invites (created_by);

CREATE TABLE installation_v10 (
  id                 INTEGER PRIMARY KEY CHECK (id = 1),
  mode               TEXT CHECK (mode IN ('local', 'deployed')),
  owner_id           TEXT REFERENCES users(id),
  bootstrap_complete INTEGER NOT NULL DEFAULT 0 CHECK (bootstrap_complete IN (0, 1)),
  team_id            TEXT REFERENCES teams(id),
  CHECK (owner_id IS NULL OR mode IS 'local'),
  CHECK (NOT bootstrap_complete OR mode IS NOT NULL),
  CHECK (mode IS NOT 'local' OR NOT bootstrap_complete OR owner_id IS NOT NULL),
  CHECK (mode IS NOT 'local' OR NOT bootstrap_complete OR team_id IS NOT NULL)
) STRICT;
INSERT INTO installation_v10 (id, mode, owner_id, bootstrap_complete, team_id)
SELECT id, mode, owner_id, bootstrap_complete, (SELECT id FROM teams WHERE id = 'default') FROM installation;
DROP TABLE installation;
ALTER TABLE installation_v10 RENAME TO installation;

-- Posts: the team is the shared team for team posts, otherwise the default.
-- FTS rowids are post sequence numbers. Preserve the rows and the sequence
-- high-water mark, which can exceed the highest remaining row.
CREATE TABLE posts_v10 (
  seq             INTEGER PRIMARY KEY AUTOINCREMENT,
  id              TEXT NOT NULL UNIQUE,
  user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  team_id         TEXT NOT NULL REFERENCES teams(id),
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
  visibility      TEXT NOT NULL CHECK (visibility IN ('private', 'team', 'link')),
  version         INTEGER NOT NULL DEFAULT 1,
  word_count      INTEGER NOT NULL DEFAULT 0,
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL,
  published_at    INTEGER,
  format          TEXT NOT NULL DEFAULT 'article' CHECK (format IN ('article', 'slides', 'html', 'markdown')),
  artifact_html   TEXT NOT NULL DEFAULT '',
  FOREIGN KEY (user_id, persona_id) REFERENCES personas(user_id, id),
  CHECK (length(CAST(artifact_html AS BLOB)) <= 1048576 AND
         ((format = 'html' AND length(trim(artifact_html)) > 0) OR
          (format <> 'html' AND artifact_html = '')))
) STRICT;
INSERT INTO posts_v10 (seq, id, user_id, team_id, persona_id, slug, title, summary, body_markdown, body_html,
  body_text, render_version, cover_image_url, canonical_url, status, visibility, version, word_count,
  created_at, updated_at, published_at, format, artifact_html)
SELECT seq, id, user_id,
  CASE WHEN visibility = 'team' THEN audience_team_id ELSE 'default' END,
  persona_id, slug, title, summary, body_markdown, body_html,
  body_text, render_version, cover_image_url, canonical_url, status,
  CASE WHEN visibility <> 'unlisted' THEN visibility
       WHEN EXISTS (SELECT 1 FROM installation WHERE mode = 'local') THEN 'private'
       ELSE 'link' END,
  version, word_count, created_at, updated_at, published_at, format, artifact_html
FROM posts;
DELETE FROM sqlite_sequence WHERE name = 'posts_v10';
UPDATE sqlite_sequence SET name = 'posts_v10' WHERE name = 'posts';

-- The persona trigger lives on another table and refers to posts by name.
DROP TRIGGER posts_fts_persona;
DROP TABLE posts;
ALTER TABLE posts_v10 RENAME TO posts;
CREATE INDEX posts_user_feed_idx ON posts (user_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_persona_feed_idx ON posts (user_id, persona_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_updated_idx ON posts (user_id, updated_at DESC, id DESC);
CREATE INDEX posts_user_created_idx ON posts (user_id, created_at DESC, id DESC);
CREATE INDEX posts_user_published_idx ON posts (user_id, published_at DESC, id DESC);
CREATE INDEX posts_user_title_idx ON posts (user_id, lower(title), id);
CREATE INDEX posts_render_version_idx ON posts (render_version);
CREATE INDEX posts_team_updated_idx ON posts (team_id, updated_at DESC, id DESC);
CREATE INDEX posts_team_user_updated_idx ON posts (team_id, user_id, updated_at DESC, id DESC);

-- Revisions keep their team snapshot as history.
CREATE TABLE post_revisions_v10 (
  post_id            TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  version            INTEGER NOT NULL,
  title              TEXT NOT NULL,
  summary            TEXT NOT NULL,
  body_markdown      TEXT NOT NULL,
  status             TEXT NOT NULL CHECK (status IN ('draft', 'published')),
  visibility         TEXT NOT NULL CHECK (visibility IN ('private', 'team', 'link')),
  edit_note          TEXT NOT NULL DEFAULT '',
  via                TEXT NOT NULL DEFAULT '',
  created_at         INTEGER NOT NULL,
  format             TEXT NOT NULL DEFAULT 'article' CHECK (format IN ('article', 'slides', 'html', 'markdown')),
  artifact_html      TEXT NOT NULL DEFAULT '',
  audience_team_id   TEXT,
  audience_team_name TEXT,
  PRIMARY KEY (post_id, version),
  CHECK (length(CAST(artifact_html AS BLOB)) <= 1048576 AND
         ((format = 'html' AND length(trim(artifact_html)) > 0) OR
          (format <> 'html' AND artifact_html = ''))),
  CHECK ((visibility = 'team') = (audience_team_id IS NOT NULL AND audience_team_name IS NOT NULL) AND
         (audience_team_id IS NULL) = (audience_team_name IS NULL))
) STRICT;
INSERT INTO post_revisions_v10 (post_id, version, title, summary, body_markdown, status, visibility,
  edit_note, via, created_at, format, artifact_html, audience_team_id, audience_team_name)
SELECT post_id, version, title, summary, body_markdown, status,
  CASE WHEN visibility <> 'unlisted' THEN visibility
       WHEN EXISTS (SELECT 1 FROM installation WHERE mode = 'local') THEN 'private'
       ELSE 'link' END,
  edit_note, via, created_at, format, artifact_html, audience_team_id, audience_team_name
FROM post_revisions;
DROP TABLE post_revisions;
ALTER TABLE post_revisions_v10 RENAME TO post_revisions;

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

-- New-post visibility per member and team; no row means the team default.
CREATE TABLE team_post_preferences (
  team_id            TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  default_visibility TEXT NOT NULL CHECK (default_visibility IN ('private', 'team', 'link')),
  updated_at         INTEGER NOT NULL,
  PRIMARY KEY (team_id, user_id)
) STRICT;
CREATE INDEX team_post_preferences_user_idx ON team_post_preferences (user_id);
INSERT INTO team_post_preferences (team_id, user_id, default_visibility, updated_at)
SELECT 'default', user_id, CASE
    WHEN new_posts_unlisted AND NOT EXISTS (SELECT 1 FROM installation WHERE mode = 'local') THEN 'link'
    ELSE 'private' END, updated_at
FROM post_preferences;
DROP TABLE post_preferences;

-- Team publish notifications per member and team; no row means on.
CREATE TABLE team_notification_preferences (
  team_id      TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  publish_push INTEGER NOT NULL CHECK (publish_push IN (0, 1)),
  updated_at   INTEGER NOT NULL,
  PRIMARY KEY (team_id, user_id)
) STRICT;
CREATE INDEX team_notification_preferences_user_idx ON team_notification_preferences (user_id);

-- The media library is per team and member.
CREATE TABLE image_owners_v10 (
  image_id   TEXT NOT NULL REFERENCES images(id) ON DELETE CASCADE,
  team_id    TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  alt        TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  PRIMARY KEY (image_id, team_id, user_id)
) STRICT;
INSERT INTO image_owners_v10 (image_id, team_id, user_id, alt, created_at)
SELECT image_id, 'default', user_id, alt, created_at FROM image_owners;
DROP TABLE image_owners;
ALTER TABLE image_owners_v10 RENAME TO image_owners;
CREATE INDEX image_owners_user_idx ON image_owners (user_id, created_at DESC);
CREATE INDEX image_owners_team_user_idx ON image_owners (team_id, user_id, created_at DESC);

-- An OAuth grant acts as one member of one team.
CREATE TABLE oauth_connections_v10 (
  id                  TEXT PRIMARY KEY,
  user_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  team_id             TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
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
INSERT INTO oauth_connections_v10 (id, user_id, team_id, client_id, client_name, resource, scopes, created_at,
  last_used_at, expires_at, absolute_expires_at, revoked_at)
SELECT id, user_id, 'default', client_id, client_name, resource, scopes, created_at,
  last_used_at, expires_at, absolute_expires_at, revoked_at
FROM oauth_connections;
DROP TABLE oauth_connections;
ALTER TABLE oauth_connections_v10 RENAME TO oauth_connections;
CREATE INDEX oauth_connections_user_idx ON oauth_connections (user_id, created_at DESC, id DESC);
CREATE INDEX oauth_connections_expiry_idx ON oauth_connections (absolute_expires_at);
CREATE INDEX oauth_connections_team_idx ON oauth_connections (team_id);

CREATE TABLE oauth_consents_v10 (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  team_id    TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  client_id  TEXT NOT NULL,
  scopes     TEXT NOT NULL CHECK (scopes = 'mcp'),
  expires_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, team_id, client_id, scopes)
) STRICT;
INSERT INTO oauth_consents_v10 (user_id, team_id, client_id, scopes, expires_at)
SELECT user_id, 'default', client_id, scopes, expires_at FROM oauth_consents;
DROP TABLE oauth_consents;
ALTER TABLE oauth_consents_v10 RENAME TO oauth_consents;

-- Signup invites admit into a team with a role.
CREATE TABLE invites_v10 (
  id               TEXT PRIMARY KEY,
  token_hash       BLOB NOT NULL UNIQUE,
  kind             TEXT NOT NULL CHECK (kind IN ('signup', 'set_password')),
  email_normalized TEXT NOT NULL DEFAULT '',
  user_id          TEXT REFERENCES users(id) ON DELETE CASCADE,
  created_by       TEXT NOT NULL REFERENCES users(id),
  created_at       INTEGER NOT NULL,
  expires_at       INTEGER NOT NULL,
  used_at          INTEGER,
  revoked_at       INTEGER,
  team_id          TEXT REFERENCES teams(id) ON DELETE CASCADE,
  role             TEXT CHECK (role IN ('admin', 'member')),
  CHECK ((kind = 'signup') = (team_id IS NOT NULL AND role IS NOT NULL))
) STRICT;
INSERT INTO invites_v10 (id, token_hash, kind, email_normalized, user_id, created_by, created_at, expires_at,
  used_at, revoked_at, team_id, role)
SELECT id, token_hash, kind, email_normalized, user_id, created_by, created_at, expires_at, used_at, revoked_at,
  CASE WHEN kind = 'signup' THEN 'default' END, CASE WHEN kind = 'signup' THEN 'member' END
FROM invites;
DROP TABLE invites;
ALTER TABLE invites_v10 RENAME TO invites;
CREATE INDEX invites_kind_created_idx ON invites (kind, created_at DESC);
CREATE INDEX invites_user_idx ON invites (user_id);
CREATE INDEX invites_created_by_idx ON invites (created_by);
CREATE INDEX invites_team_idx ON invites (team_id);
