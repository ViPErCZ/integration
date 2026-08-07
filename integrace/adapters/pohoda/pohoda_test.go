package pohoda

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"

	"integrace.local"
	"integrace.local/adaptertest"
	"integrace.local/canonical"
)

func fileSource(t *testing.T) integrace.Source {
	t.Helper()
	src, err := New(Config{Location: "testdata/export.xml"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return src
}

// mserverStub serves the fixture responses like a real mServer: basic auth,
// windows-1250 request bodies, routing by request type.
func mserverStub(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "admin" || p != "heslo" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		raw, _ := io.ReadAll(transform.NewReader(r.Body, charmap.Windows1250.NewDecoder()))
		body := string(raw)
		var file string
		switch {
		case strings.Contains(body, "listStockRequest"):
			file = "testdata/liststock.xml"
		case strings.Contains(body, "listCategoryRequest"):
			file = "testdata/listcategory.xml"
		default:
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		data, err := os.ReadFile(file)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/xml; charset=windows-1250")
		w.Write(data)
	}))
}

func mserverSource(t *testing.T, url string) integrace.Source {
	t.Helper()
	src, err := New(Config{URL: url, Username: "admin", Password: "heslo", ICO: "12345678"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return src
}

func TestContractFileMode(t *testing.T) {
	adaptertest.RunContract(t, func(t *testing.T) integrace.Source {
		return fileSource(t)
	})
}

func TestGoldenFileMode(t *testing.T) {
	adaptertest.Golden(t, fileSource(t),
		integrace.RunInfo{Mode: integrace.ModeFull}, "testdata/export.golden.jsonl")
}

func TestMServerMode(t *testing.T) {
	ts := mserverStub(t)
	defer ts.Close()
	src := mserverSource(t, ts.URL)

	var categories []*canonical.Category
	var products []*canonical.Product
	for rec, err := range src.Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeFull}) {
		if err != nil {
			if _, ok := err.(*integrace.RecordError); ok {
				continue
			}
			t.Fatalf("fatal: %v", err)
		}
		switch o := rec.Object.(type) {
		case *canonical.Category:
			categories = append(categories, o)
		case *canonical.Product:
			products = append(products, o)
		}
	}

	// Categories come from the separate request, BEFORE products.
	if len(categories) != 2 {
		t.Fatalf("categories = %d, want 2", len(categories))
	}
	if categories[0].Code != "cat-1" || categories[1].Code != "cat-2" {
		t.Errorf("category codes: %q, %q", categories[0].Code, categories[1].Code)
	}
	if categories[1].ParentCode == nil || *categories[1].ParentCode != "cat-1" {
		t.Errorf("subcategory parent = %v", categories[1].ParentCode)
	}

	if len(products) != 2 {
		t.Fatalf("products = %d, want 2 (VRT-100 merged, SADA-DILNA)", len(products))
	}

	vrt := products[0]
	if vrt.Code != "VRT-100" {
		t.Fatalf("first product = %q", vrt.Code)
	}
	v := vrt.Variants[0]
	// Two cards with the same code merged into one product, two stock rows.
	if len(v.Stock) != 2 {
		t.Fatalf("stock rows = %d, want 2 (merged warehouses)", len(v.Stock))
	}
	if v.Stock[0].WarehouseCode != "hlavní" || v.Stock[1].WarehouseCode != "prodejna" {
		t.Errorf("warehouses: %q, %q", v.Stock[0].WarehouseCode, v.Stock[1].WarehouseCode)
	}
	if v.Stock[0].Reserved == nil || v.Stock[0].Reserved.String() != "2" {
		t.Errorf("reserved = %v", v.Stock[0].Reserved)
	}
	if v.Stock[0].Ordered == nil || v.Stock[0].Ordered.String() != "24" {
		t.Errorf("ordered = %v", v.Stock[0].Ordered)
	}
	// Symbolic VAT resolved through config.
	if v.VAT.Level != canonical.VATStandard || v.VAT.Percent == nil || v.VAT.Percent.String() != "21" {
		t.Errorf("VAT = %+v", v.VAT)
	}
	// Name = name + complement; diacritics survived windows-1250 decoding.
	if got := vrt.Name.Get("cs", "cs"); got != "Vrtačka příklepová 750 W" {
		t.Errorf("name = %q", got)
	}
	if len(v.Prices) != 2 { // default + VO level
		t.Errorf("prices = %+v", v.Prices)
	}
	if vrt.Parameters[0].Number == nil || vrt.Parameters[0].Number.String() != "750" {
		t.Errorf("number param = %+v", vrt.Parameters[0])
	}

	sada := products[1]
	if sada.Kind != canonical.ProductSet || len(sada.Variants[0].Components) != 2 {
		t.Errorf("komplet: kind=%q components=%+v", sada.Kind, sada.Variants[0].Components)
	}
}

func TestRecordErrorOnMissingCode(t *testing.T) {
	n := 0
	for _, err := range fileSource(t).Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeFull}) {
		if err == nil {
			continue
		}
		re, ok := err.(*integrace.RecordError)
		if !ok {
			t.Fatalf("fatal error: %v", err)
		}
		if re.ID != "104" {
			t.Errorf("record error ID = %q, want 104", re.ID)
		}
		n++
	}
	if n != 1 {
		t.Errorf("record errors = %d, want 1", n)
	}
}

func TestConfigValidation(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Error("empty config must fail")
	}
	if _, err := New(Config{URL: "http://x", Location: "y"}); err == nil {
		t.Error("url+location must fail")
	}
}
