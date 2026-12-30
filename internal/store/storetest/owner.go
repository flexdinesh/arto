package storetest

import (
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/store"
)

// InsertOwner adds a credential-free content owner (no email, role member)
// in the default team on either engine. The installation keeps its mode
// and owner; its team becomes the default team.
func InsertOwner(t testing.TB, db *store.DB, id, name string, at time.Time) {
	t.Helper()
	err := db.Tx(t.Context(), func(tx *store.WriteTx) error {
		if _, err := tx.ExecContext(t.Context(), `
			INSERT INTO users (id, display_name, created_at, updated_at)
			VALUES ($1, $2, $3, $3)`, id, name, db.TimeArg(at)); err != nil {
			return err
		}
		return store.JoinDefaultTeam(t.Context(), tx, id, store.TeamRoleMember)
	})
	if err != nil {
		t.Fatalf("storetest: insert owner %q: %v", id, err)
	}
}
