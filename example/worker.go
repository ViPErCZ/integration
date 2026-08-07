package example

import "context"

// laneOp is one unit of work for a worker: either a product upsert or a
// delete of one product code. Records for the same product code always land
// in the same lane (hash partition), so a worker sees them in stream order.
type laneOp struct {
	del   bool
	code  string       // set when del
	write ProductWrite // set otherwise
}

// runWorker drains one lane, accumulating upserts into a batch and flushing
// via the writer. A delete first flushes pending upserts (so an earlier
// upsert of the same code is applied before the delete), then deletes. On
// the first error it records the failure and drains the rest of the lane as
// no-ops, so the dispatcher never deadlocks on a full channel.
func (im *Importer) runWorker(ctx context.Context, lane <-chan laneOp, w ProductWriter) {
	defer im.wg.Done()
	defer w.Close(ctx)

	batch := make([]ProductWrite, 0, im.opts.BatchSize)

	flush := func() bool {
		if len(batch) == 0 {
			return true
		}
		if err := w.UpsertBatch(ctx, batch); err != nil {
			im.fail(err)
			return false
		}
		batch = batch[:0]
		return true
	}

	for op := range lane {
		if im.failed() {
			continue // drain remaining ops without working
		}
		if op.del {
			if !flush() {
				continue
			}
			if err := w.DeleteByCode(ctx, im.system, []string{op.code}); err != nil {
				im.fail(err)
			}
			continue
		}
		batch = append(batch, op.write)
		if len(batch) >= im.opts.BatchSize {
			flush()
		}
	}
	flush() // final partial batch
}
