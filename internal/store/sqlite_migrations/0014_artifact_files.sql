-- Extend the format checks. Keep rowids, FTS entries and the sequence high-water mark.
CREATE TABLE posts_v14 (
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
  format          TEXT NOT NULL DEFAULT 'page' CHECK (format IN ('page', 'slides', 'html', 'markdown', 'mermaid', 'txt', 'log', 'csv', 'json', 'image')),
  artifact_html   TEXT NOT NULL DEFAULT '',
  file_source_id  TEXT,
  CHECK ((format IN ('txt', 'log', 'csv', 'json', 'image')) = (file_source_id IS NOT NULL)),
  CHECK (file_source_id IS NULL OR (body_markdown = '' AND body_html = '' AND body_text = '' AND word_count = 0)),
  FOREIGN KEY (id, format, file_source_id) REFERENCES post_file_sources (post_id, format, id)
    DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (user_id, persona_id) REFERENCES personas(user_id, id),
  CHECK (length(CAST(artifact_html AS BLOB)) <= 1048576 AND
         ((format = 'html' AND length(trim(artifact_html)) > 0) OR
          (format <> 'html' AND artifact_html = '')))
) STRICT;
INSERT INTO posts_v14 (seq, id, user_id, team_id, persona_id, slug, title, summary, body_markdown, body_html,
  body_text, render_version, cover_image_url, canonical_url, status, visibility, version, word_count,
  created_at, updated_at, published_at, format, artifact_html)
SELECT seq, id, user_id, team_id, persona_id, slug, title, summary, body_markdown, body_html,
  body_text, render_version, cover_image_url, canonical_url, status, visibility, version, word_count,
  created_at, updated_at, published_at, format, artifact_html
FROM posts;
DELETE FROM sqlite_sequence WHERE name = 'posts_v14';
UPDATE sqlite_sequence SET name = 'posts_v14' WHERE name = 'posts';

-- The persona trigger lives on another table and refers to posts by name.
DROP TRIGGER posts_fts_persona;
DROP TABLE posts;
ALTER TABLE posts_v14 RENAME TO posts;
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
CREATE TABLE post_revisions_v14 (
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
  format             TEXT NOT NULL DEFAULT 'page' CHECK (format IN ('page', 'slides', 'html', 'markdown', 'mermaid', 'txt', 'log', 'csv', 'json', 'image')),
  artifact_html      TEXT NOT NULL DEFAULT '',
  audience_team_id   TEXT,
  audience_team_name TEXT,
  file_source_id     TEXT,
  PRIMARY KEY (post_id, version),
  CHECK ((format IN ('txt', 'log', 'csv', 'json', 'image')) = (file_source_id IS NOT NULL)),
  CHECK (file_source_id IS NULL OR (body_markdown = '')),
  FOREIGN KEY (post_id, format, file_source_id) REFERENCES post_file_sources (post_id, format, id)
    DEFERRABLE INITIALLY DEFERRED,
  CHECK (length(CAST(artifact_html AS BLOB)) <= 1048576 AND
         ((format = 'html' AND length(trim(artifact_html)) > 0) OR
          (format <> 'html' AND artifact_html = ''))),
  CHECK ((visibility = 'team') = (audience_team_id IS NOT NULL AND audience_team_name IS NOT NULL) AND
         (audience_team_id IS NULL) = (audience_team_name IS NULL))
) STRICT;
INSERT INTO post_revisions_v14 (rowid, post_id, version, title, summary, body_markdown, status, visibility,
  edit_note, via, created_at, format, artifact_html, audience_team_id, audience_team_name)
SELECT rowid, post_id, version, title, summary, body_markdown, status, visibility,
  edit_note, via, created_at, format, artifact_html, audience_team_id, audience_team_name
FROM post_revisions;
DROP TABLE post_revisions;
ALTER TABLE post_revisions_v14 RENAME TO post_revisions;

-- A descriptor belongs to one post and one format for its entire life.
CREATE TABLE post_file_sources (
  id                 TEXT PRIMARY KEY NOT NULL,
  post_id            TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
  format             TEXT NOT NULL CHECK (format IN ('txt', 'log', 'csv', 'json', 'image')),
  storage_key        TEXT NOT NULL UNIQUE CHECK (length(storage_key) = 56 AND substr(storage_key, 1, 24) = 'artifact-files/original/'),
  size_bytes         INTEGER NOT NULL CHECK (size_bytes BETWEEN 0 AND
    CASE WHEN format = 'image' THEN 5242880 ELSE 26214400 END),
  sha256             TEXT NOT NULL CHECK (length(sha256) = 64),
  mime               TEXT NOT NULL CHECK (length(mime) BETWEEN 1 AND 127),
  name               TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 255),
  validation_version INTEGER NOT NULL CHECK (validation_version > 0),
  lines              INTEGER NOT NULL DEFAULT 0 CHECK (lines BETWEEN 0 AND 26214400),
  data_rows          INTEGER NOT NULL DEFAULT 0 CHECK (data_rows BETWEEN 0 AND 26214400),
  width              INTEGER NOT NULL DEFAULT 0 CHECK (width BETWEEN 0 AND 16384),
  height             INTEGER NOT NULL DEFAULT 0 CHECK (height BETWEEN 0 AND 16384),
  index_key          TEXT UNIQUE CHECK (length(index_key) = 53 AND substr(index_key, 1, 21) = 'artifact-files/index/'),
  preview_key        TEXT UNIQUE CHECK (length(preview_key) = 55 AND substr(preview_key, 1, 23) = 'artifact-files/preview/'),
  UNIQUE (post_id, format, id)
) STRICT;

CREATE TRIGGER post_file_sources_immutable BEFORE UPDATE ON post_file_sources BEGIN
  SELECT RAISE(ABORT, 'artifact file source descriptors are immutable');
END;

-- Attaching a descriptor consumes the key reservation in the same transaction.
CREATE TABLE post_file_puts (
  storage_key TEXT PRIMARY KEY NOT NULL,
  expires_at  INTEGER NOT NULL
) STRICT;
CREATE INDEX post_file_puts_expiry_idx ON post_file_puts (expires_at);

CREATE INDEX posts_file_source_idx ON posts (id, format, file_source_id) WHERE file_source_id IS NOT NULL;
CREATE INDEX post_revisions_file_source_idx ON post_revisions (post_id, format, file_source_id) WHERE file_source_id IS NOT NULL;

CREATE TRIGGER posts_fts_insert AFTER INSERT ON posts BEGIN
  INSERT INTO posts_fts (rowid, title, summary, persona, body_text)
  SELECT new.seq, new.title, new.summary, a.handle || ' ' || a.name, CASE WHEN new.format IN ('page', 'slides', 'html', 'markdown', 'mermaid') THEN new.body_text
    ELSE COALESCE((SELECT name FROM post_file_sources WHERE id = new.file_source_id AND post_id = new.id), '') END
  FROM personas a WHERE a.id = new.persona_id;
END;

CREATE TRIGGER posts_fts_update AFTER UPDATE OF title, summary, persona_id, body_text, format, file_source_id ON posts BEGIN
  UPDATE posts_fts
  SET title = new.title, summary = new.summary, body_text = CASE WHEN new.format IN ('page', 'slides', 'html', 'markdown', 'mermaid') THEN new.body_text
    ELSE COALESCE((SELECT name FROM post_file_sources WHERE id = new.file_source_id AND post_id = new.id), '') END,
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
