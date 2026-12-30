-- Invite-only accounts (ADR 0042): pending signup invites become team
-- invitations with the same token hash, so an old link resolves at
-- /join/{token}; open signup is gone. Only unused, unrevoked invites with an
-- email move (expired ones too, so their links say "expired"); per email only
-- the newest, and none where the team already has a live invitation for it.
INSERT INTO team_invites (id, token_hash, team_id, role, email_normalized, created_by, created_at, expires_at)
SELECT i.id, i.token_hash, i.team_id, i.role, i.email_normalized, i.created_by, i.created_at, i.expires_at
FROM invites i
WHERE i.kind = 'signup' AND i.used_at IS NULL AND i.revoked_at IS NULL AND i.email_normalized <> ''
  AND NOT EXISTS (SELECT 1 FROM invites n WHERE n.kind = 'signup' AND n.used_at IS NULL AND n.revoked_at IS NULL
    AND n.email_normalized = i.email_normalized
    AND (n.created_at > i.created_at OR (n.created_at = i.created_at AND n.id > i.id)))
  AND NOT EXISTS (SELECT 1 FROM team_invites t WHERE t.team_id = i.team_id
    AND t.email_normalized = i.email_normalized AND t.used_at IS NULL AND t.revoked_at IS NULL);
DELETE FROM invites WHERE kind = 'signup';
DROP INDEX invites_team_idx;
CREATE TABLE invites_v11 (
  id               TEXT PRIMARY KEY,
  token_hash       BLOB NOT NULL UNIQUE,
  kind             TEXT NOT NULL CHECK (kind = 'set_password'),
  email_normalized TEXT NOT NULL DEFAULT '',
  user_id          TEXT REFERENCES users(id) ON DELETE CASCADE,
  created_by       TEXT NOT NULL REFERENCES users(id),
  created_at       INTEGER NOT NULL,
  expires_at       INTEGER NOT NULL,
  used_at          INTEGER,
  revoked_at       INTEGER
) STRICT;
INSERT INTO invites_v11 (id, token_hash, kind, email_normalized, user_id, created_by, created_at, expires_at,
  used_at, revoked_at)
SELECT id, token_hash, kind, email_normalized, user_id, created_by, created_at, expires_at, used_at, revoked_at
FROM invites;
DROP TABLE invites;
ALTER TABLE invites_v11 RENAME TO invites;
CREATE INDEX invites_kind_created_idx ON invites (kind, created_at DESC);
CREATE INDEX invites_user_idx ON invites (user_id);
CREATE INDEX invites_created_by_idx ON invites (created_by);
ALTER TABLE instance_settings DROP COLUMN signup_open;
