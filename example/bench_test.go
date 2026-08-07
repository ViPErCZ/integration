package example

import (
	"context"
	"fmt"
	"iter"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
	"github.com/ViPErCZ/integration/pipeline"
)

// nopStore is a no-op, concurrency-safe Storage that only counts. It retains
// nothing, so a benchmark measures the importer + pipeline overhead and its
// memory stays flat regardless of catalog size.
type nopStore struct {
	defs     atomic.Int64
	products atomic.Int64
}

func (s *nopStore) BeginRun(context.Context, string, integration.Mode) error { return nil }
func (s *nopStore) UpsertDefinitions(_ context.Context, objs []canonical.Object) error {
	s.defs.Add(int64(len(objs)))
	return nil
}
func (s *nopStore) NewProductWriter(context.Context) (ProductWriter, error) {
	return &nopWriter{store: s}, nil
}
func (s *nopStore) DeleteProductsNotSeen(context.Context, string, string) (int, error) {
	return 0, nil
}

type nopWriter struct{ store *nopStore }

func (w *nopWriter) UpsertBatch(_ context.Context, batch []ProductWrite) error {
	w.store.products.Add(int64(len(batch)))
	return nil
}
func (w *nopWriter) DeleteByCode(context.Context, string, []string) error { return nil }
func (w *nopWriter) Close(context.Context) error                          { return nil }

// genSource streams n synthetic canonical products through the pipeline
// without touching XML or any concrete adapter, so a benchmark measures the
// Importer + writer pool in isolation. It builds each record lazily, so its
// own memory stays flat regardless of n.
type genSource struct{ n int }

func (g genSource) Describe() integration.Info {
	return integration.Info{Name: "bench", Entities: []canonical.Kind{canonical.KindProduct}}
}

func (g genSource) Records(ctx context.Context, _ integration.RunInfo) iter.Seq2[canonical.Record, error] {
	return func(yield func(canonical.Record, error) bool) {
		for i := 0; i < g.n; i++ {
			if err := ctx.Err(); err != nil {
				yield(canonical.Record{}, err)
				return
			}
			code := fmt.Sprintf("bench-%d", i)
			rec := canonical.Record{Object: &canonical.Product{
				Code:   code,
				Source: canonical.Source{System: "bench", Code: code},
				Name:   canonical.LocalizedString{"cs": fmt.Sprintf("Kniha číslo %d s diakritikou ěščřž", i)},
				Variants: []canonical.Variant{{
					Code: code + "-v",
					EANs: []string{fmt.Sprintf("97800000%05d", i)},
				}},
			}}
			if !yield(rec, nil) {
				return
			}
		}
	}
}

var _ integration.Source = genSource{}

// BenchmarkImport measures the full chain generate → map → validate →
// importer (parallel workers) → no-op store over synthetic canonical records.
func BenchmarkImport(b *testing.B) {
	const items = 5000
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		store := &nopStore{}
		im := New(store, Options{}) // defaults: NumCPU workers, batch 500
		if _, err := pipeline.Run(context.Background(), genSource{n: items}, im, quiet()); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(items)*float64(b.N)/b.Elapsed().Seconds(), "items/s")
}

// Test3MProducts streams 3 million products and asserts the import completes
// with bounded, catalog-independent memory. Skipped with -short.
func Test3MProducts(t *testing.T) {
	if testing.Short() {
		t.Skip("3M-product import skipped in -short mode")
	}
	const items = 3_000_000

	// A FakeSource would materialise all 3M records up front; genSource yields
	// them lazily, so the source itself does not dominate memory.
	src := genSource{n: items}
	store := &nopStore{}
	im := New(store, Options{}) // memory-first defaults: no in-memory slug set

	var m0 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)

	start := time.Now()
	sum, err := pipeline.Run(context.Background(), src, im, quiet())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("import: %v", err)
	}

	var m1 runtime.MemStats
	runtime.ReadMemStats(&m1)
	heapGrowthMB := float64(m1.HeapInuse-m0.HeapInuse) / (1 << 20)

	if store.products.Load() != items {
		t.Errorf("products written = %d, want %d", store.products.Load(), items)
	}
	rate := float64(items) / elapsed.Seconds()
	t.Logf("3M import: %d products in %s → %.0f items/s; heap growth %.0f MB; processed=%d",
		items, elapsed.Round(time.Millisecond), rate, heapGrowthMB, sum.Processed)

	// Memory must stay bounded by the in-flight window, not the catalog.
	if heapGrowthMB > 256 {
		t.Errorf("heap grew %.0f MB during a 3M import — memory is not flat", heapGrowthMB)
	}
}
