package jobs

import (
	"errors"

	"github.com/riverqueue/river/riverdriver/riversqlite"

	"github.com/flexdinesh/arto/internal/store"
)

// NewSQLite returns a queue on a local SQLite store. River runs on the
// store's single write connection, so its fetches, completions and
// maintenance queue behind app writes instead of competing for SQLite's
// write lock (no SQLITE_BUSY).
func NewSQLite(db *store.DB, opts Options) (*Queue, error) {
	if !db.IsSQLite() {
		return nil, errors.New("jobs: NewSQLite needs a SQLite store")
	}
	return newQueue(riversqlite.New(db.Write), opts)
}
