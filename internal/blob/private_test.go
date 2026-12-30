package blob_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flexdinesh/arto/internal/blob"
	"go.opentelemetry.io/otel/trace"
)

func TestPrivateContextSuppressesParentSampling(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	parent := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1}, TraceFlags: trace.FlagsSampled,
	})
	ctx = trace.ContextWithSpanContext(ctx, parent)
	private := blob.PrivateContext(ctx)
	sc := trace.SpanContextFromContext(private)
	if !sc.IsValid() || sc.IsSampled() || sc.TraceID() == parent.TraceID() {
		t.Fatal("private operation must have an independent, unsampled parent")
	}
	deadline, _ := ctx.Deadline()
	if want, ok := private.Deadline(); !ok || !want.Equal(deadline) {
		t.Fatal("private operation lost its deadline")
	}
	cancel()
	if !errors.Is(private.Err(), context.Canceled) {
		t.Fatal("private operation lost cancellation")
	}
}
