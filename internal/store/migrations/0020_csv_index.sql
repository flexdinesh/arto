-- CSV counts and sparse parser positions belong to the immutable source.
ALTER TABLE post_file_sources ADD COLUMN csv_stats TEXT
  CHECK (csv_stats IS NULL OR (format = 'csv' AND length(csv_stats) <= 256));
ALTER TABLE post_file_sources ADD COLUMN csv_checkpoints BYTEA
  CHECK (csv_checkpoints IS NULL OR (csv_stats IS NOT NULL AND
    octet_length(csv_checkpoints) <= 6400 AND octet_length(csv_checkpoints) % 16 = 0));
