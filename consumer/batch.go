package consumer

import (
	"context"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
)

// BatchHandler receives accumulated records. Batches are never empty. The
// slice is reused after ConsumeBatch returns — copy it when retaining
// records beyond the call.
type BatchHandler interface {
	Begin(ctx context.Context, src integration.Info, run integration.RunInfo) error
	ConsumeBatch(ctx context.Context, recs []canonical.Record) error
	End(ctx context.Context, sum integration.Summary) error
}

// Batch groups records into slices of up to Size before handing them to the
// handler — the natural shape for bulk inserts. The final partial batch is
// flushed before End.
type Batch struct {
	Handler BatchHandler
	Size    int

	buf []canonical.Record
}

// NewBatch wraps handler with the given batch size (default 500).
func NewBatch(handler BatchHandler, size int) *Batch {
	if size <= 0 {
		size = 500
	}
	return &Batch{Handler: handler, Size: size, buf: make([]canonical.Record, 0, size)}
}

func (b *Batch) Begin(ctx context.Context, src integration.Info, run integration.RunInfo) error {
	b.buf = b.buf[:0]
	return b.Handler.Begin(ctx, src, run)
}

func (b *Batch) Consume(ctx context.Context, rec canonical.Record) error {
	b.buf = append(b.buf, rec)
	if len(b.buf) < b.Size {
		return nil
	}
	return b.flush(ctx)
}

func (b *Batch) End(ctx context.Context, sum integration.Summary) error {
	if len(b.buf) > 0 {
		if err := b.flush(ctx); err != nil {
			// The handler still gets End for cleanup; its error wins only
			// if End succeeds.
			if endErr := b.Handler.End(ctx, sum); endErr != nil {
				return endErr
			}
			return err
		}
	}
	return b.Handler.End(ctx, sum)
}

func (b *Batch) flush(ctx context.Context) error {
	batch := b.buf
	b.buf = b.buf[:0]
	return b.Handler.ConsumeBatch(ctx, batch)
}
