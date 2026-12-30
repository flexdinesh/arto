-- Team audiences (ADR 0039). A published post may be shared read-only with
-- exactly one shared team: visibility 'team' with audience_team_id set.
-- audience_team_kind is fixed to 'shared' and part of the foreign key, so no
-- post can name a personal team. Private, unlisted and team are mutually
-- exclusive, and only published posts keep a team audience. Revisions keep
-- the team's id and its name at the time as a snapshot (no foreign key), so
-- history never depends on a later lookup. Existing rows keep their
-- visibility; nothing is shared by the upgrade.
ALTER TABLE posts
  DROP CONSTRAINT posts_visibility_check,
  ADD COLUMN audience_team_id text,
  ADD COLUMN audience_team_kind text CHECK (audience_team_kind = 'shared'),
  ADD CONSTRAINT posts_visibility_check CHECK (visibility IN ('private', 'unlisted', 'team')),
  ADD CONSTRAINT posts_audience_check CHECK (
    (visibility = 'team') = (audience_team_id IS NOT NULL AND audience_team_kind IS NOT NULL) AND
    (audience_team_id IS NULL) = (audience_team_kind IS NULL) AND
    (visibility <> 'team' OR status = 'published')),
  ADD CONSTRAINT posts_audience_team_fkey FOREIGN KEY (audience_team_id, audience_team_kind)
    REFERENCES teams (id, kind);
-- Team libraries page by updated_at/id; membership revocation finds an
-- author's shares with one team.
CREATE INDEX posts_audience_team_idx ON posts (audience_team_id, updated_at DESC, id DESC)
  WHERE audience_team_id IS NOT NULL;

ALTER TABLE post_revisions
  DROP CONSTRAINT post_revisions_visibility_check,
  ADD COLUMN audience_team_id text,
  ADD COLUMN audience_team_name text,
  ADD CONSTRAINT post_revisions_visibility_check CHECK (visibility IN ('private', 'unlisted', 'team')),
  ADD CONSTRAINT post_revisions_audience_check CHECK (
    (visibility = 'team') = (audience_team_id IS NOT NULL AND audience_team_name IS NOT NULL) AND
    (audience_team_id IS NULL) = (audience_team_name IS NULL));
