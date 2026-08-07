package example

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"integrace.local"
	"integrace.local/adapters/onix"
	"integrace.local/adaptertest"
	"integrace.local/canonical"
	"integrace.local/pipeline"
)

func quiet() pipeline.Option {
	return pipeline.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// runImport wires src → Importer(store) through the pipeline.
func runImport(t *testing.T, src integrace.Source, store Storage, opts Options, mode integrace.Mode) (integrace.Summary, error) {
	t.Helper()
	im := New(store, opts)
	return pipeline.Run(context.Background(), src, im,
		quiet(), pipeline.WithRunInfo(integrace.RunInfo{Mode: mode}))
}

func onixSource(t *testing.T) integrace.Source {
	t.Helper()
	src, err := onix.New(onix.Config{Location: "testdata/onix-sample.xml"})
	if err != nil {
		t.Fatalf("onix.New: %v", err)
	}
	return src
}

func TestImportONIX(t *testing.T) {
	store := NewMemStore()
	sum, err := runImport(t, onixSource(t), store,
		Options{Workers: 4, BatchSize: 2, SlugDedupInMemory: true}, integrace.ModeFull)
	if err != nil {
		t.Fatalf("import: %v", err)
	}

	// product1 (NT03 insert) + product2 (NT04 update) upserted; product3
	// (NT05) deleted; product4 (no RecordReference) skipped as record error.
	if store.ProductUpserts != 2 {
		t.Errorf("product upserts = %d, want 2", store.ProductUpserts)
	}
	if store.Deletes != 1 {
		t.Errorf("deletes = %d, want 1 (NotificationType 05)", store.Deletes)
	}
	if sum.Skipped != 1 {
		t.Errorf("skipped = %d, want 1 (product without RecordReference)", sum.Skipped)
	}
	if store.Reconciled != 0 {
		t.Errorf("reconciled = %d, want 0 (fresh store, all current)", store.Reconciled)
	}

	// Definitions arrived and were persisted (dedup is the DB's job; here the
	// store just records them once per code).
	if _, ok := store.Definitions["price_list:onix-02"]; !ok {
		t.Errorf("price list onix-02 not stored; defs = %v", keys(store.Definitions))
	}

	// The inserted book got a transliterated slug.
	if _, ok := store.Products["onix:cz.priklad.9788025712345"]; !ok {
		t.Fatal("inserted product missing")
	}
	if sp := store.Products["onix:cz.priklad.9788025712345"]; sp.Slug != "dejiny-ceskeho-knihtisku" {
		t.Errorf("slug = %q, want dejiny-ceskeho-knihtisku", sp.Slug)
	}
}

func TestSlugDedup(t *testing.T) {
	rec := func(code string) adaptertest.Yield {
		return adaptertest.Yield{Rec: canonical.Record{Object: &canonical.Product{
			Code:     code,
			Source:   canonical.Source{System: "fake", Code: code},
			Name:     canonical.LocalizedString{"cs": "Tričko červené"},
			Variants: []canonical.Variant{{Code: code + "-v"}},
		}}}
	}
	src := &adaptertest.FakeSource{
		Info:   integrace.Info{Name: "fake", Entities: []canonical.Kind{canonical.KindProduct}},
		Script: []adaptertest.Yield{rec("A"), rec("B"), rec("C")},
	}
	store := NewMemStore()
	if _, err := runImport(t, src, store,
		Options{Workers: 3, BatchSize: 1, SlugDedupInMemory: true}, integrace.ModeFull); err != nil {
		t.Fatalf("import: %v", err)
	}
	// Same name → base, base-2, base-3 (assigned serially in the dispatcher).
	for _, want := range []string{"tricko-cervene", "tricko-cervene-2", "tricko-cervene-3"} {
		if _, ok := store.SlugIndex[want]; !ok {
			t.Errorf("missing slug %q; have %v", want, keys2(store.SlugIndex))
		}
	}
}

func TestFullReconciliationDeletesStale(t *testing.T) {
	store := NewMemStore()
	// Pre-seed a product from a previous run (different stamp).
	seedProduct(store, "fake", "STALE-1", "prev")

	src := fakeProducts("fake", "NEW-1", "NEW-2")
	if _, err := runImport(t, src, store, Options{Workers: 2}, integrace.ModeFull); err != nil {
		t.Fatalf("import: %v", err)
	}
	if _, ok := store.Products["fake:STALE-1"]; ok {
		t.Error("stale product survived a full run; reconciliation should have deleted it")
	}
	if store.Reconciled != 1 {
		t.Errorf("reconciled = %d, want 1", store.Reconciled)
	}
	if _, ok := store.Products["fake:NEW-1"]; !ok {
		t.Error("fresh product missing after import")
	}
}

func TestDeltaKeepsStale(t *testing.T) {
	store := NewMemStore()
	seedProduct(store, "fake", "STALE-1", "prev")

	src := fakeProducts("fake", "NEW-1")
	if _, err := runImport(t, src, store, Options{Workers: 2}, integrace.ModeDelta); err != nil {
		t.Fatalf("import: %v", err)
	}
	if _, ok := store.Products["fake:STALE-1"]; !ok {
		t.Error("delta run must not delete records absent from the feed")
	}
	if store.Reconciled != 0 {
		t.Errorf("reconciled = %d, want 0 in delta mode", store.Reconciled)
	}
}

func TestAbortSkipsReconciliation(t *testing.T) {
	store := NewMemStore()
	seedProduct(store, "fake", "STALE-1", "prev")

	fatal := errors.New("source connection lost")
	src := &adaptertest.FakeSource{
		Info: integrace.Info{Name: "fake", Entities: []canonical.Kind{canonical.KindProduct}},
		Script: []adaptertest.Yield{
			{Rec: productRec("fake", "NEW-1")},
			{Err: fatal}, // fatal (non-RecordError) → pipeline aborts
		},
	}
	sum, err := runImport(t, src, store, Options{Workers: 2}, integrace.ModeFull)
	if !errors.Is(err, fatal) {
		t.Fatalf("want fatal error, got %v", err)
	}
	if !sum.Aborted || sum.Err == nil {
		t.Errorf("summary should mark the run aborted: %+v", sum)
	}
	if store.Reconciled != 0 {
		t.Error("aborted run must NOT reconcile-delete (would prune the catalog)")
	}
	if _, ok := store.Products["fake:STALE-1"]; !ok {
		t.Error("stale product must survive an aborted import")
	}
}

// --- helpers ---

func productRec(system, code string) canonical.Record {
	return canonical.Record{Object: &canonical.Product{
		Code:     code,
		Source:   canonical.Source{System: system, Code: code},
		Name:     canonical.LocalizedString{"cs": "Produkt " + code},
		Variants: []canonical.Variant{{Code: code + "-v"}},
	}}
}

func fakeProducts(system string, codes ...string) *adaptertest.FakeSource {
	var script []adaptertest.Yield
	for _, c := range codes {
		script = append(script, adaptertest.Yield{Rec: productRec(system, c)})
	}
	return &adaptertest.FakeSource{
		Info:   integrace.Info{Name: system, Entities: []canonical.Kind{canonical.KindProduct}},
		Script: script,
	}
}

func seedProduct(store *MemStore, system, code, runID string) {
	store.Products[system+":"+code] = StoredProduct{
		Product: &canonical.Product{Code: code, Source: canonical.Source{System: system, Code: code}},
		Slug:    code,
		RunID:   runID,
	}
	store.SlugIndex[code] = code
}

func keys(m map[string]canonical.Object) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func keys2(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
