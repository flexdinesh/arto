-- A sparse level index belongs to the same immutable revision as its source.
ALTER TABLE post_file_sources ADD COLUMN log_counts TEXT
  CHECK (log_counts IS NULL OR (format = 'log' AND length(log_counts) <= 96));

CREATE TABLE post_file_log_blocks (
  source_id TEXT NOT NULL REFERENCES post_file_sources(id) ON DELETE CASCADE,
  block INTEGER NOT NULL CHECK (block >= 0 AND block < 1600),
  levels BYTEA NOT NULL CHECK (octet_length(levels) = 8192),
  PRIMARY KEY (source_id, block)
);
