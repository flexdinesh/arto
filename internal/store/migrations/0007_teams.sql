-- Teams (ADR 0036). Every account has exactly one personal team; named
-- shared teams come later. A personal team's only member is its owner, held
-- by personal_owner_id (never a team_members row); its id is
-- 'personal-' || owner id, a namespace shared team ids may not use. Shared
-- teams have a name and their roles live in team_members. Teams grant no
-- content access: posts, personas and images stay owned by user_id.
CREATE TABLE teams (
  id                text PRIMARY KEY,
  kind              text NOT NULL CHECK (kind IN ('personal', 'shared')),
  personal_owner_id text UNIQUE REFERENCES users(id) ON DELETE CASCADE,
  name              text,
  created_at        timestamptz NOT NULL,
  updated_at        timestamptz NOT NULL,
  -- Target of shared-only references (team_members, team invitations).
  CONSTRAINT teams_id_kind_key UNIQUE (id, kind),
  CONSTRAINT teams_personal_check CHECK (kind <> 'personal' OR (
    personal_owner_id IS NOT NULL AND name IS NULL AND id = 'personal-' || personal_owner_id)),
  CONSTRAINT teams_shared_check CHECK (kind <> 'shared' OR (
    personal_owner_id IS NULL AND name IS NOT NULL AND length(name) > 0 AND id NOT LIKE 'personal-%'))
);

-- Shared team roles. team_kind is fixed to 'shared' and part of the foreign
-- key, so no row can point at a personal team.
CREATE TABLE team_members (
  team_id    text NOT NULL,
  team_kind  text NOT NULL DEFAULT 'shared' CHECK (team_kind = 'shared'),
  user_id    text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role       text NOT NULL CHECK (role IN ('owner', 'member')),
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (team_id, user_id),
  CONSTRAINT team_members_team_fkey FOREIGN KEY (team_id, team_kind)
    REFERENCES teams (id, kind) ON DELETE CASCADE
);
CREATE INDEX team_members_user_idx ON team_members (user_id, team_id);

-- Every existing account, disabled ones and the local owner included.
INSERT INTO teams (id, kind, personal_owner_id, created_at, updated_at)
SELECT 'personal-' || id, 'personal', id, created_at, created_at FROM users;
