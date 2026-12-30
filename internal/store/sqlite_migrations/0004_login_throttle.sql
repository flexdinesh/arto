-- Failed sign-in and password-change attempts in fixed windows (identity).
-- Same shape as on Postgres: key is the SHA-256 hex of the throttle key,
-- window_start integer Unix microseconds.
CREATE TABLE login_throttle (
  key          TEXT PRIMARY KEY,
  window_start INTEGER NOT NULL,
  fails        INTEGER NOT NULL
) STRICT;
CREATE INDEX login_throttle_window_idx ON login_throttle (window_start);
