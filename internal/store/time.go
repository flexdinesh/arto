package store

import (
	"database/sql"
	"fmt"
	"time"
)

// TimeArg encodes a timestamp for the database. The zero time denotes SQL NULL.
func (db *DB) TimeArg(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	if db.sqlite {
		return t.UnixMicro()
	}
	return t
}

// ScanTime reads a Postgres timestamp or SQLite Unix microseconds. SQL NULL
// leaves the destination at the zero time.
func ScanTime(dest *time.Time) sql.Scanner { return timeScanner{dest: dest} }

type timeScanner struct {
	dest *time.Time
}

func (s timeScanner) Scan(src any) error {
	switch v := src.(type) {
	case time.Time:
		*s.dest = v
	case int64:
		*s.dest = time.UnixMicro(v).UTC()
	case nil:
		*s.dest = time.Time{}
	default:
		return fmt.Errorf("store: cannot scan timestamp from %T", src)
	}
	return nil
}
