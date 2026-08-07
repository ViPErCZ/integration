package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"testing"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/adaptertest"
	"github.com/ViPErCZ/integration/canonical"
	"github.com/ViPErCZ/integration/validate"
)

func quiet() Option {
	return WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func product(code string) canonical.Record {
	return canonical.Record{Object: &canonical.Product{
		Code: code,
		Name: canonical.LocalizedString{"cs": "Produkt " + code},
		Variants: []canonical.Variant{{
			Code: code + "-V1",
		}},
	}}
}

func invalidProduct(code string) canonical.Record {
	return canonical.Record{Object: &canonical.Product{Code: code}} // no name, no variants
}

func recordErr(id string) error {
	return &integration.RecordError{Kind: canonical.KindProduct, ID: id, Source: "test", Err: errors.New("broken")}
}

// memorySink collects sink calls for assertions.
type memorySink struct {
	recordErrs []*integration.RecordError
	issues     []validate.Issue
}

func (s *memorySink) RecordError(_ context.Context, err *integration.RecordError) {
	s.recordErrs = append(s.recordErrs, err)
}
func (s *memorySink) ValidationIssue(_ context.Context, _ canonical.Record, issue validate.Issue) {
	s.issues = append(s.issues, issue)
}

func TestRunHappyPath(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: product("a")}, {Rec: product("b")}, {Rec: product("c")},
	}}
	cons := &adaptertest.FakeConsumer{}

	sum, err := Run(context.Background(), src, cons, quiet())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cons.Began || !cons.Ended {
		t.Error("Begin/End not called")
	}
	if sum.Processed != 3 || len(cons.Records) != 3 {
		t.Errorf("processed = %d, consumed = %d, want 3", sum.Processed, len(cons.Records))
	}
	if sum.ByKind[canonical.KindProduct] != 3 {
		t.Errorf("ByKind = %v", sum.ByKind)
	}
	if src.Cleanups() != 1 {
		t.Errorf("source cleanup ran %d times, want 1", src.Cleanups())
	}
}

func TestRunSkipsRecordErrorsAndContinues(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: product("a")},
		{Err: recordErr("x")},
		{Rec: product("b")},
	}}
	cons := &adaptertest.FakeConsumer{}
	sink := &memorySink{}

	sum, err := Run(context.Background(), src, cons, quiet(), WithErrorSink(sink))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sum.Processed != 2 || sum.Skipped != 1 {
		t.Errorf("processed=%d skipped=%d, want 2/1", sum.Processed, sum.Skipped)
	}
	if len(sink.recordErrs) != 1 || sink.recordErrs[0].ID != "x" {
		t.Errorf("sink got %v", sink.recordErrs)
	}
}

func TestRunFailFastAborts(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: product("a")},
		{Err: recordErr("x")},
		{Rec: product("b")},
	}}
	cons := &adaptertest.FakeConsumer{}

	sum, err := Run(context.Background(), src, cons, quiet(), WithErrorPolicy(FailFast{}))
	if !errors.Is(err, ErrAborted) {
		t.Fatalf("want ErrAborted, got %v", err)
	}
	if sum.Processed != 1 {
		t.Errorf("processed = %d, want 1", sum.Processed)
	}
	if !cons.Ended {
		t.Error("End must be called even after abort")
	}
}

func TestRunCollectThreshold(t *testing.T) {
	var script []adaptertest.Yield
	for i := 0; i < 10; i++ {
		script = append(script, adaptertest.Yield{Err: recordErr(fmt.Sprintf("e%d", i))})
	}
	src := &adaptertest.FakeSource{Script: script}
	cons := &adaptertest.FakeConsumer{}

	sum, err := Run(context.Background(), src, cons, quiet(),
		WithErrorPolicy(CollectAndContinue{MaxErrors: 5}))
	if !errors.Is(err, ErrAborted) {
		t.Fatalf("want ErrAborted, got %v", err)
	}
	if sum.Skipped != 6 { // aborts when Skipped > MaxErrors
		t.Errorf("skipped = %d, want 6", sum.Skipped)
	}
}

func TestRunFatalErrorAborts(t *testing.T) {
	fatal := errors.New("connection lost")
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: product("a")},
		{Err: fatal},
	}}
	cons := &adaptertest.FakeConsumer{}

	_, err := Run(context.Background(), src, cons, quiet())
	if !errors.Is(err, fatal) {
		t.Fatalf("want fatal error, got %v", err)
	}
	if !cons.Ended {
		t.Error("End must be called even after fatal error")
	}
}

func TestRunValidationSkipsInvalid(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: product("a")},
		{Rec: invalidProduct("bad")},
	}}
	cons := &adaptertest.FakeConsumer{}
	sink := &memorySink{}

	sum, err := Run(context.Background(), src, cons, quiet(), WithErrorSink(sink))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sum.Processed != 1 || sum.Skipped != 1 {
		t.Errorf("processed=%d skipped=%d, want 1/1", sum.Processed, sum.Skipped)
	}
	if len(sink.issues) == 0 {
		t.Error("validation issues did not reach the sink")
	}
	if len(cons.Records) != 1 || cons.Records[0].Object.ObjectCode() != "a" {
		t.Errorf("consumer got %d records", len(cons.Records))
	}
}

func TestRunWithoutValidation(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{{Rec: invalidProduct("bad")}}}
	cons := &adaptertest.FakeConsumer{}

	sum, err := Run(context.Background(), src, cons, quiet(), WithoutValidation())
	if err != nil || sum.Processed != 1 {
		t.Fatalf("err=%v processed=%d, want nil/1", err, sum.Processed)
	}
}

