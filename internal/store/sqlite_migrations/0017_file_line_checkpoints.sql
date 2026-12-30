-- Packed line and byte-offset pairs. Keep legacy descriptors unchanged.
ALTER TABLE post_file_sources ADD COLUMN line_checkpoints BLOB
  CHECK (length(line_checkpoints) <= 3200 AND length(line_checkpoints) % 8 = 0);
