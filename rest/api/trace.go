package api

import (
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"
)

// OpenTelemetryPlugin instruments registered routes with OpenTelemetry HTTP
// semantic conventions for both traces and metrics.
type OpenTelemetryPlugin struct {
	// TraceProvider creates route spans (defaults to global provider when nil).
	TraceProvider trace.TracerProvider
	// MeterProvider records HTTP server metrics (defaults to global provider when nil).
	MeterProvider metric.MeterProvider
}

var _ RoutePlugin = OpenTelemetryPlugin{}

// Install satisfies Plugin. Route instrumentation is installed by OnRoute.
func (o OpenTelemetryPlugin) Install(*API) error {
	return nil
}

// OnBuild satisfies RoutePlugin. Route instrumentation is installed by OnRoute.
func (o OpenTelemetryPlugin) OnBuild(*API, []*Route) error {
	return nil
}

// OnRoute prepends HTTP tracing and metric recording to route filters.
func (o OpenTelemetryPlugin) OnRoute(route *Route) error {
	var opts []otelhttp.Option
	if o.TraceProvider != nil {
		opts = append(opts, otelhttp.WithTracerProvider(o.TraceProvider))
	}
	if o.MeterProvider != nil {
		opts = append(opts, otelhttp.WithMeterProvider(o.MeterProvider))
	}
	middleware := otelhttp.NewMiddleware(route.Path, opts...)
	filter := FilterFunc(func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			routeAttribute := semconv.HTTPRoute(route.Path)
			trace.SpanFromContext(r.Context()).SetAttributes(routeAttribute)
			labeler, _ := otelhttp.LabelerFromContext(r.Context())
			labeler.Add(routeAttribute)
			next.ServeHTTP(w, r)
		})
		middleware(handler).ServeHTTP(w, r)
	})
	route.Filters = append([]Filter{filter}, route.Filters...)
	return nil
}

// NewOpenTelemetryFilter traces requests with provider.
func NewOpenTelemetryFilter(provider trace.TracerProvider) FilterFunc {
	otelhandler := otelhttp.NewMiddleware("operation", otelhttp.WithTracerProvider(provider))
	return func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		otelhandler(next).ServeHTTP(w, r)
	}
}

// NewEndUserTraceFilter records the authenticated end-user subject identifier
// on the current span. Install it after NewAuthenticationFilter only when the
// authentication domain represents its subjects as end users and collecting
// end-user identifiers has been explicitly enabled.
func NewEndUserTraceFilter() FilterFunc {
	return func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		authentication := AuthenticationFromContext(r.Context())
		trace.SpanFromContext(r.Context()).SetAttributes(semconv.EnduserID(authentication.ID))
		next.ServeHTTP(w, r)
	}
}

// NewAuthorizationTraceFilter records the request authorization target on the
// current span. Install it after NewAttributeExtractionFilter. Resource names may be
// sensitive or high-cardinality, so callers must enable this filter explicitly.
func NewAuthorizationTraceFilter() FilterFunc {
	return func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		authorization := AttributesFromContext(r.Context())
		resources := make([]string, 0, len(authorization.Resources))
		for _, resource := range authorization.Resources {
			resources = append(resources, resource.Resource+":"+resource.Name)
		}
		trace.SpanFromContext(r.Context()).SetAttributes(
			attribute.String("authorization.action", authorization.Action),
			attribute.StringSlice("authorization.resources", resources),
		)
		next.ServeHTTP(w, r)
	}
}