func TestRunDeleteSkeletonPassesValidation(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: canonical.Record{Op: canonical.OpDelete, Object: &canonical.Product{Code: "gone"}}},
	}}
	cons := &adaptertest.FakeConsumer{}

	sum, err := Run(context.Background(), src, cons, quiet())
	if err != nil || sum.Processed != 1 {
		t.Fatalf("err=%v processed=%d, want nil/1 (delete skeletons are valid)", err, sum.Processed)
	}
	if cons.Records[0].Op != canonical.OpDelete {
		t.Error("op not preserved")
	}
}

func TestRunTransformsOrderAndDrop(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: product("keep")}, {Rec: product("drop-me")},
	}}
	cons := &adaptertest.FakeConsumer{}

	var order []string
	first := func(_ context.Context, rec canonical.Record) (canonical.Record, error) {
		order = append(order, "first:"+rec.Object.ObjectCode())
		if rec.Object.ObjectCode() == "drop-me" {
			return Drop, nil
		}
		return rec, nil
	}
	second := func(_ context.Context, rec canonical.Record) (canonical.Record, error) {
		order = append(order, "second:"+rec.Object.ObjectCode())
		return rec, nil
	}

	sum, err := Run(context.Background(), src, cons, quiet(), WithTransform(first, second))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sum.Processed != 1 || sum.Dropped != 1 {
		t.Errorf("processed=%d dropped=%d, want 1/1", sum.Processed, sum.Dropped)
	}
	want := []string{"first:keep", "second:keep", "first:drop-me"}
	if fmt.Sprint(order) != fmt.Sprint(want) {
		t.Errorf("order = %v, want %v (second transform must not run after drop)", order, want)
	}
}

func TestRunConsumerRecordErrorSkips(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: product("a")}, {Rec: product("b")},
	}}
	cons := &adaptertest.FakeConsumer{
		ConsumeErr: func(_ int, rec canonical.Record) error {
			if rec.Object.ObjectCode() == "a" {
				return &integration.RecordError{Kind: canonical.KindProduct, ID: "a", Err: errors.New("db conflict")}
			}
			return nil
		},
	}

	sum, err := Run(context.Background(), src, cons, quiet())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sum.Processed != 1 || sum.Skipped != 1 {
		t.Errorf("processed=%d skipped=%d, want 1/1", sum.Processed, sum.Skipped)
	}
}

func TestRunStreamTransform(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: product("a")}, {Rec: product("a")}, {Rec: product("b")},
	}}
	cons := &adaptertest.FakeConsumer{}

	dedup := StreamTransform(func(seq iter.Seq2[canonical.Record, error]) iter.Seq2[canonical.Record, error] {
		return func(yield func(canonical.Record, error) bool) {
			seen := map[string]bool{}
			for rec, err := range seq {
				if err == nil && rec.Object != nil && seen[rec.Object.ObjectCode()] {
					continue
				}
				if err == nil && rec.Object != nil {
					seen[rec.Object.ObjectCode()] = true
				}
				if !yield(rec, err) {
					return
				}
			}
		}
	})

	sum, err := Run(context.Background(), src, cons, quiet(), WithStreamTransform(dedup))
	if err != nil || sum.Processed != 2 {
		t.Fatalf("err=%v processed=%d, want nil/2", err, sum.Processed)
	}
}

func TestRunBeginFailure(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{{Rec: product("a")}}}
	cons := &adaptertest.FakeConsumer{BeginErr: errors.New("no db")}

	_, err := Run(context.Background(), src, cons, quiet())
	if err == nil {
		t.Fatal("expected error")
	}
	if cons.Ended {
		t.Error("End must not be called when Begin failed")
	}
	if src.Starts() != 0 {
		t.Error("source must not be iterated when Begin failed")
	}
}

func TestRunContextCancellation(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: product("a")}, {Rec: product("b")},
	}}
	cons := &adaptertest.FakeConsumer{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := Run(ctx, src, cons, quiet())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if !cons.Ended {
		t.Error("End must be called after cancellation")
	}
}

func TestRunReferenceCheck(t *testing.T) {
	p := product("a")
	p.Object.(*canonical.Product).CategoryCodes = []string{"missing"}
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{{Rec: p}}}
	cons := &adaptertest.FakeConsumer{}
	sink := &memorySink{}

	sum, err := Run(context.Background(), src, cons, quiet(), WithErrorSink(sink), WithReferenceCheck())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	found := false
	for _, is := range sink.issues {
		if is.Code == "ref.unresolved" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected ref.unresolved warning, sink: %v, issues=%d", sink.issues, sum.Issues)
	}
}

func TestRunFilterKinds(t *testing.T) {
	src := &adaptertest.FakeSource{Script: []adaptertest.Yield{
		{Rec: canonical.Record{Object: &canonical.Category{Code: "c", Name: canonical.LocalizedString{"cs": "C"}}}},
		{Rec: product("a")},
	}}
	cons := &adaptertest.FakeConsumer{}

	sum, err := Run(context.Background(), src, cons, quiet(),
		WithTransform(FilterKinds(canonical.KindProduct)))
	if err != nil || sum.Processed != 1 || sum.Dropped != 1 {
		t.Fatalf("err=%v processed=%d dropped=%d, want nil/1/1", err, sum.Processed, sum.Dropped)
	}
}
