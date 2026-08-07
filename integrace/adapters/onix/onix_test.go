package onix

import (
	"context"
	"testing"

	"integrace.local"
	"integrace.local/adaptertest"
	"integrace.local/canonical"
)

func fixtureSource(t *testing.T) integrace.Source {
	t.Helper()
	src, err := New(Config{Location: "testdata/message.xml"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return src
}

func TestContract(t *testing.T) {
	adaptertest.RunContract(t, func(t *testing.T) integrace.Source {
		return fixtureSource(t)
	})
}

func TestGolden(t *testing.T) {
	adaptertest.Golden(t, fixtureSource(t),
		integrace.RunInfo{Mode: integrace.ModeFull}, "testdata/message.golden.jsonl")
}

func TestChangeOps(t *testing.T) {
	var products []canonical.Record
	var recErrs int
	for rec, err := range fixtureSource(t).Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeFull}) {
		if err != nil {
			if _, ok := err.(*integrace.RecordError); !ok {
				t.Fatalf("fatal: %v", err)
			}
			recErrs++
			continue
		}
		if rec.Object.ObjectKind() == canonical.KindProduct {
			products = append(products, rec)
		}
	}
	if recErrs != 1 { // the Product without RecordReference
		t.Errorf("record errors = %d, want 1", recErrs)
	}
	if len(products) != 3 {
		t.Fatalf("products = %d, want 3", len(products))
	}

	if products[0].Op != canonical.OpInsert {
		t.Errorf("notification 03 → op %q, want insert", products[0].Op)
	}
	if products[1].Op != canonical.OpUpdate {
		t.Errorf("notification 04 → op %q, want update", products[1].Op)
	}
	upd := products[1].Object.(*canonical.Product)
	stock := upd.Variants[0].Stock
	if len(stock) != 1 || stock[0].LeadTimeDays == nil || *stock[0].LeadTimeDays != 14 ||
		stock[0].Availability != canonical.AvailPreorder {
		t.Errorf("OrderTime mapping: stock = %+v", stock)
	}
	if products[2].Op != canonical.OpDelete {
		t.Errorf("notification 05 → op %q, want delete", products[2].Op)
	}

	// Delete is a skeleton: identity only.
	del := products[2].Object.(*canonical.Product)
	if del.Code != "cz.priklad.9788025700001" || del.Name != nil || len(del.Variants) != 0 {
		t.Errorf("delete skeleton = %+v", del)
	}
}

func TestBookMapping(t *testing.T) {
	var book *canonical.Product
	for rec, err := range fixtureSource(t).Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeFull}) {
		if err != nil {
			continue
		}
		if p, ok := rec.Object.(*canonical.Product); ok {
			book = p
			break
		}
	}
	if book == nil {
		t.Fatal("no product")
	}

	if got := book.Name.Get("cs", "cs"); got != "Dějiny českého knihtisku" {
		t.Errorf("name = %q (language must come from <Language> cze→cs)", got)
	}
	if got := book.ShortDescription.Get("cs", "cs"); got != "Od počátků do roku 1620" {
		t.Errorf("subtitle = %q", got)
	}
	v := book.Variants[0]
	if len(v.EANs) != 1 || v.EANs[0] != "9788025712345" {
		t.Errorf("EANs = %v (ISBN-13 and GTIN-13 must dedupe)", v.EANs)
	}
	if book.Custom["onix.isbn10"] != "8025712346" || book.Custom["onix.product_form"] != "BB" {
		t.Errorf("custom = %v", book.Custom)
	}
	if v.Weight == nil || v.Weight.String() != "0.54" {
		t.Errorf("weight = %v, want 0.54 kg from 540 g", v.Weight)
	}
	if len(v.Prices) != 2 {
		t.Fatalf("prices = %+v", v.Prices)
	}
	if v.VAT.Percent == nil || v.VAT.Percent.String() != "12" {
		t.Errorf("VAT = %+v", v.VAT)
	}
	if len(v.Stock) != 1 || v.Stock[0].Quantity.String() != "25" ||
		v.Stock[0].Availability != canonical.AvailInStock {
		t.Errorf("stock = %+v", v.Stock)
	}
	if len(book.Parameters) != 2 || book.Parameters[0].ParameterCode != "author" ||
		book.Parameters[1].ParameterCode != "translator" {
		t.Errorf("parameters = %+v", book.Parameters)
	}
	if book.ManufacturerCode == nil || *book.ManufacturerCode != "nakladatelství-příklad" {
		t.Errorf("manufacturer = %v", book.ManufacturerCode)
	}
	if len(book.Media) != 1 || !book.Media[0].Main {
		t.Errorf("media = %+v", book.Media)
	}
	if len(book.CategoryCodes) != 1 || book.CategoryCodes[0] != "subj-93-dnt" {
		t.Errorf("categories = %v", book.CategoryCodes)
	}
}

func TestPriceListVATInclusiveness(t *testing.T) {
	lists := map[string]*canonical.PriceList{}
	for rec, err := range fixtureSource(t).Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeFull}) {
		if err != nil {
			continue
		}
		if pl, ok := rec.Object.(*canonical.PriceList); ok {
			lists[pl.Code] = pl
		}
	}
	if pl := lists["onix-02"]; pl == nil || !pl.IncludesVAT {
		t.Errorf("onix-02 (RRP incl. tax) = %+v", pl)
	}
	if pl := lists["onix-01"]; pl == nil || pl.IncludesVAT {
		t.Errorf("onix-01 (RRP excl. tax) = %+v", pl)
	}
}
