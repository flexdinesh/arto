-- Team-owned content (ADR 0042). Teams own artifacts, media, OAuth grants and
-- preferences; personal teams are gone. When any account exists, one default
-- team (id and slug 'default') holds everything that had no team: every
-- account joins it, instance admins (and the local owner) as its admins.
-- Artifacts shared with a team (0009) move into that team with visibility
-- 'team'; unlisted becomes link (local installations: private). A fresh
-- database gets no team until /setup or the local bootstrap.

-- Shared-only composite keys and personal teams go first.
ALTER TABLE team_members DROP CONSTRAINT team_members_team_fkey;
ALTER TABLE team_invites DROP CONSTRAINT team_invites_team_fkey;
ALTER TABLE posts DROP CONSTRAINT posts_audience_team_fkey;
DELETE FROM teams WHERE kind = 'personal';

ALTER TABLE teams
  DROP CONSTRAINT teams_id_kind_key,
  DROP CONSTRAINT teams_personal_check,
  DROP CONSTRAINT teams_shared_check,
  DROP COLUMN personal_owner_id,
  DROP COLUMN kind,
  ADD COLUMN slug text,
  ADD COLUMN default_visibility text NOT NULL DEFAULT 'private'
    CONSTRAINT teams_default_visibility_check CHECK (default_visibility IN ('private', 'team'));
UPDATE teams SET slug = 'team-' || id;
INSERT INTO teams (id, slug, name, default_visibility, created_at, updated_at)
SELECT 'default', 'default', 'Default team', 'private', created_at, created_at
FROM (SELECT min(created_at) AS created_at FROM users) first WHERE created_at IS NOT NULL;
ALTER TABLE teams
  ALTER COLUMN slug SET NOT NULL,
  ALTER COLUMN name SET NOT NULL,
  ADD CONSTRAINT teams_slug_key UNIQUE (slug),
  ADD CONSTRAINT teams_slug_check CHECK (length(slug) BETWEEN 2 AND 40),
  ADD CONSTRAINT teams_name_check CHECK (length(name) > 0);

ALTER TABLE installation ADD COLUMN team_id text REFERENCES teams(id);
UPDATE installation SET team_id = 'default' WHERE EXISTS (SELECT 1 FROM teams WHERE id = 'default');
ALTER TABLE installation ADD CONSTRAINT installation_local_team_check
  CHECK (mode IS DISTINCT FROM 'local' OR NOT bootstrap_complete OR team_id IS NOT NULL);

ALTER TABLE team_members
  DROP CONSTRAINT team_members_role_check,
  DROP COLUMN team_kind;
UPDATE team_members SET role = 'admin' WHERE role = 'owner';
ALTER TABLE team_members
  ADD CONSTRAINT team_members_role_check CHECK (role IN ('admin', 'member')),
  ADD CONSTRAINT team_members_team_fkey FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE;
INSERT INTO team_members (team_id, user_id, role, created_at, updated_at)
SELECT 'default', id, CASE WHEN role = 'admin' THEN 'admin' ELSE 'member' END, created_at, created_at
FROM users WHERE EXISTS (SELECT 1 FROM teams WHERE id = 'default');

ALTER TABLE team_invites
  DROP CONSTRAINT team_invites_role_check,
  DROP COLUMN team_kind;
UPDATE team_invites SET role = 'admin' WHERE role = 'owner';
ALTER TABLE team_invites
  ADD CONSTRAINT team_invites_role_check CHECK (role IN ('admin', 'member')),
  ADD CONSTRAINT team_invites_team_fkey FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE;

-- Posts: the team is the shared team for team posts, otherwise the default.
ALTER TABLE posts
  DROP CONSTRAINT posts_visibility_check,
  DROP CONSTRAINT posts_audience_check,
  ADD COLUMN team_id text;
UPDATE posts SET team_id = CASE WHEN visibility = 'team' THEN audience_team_id ELSE 'default' END;
UPDATE posts SET visibility = CASE
    WHEN EXISTS (SELECT 1 FROM installation WHERE mode = 'local') THEN 'private' ELSE 'link' END
  WHERE visibility = 'unlisted';
