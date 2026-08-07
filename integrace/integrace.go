package integrace

import (
	"context"
	"errors"
	"iter"
	"time"

	"integrace.local/canonical"
)

// Mode selects the scope of an integration run.
type Mode string

const (
	// ModeFull means the source emits its complete catalog. Absence of a
	// previously known record means the record was removed at the source.
	ModeFull Mode = "full"
	// ModeDelta means the source emits only records changed since
	// RunInfo.Since. Absence of a record means "no change".
	ModeDelta Mode = "delta"
)

// ErrUnsupportedMode is returned (as the first iteration error) by adapters
// that cannot serve the requested RunInfo — e.g. Delta on a source without
// change tracking.
var ErrUnsupportedMode = errors.New("integrace: source does not support the requested run mode")

// Info is static adapter metadata. Describe must not perform I/O.
type Info struct {
	// Name is the adapter identifier, e.g. "moneys5", "pohoda", "genericxml".
	Name    string
	Version string
	// Entities lists the kinds the adapter can emit.
	Entities []canonical.Kind
	// SupportsDelta reports whether the adapter can serve ModeDelta.
	SupportsDelta bool
}

// RunInfo parameterises one integration run.
type RunInfo struct {
	Mode Mode
	// Since bounds a ModeDelta run: only records changed at or after this
	// instant are emitted.
	Since time.Time
	// Include restricts the run to the listed kinds. Empty = everything.
	// Typical use: a fast hourly run with only KindProduct stock/prices.
	Include []canonical.Kind
}

// Includes reports whether kind is requested by this run.
func (r RunInfo) Includes(kind canonical.Kind) bool {
	if len(r.Include) == 0 {
		return true
	}
	for _, k := range r.Include {
		if k == kind {
			return true
		}
	}
	return false
}

// Source is the contract every adapter implements. Transport (HTTP, FTP,
// file, mServer...) is entirely the adapter's business; the framework only
// defines what the adapter emits.
type Source interface {
	// Describe returns static metadata and must not perform I/O.
	Describe() Info

	// Records returns a single-use stream of canonical records. I/O starts
	// lazily on first iteration. The adapter must:
	//   - stop promptly when ctx is done and yield ctx.Err() as the final
	//     error,
	//   - yield (Record{}, *RecordError) for skippable per-record problems
	//     and continue,
	//   - yield (Record{}, err) with any other error and stop (fatal),
	//   - release all resources when iteration ends, including an early
	//     break by the caller,
	//   - emit definition entities (categories, price lists, warehouses,
	//     parameter definitions, manufacturers, units) before products and
	//     category parents before children whenever the source format
	//     allows it.
	Records(ctx context.Context, run RunInfo) iter.Seq2[canonical.Record, error]
}

// Consumer receives validated canonical records. Persistence is entirely
// the consumer's job.
type Consumer interface {
	// Begin is called once before the first record.
	Begin(ctx context.Context, src Info, run RunInfo) error

	// Consume receives one validated record. A returned error is treated
	// according to the pipeline's error policy; wrap it in *RecordError to
	// mark it skippable.
	Consume(ctx context.Context, rec canonical.Record) error

	// End is always called if Begin succeeded, even after a failure, with
	// the run summary. Commit/rollback decisions belong here.
	End(ctx context.Context, sum Summary) error
}

// Summary describes the outcome of one pipeline run.
type Summary struct {
	// Processed counts records handed to the consumer.
	Processed int
	// Skipped counts records dropped because of record errors or failed
	// validation.
	Skipped int
	// Dropped counts records removed by transforms (filtering).
	Dropped int
	// ByKind breaks Processed down per entity kind.
	ByKind map[canonical.Kind]int
	// Issues counts validation issues encountered (errors and warnings).
	Issues int

	Started  time.Time
	Finished time.Time

	// Aborted reports whether the run stopped early because of a fatal error
	// or an error policy decision (as opposed to draining the whole source).
	Aborted bool
	// Err is the fatal error that ended the run, or nil if it completed.
	// It is set before Consumer.End is called, so a consumer can decide in
	// End whether to commit results or skip destructive finalisation (e.g.
	// deleting records absent from a failed import).
	Err error
}

// Factory is the bridge between an adapter package and generic runners such
// as the reference CLI. Adapter packages export a Factory() constructor;
// registration is an explicit list in the runner — no init() magic.
type Factory struct {
	// Name under which the adapter is registered, e.g. "pohoda".
	Name string
	// Info returns the same static metadata as Source.Describe, without
	// needing a valid configuration. Used by runners for listings.
	Info func() Info
	// NewConfig returns a pointer to the adapter's typed config struct
	// with defaults applied; runners unmarshal user configuration into it.
	NewConfig func() any
	// Open builds a Source from a config previously produced by NewConfig.
	Open func(ctx context.Context, cfg any) (Source, error)
}
