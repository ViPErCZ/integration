package example

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"integrace.local"
	"integrace.local/adapters/onix"
	"integrace.local/canonical"
	"integrace.local/pipeline"
)

// nopStore is a no-op, concurrency-safe Storage that only counts. It retains
// nothing, so a benchmark measures the importer + pipeline overhead and its
// memory stays flat regardless of catalog size.
type nopStore struct {
	defs     atomic.Int64
	products atomic.Int64
}

func (s *nopStore) BeginRun(context.Context, string, integrace.Mode) error { return nil }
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

// writeONIX streams a synthetic ONIX 3.0 message with n products.
func writeONIX(w io.Writer, n int) error {
	bw := bufio.NewWriterSize(w, 1<<20)
	bw.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	bw.WriteString(`<ONIXMessage release="3.0" xmlns="http://ns.editeur.org/onix/3.0/reference"><Header><Sender><SenderName>Bench</SenderName></Sender></Header>` + "\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(bw, `<Product><RecordReference>bench-%d</RecordReference><NotificationType>03</NotificationType>`+
			`<ProductIdentifier><ProductIDType>15</ProductIDType><IDValue>97800000%05d</IDValue></ProductIdentifier>`+
			`<DescriptiveDetail><ProductForm>BB</ProductForm>`+
			`<TitleDetail><TitleType>01</TitleType><TitleElement><TitleText>Kniha číslo %d s diakritikou ěščřž</TitleText></TitleElement></TitleDetail>`+
			`<Contributor><ContributorRole>A01</ContributorRole><PersonName>Autor %d</PersonName></Contributor>`+
			`<Language><LanguageRole>01</LanguageRole><LanguageCode>cze</LanguageCode></Language>`+
			`<Subject><SubjectSchemeIdentifier>93</SubjectSchemeIdentifier><SubjectCode>CAT%d</SubjectCode></Subject>`+
			`</DescriptiveDetail>`+
			`<PublishingDetail><Publisher><PublisherName>Nakladatel %d</PublisherName></Publisher></PublishingDetail>`+
			`<ProductSupply><SupplyDetail><Supplier><SupplierName>Distribuce</SupplierName></Supplier>`+
			`<ProductAvailability>21</ProductAvailability>`+
			`<Price><PriceType>02</PriceType><PriceAmount>%d.90</PriceAmount><CurrencyCode>CZK</CurrencyCode></Price>`+
			`</SupplyDetail></ProductSupply></Product>`+"\n",
			i, i, i, i, i%50, i%20, 100+i%900)
	}
	bw.WriteString(`</ONIXMessage>` + "\n")
	return bw.Flush()
}

func benchSource(b testing.TB, data []byte) integrace.Source {
	src, err := onix.New(onix.Config{}, onix.WithOpener(func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	}))
	if err != nil {
		b.Fatal(err)
	}
	return src
}

// BenchmarkImport measures the full chain ONIX parse → map → validate →
// importer (parallel workers) → no-op store.
func BenchmarkImport(b *testing.B) {
	const items = 5000
	var buf bytes.Buffer
	if err := writeONIX(&buf, items); err != nil {
		b.Fatal(err)
	}
	data := buf.Bytes()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		store := &nopStore{}
		im := New(store, Options{}) // defaults: NumCPU workers, batch 500
		if _, err := pipeline.Run(context.Background(), benchSource(b, data), im, quiet()); err != nil {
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

	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(writeONIX(pw, items)) }()

	src, err := onix.New(onix.Config{}, onix.WithOpener(func(context.Context) (io.ReadCloser, error) {
		return pr, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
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
