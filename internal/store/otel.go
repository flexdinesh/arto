package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"

	"github.com/XSAM/otelsql"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.opentelemetry.io/otel/trace"
)

// instrument returns otelsql options for one pool: spans and metrics through
// the global OpenTelemetry providers (no-ops unless internal/telemetry
// installed them), tagged with the engine and pool. Query text is recorded,
// arguments never. A statement gets a span only inside a traced operation (a
// request, a job, opening the backends), so River's polling adds metrics
// but no traces of its own.
func instrument(system attribute.KeyValue, pool string) []otelsql.Option {
	return []otelsql.Option{
		otelsql.WithAttributes(system, attribute.String("db.client.connection.pool.name", pool)),
		otelsql.WithSpanOptions(otelsql.SpanOptions{
			DisableErrSkip:       true,
			OmitConnResetSession: true,
			OmitRows:             true,
			SpanFilter: func(ctx context.Context, _ otelsql.Method, _ string, _ []driver.NamedValue) bool {
				return trace.SpanContextFromContext(ctx).IsValid()
			},
		}),
	}
}

var (
	postgresSystem = semconv.DBSystemNamePostgreSQL
	sqliteSystem   = semconv.DBSystemNameSQLite
)

// registerPoolStats reports both pools' connection statistics as metrics
// until Close.
func (db *DB) registerPoolStats(system attribute.KeyValue) error {
	for name, pool := range map[string]*sql.DB{"write": db.Write, "read": db.Read} {
		reg, err := otelsql.RegisterDBStatsMetrics(pool, instrument(system, name)...)
		if err != nil {
			return errors.Join(err, db.unregisterPoolStats())
		}
		db.stats = append(db.stats, reg)
	}
	return nil
}

func (db *DB) unregisterPoolStats() error {
	var errs []error
	for _, reg := range db.stats {
		errs = append(errs, reg.Unregister())
	}
	db.stats = nil
	return errors.Join(errs...)
}
