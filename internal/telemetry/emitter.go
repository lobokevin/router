package telemetry

import (
	"context"
	"net/http"
)

type Emitter interface {
	NewRecorder(context.Context) Recorder
	NewUsageExtractor(http.ResponseWriter, string) (*UsageExtractor, http.ResponseWriter)
}
