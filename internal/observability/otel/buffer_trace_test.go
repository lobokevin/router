package otel_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	oteltrace "go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"

	"weave-os/router/internal/observability/otel"
	"weave-os/router/internal/telemetry"
)

func (c *collector) allSpans(t *testing.T) []*tracev1.Span {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var spans []*tracev1.Span
	for _, p := range c.payloads {
		var req coltracepb.ExportTraceServiceRequest
		require.NoError(t, proto.Unmarshal(p, &req))
		for _, rs := range req.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				spans = append(spans, ss.Spans...)
			}
		}
	}
	return spans
}

func TestNewBufferWithContext_UsesActiveSpanContext(t *testing.T) {
	tracerProvider := trace.NewTracerProvider(trace.WithSyncer(tracetest.NewInMemoryExporter()))
	defer func() {
		_ = tracerProvider.Shutdown(context.Background())
	}()

	coll := newCollector(t)
	em := newTestEmitter(t, coll.server.URL)

	ctx := context.Background()
	tracer := tracerProvider.Tracer("test-tracer")
	ctx, span := tracer.Start(ctx, "test-parent")
	span.SetAttributes(attribute.String("test", "value"))
	defer span.End()

	sc := span.SpanContext()
	require.True(t, sc.IsValid(), "span context must be valid")

	buf := otel.NewBufferWithContext(ctx, em)
	require.NotNil(t, buf)

	buf.Record(makeSpan("child-span"))
	buf.Flush()

	require.NoError(t, em.Shutdown(ctx))

	spans := coll.allSpans(t)
	require.Len(t, spans, 1)

	traceID := sc.TraceID()
	spanID := sc.SpanID()
	assert.Equal(t, traceID[:], spans[0].TraceId, "trace ID must match parent span")
	assert.Equal(t, spanID[:], spans[0].ParentSpanId, "parent span ID must match")
}

func TestNewBufferWithContext_FallbackWithoutSpan(t *testing.T) {
	coll := newCollector(t)
	em := newTestEmitter(t, coll.server.URL)

	ctx := context.Background()
	buf := otel.NewBufferWithContext(ctx, em)
	require.NotNil(t, buf)

	buf.Record(makeSpan("orphan-span"))
	buf.Flush()

	require.NoError(t, em.Shutdown(ctx))

	spans := coll.allSpans(t)
	require.Len(t, spans, 1)
	assert.Len(t, spans[0].TraceId, 16)
	assert.NotEqual(t, make([]byte, 16), spans[0].TraceId, "trace ID must be non-zero")
	assert.Empty(t, spans[0].ParentSpanId, "parent span ID must be empty when no parent")
}

func TestNewBufferWithContext_NilContext(t *testing.T) {
	coll := newCollector(t)
	em := newTestEmitter(t, coll.server.URL)

	var buf *otel.Buffer
	assert.NotPanics(t, func() { buf = otel.NewBufferWithContext(nil, em) }) //nolint:staticcheck // deliberate nil ctx pins the panic guard
	require.NotNil(t, buf)

	buf.Record(makeSpan("nil-ctx-span"))
	buf.Flush()

	require.NoError(t, em.Shutdown(context.Background()))

	spans := coll.allSpans(t)
	require.Len(t, spans, 1)
	assert.NotEqual(t, make([]byte, 16), spans[0].TraceId)
	assert.Empty(t, spans[0].ParentSpanId)
}

func TestNewBufferWithContext_PartialSpanContextSeedsTraceOnly(t *testing.T) {
	coll := newCollector(t)
	em := newTestEmitter(t, coll.server.URL)

	tid, err := oteltrace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	require.NoError(t, err)
	sc := oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
		TraceID:    tid,
		TraceFlags: oteltrace.FlagsSampled,
	})
	require.True(t, sc.HasTraceID())
	require.False(t, sc.HasSpanID())
	require.False(t, sc.IsValid())

	ctx := oteltrace.ContextWithSpanContext(context.Background(), sc)
	buf := otel.NewBufferWithContext(ctx, em)
	require.NotNil(t, buf)

	buf.Record(makeSpan("partial-ctx-span"))
	buf.Flush()

	require.NoError(t, em.Shutdown(ctx))

	spans := coll.allSpans(t)
	require.Len(t, spans, 1)
	assert.Equal(t, tid[:], spans[0].TraceId, "valid trace ID must seed even without a span ID")
	assert.Empty(t, spans[0].ParentSpanId, "zero span ID must not become a parent")
}

