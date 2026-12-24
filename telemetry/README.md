# telemetry

`telemetry` configures global OpenTelemetry OTLP gRPC tracing and metrics export for Go services.

## Usage

```go
shutdown, err := telemetry.Setup(ctx, "edge", opts.Telemetry)
if err != nil {
    return err
}
defer shutdown()
```

- When `opts.Endpoint` is set (for example `http://otel-collector:4317` or `https://otel.example.com:4317`), both traces and metrics export over OTLP gRPC using the URL scheme to select plaintext or TLS.
- When `opts.Endpoint` is empty, standard `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, and `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT` environment variables enable export.
- When `opts.Endpoint` and those environment variables are all empty, `Setup` returns a no-op shutdown function without starting any exporter.
- The returned `shutdown` function flushes pending spans and metrics using an independent 5-second timeout context.
