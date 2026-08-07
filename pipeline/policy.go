package pipeline

import (
	"context"
	"log/slog"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
	"github.com/ViPErCZ/integration/validate"
)

// ErrorPolicy decides after each skippable (record-level) error whether the
// run continues. Fatal errors always abort regardless of policy.
type ErrorPolicy interface {
	// OnRecordError is called after the error was counted in sum and
	// reported to the sink. Returning false aborts the run.
	OnRecordError(sum *integration.Summary, err *integration.RecordError) (continueRun bool)
}

// FailFast aborts on the first record error.
type FailFast struct{}

func (FailFast) OnRecordError(*integration.Summary, *integration.RecordError) bool { return false }

// CollectAndContinue skips broken records and aborts only when a threshold
// is exceeded — protecting consumers from committing a largely broken feed.
type CollectAndContinue struct {
	// MaxErrors aborts the run when more than this many records were
	// skipped. 0 means no absolute limit.
	MaxErrors int
	// MaxRatio aborts when skipped/(processed+skipped) exceeds this ratio,
	// evaluated once at least 100 records were seen. 0 means no ratio limit.
	MaxRatio float64
}

func (p CollectAndContinue) OnRecordError(sum *integration.Summary, _ *integration.RecordError) bool {
	if p.MaxErrors > 0 && sum.Skipped > p.MaxErrors {
		return false
	}
	if p.MaxRatio > 0 {
		total := sum.Processed + sum.Skipped
		if total >= 100 && float64(sum.Skipped)/float64(total) > p.MaxRatio {
			return false
		}
	}
	return true
}

// ErrorSink receives everything an operator needs to fix a feed: skipped
// records with their cause and non-blocking validation warnings.
type ErrorSink interface {
	RecordError(ctx context.Context, err *integration.RecordError)
	ValidationIssue(ctx context.Context, rec canonical.Record, issue validate.Issue)
}

// SlogSink logs record errors at Warn and validation issues at Warn/Info.
type SlogSink struct {
	Logger *slog.Logger
}

func (s SlogSink) RecordError(ctx context.Context, err *integration.RecordError) {
	s.Logger.WarnContext(ctx, "record skipped",
		"kind", err.Kind, "id", err.ID, "source", err.Source, "err", err.Err)
}

func (s SlogSink) ValidationIssue(ctx context.Context, rec canonical.Record, issue validate.Issue) {
	level := slog.LevelInfo
	if issue.Severity == validate.SeverityError {
		level = slog.LevelWarn
	}
	var kind canonical.Kind
	var code string
	if rec.Object != nil {
		kind = rec.Object.ObjectKind()
		code = rec.Object.ObjectCode()
	}
	s.Logger.Log(ctx, level, "validation issue",
		"kind", kind, "id", code, "path", issue.Path, "code", issue.Code, "msg", issue.Message)
}

// MultiSink fans out to several sinks.
type MultiSink []ErrorSink

func (m MultiSink) RecordError(ctx context.Context, err *integration.RecordError) {
	for _, s := range m {
		s.RecordError(ctx, err)
	}
}

func (m MultiSink) ValidationIssue(ctx context.Context, rec canonical.Record, issue validate.Issue) {
	for _, s := range m {
		s.ValidationIssue(ctx, rec, issue)
	}
}
