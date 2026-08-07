package example

import (
	"context"
	"fmt"
	"hash/fnv"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
)

// Options tune the import engine. Zero values fall back to sensible defaults.
type Options struct {
	// Workers is the number of parallel writer goroutines (and DB
	// connections). Default runtime.NumCPU(). Size your DB connection pool
	// at least this large.
	Workers int
	// BatchSize is the number of products per bulk upsert. Default 500.
	// Lower it for variant-heavy products to bound memory and statement size.
	BatchSize int
	// QueueSize is the per-lane channel buffer. Default BatchSize*2. The
	// total in-flight product count (and thus memory) is bounded by
	// Workers*(QueueSize+BatchSize).
	QueueSize int
	// SlugDedupInMemory keeps a set of slugs assigned during the run to
	// resolve collisions with a "-2"/"-3" suffix. Cheap and exact for small
	// to medium catalogs. Leave OFF (default) for millions of products and
	// enforce slug uniqueness with a DB UNIQUE index instead — the in-memory
	// set would cost hundreds of MB at that scale.
	SlugDedupInMemory bool
	// FallbackSlug is used when a product name yields an empty slug
	// (e.g. a non-Latin title). Default "produkt".
	FallbackSlug string
}

func (o *Options) applyDefaults() {
	if o.Workers <= 0 {
		o.Workers = runtime.NumCPU()
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 500
	}
	if o.QueueSize <= 0 {
		o.QueueSize = o.BatchSize * 2
	}
	if o.FallbackSlug == "" {
		o.FallbackSlug = "produkt"
	}
}

// Importer is an integration.Consumer that maps canonical records to your
// entities and persists them through a Storage, using a parallel batched
// writer pool. It is single-use per run: one Begin/…/End cycle.
type Importer struct {
	storage Storage
	opts    Options

	// run state
	runID  string
	system string
	mode   integration.Mode

	lanes []chan laneOp
	wg    sync.WaitGroup

	errMu   sync.Mutex
	workErr error

	defBuf []canonical.Object  // buffered definition entities (dispatcher only)
	slugs  map[string]struct{} // optional in-run slug dedup (dispatcher only)
}

// New builds an Importer writing through storage.
func New(storage Storage, opts Options) *Importer {
	opts.applyDefaults()
	return &Importer{storage: storage, opts: opts}
}

var _ integration.Consumer = (*Importer)(nil)

// Begin starts the run: stamps a runID, opens the writer pool and starts the
// worker goroutines.
func (im *Importer) Begin(ctx context.Context, src integration.Info, run integration.RunInfo) error {
	im.runID = src.Name + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	im.system = src.Name
	im.mode = run.Mode
	im.workErr = nil
	im.defBuf = im.defBuf[:0]
	if im.opts.SlugDedupInMemory {
		im.slugs = make(map[string]struct{})
	}

	if err := im.storage.BeginRun(ctx, im.runID, run.Mode); err != nil {
		return err
	}

	im.lanes = make([]chan laneOp, im.opts.Workers)
	for i := range im.lanes {
		w, err := im.storage.NewProductWriter(ctx)
		if err != nil {
			// Tear down the workers already started before failing, so we
			// don't leak goroutines (the pipeline won't call End on a failed
			// Begin).
			im.shutdownLanes(i)
			return fmt.Errorf("importer: new product writer: %w", err)
		}
		lane := make(chan laneOp, im.opts.QueueSize)
		im.lanes[i] = lane
		im.wg.Add(1)
		go im.runWorker(ctx, lane, w)
	}
	return nil
}

// Consume routes one record. Definitions are buffered and flushed before the
// next product (guaranteeing they are persisted before anything references
// them); products are slugged and dispatched to a lane.
func (im *Importer) Consume(ctx context.Context, rec canonical.Record) error {
	if err := im.firstErr(); err != nil {
		return err // surface a worker failure; non-RecordError aborts the run
	}

	p, ok := rec.Object.(*canonical.Product)
	if !ok {
		// Definition entity (category, parameter def, price list, ...).
		im.defBuf = append(im.defBuf, rec.Object)
		if len(im.defBuf) >= im.opts.BatchSize {
			return im.flushDefs(ctx)
		}
		return nil
	}

	// A product references definitions seen before it; make sure those are
	// committed before we hand the product to an async worker.
	if len(im.defBuf) > 0 {
		if err := im.flushDefs(ctx); err != nil {
			return err
		}
	}

	lane := im.lanes[im.laneFor(p.Code)]
	if rec.Op == canonical.OpDelete {
		return im.send(ctx, lane, laneOp{del: true, code: p.Code})
	}
	return im.send(ctx, lane, laneOp{write: ProductWrite{Product: p, Slug: im.assignSlug(p)}})
}

// End drains the pool, then performs full-run delete reconciliation — but
// only when the whole run succeeded (sum.Err == nil and no worker error),
// so an aborted import never prunes the catalog.
func (im *Importer) End(ctx context.Context, sum integration.Summary) error {
	flushErr := im.flushDefs(ctx) // trailing definitions (e.g. a defs-only run)

	im.shutdownLanes(len(im.lanes))

	if err := im.firstErr(); err != nil {
		return err
	}
	if flushErr != nil {
		return flushErr
	}
	if sum.Err == nil && im.mode == integration.ModeFull {
		if _, err := im.storage.DeleteProductsNotSeen(ctx, im.system, im.runID); err != nil {
			return fmt.Errorf("importer: reconcile deletes: %w", err)
		}
	}
	return nil
}

// shutdownLanes closes the first n lanes and waits for their workers.
func (im *Importer) shutdownLanes(n int) {
	for i := 0; i < n; i++ {
		if im.lanes[i] != nil {
			close(im.lanes[i])
		}
	}
	im.wg.Wait()
}

func (im *Importer) send(ctx context.Context, lane chan laneOp, op laneOp) error {
	select {
	case lane <- op:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (im *Importer) flushDefs(ctx context.Context) error {
	if len(im.defBuf) == 0 {
		return nil
	}
	if err := im.storage.UpsertDefinitions(ctx, im.defBuf); err != nil {
		return err
	}
	im.defBuf = im.defBuf[:0]
	return nil
}

func (im *Importer) laneFor(code string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(code))
	return int(h.Sum32() % uint32(len(im.lanes)))
}

// assignSlug derives the SEO slug. With SlugDedupInMemory it guarantees
// in-run uniqueness via a suffix; otherwise it returns the bare slug and
// relies on a DB UNIQUE index for uniqueness.
func (im *Importer) assignSlug(p *canonical.Product) string {
	base := Slugify(p.Name.Get("", ""))
	if base == "" {
		base = Slugify(p.Code)
	}
	if base == "" {
		base = im.opts.FallbackSlug
	}
	if !im.opts.SlugDedupInMemory {
		return base
	}
	s := base
	for n := 2; ; n++ {
		if _, taken := im.slugs[s]; !taken {
			im.slugs[s] = struct{}{}
			return s
		}
		s = base + "-" + strconv.Itoa(n)
	}
}

func (im *Importer) fail(err error) {
	im.errMu.Lock()
	if im.workErr == nil {
		im.workErr = err
	}
	im.errMu.Unlock()
}

func (im *Importer) failed() bool {
	im.errMu.Lock()
	defer im.errMu.Unlock()
	return im.workErr != nil
}

func (im *Importer) firstErr() error {
	im.errMu.Lock()
	defer im.errMu.Unlock()
	return im.workErr
}
