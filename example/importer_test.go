package example

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/adaptertest"
	"github.com/ViPErCZ/integration/canonical"
	"github.com/ViPErCZ/integration/pipeline"

	"github.com/ViPErCZ/integration/example/adapters/moneys5"
)

func quiet() pipeline.Option {
	return pipeline.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// runImport wires src → Importer(store) through the pipeline.
func runImport(t *testing.T, src integration.Source, store Storage, opts Options, mode integration.Mode) (integration.Summary, error) {
	t.Helper()
	im := New(store, opts)
	return pipeline.Run(context.Background(), src, im,
		quiet(), pipeline.WithRunInfo(integration.RunInfo{Mode: mode}))
}

// deleteRec builds an OpDelete record: a skeleton product carrying identity
// only, the way a source that reports removals emits them.
func deleteRec(system, code string) canonical.Record {
	return canonical.Record{
		Op:     canonical.OpDelete,
		Object: &canonical.Product{Code: code, Source: canonical.Source{System: system, Code: code}},
	}
}

// TestImportUpsertAndDelete drives the Importer with a scripted FakeSource
// that mixes upserts with an explicit OpDelete, over a store pre-seeded with
// a product to delete AND a stale product to reconcile. Money S5 emits no
// deletes, so the delete-by-code + run-stamp reconciliation paths are covered
// here with a fake instead of a concrete adapter.
func TestImportUpsertAndDelete(t *testing.T) {
	store := NewMemStore()
	// Pre-seed from a previous run (RunID "prev"): DEL-ME is explicitly
	// removed by the feed; STALE-1 is simply absent → reconciled away.
	seedProduct(store, "fake", "DEL-ME", "prev")
	seedProduct(store, "fake", "STALE-1", "prev")

	src := &adaptertest.FakeSource{
		Info: integration.Info{Name: "fake", Entities: []canonical.Kind{canonical.KindProduct}},
		Script: []adaptertest.Yield{
			{Rec: namedProductRec("fake", "VRT-100", "Vrtačka příklepová 750 W")},
			{Rec: productRec("fake", "NEW-2")},
			{Rec: deleteRec("fake", "DEL-ME")},
		},
	}

	sum, err := runImport(t, src, store,
		Options{Workers: 4, BatchSize: 2, SlugDedupInMemory: true}, integration.ModeFull)
	if err != nil {
		t.Fatalf("import: %v", err)
	}

	if store.ProductUpserts != 2 {
		t.Errorf("product upserts = %d, want 2", store.ProductUpserts)
	}
	if store.Deletes != 1 {
		t.Errorf("deletes = %d, want 1 (OpDelete DEL-ME)", store.Deletes)
	}
	if sum.Skipped != 0 {
		t.Errorf("skipped = %d, want 0", sum.Skipped)
	}
	// STALE-1 was not in the feed → run-stamp reconciliation deletes it.
	if store.Reconciled != 1 {
		t.Errorf("reconciled = %d, want 1 (STALE-1)", store.Reconciled)
	}
	if _, ok := store.Products["fake:DEL-ME"]; ok {
		t.Error("DEL-ME survived an explicit OpDelete")
	}
	if _, ok := store.Products["fake:STALE-1"]; ok {
		t.Error("STALE-1 survived full-run reconciliation")
	}

	// The upserted product got a transliterated slug.
	sp, ok := store.Products["fake:VRT-100"]
	if !ok {
		t.Fatal("upserted product VRT-100 missing")
	}
	if sp.Slug != "vrtacka-priklepova-750-w" {
		t.Errorf("slug = %q, want vrtacka-priklepova-750-w", sp.Slug)
	}
}

// TestImportMoneyS5 is the one end-to-end test over the real reference adapter:
// it reads the moneys5 testdata export and asserts a couple of stable fields.
func TestImportMoneyS5(t *testing.T) {
	src, err := moneys5.New(moneys5.Config{Location: "adapters/moneys5/testdata/export.xml"})
	if err != nil {
		t.Fatalf("moneys5.New: %v", err)
	}
	store := NewMemStore()
	sum, err := runImport(t, src, store,
		Options{Workers: 4, BatchSize: 2, SlugDedupInMemory: true}, integration.ModeFull)
	if err != nil {
		t.Fatalf("import: %v", err)
	}

	// export.xml carries 2 valid products (VRT-100, SADA-DILNA) plus 2 broken
	// Artikl records (empty Kod, unparsable price) → skipped as record errors.
	if store.ProductUpserts != 2 {
		t.Errorf("product upserts = %d, want 2", store.ProductUpserts)
	}
	if sum.Skipped != 2 {
		t.Errorf("skipped = %d, want 2 (broken Artikl records)", sum.Skipped)
	}
	if _, ok := store.Definitions["price_list:MOC"]; !ok {
		t.Errorf("price list MOC not stored; defs = %v", keys(store.Definitions))
	}
	sp, ok := store.Products["moneys5:VRT-100"]
	if !ok {
		t.Fatal("product VRT-100 missing")
	}
	if sp.Slug != "vrtacka-priklepova-750-w" {
		t.Errorf("slug = %q, want vrtacka-priklepova-750-w", sp.Slug)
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
		Info:   integration.Info{Name: "fake", Entities: []canonical.Kind{canonical.KindProduct}},
		Script: []adaptertest.Yield{rec("A"), rec("B"), rec("C")},
	}
	store := NewMemStore()
	if _, err := runImport(t, src, store,
		Options{Workers: 3, BatchSize: 1, SlugDedupInMemory: true}, integration.ModeFull); err != nil {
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
	if _, err := runImport(t, src, store, Options{Workers: 2}, integration.ModeFull); err != nil {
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
	if _, err := runImport(t, src, store, Options{Workers: 2}, integration.ModeDelta); err != nil {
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
		Info: integration.Info{Name: "fake", Entities: []canonical.Kind{canonical.KindProduct}},
		Script: []adaptertest.Yield{
			{Rec: productRec("fake", "NEW-1")},
			{Err: fatal}, // fatal (non-RecordError) → pipeline aborts
		},
	}
	sum, err := runImport(t, src, store, Options{Workers: 2}, integration.ModeFull)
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
	return namedProductRec(system, code, "Produkt "+code)
}

func namedProductRec(system, code, name string) canonical.Record {
	return canonical.Record{Object: &canonical.Product{
		Code:     code,
		Source:   canonical.Source{System: system, Code: code},
		Name:     canonical.LocalizedString{"cs": name},
		Variants: []canonical.Variant{{Code: code + "-v"}},
	}}
}

func fakeProducts(system string, codes ...string) *adaptertest.FakeSource {
	var script []adaptertest.Yield
	for _, c := range codes {
		script = append(script, adaptertest.Yield{Rec: productRec(system, c)})
	}
	return &adaptertest.FakeSource{
		Info:   integration.Info{Name: system, Entities: []canonical.Kind{canonical.KindProduct}},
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
