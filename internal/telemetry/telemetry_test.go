package telemetry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/flexdinesh/arto/internal/config"
)

// Setup installs OpenTelemetry globals, so the tests that call it are not
// parallel; tests that run in parallel pass providers explicitly.

func TestDisabledLeavesGlobals(t *testing.T) {
	tp, mp, prop := otel.GetTracerProvider(), otel.GetMeterProvider(), otel.GetTextMapPropagator()
	tel, err := Setup(t.Context(), config.Telemetry{
		ServiceName: "arto", SampleRatio: 1, Prometheus: true, MetricsAddr: "127.0.0.1:0",
	}, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if otel.GetTracerProvider() != tp || otel.GetMeterProvider() != mp || otel.GetTextMapPropagator() != prop {
		t.Error("disabled Setup changed the OpenTelemetry globals")
	}
	if tel.MetricsAddr() != "" {
		t.Errorf("disabled Setup listens on %s", tel.MetricsAddr())
	}
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Errorf("Shutdown = %v", err)
	}
}

func TestPrometheusServesHTTPMetrics(t *testing.T) {
	tel, err := Setup(t.Context(), config.Telemetry{
		Enabled: true, ServiceName: "arto", SampleRatio: 1, Prometheus: true, MetricsAddr: "127.0.0.1:0",
	}, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })
	addr := tel.MetricsAddr()
	if addr == "" {
		t.Fatal("no metrics listener")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /p/{id}", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	h := Handler(Route(mux))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/p/abc123", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("request = %d", rec.Code)
	}

	body := get(t, "http://"+addr+"/metrics")
	for _, want := range []string{"http_server_request_duration_seconds", `http_route="/p/{id}"`, `service_name="arto"`, "go_goroutines"} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics lacks %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "abc123") {
		t.Error("/metrics records the request path")
	}
	// The app's public mux never serves metrics; the listener serves nothing else.
	if resp, err := http.Get("http://" + addr + "/"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET / on the metrics listener = %v, %v", resp, err)
	} else {
		resp.Body.Close()
	}

	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown = %v", err)
	}
	if resp, err := http.Get("http://" + addr + "/metrics"); err == nil {
		resp.Body.Close()
		t.Error("metrics listener still serves after Shutdown")
	}
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Errorf("second Shutdown = %v", err)
	}
}

func TestOTLPExportsOnShutdown(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{} // path -> body
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("X-Api-Key") != "key-value" {
			t.Errorf("%s without the configured header: %v", r.URL.Path, r.Header)
		}
		got[r.URL.Path] += string(b)
	}))
	defer collector.Close()

	tel, err := Setup(t.Context(), config.Telemetry{
		Enabled: true, ServiceName: "arto", SampleRatio: 1, OTLPEndpoint: collector.URL + "/otlp",
		OTLPHeaders: map[string]config.Secret{"X-Api-Key": config.NewSecret("key-value")},
	}, "v1.2.3", nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /p/{id}", func(http.ResponseWriter, *http.Request) {})
	Handler(Route(mux)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/p/secret-share-id?token=t0k", nil))
	if err := tel.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	traces, metrics := got["/otlp/v1/traces"], got["/otlp/v1/metrics"]
	for _, want := range []string{"/p/{id}", "v1.2.3"} {
		if !strings.Contains(traces, want) {
			t.Errorf("exported traces lack %q (paths %v)", want, keys(got))
		}
	}
	if !strings.Contains(metrics, "http.server.request.duration") {
		t.Errorf("exported metrics lack http.server.request.duration (paths %v)", keys(got))
	}
	for path, body := range got {
		if strings.Contains(body, "secret-share-id") || strings.Contains(body, "t0k") {
			t.Errorf("%s exports the request path or query", path)
		}
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestSetupFailsOnBusyMetricsAddr(t *testing.T) {
	first, err := Setup(t.Context(), config.Telemetry{
		Enabled: true, ServiceName: "arto", SampleRatio: 1, Prometheus: true, MetricsAddr: "127.0.0.1:0",
	}, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Shutdown(context.Background()) })
	_, err = Setup(t.Context(), config.Telemetry{
		Enabled: true, ServiceName: "arto", SampleRatio: 1, Prometheus: true, MetricsAddr: first.MetricsAddr(),
	}, "test", nil)
	if err == nil || !strings.Contains(err.Error(), "metrics listener") {
		t.Errorf("Setup on a busy address = %v", err)
	}
}

func TestSpansNamedByRouteWithoutPathOrQuery(t *testing.T) {
	t.Parallel()
	spans := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(redacting{spans}))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	mux := http.NewServeMux()
	mux.HandleFunc("GET /p/{id}", func(http.ResponseWriter, *http.Request) {})
	// A middleware that copies the request sits between the two, as
	// authn's does in the app.
	copying := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithoutCancel(r.Context())))
		})
	}
	h := newHandler(copying(Route(mux)), otelhttp.WithTracerProvider(tp))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/p/secret-share-id?token=setup-token", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/nowhere/else", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", nil))

	got := spans.GetSpans()
	if len(got) != 2 {
		t.Fatalf("spans = %d, want 2 (health checks are not traced)", len(got))
	}
	if got[0].Name != "GET /p/{id}" || got[1].Name != "GET" {
		t.Errorf("span names = %q, %q", got[0].Name, got[1].Name)
	}
	attrs := map[attribute.Key]string{}
	for _, kv := range got[0].Attributes {
		attrs[kv.Key] = kv.Value.String()
	}
	if attrs["http.route"] != "/p/{id}" {
		t.Errorf("http.route = %q", attrs["http.route"])
	}
	for _, s := range got {
		for _, kv := range s.Attributes {
			v := kv.Value.String()
			if strings.Contains(v, "secret-share-id") || strings.Contains(v, "setup-token") || strings.Contains(v, "nowhere") {
				t.Errorf("span %q records %s = %q", s.Name, kv.Key, v)
			}
		}
	}
}

func get(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d, %v", url, resp.StatusCode, err)
	}
	return string(b)
}
