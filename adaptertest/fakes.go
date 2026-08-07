// Package adaptertest is the exported test kit of the integration framework:
// fakes for pipeline tests, a golden-file harness for adapter mapping tests
// and the contract suite every adapter must pass. It is exported (not
// internal) so adapters maintained in other repositories can use it too.
package adaptertest

import (
	"context"
	"iter"
	"sync"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
)

// Yield is one scripted item of a FakeSource.
type Yield struct {
	Rec canonical.Record
	Err error
}

// FakeSource replays a scripted sequence of yields. It checks ctx between
// records and reports whether its (simulated) resources were released.
type FakeSource struct {
	Info   integration.Info
	Script []Yield

	mu       sync.Mutex
	cleanups int
	starts   int
}

func (s *FakeSource) Describe() integration.Info {
	if s.Info.Name == "" {
		return integration.Info{Name: "fake", Entities: []canonical.Kind{canonical.KindProduct}}
	}
	return s.Info
}

func (s *FakeSource) Records(ctx context.Context, _ integration.RunInfo) iter.Seq2[canonical.Record, error] {
	return func(yield func(canonical.Record, error) bool) {
		s.mu.Lock()
		s.starts++
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			s.cleanups++
			s.mu.Unlock()
		}()
		for _, y := range s.Script {
			if err := ctx.Err(); err != nil {
				yield(canonical.Record{}, err)
				return
			}
			if !yield(y.Rec, y.Err) {
				return
			}
		}
	}
}

// Cleanups reports how many iterations released their resources.
func (s *FakeSource) Cleanups() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cleanups
}

// Starts reports how many times iteration began.
func (s *FakeSource) Starts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starts
}

// FakeConsumer records every call and can fail on demand.
type FakeConsumer struct {
	BeginErr error
	EndErr   error
	// ConsumeErr, when non-nil, is consulted with the 0-based index of the
	// incoming record; a non-nil result is returned from Consume.
	ConsumeErr func(i int, rec canonical.Record) error

	Began    bool
	BeginSrc integration.Info
	BeginRun integration.RunInfo
	Records  []canonical.Record
	Ended    bool
	EndSum   integration.Summary
}

func (c *FakeConsumer) Begin(_ context.Context, src integration.Info, run integration.RunInfo) error {
	c.Began = true
	c.BeginSrc = src
	c.BeginRun = run
	return c.BeginErr
}

func (c *FakeConsumer) Consume(_ context.Context, rec canonical.Record) error {
	i := len(c.Records)
	c.Records = append(c.Records, rec)
	if c.ConsumeErr != nil {
		return c.ConsumeErr(i, rec)
	}
	return nil
}

func (c *FakeConsumer) End(_ context.Context, sum integration.Summary) error {
	c.Ended = true
	c.EndSum = sum
	return c.EndErr
}
