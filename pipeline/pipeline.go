// Package pipeline orchestrates one integration run: it pulls canonical
// records from a Source, applies transforms, validates and hands records to
// a Consumer, with pluggable error policy, error sink, progress and metrics.
//
// The loop is strictly sequential — determinism for tests and simple
// reasoning. Adapters are free to be concurrent internally and consumers can
// batch or parallelise behind Consume.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
	"github.com/ViPErCZ/integration/validate"
)

// ErrAborted wraps the record error that made the error policy stop a run.
var ErrAborted = errors.New("pipeline: run aborted by error policy")

// Run executes one integration run. The returned Summary is valid even when
// err is non-nil. Consumer.End is always called once Begin succeeded.
func Run(ctx context.Context, src integration.Source, cons integration.Consumer, opts ...Option) (integration.Summary, error) {
	o := defaultOptions()
	for _, opt := range opts {
		opt(&o)
	}
	if o.validator == nil {
		o.validator = validate.Default()
	}
	if o.sink == nil {
		o.sink = SlogSink{Logger: o.logger}
	}

	info := src.Describe()
	sum := integration.Summary{
		Started: time.Now(),
		ByKind:  make(map[canonical.Kind]int),
	}

	o.logger.Info("run started", "source", info.Name, "mode", o.run.Mode)

	if err := cons.Begin(ctx, info, o.run); err != nil {
		sum.Finished = time.Now()
		return sum, fmt.Errorf("consumer begin: %w", err)
	}

	var rc *validate.RefChecker
	if o.refCheck {
		rc = validate.NewRefChecker()
	}

	snapshot := func() Progress {
		byKind := make(map[canonical.Kind]int, len(sum.ByKind))
		for k, v := range sum.ByKind {
			byKind[k] = v
		}
		return Progress{
			Processed: sum.Processed,
			Skipped:   sum.Skipped,
			Dropped:   sum.Dropped,
			ByKind:    byKind,
			Elapsed:   time.Since(sum.Started),
		}
	}

	var runErr error

	// handleRecordErr routes a skippable error through sink and policy.
	// It returns false when the run must stop (sets runErr).
	handleRecordErr := func(recErr *integration.RecordError, report bool) bool {
		sum.Skipped++
		if o.metrics != nil {
			o.metrics.IncSkipped(recErr.Kind)
		}
		if report {
			o.sink.RecordError(ctx, recErr)
		}
		if !o.policy.OnRecordError(&sum, recErr) {
			runErr = fmt.Errorf("%w: last error: %v", ErrAborted, recErr)
			return false
		}
		return true
	}

	stream := src.Records(ctx, o.run)
	for _, st := range o.streamTransforms {
		stream = st(stream)
	}

	lastProgress := time.Now()

loop:
	for rec, err := range stream {
		if cerr := ctx.Err(); cerr != nil {
			runErr = cerr
			break
		}
		if err != nil {
			var recErr *integration.RecordError
			if errors.As(err, &recErr) {
				if !handleRecordErr(recErr, true) {
					break
				}
				continue
			}
			runErr = err
			break
		}

		for _, t := range o.transforms {
			rec, err = t(ctx, rec)
			if err != nil {
				var recErr *integration.RecordError
				if errors.As(err, &recErr) {
					if !handleRecordErr(recErr, true) {
						break loop
					}
					rec = Drop
					break
				}
				runErr = fmt.Errorf("transform: %w", err)
				break loop
			}
			if rec.Object == nil {
				break
			}
		}
		if rec.Object == nil {
			sum.Dropped++
			continue
		}

		if !o.noValidation {
			issues := o.validator.Validate(ctx, rec)
			sum.Issues += len(issues)
			for _, is := range issues {
				o.sink.ValidationIssue(ctx, rec, is)
			}
			if issues.HasErrors() {
				recErr := &integration.RecordError{
					Kind:   rec.Object.ObjectKind(),
					ID:     rec.Object.ObjectCode(),
					Source: "validation",
					Err:    fmt.Errorf("%d validation error(s), first: %s", len(issues.Errors()), issues.Errors()[0]),
				}
				// Issues were already sent to the sink individually.
				if !handleRecordErr(recErr, false) {
					break
				}
				continue
			}
		}

		if rc != nil {
			rc.Observe(rec)
		}

		if err := cons.Consume(ctx, rec); err != nil {
			var recErr *integration.RecordError
			if errors.As(err, &recErr) {
				if !handleRecordErr(recErr, true) {
					break
				}
				continue
			}
			runErr = fmt.Errorf("consumer: %w", err)
			break
		}

		sum.Processed++
		kind := rec.Object.ObjectKind()
		sum.ByKind[kind]++
		if o.metrics != nil {
			o.metrics.IncProcessed(kind)
		}

		if o.progress != nil && time.Since(lastProgress) >= o.progressEvery {
			o.progress(snapshot())
			lastProgress = time.Now()
		}
	}

	if rc != nil && runErr == nil {
		for _, is := range rc.Finish() {
			sum.Issues++
			o.sink.ValidationIssue(ctx, canonical.Record{}, is)
		}
	}

	sum.Finished = time.Now()
	sum.Err = runErr
	sum.Aborted = runErr != nil
	if o.metrics != nil {
		o.metrics.ObserveRunDuration(sum.Finished.Sub(sum.Started))
	}
	if o.progress != nil {
		o.progress(snapshot())
	}

	endErr := cons.End(ctx, sum)

	o.logger.Info("run finished",
		"source", info.Name,
		"processed", sum.Processed,
		"skipped", sum.Skipped,
		"dropped", sum.Dropped,
		"issues", sum.Issues,
		"duration", sum.Finished.Sub(sum.Started),
		"err", runErr,
	)

	if runErr != nil {
		return sum, runErr
	}
	if endErr != nil {
		return sum, fmt.Errorf("consumer end: %w", endErr)
	}
	return sum, nil
}
