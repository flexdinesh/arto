-- Team audiences (ADR 0039). Same rules as on Postgres: visibility 'team'
-- with exactly one shared audience team (composite key to teams(id, kind)),
-- only while published; revisions snapshot the team's id and name. Changing
-- the checks rebuilds both tables. The migration runner disables cascading
-- foreign keys and checks every reference before commit. Existing rows keep
-- their visibility; nothing is shared by the upgrade.
CREATE TABLE posts_v9 (
  seq                INTEGER PRIMARY KEY AUTOINCREMENT,
  id                 TEXT NOT NULL UNIQUE,
  user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  persona_id         INTEGER NOT NULL,
  slug               TEXT NOT NULL,
  title              TEXT NOT NULL DEFAULT '',
  summary            TEXT NOT NULL DEFAULT '',
  body_markdown      TEXT NOT NULL,
  body_html          TEXT NOT NULL,
  body_text          TEXT NOT NULL,
  render_version     INTEGER NOT NULL,
  cover_image_url    TEXT NOT NULL DEFAULT '',
  canonical_url      TEXT NOT NULL DEFAULT '',
  status             TEXT NOT NULL CHECK (status IN ('draft', 'published')),
  visibility         TEXT NOT NULL CHECK (visibility IN ('private', 'unlisted', 'team')),
  version            INTEGER NOT NULL DEFAULT 1,
  word_count         INTEGER NOT NULL DEFAULT 0,
  created_at         INTEGER NOT NULL,
  updated_at         INTEGER NOT NULL,
  published_at       INTEGER,
  format             TEXT NOT NULL DEFAULT 'article' CHECK (format IN ('article', 'slides', 'html', 'markdown')),
  artifact_html      TEXT NOT NULL DEFAULT '',
  audience_team_id   TEXT,
  audience_team_kind TEXT CHECK (audience_team_kind = 'shared'),
  FOREIGN KEY (user_id, persona_id) REFERENCES personas(user_id, id),
  FOREIGN KEY (audience_team_id, audience_team_kind) REFERENCES teams (id, kind),
  CHECK (length(CAST(artifact_html AS BLOB)) <= 1048576 AND
         ((format = 'html' AND length(trim(artifact_html)) > 0) OR
          (format <> 'html' AND artifact_html = ''))),
  CHECK ((visibility = 'team') = (audience_team_id IS NOT NULL AND audience_team_kind IS NOT NULL) AND
         (audience_team_id IS NULL) = (audience_team_kind IS NULL) AND
         (visibility <> 'team' OR status = 'published'))
) STRICT;

-- FTS rowids are post sequence numbers. Preserve the rows and the sequence
-- high-water mark, which can exceed the highest remaining row.
INSERT INTO posts_v9 (seq, id, user_id, persona_id, slug, title, summary, body_markdown, body_html, body_text,
  render_version, cover_image_url, canonical_url, status, visibility, version, word_count,
  created_at, updated_at, published_at, format, artifact_html)
SELECT seq, id, user_id, persona_id, slug, title, summary, body_markdown, body_html, body_text,
  render_version, cover_image_url, canonical_url, status, visibility, version, word_count,
  created_at, updated_at, published_at, format, artifact_html
FROM posts;
DELETE FROM sqlite_sequence WHERE name = 'posts_v9';
UPDATE sqlite_sequence SET name = 'posts_v9' WHERE name = 'posts';

-- The persona trigger lives on another table and refers to posts by name.
DROP TRIGGER posts_fts_persona;
DROP TABLE posts;
ALTER TABLE posts_v9 RENAME TO posts;
CREATE INDEX posts_user_feed_idx ON posts (user_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_persona_feed_idx ON posts (user_id, persona_id, status, published_at DESC, id DESC);
CREATE INDEX posts_user_updated_idx ON posts (user_id, updated_at DESC, id DESC);
CREATE INDEX posts_user_created_idx ON posts (user_id, created_at DESC, id DESC);
CREATE INDEX posts_user_published_idx ON posts (user_id, published_at DESC, id DESC);
CREATE INDEX posts_user_title_idx ON posts (user_id, lower(title), id);
CREATE INDEX posts_render_version_idx ON posts (render_version);
-- Team libraries page by updated_at/id; membership revocation finds an
-- author's shares with one team.
CREATE INDEX posts_audience_team_idx ON posts (audience_team_id, updated_at DESC, id DESC)
  WHERE audience_team_id IS NOT NULL;

CREATE TABLE post_revisions_v9 (
  post_id            TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  version            INTEGER NOT NULL,
  title              TEXT NOT NULL,
  summary            TEXT NOT NULL,
  body_markdown      TEXT NOT NULL,
  status             TEXT NOT NULL CHECK (status IN ('draft', 'published')),
  visibility         TEXT NOT NULL CHECK (visibility IN ('private', 'unlisted', 'team')),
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
INSERT INTO post_revisions_v9 (post_id, version, title, summary, body_markdown, status, visibility,
  edit_note, via, created_at, format, artifact_html)
SELECT post_id, version, title, summary, body_markdown, status, visibility,
  edit_note, via, created_at, format, artifact_html
FROM post_revisions;
DROP TABLE post_revisions;
ALTER TABLE post_revisions_v9 RENAME TO post_revisions;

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
