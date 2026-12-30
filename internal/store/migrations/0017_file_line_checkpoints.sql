-- Packed line and byte-offset pairs. Descriptors written before TXT activation
-- have no checkpoints. Each validated source is at most 25 MiB.
ALTER TABLE post_file_sources ADD COLUMN line_checkpoints BYTEA
  CHECK (octet_length(line_checkpoints) <= 3200 AND octet_length(line_checkpoints) % 8 = 0);
