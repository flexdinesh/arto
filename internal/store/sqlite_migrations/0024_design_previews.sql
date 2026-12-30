-- Add design previews. Rebuild both tables for their format and source checks,
-- keeping rowids, FTS entries and the sequence high-water mark.
CREATE TABLE posts_v24 (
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
  format          TEXT NOT NULL DEFAULT 'page' CHECK (format IN ('page', 'slides', 'html', 'design', 'markdown', 'mermaid', 'txt', 'log', 'csv', 'json', 'image')),
  artifact_html   TEXT NOT NULL DEFAULT '',
  file_source_id  TEXT,
  alt_text        TEXT NOT NULL DEFAULT '' CHECK (length(alt_text) <= 300 AND (format = 'image' OR alt_text = '')),
  screen_count    INTEGER NOT NULL DEFAULT 0 CHECK (screen_count >= 0 AND (format = 'design') = (screen_count > 0)),
  CHECK ((format IN ('txt', 'log', 'csv', 'json', 'image')) = (file_source_id IS NOT NULL)),
  CHECK (file_source_id IS NULL OR (body_markdown = '' AND body_html = '' AND body_text = '' AND word_count = 0)),
  FOREIGN KEY (id, format, file_source_id) REFERENCES post_file_sources (post_id, format, id)
    DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (user_id, persona_id) REFERENCES personas(user_id, id),
  CHECK (length(CAST(artifact_html AS BLOB)) <= 1048576 AND
         ((format IN ('html', 'design') AND length(trim(artifact_html)) > 0) OR
          (format NOT IN ('html', 'design') AND artifact_html = '')))
) STRICT;
INSERT INTO posts_v24 (seq, id, user_id, team_id, persona_id, slug, title, summary, body_markdown, body_html,
  body_text, render_version, cover_image_url, canonical_url, status, visibility, version, word_count,
  created_at, updated_at, published_at, format, artifact_html, file_source_id, alt_text)
SELECT seq, id, user_id, team_id, persona_id, slug, title, summary, body_markdown, body_html,
  body_text, render_version, cover_image_url, canonical_url, status, visibility, version, word_count,
  created_at, updated_at, published_at, format, artifact_html, file_source_id, alt_text
FROM posts;
DELETE FROM sqlite_sequence WHERE name = 'posts_v24';
UPDATE sqlite_sequence SET name = 'posts_v24' WHERE name = 'posts';

-- The persona trigger lives on another table and refers to posts by name.
DROP TRIGGER posts_fts_persona;
DROP TABLE posts;
ALTER TABLE posts_v24 RENAME TO posts;
CREATE INDEX posts_user_feed_idx ON posts (user_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_persona_feed_idx ON posts (user_id, persona_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_updated_idx ON posts (user_id, updated_at DESC, id DESC);
CREATE INDEX posts_user_created_idx ON posts (user_id, created_at DESC, id DESC);
CREATE INDEX posts_user_published_idx ON posts (user_id, published_at DESC, id DESC);
CREATE INDEX posts_user_title_idx ON posts (user_id, lower(title), id);
CREATE INDEX posts_render_version_idx ON posts (render_version);
CREATE INDEX posts_team_updated_idx ON posts (team_id, updated_at DESC, id DESC);
CREATE INDEX posts_team_user_updated_idx ON posts (team_id, user_id, updated_at DESC, id DESC);
CREATE UNIQUE INDEX posts_team_id_key ON posts (team_id, id);

-- Revisions keep their team snapshot as history.
CREATE TABLE post_revisions_v24 (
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
  format             TEXT NOT NULL DEFAULT 'page' CHECK (format IN ('page', 'slides', 'html', 'design', 'markdown', 'mermaid', 'txt', 'log', 'csv', 'json', 'image')),
  artifact_html      TEXT NOT NULL DEFAULT '',
  audience_team_id   TEXT,
  audience_team_name TEXT,
  file_source_id     TEXT,
  slug               TEXT,
  cover_image_url    TEXT,
  canonical_url      TEXT,
  alt_text           TEXT NOT NULL DEFAULT '' CHECK (length(alt_text) <= 300 AND (format = 'image' OR alt_text = '')),
  PRIMARY KEY (post_id, version),
  CHECK ((format IN ('txt', 'log', 'csv', 'json', 'image')) = (file_source_id IS NOT NULL)),
  CHECK (file_source_id IS NULL OR (body_markdown = '')),
  FOREIGN KEY (post_id, format, file_source_id) REFERENCES post_file_sources (post_id, format, id)
    DEFERRABLE INITIALLY DEFERRED,
  CHECK (length(CAST(artifact_html AS BLOB)) <= 1048576 AND
         ((format IN ('html', 'design') AND length(trim(artifact_html)) > 0) OR
          (format NOT IN ('html', 'design') AND artifact_html = ''))),
  CHECK ((visibility = 'team') = (audience_team_id IS NOT NULL AND audience_team_name IS NOT NULL) AND
         (audience_team_id IS NULL) = (audience_team_name IS NULL))
) STRICT;
INSERT INTO post_revisions_v24 (rowid, post_id, version, title, summary, body_markdown, status, visibility,
  edit_note, via, created_at, format, artifact_html, audience_team_id, audience_team_name,
  file_source_id, slug, cover_image_url, canonical_url, alt_text)
SELECT rowid, post_id, version, title, summary, body_markdown, status, visibility,
  edit_note, via, created_at, format, artifact_html, audience_team_id, audience_team_name,
  file_source_id, slug, cover_image_url, canonical_url, alt_text
FROM post_revisions;
DROP TABLE post_revisions;
ALTER TABLE post_revisions_v24 RENAME TO post_revisions;

CREATE INDEX posts_file_source_idx ON posts (id, format, file_source_id) WHERE file_source_id IS NOT NULL;
CREATE INDEX post_revisions_file_source_idx ON post_revisions (post_id, format, file_source_id) WHERE file_source_id IS NOT NULL;

CREATE TRIGGER posts_fts_insert AFTER INSERT ON posts BEGIN
  INSERT INTO posts_fts (rowid, title, summary, persona, body_text)
  SELECT new.seq, new.title, new.summary, a.handle || ' ' || a.name, CASE WHEN new.format IN ('page', 'slides', 'html', 'design', 'markdown', 'mermaid') THEN new.body_text
    ELSE COALESCE((SELECT name FROM post_file_sources WHERE id = new.file_source_id AND post_id = new.id), '') END
  FROM personas a WHERE a.id = new.persona_id;
END;

CREATE TRIGGER posts_fts_update AFTER UPDATE OF title, summary, persona_id, body_text, format, file_source_id ON posts BEGIN
  UPDATE posts_fts
  SET title = new.title, summary = new.summary, body_text = CASE WHEN new.format IN ('page', 'slides', 'html', 'design', 'markdown', 'mermaid') THEN new.body_text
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
