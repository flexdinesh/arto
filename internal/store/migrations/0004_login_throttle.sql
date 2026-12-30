-- Failed sign-in and password-change attempts in fixed windows (identity),
-- shared by every replica. key is the SHA-256 hex of the throttle key, never
-- the raw email or user id.
CREATE TABLE login_throttle (
  key          text PRIMARY KEY,
  window_start timestamptz NOT NULL,
  fails        integer NOT NULL
);
CREATE INDEX login_throttle_window_idx ON login_throttle (window_start);
