package moneys5

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/adaptertest"
	"github.com/ViPErCZ/integration/canonical"
)

func fixtureSource(t *testing.T) integration.Source {
	t.Helper()
	src, err := New(Config{Location: "testdata/export.xml"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return src
}

func TestContract(t *testing.T) {
	adaptertest.RunContract(t, func(t *testing.T) integration.Source {
		return fixtureSource(t)
	})
}

func TestGolden(t *testing.T) {
	adaptertest.Golden(t, fixtureSource(t),
		integration.RunInfo{Mode: integration.ModeFull}, "testdata/export.golden.jsonl")
}

func TestMapping(t *testing.T) {
	var products []*canonical.Product
	var recErrs []*integration.RecordError
	for rec, err := range fixtureSource(t).Records(context.Background(), integration.RunInfo{Mode: integration.ModeFull}) {
		if err != nil {
			if re, ok := err.(*integration.RecordError); ok {
				recErrs = append(recErrs, re)
				continue
			}
			t.Fatalf("fatal error: %v", err)
		}
		if p, ok := rec.Object.(*canonical.Product); ok {
			products = append(products, p)
		}
	}
	if len(products) != 2 {
		t.Fatalf("got %d products, want 2", len(products))
	}
	if len(recErrs) != 2 { // missing Kod + unparsable price
		t.Fatalf("got %d record errors, want 2: %v", len(recErrs), recErrs)
	}

	vrt := products[0]
	if vrt.Code != "VRT-100" || vrt.Source.ID != "9f1b2c3d-0000-0000-0000-000000000001" {
		t.Errorf("identity: code=%q source.id=%q", vrt.Code, vrt.Source.ID)
	}
	v := vrt.Variants[0]
	if len(v.EANs) != 2 {
		t.Errorf("EANs = %v", v.EANs)
	}
	if len(v.AlternativeUnits) != 1 || v.AlternativeUnits[0].Coefficient.String() != "6" {
		t.Errorf("alt units = %+v", v.AlternativeUnits)
	}
	if len(v.Prices) != 3 {
		t.Fatalf("prices = %d, want 3", len(v.Prices))
	}
	if v.Prices[1].MinQuantity == nil || v.Prices[1].MinQuantity.String() != "10" {
		t.Errorf("tier price: %+v", v.Prices[1])
	}
	if v.Prices[2].ValidFrom == nil || v.Prices[2].ValidTo == nil {
		t.Errorf("action price validity missing: %+v", v.Prices[2])
	}
	if v.PurchasePrice == nil || v.PurchasePrice.Amount.String() != "1100" {
		t.Errorf("purchase price = %+v", v.PurchasePrice)
	}
	if len(v.Stock) != 2 {
		t.Fatalf("stock rows = %d, want 2", len(v.Stock))
	}
	if v.Stock[0].WarehouseCode != "HLAVNI" || v.Stock[0].Reserved.String() != "2" ||
		v.Stock[0].Availability != canonical.AvailInStock {
		t.Errorf("stock[0] = %+v", v.Stock[0])
	}
	if v.Stock[1].Availability != canonical.AvailOutOfStock {
		t.Errorf("stock[1] = %+v", v.Stock[1])
	}
	if vrt.MainCategoryCode == nil || *vrt.MainCategoryCode != "naradi" {
		t.Errorf("main category = %v", vrt.MainCategoryCode)
	}

	sada := products[1]
	if sada.Kind != canonical.ProductSet {
		t.Errorf("sada kind = %q", sada.Kind)
	}
	if len(sada.Variants[0].Components) != 2 || sada.Variants[0].Components[1].Quantity.String() != "2" {
		t.Errorf("components = %+v", sada.Variants[0].Components)
	}
}

func TestDefinitionsPrecedeProducts(t *testing.T) {
	seen := map[string]bool{}
	for rec, err := range fixtureSource(t).Records(context.Background(), integration.RunInfo{Mode: integration.ModeFull}) {
		if err != nil {
			continue
		}
		switch o := rec.Object.(type) {
		case *canonical.PriceList, *canonical.Warehouse, *canonical.Category,
			*canonical.Manufacturer, *canonical.ParameterDefinition, *canonical.Unit:
			seen[string(rec.Object.ObjectKind())+":"+rec.Object.ObjectCode()] = true
		case *canonical.Product:
			for _, v := range o.Variants {
				for _, pr := range v.Prices {
					if !seen["price_list:"+pr.PriceListCode] {
						t.Errorf("product %s references price list %q before its definition", o.Code, pr.PriceListCode)
					}
				}
				for _, s := range v.Stock {
					if !seen["warehouse:"+s.WarehouseCode] {
						t.Errorf("product %s references warehouse %q before its definition", o.Code, s.WarehouseCode)
					}
				}
			}
			for _, c := range o.CategoryCodes {
				if !seen["category:"+c] {
					t.Errorf("product %s references category %q before its definition", o.Code, c)
				}
			}
		}
	}
}

// TestHTTPTransport verifies the in-adapter transport including basic auth.
func TestHTTPTransport(t *testing.T) {
	data, err := os.ReadFile("testdata/export.xml")
	if err != nil {
		t.Fatal(err)
	}
	var gotAuth bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		gotAuth = ok && u == "github.com/ViPErCZ/integration" && p == "tajne"
		w.Write(data)
	}))
	defer ts.Close()

	src, err := New(Config{Location: ts.URL, Username: "github.com/ViPErCZ/integration", Password: "tajne"})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, err := range src.Records(context.Background(), integration.RunInfo{Mode: integration.ModeFull}) {
		if err == nil {
			n++
		}
	}
	if !gotAuth {
		t.Error("basic auth not sent")
	}
	if n == 0 {
		t.Error("no records over HTTP")
	}
}
