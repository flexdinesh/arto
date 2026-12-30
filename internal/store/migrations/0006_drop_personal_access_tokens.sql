-- Retire personal access tokens. OAuth credentials and revision audit values remain in their own tables.
DROP TABLE IF EXISTS tokens;
