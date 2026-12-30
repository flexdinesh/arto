ALTER TABLE posts
  DROP CONSTRAINT posts_format_check,
  ADD CONSTRAINT posts_format_check CHECK (format IN ('page', 'slides', 'html', 'markdown', 'mermaid', 'txt', 'log', 'csv', 'json', 'image'));

ALTER TABLE post_revisions
  DROP CONSTRAINT post_revisions_format_check,
  ADD CONSTRAINT post_revisions_format_check CHECK (format IN ('page', 'slides', 'html', 'markdown', 'mermaid', 'txt', 'log', 'csv', 'json', 'image'));

-- A descriptor belongs to one post and one format for its entire life.
CREATE TABLE post_file_sources (
  id                 TEXT PRIMARY KEY NOT NULL,
  post_id            TEXT NOT NULL REFERENCES posts(id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
  format             TEXT NOT NULL CHECK (format IN ('txt', 'log', 'csv', 'json', 'image')),
  storage_key        TEXT NOT NULL UNIQUE CHECK (length(storage_key) = 56 AND substr(storage_key, 1, 24) = 'artifact-files/original/'),
  size_bytes         BIGINT NOT NULL CHECK (size_bytes BETWEEN 0 AND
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
);

CREATE FUNCTION reject_post_file_source_update() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'artifact file source descriptors are immutable';
END;
$$;
CREATE TRIGGER post_file_sources_immutable BEFORE UPDATE ON post_file_sources
  FOR EACH ROW EXECUTE FUNCTION reject_post_file_source_update();

-- Attaching a descriptor consumes the key reservation in the same transaction.
CREATE TABLE post_file_puts (
  storage_key TEXT PRIMARY KEY NOT NULL,
  expires_at  TIMESTAMPTZ NOT NULL
);
CREATE INDEX post_file_puts_expiry_idx ON post_file_puts (expires_at);

ALTER TABLE posts
  ADD COLUMN file_source_id TEXT,
  ADD CHECK ((format IN ('txt', 'log', 'csv', 'json', 'image')) = (file_source_id IS NOT NULL)),
  ADD CHECK (file_source_id IS NULL OR (body_markdown = '' AND body_html = '' AND body_text = '' AND word_count = 0)),
  ADD FOREIGN KEY (id, format, file_source_id) REFERENCES post_file_sources (post_id, format, id)
    DEFERRABLE INITIALLY DEFERRED;

ALTER TABLE post_revisions
  ADD COLUMN file_source_id TEXT,
  ADD CHECK ((format IN ('txt', 'log', 'csv', 'json', 'image')) = (file_source_id IS NOT NULL)),
  ADD CHECK (file_source_id IS NULL OR (body_markdown = '')),
  ADD FOREIGN KEY (post_id, format, file_source_id) REFERENCES post_file_sources (post_id, format, id)
    DEFERRABLE INITIALLY DEFERRED;

CREATE INDEX posts_file_source_idx ON posts (id, format, file_source_id) WHERE file_source_id IS NOT NULL;
CREATE INDEX post_revisions_file_source_idx ON post_revisions (post_id, format, file_source_id) WHERE file_source_id IS NOT NULL;
