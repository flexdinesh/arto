-- Team invitations (ADR 0037). Single-use, email-bound links into a shared
-- team: only the SHA-256 of the token is stored. team_kind is fixed to
-- 'shared' and part of the foreign key, so no invitation can target a
-- personal team. Owner-role invitations are issued by instance admins
-- (bootstrap, owner recovery), member-role ones by the team's owners.
-- At most one live (unused, unrevoked) invitation per team and email;
-- reissuing revokes the old one first.
CREATE TABLE team_invites (
  id               text PRIMARY KEY,
  token_hash       bytea NOT NULL UNIQUE,
  team_id          text NOT NULL,
  team_kind        text NOT NULL DEFAULT 'shared' CHECK (team_kind = 'shared'),
  role             text NOT NULL CHECK (role IN ('owner', 'member')),
  email_normalized text NOT NULL CHECK (length(email_normalized) > 0),
  created_by       text NOT NULL REFERENCES users(id),
  created_at       timestamptz NOT NULL,
  expires_at       timestamptz NOT NULL,
  used_at          timestamptz,
  revoked_at       timestamptz,
  CONSTRAINT team_invites_team_fkey FOREIGN KEY (team_id, team_kind)
    REFERENCES teams (id, kind) ON DELETE CASCADE
);
CREATE UNIQUE INDEX team_invites_live_idx ON team_invites (team_id, email_normalized)
  WHERE used_at IS NULL AND revoked_at IS NULL;
CREATE INDEX team_invites_created_by_idx ON team_invites (created_by);
