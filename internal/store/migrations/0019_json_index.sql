-- JSON preview metadata consists only of counts, types and source offsets.
ALTER TABLE post_file_sources ADD COLUMN json_index TEXT
  CHECK (json_index IS NULL OR (format = 'json' AND length(json_index) <= 4096));
