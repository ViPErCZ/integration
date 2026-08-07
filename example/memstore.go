package example

import (
	"context"
	"fmt"
	"sync"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
)

// MemStore is a concurrency-safe in-memory Storage for tests and the demo
// wiring. It mimics a real database: it stamps products with the run, keeps
// a slug uniqueness index (rejecting collisions like a UNIQUE constraint
// would), and supports run-stamp reconciliation. It is NOT for production.
type MemStore struct {
	mu sync.Mutex

	Definitions map[string]canonical.Object // key: "<kind>:<code>"
	Products    map[string]StoredProduct    // key: "<system>:<code>"
	SlugIndex   map[string]string           // slug -> product code

	runID string

	// counters for assertions / demo output
	DefUpserts     int
	ProductUpserts int
	Deletes        int
	Reconciled     int
}

// StoredProduct is one persisted product.
type StoredProduct struct {
	Product *canonical.Product
	Slug    string
	RunID   string
}

// NewMemStore returns an empty store.
func NewMemStore() *MemStore {
	return &MemStore{
		Definitions: map[string]canonical.Object{},
		Products:    map[string]StoredProduct{},
		SlugIndex:   map[string]string{},
	}
}

func (m *MemStore) BeginRun(_ context.Context, runID string, _ integration.Mode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runID = runID
	return nil
}

func (m *MemStore) UpsertDefinitions(_ context.Context, objs []canonical.Object) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range objs {
		m.Definitions[string(o.ObjectKind())+":"+o.ObjectCode()] = o
		m.DefUpserts++
	}
	return nil
}

func (m *MemStore) NewProductWriter(_ context.Context) (ProductWriter, error) {
	// All writers share the (mutex-guarded) store; a real impl would hand out
	// a dedicated *sql.Conn per writer instead.
	return &memWriter{store: m}, nil
}

func (m *MemStore) DeleteProductsNotSeen(_ context.Context, system, runID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for key, sp := range m.Products {
		if sp.Product.Source.System == system && sp.RunID != runID {
			delete(m.Products, key)
			delete(m.SlugIndex, sp.Slug)
			n++
		}
	}
	m.Reconciled += n
	return n, nil
}

type memWriter struct{ store *MemStore }

func (w *memWriter) UpsertBatch(_ context.Context, batch []ProductWrite) error {
	m := w.store
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, pw := range batch {
		key := pw.Product.Source.System + ":" + pw.Product.Code
		// Enforce slug uniqueness like a UNIQUE index: a slug may belong to
		// only one product code.
		if owner, taken := m.SlugIndex[pw.Slug]; taken && owner != pw.Product.Code {
			return fmt.Errorf("memstore: slug %q already used by %q (conflict with %q)", pw.Slug, owner, pw.Product.Code)
		}
		if old, ok := m.Products[key]; ok && old.Slug != pw.Slug {
			delete(m.SlugIndex, old.Slug)
		}
		m.SlugIndex[pw.Slug] = pw.Product.Code
		m.Products[key] = StoredProduct{Product: pw.Product, Slug: pw.Slug, RunID: m.runID}
		m.ProductUpserts++
	}
	return nil
}

func (w *memWriter) DeleteByCode(_ context.Context, system string, codes []string) error {
	m := w.store
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, code := range codes {
		key := system + ":" + code
		if sp, ok := m.Products[key]; ok {
			delete(m.Products, key)
			delete(m.SlugIndex, sp.Slug)
		}
		m.Deletes++
	}
	return nil
}

func (w *memWriter) Close(context.Context) error { return nil }
