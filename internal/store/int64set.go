package store

import (
	"strconv"
	"strings"
)

// Int64Set returns a subquery that lists the integers of an Int64SetArg
// bound to param, for conditions such as "p.seq IN (" + db.Int64Set("$3") + ")".
// One bind parameter carries any number of values.
func (db *DB) Int64Set(param string) string {
	if db.sqlite {
		return "SELECT value FROM json_each(" + param + ")"
	}
	return "SELECT jsonb_array_elements_text(" + param + "::jsonb)::bigint"
}

// Int64SetArg encodes vals for a parameter used with Int64Set.
func Int64SetArg(vals []int64) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, v := range vals {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(v, 10))
	}
	b.WriteByte(']')
	return b.String()
}
