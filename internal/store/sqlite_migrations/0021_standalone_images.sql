-- Alt text belongs to the editable artifact and its revision, not its source.
ALTER TABLE posts ADD COLUMN alt_text TEXT NOT NULL DEFAULT ''
  CHECK (length(alt_text) <= 300 AND (format = 'image' OR alt_text = ''));
ALTER TABLE post_revisions ADD COLUMN alt_text TEXT NOT NULL DEFAULT ''
  CHECK (length(alt_text) <= 300 AND (format = 'image' OR alt_text = ''));

ALTER TABLE post_file_sources ADD COLUMN image_frames INTEGER
  CHECK (image_frames IS NULL OR (format = 'image' AND image_frames BETWEEN 0 AND 200));
ALTER TABLE post_file_sources ADD COLUMN image_animated INTEGER
  CHECK (image_animated IS NULL OR (format = 'image' AND image_animated IN (0, 1)));

CREATE TABLE post_file_image_assets (
  source_id TEXT NOT NULL REFERENCES post_file_sources(id) ON DELETE CASCADE,
  variant TEXT NOT NULL CHECK (variant IN ('preview', 'thumbnail', 'detail', 'animation')),
  storage_key TEXT NOT NULL UNIQUE
    CHECK (length(storage_key) = 55 AND substr(storage_key, 1, 23) = 'artifact-files/preview/'),
  mime TEXT NOT NULL CHECK (mime IN ('image/png', 'image/jpeg', 'image/gif', 'image/svg+xml')),
  size_bytes INTEGER NOT NULL CHECK (size_bytes > 0),
  PRIMARY KEY (source_id, variant)
) STRICT;