DROP INDEX posts_audience_team_idx;
ALTER TABLE posts
  DROP COLUMN audience_team_id,
  DROP COLUMN audience_team_kind,
  ALTER COLUMN team_id SET NOT NULL,
  ADD CONSTRAINT posts_team_fkey FOREIGN KEY (team_id) REFERENCES teams(id),
  ADD CONSTRAINT posts_visibility_check CHECK (visibility IN ('private', 'team', 'link'));
CREATE INDEX posts_team_updated_idx ON posts (team_id, updated_at DESC, id DESC);
CREATE INDEX posts_team_user_updated_idx ON posts (team_id, user_id, updated_at DESC, id DESC);

-- Revisions keep their team snapshot as history.
ALTER TABLE post_revisions DROP CONSTRAINT post_revisions_visibility_check;
UPDATE post_revisions SET visibility = CASE
    WHEN EXISTS (SELECT 1 FROM installation WHERE mode = 'local') THEN 'private' ELSE 'link' END
  WHERE visibility = 'unlisted';
ALTER TABLE post_revisions
  ADD CONSTRAINT post_revisions_visibility_check CHECK (visibility IN ('private', 'team', 'link'));

-- New-post visibility per member and team; no row means the team default.
CREATE TABLE team_post_preferences (
  team_id            text NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  user_id            text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  default_visibility text NOT NULL CHECK (default_visibility IN ('private', 'team', 'link')),
  updated_at         timestamptz NOT NULL,
  PRIMARY KEY (team_id, user_id)
);
CREATE INDEX team_post_preferences_user_idx ON team_post_preferences (user_id);
INSERT INTO team_post_preferences (team_id, user_id, default_visibility, updated_at)
SELECT 'default', user_id, CASE
    WHEN new_posts_unlisted AND NOT EXISTS (SELECT 1 FROM installation WHERE mode = 'local') THEN 'link'
    ELSE 'private' END, updated_at
FROM post_preferences;
DROP TABLE post_preferences;

-- Team publish notifications per member and team; no row means on.
CREATE TABLE team_notification_preferences (
  team_id      text NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  user_id      text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  publish_push boolean NOT NULL,
  updated_at   timestamptz NOT NULL,
  PRIMARY KEY (team_id, user_id)
);
CREATE INDEX team_notification_preferences_user_idx ON team_notification_preferences (user_id);

-- The media library is per team and member.
ALTER TABLE image_owners
  DROP CONSTRAINT image_owners_pkey,
  ADD COLUMN team_id text REFERENCES teams(id) ON DELETE CASCADE;
UPDATE image_owners SET team_id = 'default';
ALTER TABLE image_owners
  ALTER COLUMN team_id SET NOT NULL,
  ADD CONSTRAINT image_owners_pkey PRIMARY KEY (image_id, team_id, user_id);
CREATE INDEX image_owners_team_user_idx ON image_owners (team_id, user_id, created_at DESC);

-- An OAuth grant acts as one member of one team.
ALTER TABLE oauth_connections ADD COLUMN team_id text REFERENCES teams(id) ON DELETE CASCADE;
UPDATE oauth_connections SET team_id = 'default';
ALTER TABLE oauth_connections ALTER COLUMN team_id SET NOT NULL;
CREATE INDEX oauth_connections_team_idx ON oauth_connections (team_id);

ALTER TABLE oauth_consents
  DROP CONSTRAINT oauth_consents_pkey,
  ADD COLUMN team_id text REFERENCES teams(id) ON DELETE CASCADE;
UPDATE oauth_consents SET team_id = 'default';
ALTER TABLE oauth_consents
  ALTER COLUMN team_id SET NOT NULL,
  ADD CONSTRAINT oauth_consents_pkey PRIMARY KEY (user_id, team_id, client_id, scopes);

-- Signup invites admit into a team with a role.
ALTER TABLE invites
  ADD COLUMN team_id text REFERENCES teams(id) ON DELETE CASCADE,
  ADD COLUMN role text CONSTRAINT invites_role_check CHECK (role IN ('admin', 'member'));
UPDATE invites SET team_id = 'default', role = 'member' WHERE kind = 'signup';
ALTER TABLE invites
  ADD CONSTRAINT invites_team_check CHECK ((kind = 'signup') = (team_id IS NOT NULL AND role IS NOT NULL));
CREATE INDEX invites_team_idx ON invites (team_id);
