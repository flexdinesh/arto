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
ALTER TABLE invites DROP CONSTRAINT invites_team_check, DROP COLUMN team_id, DROP COLUMN role;
ALTER TABLE invites DROP CONSTRAINT invites_kind_check,
  ADD CONSTRAINT invites_kind_check CHECK (kind = 'set_password');
ALTER TABLE instance_settings DROP COLUMN signup_open;
