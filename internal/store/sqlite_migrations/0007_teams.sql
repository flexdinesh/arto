-- Teams (ADR 0036). Same shape and rules as on Postgres: one personal team
-- per account, owned through personal_owner_id with id
-- 'personal-' || owner id; shared teams are named and keep their roles in
-- team_members. Teams grant no content access.
CREATE TABLE teams (
  id                TEXT PRIMARY KEY,
  kind              TEXT NOT NULL CHECK (kind IN ('personal', 'shared')),
  personal_owner_id TEXT UNIQUE REFERENCES users(id) ON DELETE CASCADE,
  name              TEXT,
  created_at        INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL,
  -- Target of shared-only references (team_members, team invitations).
  UNIQUE (id, kind),
  CHECK (kind <> 'personal' OR (
    personal_owner_id IS NOT NULL AND name IS NULL AND id = 'personal-' || personal_owner_id)),
  CHECK (kind <> 'shared' OR (
    personal_owner_id IS NULL AND name IS NOT NULL AND length(name) > 0 AND id NOT LIKE 'personal-%'))
) STRICT;

-- Shared team roles; team_kind keeps every row off personal teams.
CREATE TABLE team_members (
  team_id    TEXT NOT NULL,
  team_kind  TEXT NOT NULL DEFAULT 'shared' CHECK (team_kind = 'shared'),
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role       TEXT NOT NULL CHECK (role IN ('owner', 'member')),
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (team_id, user_id),
  FOREIGN KEY (team_id, team_kind) REFERENCES teams (id, kind) ON DELETE CASCADE
) STRICT;
CREATE INDEX team_members_user_idx ON team_members (user_id, team_id);

-- Every existing account, disabled ones and the local owner included.
INSERT INTO teams (id, kind, personal_owner_id, created_at, updated_at)
SELECT 'personal-' || id, 'personal', id, created_at, created_at FROM users;
