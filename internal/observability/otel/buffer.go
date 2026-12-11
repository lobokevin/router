package otel

import (
	"context"
	"sync"

	oteltrace "go.opentelemetry.io/otel/trace"

	"weave-os/router/internal/telemetry"
)

type Buffer struct {
	emitter      *Emitter
	traceID      [16]byte
	parentSpanID [8]byte
	mu           sync.Mutex
	spans        []telemetry.Span
	logs         []telemetry.LogRecord
}

func NewBuffer(emitter *Emitter) *Buffer {
	return NewBufferWithContext(context.Background(), emitter)
}

func NewBufferWithContext(ctx context.Context, emitter *Emitter) *Buffer {
	if emitter == nil {
		return nil
	}
	b := &Buffer{
		emitter: emitter,
		traceID: generateTraceID(),
	}
	if ctx != nil {
		if sc := oteltrace.SpanContextFromContext(ctx); sc.HasTraceID() {
			b.traceID = sc.TraceID()
			if sc.HasSpanID() {
				b.parentSpanID = sc.SpanID()
			}
		}
	}
	return b
}

func (b *Buffer) Record(s telemetry.Span) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.spans = append(b.spans, s)
	b.mu.Unlock()
}

func (b *Buffer) RecordLog(r telemetry.LogRecord) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.logs = append(b.logs, r)
	b.mu.Unlock()
}

func (b *Buffer) Flush() {
	if b == nil {
		return
	}

	b.mu.Lock()
	pendingSpans := b.spans
	b.spans = nil
	pendingLogs := b.logs
	b.logs = nil
	b.mu.Unlock()

	for _, s := range pendingSpans {
		b.emitter.Enqueue(spanToProto(s, b.traceID, b.parentSpanID))
	}
	for _, r := range pendingLogs {
		b.emitter.EnqueueLog(logRecordToProto(r, b.traceID, b.parentSpanID))
	}
}
