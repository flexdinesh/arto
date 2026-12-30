-- Team invitations (ADR 0037). Same shape and rules as on Postgres:
-- single-use, email-bound, token hash only, shared teams only, at most one
-- live invitation per team and email.
CREATE TABLE team_invites (
  id               TEXT PRIMARY KEY,
  token_hash       BLOB NOT NULL UNIQUE,
  team_id          TEXT NOT NULL,
  team_kind        TEXT NOT NULL DEFAULT 'shared' CHECK (team_kind = 'shared'),
  role             TEXT NOT NULL CHECK (role IN ('owner', 'member')),
  email_normalized TEXT NOT NULL CHECK (length(email_normalized) > 0),
  created_by       TEXT NOT NULL REFERENCES users(id),
  created_at       INTEGER NOT NULL,
  expires_at       INTEGER NOT NULL,
  used_at          INTEGER,
  revoked_at       INTEGER,
  FOREIGN KEY (team_id, team_kind) REFERENCES teams (id, kind) ON DELETE CASCADE
) STRICT;
CREATE UNIQUE INDEX team_invites_live_idx ON team_invites (team_id, email_normalized)
  WHERE used_at IS NULL AND revoked_at IS NULL;
CREATE INDEX team_invites_created_by_idx ON team_invites (created_by);
