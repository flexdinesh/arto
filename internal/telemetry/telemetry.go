// Package telemetry sets up OpenTelemetry traces and metrics from the
// [telemetry] configuration (ADR 0031). It is the only package that links the
// OpenTelemetry SDK, its exporters and the Prometheus client. Instrumentation
// elsewhere (HTTP here, SQL in store, jobs in jobs, blobs in gocloud.dev)
// reads the OpenTelemetry globals, so it costs next to nothing while
// telemetry is off: Setup then leaves the globals untouched.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"

	"github.com/flexdinesh/arto/internal/config"
)

// ShutdownTimeout bounds Shutdown: flushing spans and metrics and stopping
// the metrics listener.
const ShutdownTimeout = 5 * time.Second

// Telemetry is the running telemetry: providers, exporters and the metrics
// listener. The zero value (telemetry off) is valid; Shutdown is then a no-op.
type Telemetry struct {
	traces  *sdktrace.TracerProvider
	metrics *sdkmetric.MeterProvider
	server  *http.Server
	ln      net.Listener
	served  chan struct{}

	once sync.Once
	err  error
}

// Setup builds the providers cfg asks for and installs them as the
// OpenTelemetry globals with the W3C trace-context propagator. Traces need
// an OTLP endpoint; metrics go to it and, with cfg.Prometheus, to /metrics
// on cfg.MetricsAddr, served by a listener Setup opens and Shutdown closes.
// When cfg.Enabled is false it returns a no-op Telemetry and changes nothing.
// The caller calls Shutdown last, after everything that records telemetry
// has stopped.
func Setup(ctx context.Context, cfg config.Telemetry, version string, logger *slog.Logger) (*Telemetry, error) {
	if !cfg.Enabled {
		return &Telemetry{}, nil
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		semconv.ServiceName(cfg.ServiceName), semconv.ServiceVersion(version)))
	if err != nil {
		return nil, fmt.Errorf("telemetry: resource: %w", err)
	}
	t := &Telemetry{}
	if err := t.build(ctx, cfg, res); err != nil {
		_ = t.Shutdown(ctx)
		return nil, err
	}
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn("telemetry", "err", err)
	}))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	if t.traces != nil {
		otel.SetTracerProvider(t.traces)
	}
	otel.SetMeterProvider(t.metrics)
	if t.server != nil {
		t.served = make(chan struct{})
		go func() {
			defer close(t.served)
			if err := t.server.Serve(t.ln); !errors.Is(err, http.ErrServerClosed) {
				logger.Error("metrics listener stopped", "err", err)
			}
		}()
		logger.Info("serving Prometheus metrics", "url", "http://"+t.ln.Addr().String()+"/metrics")
	}
	if cfg.OTLPEndpoint != "" {
		logger.Info("exporting telemetry over OTLP/HTTP", "endpoint", cfg.OTLPEndpoint, "sample_ratio", cfg.SampleRatio)
	}
	return t, nil
}

// build creates the providers, exporters and metrics listener without
// installing or starting anything; Shutdown releases what it made.
func (t *Telemetry) build(ctx context.Context, cfg config.Telemetry, res *resource.Resource) error {
	headers := make(map[string]string, len(cfg.OTLPHeaders))
	for k, v := range cfg.OTLPHeaders {
		headers[k] = v.Reveal()
	}
	readers := []sdkmetric.Option{sdkmetric.WithResource(res)}
	if cfg.OTLPEndpoint != "" {
		spans, err := otlptracehttp.New(ctx,
			otlptracehttp.WithEndpointURL(cfg.OTLPEndpoint+"/v1/traces"), otlptracehttp.WithHeaders(headers))
		if err != nil {
			return fmt.Errorf("telemetry: OTLP trace exporter: %w", err)
		}
		t.traces = sdktrace.NewTracerProvider(
			sdktrace.WithResource(res),
			sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRatio))),
			sdktrace.WithBatcher(redacting{spans}),
		)
		metrics, err := otlpmetrichttp.New(ctx,
			otlpmetrichttp.WithEndpointURL(cfg.OTLPEndpoint+"/v1/metrics"), otlpmetrichttp.WithHeaders(headers))
		if err != nil {
			return fmt.Errorf("telemetry: OTLP metric exporter: %w", err)
		}
		readers = append(readers, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metrics)))
	}
	if cfg.Prometheus {
		reg := prometheus.NewRegistry()
		if err := reg.Register(collectors.NewGoCollector()); err != nil {
			return fmt.Errorf("telemetry: Go collector: %w", err)
		}
		if err := reg.Register(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{})); err != nil {
			return fmt.Errorf("telemetry: process collector: %w", err)
		}
		exporter, err := otelprom.New(otelprom.WithRegisterer(reg))
		if err != nil {
			return fmt.Errorf("telemetry: Prometheus exporter: %w", err)
		}
		readers = append(readers, sdkmetric.WithReader(exporter))
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.MetricsAddr)
		if err != nil {
			return fmt.Errorf("telemetry: metrics listener: %w", err)
		}
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
		t.ln = ln
		t.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	}
	t.metrics = sdkmetric.NewMeterProvider(readers...)
	return nil
}

// MetricsAddr returns the metrics listener's address, or "" without one.
func (t *Telemetry) MetricsAddr() string {
	if t == nil || t.ln == nil {
		return ""
	}
	return t.ln.Addr().String()
}

// Shutdown flushes and stops the providers and closes the metrics listener,
// within ShutdownTimeout. Later calls return the first call's result.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	if t == nil {
		return nil
	}
	t.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
		defer cancel()
		var errs []error
		if t.traces != nil {
			errs = append(errs, t.traces.Shutdown(ctx))
		}
		if t.metrics != nil {
			errs = append(errs, t.metrics.Shutdown(ctx))
		}
		if t.server != nil && t.served != nil {
			errs = append(errs, t.server.Shutdown(ctx))
			<-t.served
		} else if t.ln != nil {
			errs = append(errs, t.ln.Close())
		}
		if err := errors.Join(errs...); err != nil {
			t.err = fmt.Errorf("telemetry: shutdown: %w", err)
		}
	})
	return t.err
}
