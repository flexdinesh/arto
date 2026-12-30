package blob

import (
	"context"
	"crypto/rand"

	"go.opentelemetry.io/otel/trace"
)

// PrivateContext keeps cancellation and deadlines while suppressing spans
// under Arto's parent-based sampler. The blob driver can record a provider
// error before the caller redacts it, so use this around private byte I/O.
func PrivateContext(ctx context.Context) context.Context {
	var traceID trace.TraceID
	var spanID trace.SpanID
	_, _ = rand.Read(traceID[:])
	_, _ = rand.Read(spanID[:])
	return trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID,
		SpanID:  spanID,
	}))
}
