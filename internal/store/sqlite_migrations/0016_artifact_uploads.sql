CREATE TABLE artifact_uploads (
  id TEXT PRIMARY KEY NOT NULL,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  team_id TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  format TEXT NOT NULL CHECK (format IN ('txt', 'log', 'csv', 'json', 'image')),
  size_bytes INTEGER NOT NULL CHECK (size_bytes BETWEEN 0 AND
    CASE WHEN format = 'image' THEN 5242880 ELSE 26214400 END),
  sha256 TEXT NOT NULL CHECK (length(sha256) IN (0, 64)),
  next_offset INTEGER NOT NULL DEFAULT 0 CHECK (next_offset BETWEEN 0 AND size_bytes),
  expires_at INTEGER NOT NULL,
  aborted INTEGER NOT NULL DEFAULT 0 CHECK (aborted IN (0, 1)),
  request_sha256 TEXT NOT NULL DEFAULT '',
  receipt TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX artifact_uploads_quota_idx ON artifact_uploads (team_id, user_id, expires_at)
  WHERE next_offset < size_bytes AND aborted = 0;
CREATE INDEX artifact_uploads_expiry_idx ON artifact_uploads (expires_at);

CREATE TABLE artifact_upload_parts (
  upload_id TEXT NOT NULL REFERENCES artifact_uploads(id) ON DELETE CASCADE,
  byte_offset INTEGER NOT NULL CHECK (byte_offset >= 0 AND byte_offset % 262144 = 0),
  size_bytes INTEGER NOT NULL CHECK (size_bytes BETWEEN 1 AND 262144),
  sha256 TEXT NOT NULL CHECK (length(sha256) = 64),
  storage_key TEXT NOT NULL UNIQUE CHECK (length(storage_key) = 55 AND substr(storage_key, 1, 23) = 'artifact-files/staging/'),
  PRIMARY KEY (upload_id, byte_offset)
) STRICT;
