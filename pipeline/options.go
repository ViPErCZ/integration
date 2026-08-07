package pipeline

import (
	"log/slog"
	"time"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/validate"
)

type options struct {
	run              integration.RunInfo
	transforms       []Transform
	streamTransforms []StreamTransform
	validator        validate.Validator
	noValidation     bool
	policy           ErrorPolicy
	sink             ErrorSink
	logger           *slog.Logger
	progress         func(Progress)
	progressEvery    time.Duration
	metrics          Metrics
	refCheck         bool
}

// Option customises one pipeline run.
type Option func(*options)

func defaultOptions() options {
	return options{
		run:           integration.RunInfo{Mode: integration.ModeFull},
		policy:        CollectAndContinue{MaxErrors: 100},
		logger:        slog.Default(),
		progressEvery: 10 * time.Second,
	}
}

// WithRunInfo sets the run parameters handed to the source and consumer.
// Default is a full run with no kind restriction.
func WithRunInfo(run integration.RunInfo) Option {
	return func(o *options) { o.run = run }
}

// WithTransform appends per-record transforms, applied in order before
// validation.
func WithTransform(ts ...Transform) Option {
	return func(o *options) { o.transforms = append(o.transforms, ts...) }
}

// WithStreamTransform appends whole-stream transforms, applied in order
// around the source's stream (before per-record transforms).
func WithStreamTransform(ts ...StreamTransform) Option {
	return func(o *options) { o.streamTransforms = append(o.streamTransforms, ts...) }
}

// WithValidator replaces the default validator (validate.Default()). To
// extend rather than replace, chain it yourself:
//
//	pipeline.WithValidator(validate.Chain(validate.Default(), custom))
func WithValidator(v validate.Validator) Option {
	return func(o *options) { o.validator = v }
}

// WithoutValidation disables validation entirely.
func WithoutValidation() Option {
	return func(o *options) { o.noValidation = true }
}

// WithErrorPolicy replaces the default CollectAndContinue{MaxErrors: 100}.
func WithErrorPolicy(p ErrorPolicy) Option {
	return func(o *options) { o.policy = p }
}

// WithErrorSink replaces the default slog-backed sink.
func WithErrorSink(s ErrorSink) Option {
	return func(o *options) { o.sink = s }
}

// WithLogger sets the structured logger. Default is slog.Default().
func WithLogger(l *slog.Logger) Option {
	return func(o *options) { o.logger = l }
}

// WithProgress reports a Progress snapshot through fn at most once per
// every (default 10s) plus once at the end of the run.
func WithProgress(fn func(Progress), every time.Duration) Option {
	return func(o *options) {
		o.progress = fn
		if every > 0 {
			o.progressEvery = every
		}
	}
}

// WithMetrics attaches a metrics hook.
func WithMetrics(m Metrics) Option {
	return func(o *options) { o.metrics = m }
}

// WithReferenceCheck enables the opt-in end-of-run referential integrity
// check (validate.RefChecker). Findings are warnings sent to the error sink.
func WithReferenceCheck() Option {
	return func(o *options) { o.refCheck = true }
}
