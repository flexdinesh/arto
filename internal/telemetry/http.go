package telemetry

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Handler traces and measures each request h serves (a server span and the
// http.server.* metrics), through the global providers. Wrap the outermost
// handler; put Route directly around the ServeMux so spans and metrics are
// named by the matched pattern ("GET /p/{id}"), never by the path. Health
// checks are not recorded.
func Handler(h http.Handler) http.Handler { return newHandler(h) }

func newHandler(h http.Handler, opts ...otelhttp.Option) http.Handler {
	return otelhttp.NewHandler(h, "http.server", append([]otelhttp.Option{
		otelhttp.WithRouteTracking(),
		otelhttp.WithSpanNameFormatter(spanName),
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/healthz" && r.URL.Path != "/readyz"
		}),
	}, opts...)...)
}

// Route records the ServeMux pattern that served the request on Handler's
// span and metrics. It must wrap the mux directly, inside any middleware
// that copies the request.
func Route(mux http.Handler) http.Handler { return otelhttp.RouteMiddleware(mux) }

// spanName is "METHOD /route" with the matched pattern's path (no method or
// host), or the method alone before a pattern matched.
func spanName(_ string, r *http.Request) string {
	route := r.Pattern
	if route == "" {
		return r.Method
	}
	if _, rest, ok := strings.Cut(route, " "); ok {
		route = rest
	}
	if i := strings.IndexByte(route, '/'); i > 0 {
		route = route[i:]
	}
	return r.Method + " " + route
}

// redactedKeys are span attributes never exported: request paths and
// queries carry link posts' share links, media keys and setup or
// set-password tokens. The route (http.route) stays.
var redactedKeys = []attribute.Key{"url.path", "url.query", "url.full"}

// redacting drops redactedKeys from every span before export.
type redacting struct{ sdktrace.SpanExporter }

func (e redacting) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	out := make([]sdktrace.ReadOnlySpan, len(spans))
	for i, s := range spans {
		out[i] = redactedSpan{s}
	}
	return e.SpanExporter.ExportSpans(ctx, out)
}

type redactedSpan struct{ sdktrace.ReadOnlySpan }

func (s redactedSpan) Attributes() []attribute.KeyValue {
	return slices.DeleteFunc(slices.Clone(s.ReadOnlySpan.Attributes()), func(kv attribute.KeyValue) bool {
		return slices.Contains(redactedKeys, kv.Key)
	})
}
