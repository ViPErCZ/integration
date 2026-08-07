package pipeline

import (
	"context"
	"iter"

	"github.com/ViPErCZ/integration/canonical"
)

// Transform mutates, replaces or filters one record before validation.
// Returning a record with a nil Object drops the record (counted as
// Dropped in the summary). A returned *integration.RecordError is skippable
// per the error policy; any other error aborts the run.
type Transform func(ctx context.Context, rec canonical.Record) (canonical.Record, error)

// StreamTransform rewrites the whole stream. It is the escape hatch for
// stateful, cross-record work (dedup, buffering, aggregation); per-record
// Transform covers the common cases and is much easier to test.
type StreamTransform func(seq iter.Seq2[canonical.Record, error]) iter.Seq2[canonical.Record, error]

// Drop is the value a Transform returns to remove a record from the stream.
var Drop = canonical.Record{}

// FilterFunc keeps only records for which pred returns true.
func FilterFunc(pred func(rec canonical.Record) bool) Transform {
	return func(_ context.Context, rec canonical.Record) (canonical.Record, error) {
		if pred(rec) {
			return rec, nil
		}
		return Drop, nil
	}
}

// FilterKinds keeps only records of the listed kinds.
func FilterKinds(kinds ...canonical.Kind) Transform {
	set := make(map[canonical.Kind]struct{}, len(kinds))
	for _, k := range kinds {
		set[k] = struct{}{}
	}
	return FilterFunc(func(rec canonical.Record) bool {
		if rec.Object == nil {
			return false
		}
		_, ok := set[rec.Object.ObjectKind()]
		return ok
	})
}
