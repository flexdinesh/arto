-- Archived artifacts keep their link, status and version but leave the library
-- and search until asked for (ADR 0065).
ALTER TABLE posts ADD COLUMN archived_at timestamptz;
