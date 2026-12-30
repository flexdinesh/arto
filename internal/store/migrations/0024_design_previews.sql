-- Design previews keep their HTML beside html artifacts and count their screens
-- on write, so lists never read the source.
ALTER TABLE posts
  DROP CONSTRAINT posts_format_check,
  ADD CONSTRAINT posts_format_check CHECK (format IN ('page', 'slides', 'html', 'design', 'markdown', 'mermaid', 'txt', 'log', 'csv', 'json', 'image')),
  DROP CONSTRAINT posts_artifact_html_check,
  ADD CONSTRAINT posts_artifact_html_check CHECK (
    octet_length(artifact_html) <= 1048576 AND
    ((format IN ('html', 'design') AND length(btrim(artifact_html)) > 0) OR
     (format NOT IN ('html', 'design') AND artifact_html = ''))
  );

ALTER TABLE post_revisions
  DROP CONSTRAINT post_revisions_format_check,
  ADD CONSTRAINT post_revisions_format_check CHECK (format IN ('page', 'slides', 'html', 'design', 'markdown', 'mermaid', 'txt', 'log', 'csv', 'json', 'image')),
  DROP CONSTRAINT post_revisions_artifact_html_check,
  ADD CONSTRAINT post_revisions_artifact_html_check CHECK (
    octet_length(artifact_html) <= 1048576 AND
    ((format IN ('html', 'design') AND length(btrim(artifact_html)) > 0) OR
     (format NOT IN ('html', 'design') AND artifact_html = ''))
  );

ALTER TABLE posts
  ADD COLUMN screen_count INTEGER NOT NULL DEFAULT 0,
  ADD CONSTRAINT posts_screen_count_check CHECK (screen_count >= 0 AND (format = 'design') = (screen_count > 0));
