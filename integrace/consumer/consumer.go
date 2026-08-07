// Package consumer provides reusable integrace.Consumer implementations:
// JSONL output for debugging/inspection, Mux for kind-based routing, Multi
// for fan-out and Discard for validate-only runs.
package consumer

import (
	"context"

	"integrace.local"
	"integrace.local/canonical"
)

// Discard accepts everything and stores nothing. Useful for validate-only
// runs and tests.
type Discard struct{}

func (Discard) Begin(context.Context, integrace.Info, integrace.RunInfo) error { return nil }
func (Discard) Consume(context.Context, canonical.Record) error                { return nil }
func (Discard) End(context.Context, integrace.Summary) error                   { return nil }

// Func adapts a single function to a Consumer with no-op Begin/End.
type Func func(ctx context.Context, rec canonical.Record) error

func (Func) Begin(context.Context, integrace.Info, integrace.RunInfo) error { return nil }
func (f Func) Consume(ctx context.Context, rec canonical.Record) error      { return f(ctx, rec) }
func (Func) End(context.Context, integrace.Summary) error                   { return nil }

// Multi fans every call out to all wrapped consumers, in order. The first
// error stops the call and is returned.
type Multi []integrace.Consumer

func (m Multi) Begin(ctx context.Context, src integrace.Info, run integrace.RunInfo) error {
	for _, c := range m {
		if err := c.Begin(ctx, src, run); err != nil {
			return err
		}
	}
	return nil
}

func (m Multi) Consume(ctx context.Context, rec canonical.Record) error {
	for _, c := range m {
		if err := c.Consume(ctx, rec); err != nil {
			return err
		}
	}
	return nil
}

func (m Multi) End(ctx context.Context, sum integrace.Summary) error {
	var first error
	for _, c := range m {
		if err := c.End(ctx, sum); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Mux routes records to per-kind consumers. Records of kinds without a
// handler go to Fallback when set, otherwise they are silently accepted.
// Begin and End are forwarded exactly once to every distinct consumer.
type Mux struct {
	Handlers map[canonical.Kind]integrace.Consumer
	Fallback integrace.Consumer
}

func (m Mux) distinct() []integrace.Consumer {
	seen := make(map[integrace.Consumer]struct{}, len(m.Handlers)+1)
	var out []integrace.Consumer
	for _, k := range []canonical.Kind{
		canonical.KindCategory, canonical.KindManufacturer, canonical.KindParameterDef,
		canonical.KindPriceList, canonical.KindWarehouse, canonical.KindUnit, canonical.KindProduct,
	} {
		if c, ok := m.Handlers[k]; ok {
			if _, dup := seen[c]; !dup {
				seen[c] = struct{}{}
				out = append(out, c)
			}
		}
	}
	if m.Fallback != nil {
		if _, dup := seen[m.Fallback]; !dup {
			out = append(out, m.Fallback)
		}
	}
	return out
}

func (m Mux) Begin(ctx context.Context, src integrace.Info, run integrace.RunInfo) error {
	for _, c := range m.distinct() {
		if err := c.Begin(ctx, src, run); err != nil {
			return err
		}
	}
	return nil
}

func (m Mux) Consume(ctx context.Context, rec canonical.Record) error {
	if rec.Object == nil {
		return nil
	}
	if c, ok := m.Handlers[rec.Object.ObjectKind()]; ok {
		return c.Consume(ctx, rec)
	}
	if m.Fallback != nil {
		return m.Fallback.Consume(ctx, rec)
	}
	return nil
}

func (m Mux) End(ctx context.Context, sum integrace.Summary) error {
	var first error
	for _, c := range m.distinct() {
		if err := c.End(ctx, sum); err != nil && first == nil {
			first = err
		}
	}
	return first
}
