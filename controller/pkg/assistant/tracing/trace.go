package tracing

import (
	"log"
	"time"
)

// Only finite operation labels, durations and budgets are logged. The task timeline
// carries correlation via (run_id, seq) in the authenticated event store.
func End(kind string, start time.Time, reserved int, err error) {
	log.Printf("assistant operation=%s duration_ms=%d reserved=%d ok=%t", kind, time.Since(start).Milliseconds(), reserved, err == nil)
}
