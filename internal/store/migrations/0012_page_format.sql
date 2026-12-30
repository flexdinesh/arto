ALTER TABLE posts
  DROP CONSTRAINT posts_format_check,
  ALTER COLUMN format SET DEFAULT 'page';
UPDATE posts SET format = 'page' WHERE format = 'article';
ALTER TABLE posts
  ADD CONSTRAINT posts_format_check CHECK (format IN ('page', 'slides', 'html', 'markdown'));

ALTER TABLE post_revisions
  DROP CONSTRAINT post_revisions_format_check,
  ALTER COLUMN format SET DEFAULT 'page';
UPDATE post_revisions SET format = 'page' WHERE format = 'article';
ALTER TABLE post_revisions
  ADD CONSTRAINT post_revisions_format_check CHECK (format IN ('page', 'slides', 'html', 'markdown'));
