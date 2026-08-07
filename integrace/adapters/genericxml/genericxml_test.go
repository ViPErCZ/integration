package genericxml

import (
	"context"
	"testing"

	"integrace.local"
	"integrace.local/adaptertest"
	"integrace.local/canonical"
)

func fixtureSource(t *testing.T) integrace.Source {
	t.Helper()
	src, err := New(Config{Location: "testdata/heureka.xml"})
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
		integrace.RunInfo{Mode: integrace.ModeFull}, "testdata/heureka.golden.jsonl")
}

func TestGrouping(t *testing.T) {
	var products []*canonical.Product
	for rec, err := range fixtureSource(t).Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeFull}) {
		if err != nil {
			continue
		}
		if p, ok := rec.Object.(*canonical.Product); ok {
			products = append(products, p)
		}
	}
	if len(products) != 2 {
		t.Fatalf("got %d products, want 2 (TV + grouped TRIKO)", len(products))
	}
	tv, triko := products[0], products[1]
	if tv.Code != "TV-100" || len(tv.Variants) != 1 {
		t.Errorf("tv: code=%q variants=%d", tv.Code, len(tv.Variants))
	}
	// Single-variant product: parameters and media promoted to product level.
	if len(tv.Parameters) != 2 || len(tv.Variants[0].Parameters) != 0 {
		t.Errorf("tv params not promoted: product=%d variant=%d", len(tv.Parameters), len(tv.Variants[0].Parameters))
	}
	if len(tv.Media) != 2 || !tv.Media[0].Main {
		t.Errorf("tv media = %+v", tv.Media)
	}
	if tv.MainCategoryCode == nil || *tv.MainCategoryCode != "elektronika/televize" {
		t.Errorf("tv main category = %v", tv.MainCategoryCode)
	}

	if triko.Code != "TRIKO" || len(triko.Variants) != 2 {
		t.Fatalf("triko: code=%q variants=%d, want grouped product with 2 variants", triko.Code, len(triko.Variants))
	}
	if triko.Variants[0].Code != "TRIKO-RED-M" || triko.Variants[1].Code != "TRIKO-RED-L" {
		t.Errorf("variant codes: %q, %q", triko.Variants[0].Code, triko.Variants[1].Code)
	}
	// Multi-variant: parameters stay on variants.
	if len(triko.Variants[0].Parameters) != 2 {
		t.Errorf("variant params = %d, want 2", len(triko.Variants[0].Parameters))
	}
	// Unparsable DELIVERY_DATE lands in Custom.
	if triko.Variants[1].Custom["genericxml.delivery_date"] != "2026-08-01" {
		t.Errorf("custom = %v", triko.Variants[1].Custom)
	}
}

func TestRecordErrors(t *testing.T) {
	var recErrs []*integrace.RecordError
	for _, err := range fixtureSource(t).Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeFull}) {
		if err == nil {
			continue
		}
		if re, ok := err.(*integrace.RecordError); ok {
			recErrs = append(recErrs, re)
		} else {
			t.Fatalf("unexpected fatal error: %v", err)
		}
	}
	if len(recErrs) != 2 {
		t.Fatalf("got %d record errors, want 2 (missing ITEM_ID, bad price), %v", len(recErrs), recErrs)
	}
	if recErrs[1].ID != "BAD-PRICE" {
		t.Errorf("second record error ID = %q", recErrs[1].ID)
	}
}

func TestDeltaUnsupported(t *testing.T) {
	var last error
	for _, err := range fixtureSource(t).Records(context.Background(), integrace.RunInfo{Mode: integrace.ModeDelta}) {
		last = err
	}
	if last != integrace.ErrUnsupportedMode {
		t.Fatalf("want ErrUnsupportedMode, got %v", last)
	}
}

func TestIncludeFilter(t *testing.T) {
	run := integrace.RunInfo{Mode: integrace.ModeFull, Include: []canonical.Kind{canonical.KindProduct}}
	for rec, err := range fixtureSource(t).Records(context.Background(), run) {
		if err != nil {
			continue
		}
		if rec.Object.ObjectKind() != canonical.KindProduct {
			t.Fatalf("got %s record despite Include filter", rec.Object.ObjectKind())
		}
	}
}
