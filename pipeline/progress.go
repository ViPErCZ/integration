package pipeline

import (
	"time"

	"github.com/ViPErCZ/integration/canonical"
)

// Progress is a point-in-time snapshot reported during a run.
type Progress struct {
	Processed int
	Skipped   int
	Dropped   int
	ByKind    map[canonical.Kind]int
	Elapsed   time.Duration
}

// Metrics is the minimal hook for external metric systems (Prometheus...).
// The framework never imports one; bolt it on from the outside.
type Metrics interface {
	IncProcessed(kind canonical.Kind)
	IncSkipped(kind canonical.Kind)
	ObserveRunDuration(d time.Duration)
}