func TestNewBufferWithContext_FlushReuseKeepsSeededIDs(t *testing.T) {
	tracerProvider := trace.NewTracerProvider(trace.WithSyncer(tracetest.NewInMemoryExporter()))
	defer func() {
		_ = tracerProvider.Shutdown(context.Background())
	}()

	coll := newCollector(t)
	em := newTestEmitter(t, coll.server.URL)

	ctx := context.Background()
	tracer := tracerProvider.Tracer("test-tracer")
	ctx, span := tracer.Start(ctx, "test-parent")
	defer span.End()
	sc := span.SpanContext()
	require.True(t, sc.IsValid())

	buf := otel.NewBufferWithContext(ctx, em)
	require.NotNil(t, buf)

	buf.Record(makeSpan("first-flush"))
	buf.Flush()
	buf.Record(makeSpan("second-flush"))
	buf.Flush()

	require.NoError(t, em.Shutdown(ctx))

	spans := coll.allSpans(t)
	require.Len(t, spans, 2)
	traceID := sc.TraceID()
	spanID := sc.SpanID()
	for _, s := range spans {
		assert.Equal(t, traceID[:], s.TraceId)
		assert.Equal(t, spanID[:], s.ParentSpanId)
	}
}

func TestNewBufferWithContext_LogsCarrySeededTraceAndSpanIDs(t *testing.T) {
	tracerProvider := trace.NewTracerProvider(trace.WithSyncer(tracetest.NewInMemoryExporter()))
	defer func() {
		_ = tracerProvider.Shutdown(context.Background())
	}()

	coll := newPathCollector(t)
	em := newPathEmitter(t, coll.server.URL)

	ctx := context.Background()
	tracer := tracerProvider.Tracer("test-tracer")
	ctx, span := tracer.Start(ctx, "test-parent")
	defer span.End()
	sc := span.SpanContext()
	require.True(t, sc.IsValid())

	buf := otel.NewBufferWithContext(ctx, em)
	require.NotNil(t, buf)
	buf.RecordLog(telemetry.LogRecord{Name: "router.call", Time: time.Now(), Severity: telemetry.SeverityInfo})
	buf.Flush()

	require.NoError(t, em.Shutdown(ctx))

	recs := coll.logRecords(t)
	require.Len(t, recs, 1)
	traceID := sc.TraceID()
	spanID := sc.SpanID()
	assert.Equal(t, traceID[:], recs[0].traceID)
	assert.Equal(t, spanID[:], recs[0].spanID)
}

func TestEmitterNewRecorder_WithContext(t *testing.T) {
	tracerProvider := trace.NewTracerProvider(trace.WithSyncer(tracetest.NewInMemoryExporter()))
	defer func() {
		_ = tracerProvider.Shutdown(context.Background())
	}()

	coll := newCollector(t)
	em := newTestEmitter(t, coll.server.URL)

	ctx := context.Background()
	tracer := tracerProvider.Tracer("test-tracer")
	ctx, span := tracer.Start(ctx, "test-parent")
	defer span.End()

	sc := span.SpanContext()
	require.True(t, sc.IsValid())

	recorder := em.NewRecorder(ctx)
	require.NotNil(t, recorder)

	ctxWithRecorder := telemetry.WithRecorder(ctx, recorder)
	telemetry.Record(ctxWithRecorder, makeSpan("test-span"))
	telemetry.Flush(ctxWithRecorder)

	require.NoError(t, em.Shutdown(ctx))

	spans := coll.allSpans(t)
	require.Len(t, spans, 1)
	traceID := sc.TraceID()
	spanID := sc.SpanID()
	assert.Equal(t, traceID[:], spans[0].TraceId)
	assert.Equal(t, spanID[:], spans[0].ParentSpanId)
}
