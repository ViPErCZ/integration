// Package importer is a reference integration.Consumer that maps the canonical
// catalog model onto application entities and persists them with
// insert/update/delete semantics. It is a skeleton: the SQL is behind the
// Storage interface, which you implement for your database. The consumer
// itself provides the performance machinery — bounded streaming, batching
// and a parallel writer pool — so a real import is fast and memory-flat even
// at millions of products.
//
// See docs/consumer-guide.md for the full picture.
package example

import (
	"context"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
)

// Storage is the seam to your database. Implementations do ONLY SQL: a bulk
// upsert on a single connection (ProductWriter) plus definition upserts and
// reconciliation. Batching, concurrency and backpressure are handled by the
// Importer — your implementation never needs goroutines.
//
// All methods except those on a single ProductWriter may be called from the
// Importer's dispatcher goroutine; each ProductWriter is used by exactly one
// worker goroutine, so a writer need not be concurrency-safe, but distinct
// writers (from repeated NewProductWriter) run in parallel and must not share
// mutable state or a single *sql.Conn/*sql.Tx.
type Storage interface {
	// BeginRun is called once before any writes. runID identifies this run
	// (used for run-stamp reconciliation); mode tells you whether absence of
	// a record means deletion (ModeFull) or no change (ModeDelta).
	BeginRun(ctx context.Context, runID string, mode integration.Mode) error

	// UpsertDefinitions idempotently writes definition entities (categories,
	// parameter definitions, price lists, warehouses, manufacturers, units).
	// They are few and are flushed before the products that reference them,
	// so this runs on the dispatcher goroutine, serially. Implement as
	// INSERT ... ON CONFLICT DO UPDATE — that is what makes "I already have
	// this parameter, don't recreate it" free.
	UpsertDefinitions(ctx context.Context, objs []canonical.Object) error

	// NewProductWriter returns an independent writer with its own DB
	// connection. The Importer calls this once per worker.
	NewProductWriter(ctx context.Context) (ProductWriter, error)

	// DeleteProductsNotSeen removes (or deactivates) products of the given
	// source system whose run-stamp differs from runID — i.e. products not
	// present in a full run. Called once at the end, ONLY when the run
	// succeeded (see Importer.End). Return the affected count.
	DeleteProductsNotSeen(ctx context.Context, system, runID string) (int, error)
}

// ProductWriter persists a stream of product operations for one worker. It
// owns a single connection; the Importer guarantees it is used by one
// goroutine at a time.
type ProductWriter interface {
	// UpsertBatch idempotently writes a batch of products, stamping each row
	// with the current runID (pass it through from BeginRun, or have the
	// implementation capture it). Implement as a multi-row INSERT ... ON
	// CONFLICT DO UPDATE (or COPY) for throughput.
	UpsertBatch(ctx context.Context, batch []ProductWrite) error

	// DeleteByCode removes products by their canonical Code (explicit deletes,
	// i.e. records the source reported with canonical.OpDelete). The skeleton
	// flushes pending upserts of the same code before calling this, preserving
	// per-code ordering.
	DeleteByCode(ctx context.Context, system string, codes []string) error

	// Close releases the writer's connection.
	Close(ctx context.Context) error
}

// ProductWrite is one product to persist together with its computed slug.
// Slug is the application-level SEO slug derived from the product name;
// uniqueness is the consumer's concern (see Importer slug handling).
type ProductWrite struct {
	Product *canonical.Product
	Slug    string
}
