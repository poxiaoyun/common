package telemetry_test

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	colmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"

	"xiaoshiai.cn/common/telemetry"
)

type fakeOTLPCollector struct {
	coltracepb.UnimplementedTraceServiceServer
	colmetricspb.UnimplementedMetricsServiceServer

	mu         sync.Mutex
	traceReqs  []*coltracepb.ExportTraceServiceRequest
	metricReqs []*colmetricspb.ExportMetricsServiceRequest
}

func (f *fakeOTLPCollector) Export(_ context.Context, req *coltracepb.ExportTraceServiceRequest) (*coltracepb.ExportTraceServiceResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.traceReqs = append(f.traceReqs, req)
	return &coltracepb.ExportTraceServiceResponse{}, nil
}

type fakeMetricsServer struct {
	colmetricspb.UnimplementedMetricsServiceServer
	collector *fakeOTLPCollector
}

func (m *fakeMetricsServer) Export(_ context.Context, req *colmetricspb.ExportMetricsServiceRequest) (*colmetricspb.ExportMetricsServiceResponse, error) {
	m.collector.mu.Lock()
	defer m.collector.mu.Unlock()
	m.collector.metricReqs = append(m.collector.metricReqs, req)
	return &colmetricspb.ExportMetricsServiceResponse{}, nil
}

func startFakeCollector(t *testing.T) (string, *fakeOTLPCollector) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	collector := &fakeOTLPCollector{}
	srv := grpc.NewServer()
	coltracepb.RegisterTraceServiceServer(srv, collector)
	colmetricspb.RegisterMetricsServiceServer(srv, &fakeMetricsServer{collector: collector})
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		srv.Stop()
		_ = ln.Close()
	})
	return ln.Addr().String(), collector
}

func TestSetupDisabledByDefault(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "")

	shutdown, err := telemetry.Setup(t.Context(), "edge", nil)
	if err != nil {
		t.Fatalf("Setup(nil): %v", err)
	}
	shutdown()
}

func TestSetupValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		opts *telemetry.Options
		want string
	}{
		{
			name: "negative sample rate",
			opts: &telemetry.Options{SampleRate: -1},
			want: "sampleRate",
		},
		{
			name: "sample rate above 100",
			opts: &telemetry.Options{SampleRate: 101},
			want: "sampleRate",
		},
		{
			name: "unsupported scheme",
			opts: &telemetry.Options{Endpoint: "ftp://otel:4317", SampleRate: 100},
			want: "unsupported endpoint scheme",
		},
		{
			name: "invalid endpoint",
			opts: &telemetry.Options{Endpoint: "bad host:4317", SampleRate: 100},
			want: "invalid endpoint",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := telemetry.Setup(t.Context(), "edge", tc.opts); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Setup(%+v) err = %v; want error containing %q", tc.opts, err, tc.want)
			}
		})
	}
}

func TestSetupExportsTracesAndMetricsAndFlushesAfterCancel(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "")

	addr, collector := startFakeCollector(t)

	runCtx, cancel := context.WithCancel(t.Context())
	shutdown, err := telemetry.Setup(runCtx, "edge-test", &telemetry.Options{
		Endpoint:   "http://" + addr,
		SampleRate: 100,
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}

	_, span := otel.Tracer("test").Start(runCtx, "test-op")
	span.End()

	counter, err := otel.Meter("test").Int64Counter("edge.test.counter")
	if err != nil {
		t.Fatalf("Int64Counter: %v", err)
	}
	counter.Add(runCtx, 7)

	// Cancel runtime context before shutdown to verify flush uses an independent context.
	cancel()
	shutdown()

	collector.mu.Lock()
	defer collector.mu.Unlock()

	if len(collector.traceReqs) == 0 {
		t.Fatal("expected exported trace requests, got 0")
	}
	if len(collector.metricReqs) == 0 {
		t.Fatal("expected exported metric requests, got 0")
	}

	var sawServiceName bool
	for _, rm := range collector.metricReqs[0].GetResourceMetrics() {
		for _, kv := range rm.GetResource().GetAttributes() {
			if kv.GetKey() == "service.name" && kv.GetValue().GetStringValue() == "edge-test" {
				sawServiceName = true
			}
		}
	}
	if !sawServiceName {
		t.Fatal("resource attributes missing service.name=edge-test")
	}
}

func TestSetupHonorsStandardEnvVars(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")

	addr, collector := startFakeCollector(t)
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "http://"+addr)

	shutdown, err := telemetry.Setup(t.Context(), "edge-env", telemetry.NewDefaultOptions())
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	c, err := otel.Meter("test").Int64Counter("edge.env.counter")
	if err != nil {
		t.Fatal(err)
	}
	c.Add(t.Context(), 2)
	shutdown()

	collector.mu.Lock()
	defer collector.mu.Unlock()
	if len(collector.metricReqs) == 0 {
		t.Fatal("expected exported metric request via OTEL_EXPORTER_OTLP_METRICS_ENDPOINT")
	}
	if len(collector.traceReqs) != 0 {
		t.Fatalf("expected 0 trace requests when only OTEL_EXPORTER_OTLP_METRICS_ENDPOINT is set, got %d", len(collector.traceReqs))
	}
}
