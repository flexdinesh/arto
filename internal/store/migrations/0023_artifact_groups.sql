-- The team and kind on an item are proven by its parents. Only a series
-- has positions, so the partial index also enforces one series per post.
CREATE UNIQUE INDEX posts_team_id_key ON posts (team_id, id);
CREATE TABLE artifact_groups (
    id text PRIMARY KEY,
    team_id text NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('collection', 'series')),
    title text NOT NULL CHECK (length(title) > 0),
    description text NOT NULL,
    visibility text NOT NULL CHECK (visibility IN ('private', 'team', 'link')),
    version integer NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (team_id, id, kind)
);
CREATE INDEX artifact_groups_library ON artifact_groups (team_id, kind, updated_at DESC, id DESC);

CREATE TABLE artifact_group_items (
    team_id text NOT NULL,
    group_id text NOT NULL,
    kind text NOT NULL,
    post_id text NOT NULL,
    position integer,
    PRIMARY KEY (group_id, post_id),
    FOREIGN KEY (team_id, group_id, kind) REFERENCES artifact_groups(team_id, id, kind) ON DELETE CASCADE,
    FOREIGN KEY (team_id, post_id) REFERENCES posts(team_id, id) ON DELETE CASCADE,
    CHECK ((kind = 'collection' AND position IS NULL) OR
           (kind = 'series' AND position IS NOT NULL AND position > 0)),
    UNIQUE (group_id, position)
);
CREATE INDEX artifact_group_items_post ON artifact_group_items (team_id, post_id);
CREATE UNIQUE INDEX artifact_group_one_series ON artifact_group_items (post_id) WHERE kind = 'series';
