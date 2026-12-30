-- Older snapshots did not record these fields. Backfill only the revision
-- whose values are still known from the current post.
ALTER TABLE post_revisions ADD COLUMN slug text;
ALTER TABLE post_revisions ADD COLUMN cover_image_url text;
ALTER TABLE post_revisions ADD COLUMN canonical_url text;

UPDATE post_revisions AS r
SET slug = p.slug, cover_image_url = p.cover_image_url, canonical_url = p.canonical_url
FROM posts AS p
WHERE r.post_id = p.id AND r.version = p.version;
