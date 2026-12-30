ALTER TABLE posts
  DROP CONSTRAINT posts_format_check,
  ADD CONSTRAINT posts_format_check CHECK (format IN ('article', 'slides', 'html', 'markdown'));

ALTER TABLE post_revisions
  DROP CONSTRAINT post_revisions_format_check,
  ADD CONSTRAINT post_revisions_format_check CHECK (format IN ('article', 'slides', 'html', 'markdown'));
