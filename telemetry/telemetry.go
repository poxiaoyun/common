// Package telemetry configures global OpenTelemetry OTLP gRPC tracing and
// metrics export for services using xiaoshiai.cn/common.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"xiaoshiai.cn/common/log"
	"xiaoshiai.cn/common/version"
)

const shutdownTimeout = 5 * time.Second

// Options configures OpenTelemetry OTLP gRPC tracing and metrics export.
type Options struct {
	// Endpoint is the OTLP gRPC collector URL (for example "http://otel-collector:4317"
	// or "https://otel.example.com:4317"). When empty, standard
	// OTEL_EXPORTER_OTLP[_TRACES|_METRICS]_ENDPOINT environment variables apply.
	Endpoint string `json:"endpoint,omitempty" description:"OTLP gRPC endpoint URL (e.g. http://otel-collector:4317)"`
	// SampleRate is the trace sampling percentage in [0, 100].
	SampleRate int `json:"sampleRate,omitempty" description:"Trace sampling rate percentage (0-100)"`
}

// NewDefaultOptions returns the default telemetry configuration.
func NewDefaultOptions() *Options {
	return &Options{SampleRate: 100}
}

// Setup initializes global OpenTelemetry TracerProvider, MeterProvider, and W3C
// propagators, returning a shutdown function that flushes within 5 seconds.
// When Endpoint and standard OTEL_EXPORTER_OTLP_* environment variables are
// unset, Setup returns a no-op shutdown function without starting any exporter.
func Setup(ctx context.Context, service string, opts *Options) (func(), error) {
	if opts == nil {
		opts = NewDefaultOptions()
	}
	if opts.SampleRate < 0 || opts.SampleRate > 100 {
		return nil, fmt.Errorf("telemetry: sampleRate %d out of range [0, 100]", opts.SampleRate)
	}

	endpoint := strings.TrimSpace(opts.Endpoint)
	if endpoint != "" {
		if err := validateEndpoint(endpoint); err != nil {
			return nil, fmt.Errorf("telemetry: %w", err)
		}
	}

	enableTraces := endpoint != "" || hasEnv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_ENDPOINT")
	enableMetrics := endpoint != "" || hasEnv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "OTEL_EXPORTER_OTLP_ENDPOINT")
	if !enableTraces && !enableMetrics {
		return func() {}, nil
	}

	res, err := buildResource(ctx, service)
	if err != nil {
		return nil, err
	}

	var tp *sdktrace.TracerProvider
	if enableTraces {
		var expOpts []otlptracegrpc.Option
		if endpoint != "" {
			expOpts = append(expOpts, traceEndpointOption(endpoint))
		}
		exp, err := otlptracegrpc.New(ctx, expOpts...)
		if err != nil {
			return nil, fmt.Errorf("telemetry: create trace exporter: %w", err)
		}
		tp = sdktrace.NewTracerProvider(
			sdktrace.WithResource(res),
			sdktrace.WithSampler(buildSampler(opts.SampleRate)),
			sdktrace.WithBatcher(exp),
		)
		otel.SetTracerProvider(tp)
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
			propagation.TraceContext{},
			propagation.Baggage{},
		))
	}

	var mp *sdkmetric.MeterProvider
	if enableMetrics {
		var expOpts []otlpmetricgrpc.Option
		if endpoint != "" {
			expOpts = append(expOpts, metricEndpointOption(endpoint))
		}
		exp, err := otlpmetricgrpc.New(ctx, expOpts...)
		if err != nil {
			if tp != nil {
				shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
				_ = tp.Shutdown(shutdownCtx)
				cancel()
			}
			return nil, fmt.Errorf("telemetry: create metric exporter: %w", err)
		}
		mp = sdkmetric.NewMeterProvider(
			sdkmetric.WithResource(res),
			sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp)),
		)
		otel.SetMeterProvider(mp)
	}

	logger := log.FromContext(ctx)
	return func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if tp != nil {
			if err := tp.Shutdown(shutdownCtx); err != nil {
				logger.Error(err, "failed to shutdown trace provider")
			}
		}
		if mp != nil {
			if err := mp.Shutdown(shutdownCtx); err != nil {
				logger.Error(err, "failed to shutdown meter provider")
			}
		}
	}, nil
}

func buildSampler(sampleRate int) sdktrace.Sampler {
	switch {
	case sampleRate <= 0:
		return sdktrace.ParentBased(sdktrace.NeverSample())
	case sampleRate >= 100:
		return sdktrace.ParentBased(sdktrace.AlwaysSample())
	default:
		return sdktrace.ParentBased(sdktrace.TraceIDRatioBased(float64(sampleRate) / 100))
	}
}

func buildResource(ctx context.Context, service string) (*resource.Resource, error) {
	var attrs []attribute.KeyValue
	if name := strings.TrimSpace(service); name != "" {
		attrs = append(attrs, semconv.ServiceName(name))
	}
	if ver := strings.TrimSpace(version.Get().GitVersion); ver != "" {
		attrs = append(attrs, semconv.ServiceVersion(ver))
	}
	res, err := resource.New(
		ctx,
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
		resource.WithHost(),
		resource.WithAttributes(attrs...),
	)
	if err != nil && !errors.Is(err, resource.ErrPartialResource) && !errors.Is(err, resource.ErrSchemaURLConflict) {
		return nil, fmt.Errorf("telemetry: build resource: %w", err)
	}
	return res, nil
}

func hasEnv(keys ...string) bool {
	for _, key := range keys {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	return false
}

func validateEndpoint(raw string) error {
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return fmt.Errorf("invalid endpoint URL %q: %w", raw, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("unsupported endpoint scheme %q in %q (expected http or https)", u.Scheme, raw)
		}
		if u.Host == "" {
			return fmt.Errorf("missing host in endpoint %q", raw)
		}
		return nil
	}
	if strings.ContainsAny(raw, " /\t\r\n") {
		return fmt.Errorf("invalid endpoint %q", raw)
	}
	return nil
}

func traceEndpointOption(endpoint string) otlptracegrpc.Option {
	if strings.Contains(endpoint, "://") {
		return otlptracegrpc.WithEndpointURL(endpoint)
	}
	return otlptracegrpc.WithEndpoint(endpoint)
}

func metricEndpointOption(endpoint string) otlpmetricgrpc.Option {
	if strings.Contains(endpoint, "://") {
		return otlpmetricgrpc.WithEndpointURL(endpoint)
	}
	return otlpmetricgrpc.WithEndpoint(endpoint)
}
