package identity

import (
	"context"

	"github.com/flexdinesh/arto/internal/store"
)

// DummyHashUsable reports whether the hash verified for unknown emails is a
// well-formed argon2id hash, so those logins cost a real check.
func DummyHashUsable(s *Service) bool {
	_, _, _, err := decodeHash(s.dummy)
	return err == nil
}

// RequireOtherAdmin runs the last-enabled-admin guard SetRole and
// SetDisabled apply before taking admin away from userID. Through those
// operations the acting admin always remains, so tests reach it directly.
func RequireOtherAdmin(ctx context.Context, s *Service, userID string) error {
	return s.db.Tx(ctx, func(tx *store.WriteTx) error { return requireOtherAdmin(ctx, tx, userID) })
}

// DeriveTeamSlug is the slug derived from a team name ("" if none).
var DeriveTeamSlug = deriveTeamSlug

// ParseTeamSlug normalizes a slug input as team creation does.
func ParseTeamSlug(raw, name string) (string, error) { return parseTeamSlug("slug", raw, name) }
