package store_test

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/flexdinesh/arto/internal/store"
)

func TestInt64Set(t *testing.T) {
	t.Parallel()
	eachEngine(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		if _, err := db.Write.ExecContext(ctx, `CREATE TABLE nums (n bigint PRIMARY KEY)`); err != nil {
			t.Fatal(err)
		}
		all := []int64{-3, 1, 2, 1<<53 + 1, math.MaxInt64}
		for _, n := range all {
			if _, err := db.Write.ExecContext(ctx, `INSERT INTO nums (n) VALUES ($1)`, n); err != nil {
				t.Fatal(err)
			}
		}
		pick := func(vals []int64) []int64 {
			t.Helper()
			rows, err := db.Read.QueryContext(ctx,
				`SELECT n FROM nums WHERE n IN (`+db.Int64Set("$1")+`) ORDER BY n`, store.Int64SetArg(vals))
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var out []int64
			for rows.Next() {
				var n int64
				if err := rows.Scan(&n); err != nil {
					t.Fatal(err)
				}
				out = append(out, n)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			return out
		}
		if got := pick(nil); len(got) != 0 {
			t.Errorf("empty set = %v", got)
		}
		if got, want := pick([]int64{math.MaxInt64, 2, 7, -3, 2}), []int64{-3, 2, math.MaxInt64}; !slices.Equal(got, want) {
			t.Errorf("set = %v, want %v", got, want)
		}
		if got := pick([]int64{1<<53 + 1}); !slices.Equal(got, []int64{1<<53 + 1}) {
			t.Errorf("large value = %v (precision lost)", got)
		}
		if got := pick(all); !slices.Equal(got, all) {
			t.Errorf("all = %v", got)
		}
	})
}
