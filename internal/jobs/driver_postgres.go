package jobs

import (
	"errors"

	"github.com/riverqueue/river/riverdriver/riverdatabasesql"

	"github.com/flexdinesh/arto/internal/store"
)

// NewPostgres returns a queue on a Postgres store. River uses the store's
// write pool (its background client shares the write connection budget) and
// polls for jobs instead of LISTEN/NOTIFY.
func NewPostgres(db *store.DB, opts Options) (*Queue, error) {
	if db.IsSQLite() {
		return nil, errors.New("jobs: NewPostgres needs a Postgres store")
	}
	return newQueue(riverdatabasesql.New(db.Write), opts)
}
