package genericxml

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"integrace.local"
	"integrace.local/canonical"
)

// writeFeed generates a deterministic synthetic Heureka-style feed with n
// items: ~85 % simple products, ~15 % three-variant groups, realistic field
// mix (params, categories, EANs, prices).
func writeFeed(w io.Writer, n int) error {
	bw := bufio.NewWriterSize(w, 1<<20)
	bw.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<SHOP>\n")
	for i := 0; i < n; i++ {
		group := ""
		if i%20 < 3 { // three adjacent items share a group
			group = fmt.Sprintf("<ITEMGROUP_ID>G%d</ITEMGROUP_ID>", i/20)
		}
		fmt.Fprintf(bw, `<SHOPITEM>
<ITEM_ID>SKU-%d</ITEM_ID>%s
<PRODUCTNAME>Produkt číslo %d s diakritikou ěščřž</PRODUCTNAME>
<DESCRIPTION>Popis produktu %d. Obsahuje <![CDATA[<b>HTML</b>]]> a další text pro realistickou velikost záznamu.</DESCRIPTION>
<URL>https://eshop.example.cz/produkt-%d</URL>
<IMGURL>https://eshop.example.cz/img/%d.jpg</IMGURL>
<PRICE_VAT>%d.90</PRICE_VAT>
<VAT>21</VAT>
<MANUFACTURER>Výrobce %d</MANUFACTURER>
<CATEGORYTEXT>Kategorie %d | Podkategorie %d</CATEGORYTEXT>
<EAN>859403319015%d</EAN>
<PRODUCTNO>PN-%d</PRODUCTNO>
<PARAM><PARAM_NAME>Barva</PARAM_NAME><VAL>barva-%d</VAL></PARAM>
<PARAM><PARAM_NAME>Velikost</PARAM_NAME><VAL>%d</VAL></PARAM>
<DELIVERY_DATE>%d</DELIVERY_DATE>
</SHOPITEM>
`, i, group, i, i, i, i, 100+i%9000, i%50, i%30, i%200, i%10, i, i%12, i%5, i%4)
	}
	bw.WriteString("</SHOP>\n")
	return bw.Flush()
}

func drainCount(b testing.TB, src integrace.Source) (records int) {
	for rec, err := range src.Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeFull}) {
		if err != nil {
			b.Fatalf("stream error: %v", err)
		}
		_ = rec
		records++
	}
	return records
}

// BenchmarkRecords measures the full adapter chain (XML parse → map →
// canonical objects) over an in-memory feed.
func BenchmarkRecords(b *testing.B) {
	const items = 5000
	var feed bytes.Buffer
	if err := writeFeed(&feed, items); err != nil {
		b.Fatal(err)
	}
	data := feed.Bytes()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()

	total := 0
	for i := 0; i < b.N; i++ {
		src, err := New(Config{}, WithOpener(func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(data)), nil
		}))
		if err != nil {
			b.Fatal(err)
		}
		total += drainCount(b, src)
	}
	b.StopTimer()
	b.ReportMetric(float64(items)*float64(b.N)/b.Elapsed().Seconds(), "items/s")
	_ = total
}

// Test2MRecords streams a synthetic feed with 2 million items through the
// adapter — the performance target from the spec. Skipped with -short.
func Test2MRecords(t *testing.T) {
	if testing.Short() {
		t.Skip("2M-record stress test skipped in -short mode")
	}
	const items = 2_000_000

	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(writeFeed(pw, items))
	}()

	src, err := New(Config{}, WithOpener(func(context.Context) (io.ReadCloser, error) {
		return pr, nil
	}))
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	products := 0
	records := 0
	for rec, err := range src.Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeFull}) {
		if err != nil {
			t.Fatalf("stream error after %d records: %v", records, err)
		}
		records++
		if rec.Object.ObjectKind() == canonical.KindProduct {
			products++
		}
	}
	elapsed := time.Since(start)

	// 2 items per 3-item group merge away: 20-item window has 18 products.
	wantProducts := items / 20 * 18
	if products != wantProducts {
		t.Errorf("products = %d, want %d", products, wantProducts)
	}
	rate := float64(items) / elapsed.Seconds()
	t.Logf("2M feed: %d records (%d products) in %s → %.0f items/s", records, products, elapsed, rate)
	if rate < 50_000 {
		t.Errorf("throughput %.0f items/s is below the 50k items/s target", rate)
	}
}
