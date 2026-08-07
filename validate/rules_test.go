package validate

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/ViPErCZ/integration/canonical"
)

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }
func decp(s string) *decimal.Decimal {
	d := decimal.RequireFromString(s)
	return &d
}
func strp(s string) *string { return &s }

// validProduct returns a minimal product that passes Default().
func validProduct() *canonical.Product {
	return &canonical.Product{
		Code: "P1",
		Name: canonical.LocalizedString{"cs": "Produkt"},
		Variants: []canonical.Variant{{
			Code: "P1-V1",
			Prices: []canonical.Price{
				{PriceListCode: "default", Amount: dec("199.90")},
			},
		}},
	}
}

func codes(is Issues) map[string]Severity {
	m := make(map[string]Severity, len(is))
	for _, i := range is {
		m[i.Code] = i.Severity
	}
	return m
}

func TestDefaultRules(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	earlier := now.Add(-time.Hour)

	tests := []struct {
		name string
		rec  canonical.Record
		want map[string]Severity // expected issue codes; empty = valid
	}{
		{
			name: "valid minimal product",
			rec:  canonical.Record{Object: validProduct()},
			want: map[string]Severity{},
		},
		{
			name: "nil object",
			rec:  canonical.Record{},
			want: map[string]Severity{"object.nil": SeverityError},
		},
		{
			name: "empty code",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Code = ""
				return p
			}()},
			want: map[string]Severity{"code.empty": SeverityError},
		},
		{
			name: "code with whitespace",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Code = "P 1"
				return p
			}()},
			want: map[string]Severity{"code.invalid_chars": SeverityError},
		},
		{
			name: "delete skeleton validates identity only",
			rec: canonical.Record{
				Op:     canonical.OpDelete,
				Object: &canonical.Product{Code: "P1"}, // no name, no variants
			},
			want: map[string]Severity{},
		},
		{
			name: "delete skeleton still needs a code",
			rec:  canonical.Record{Op: canonical.OpDelete, Object: &canonical.Product{}},
			want: map[string]Severity{"code.empty": SeverityError},
		},
		{
			name: "product without name",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Name = nil
				return p
			}()},
			want: map[string]Severity{"name.missing": SeverityError},
		},
		{
			name: "invalid language tag",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Name = canonical.LocalizedString{"czech": "Produkt"}
				return p
			}()},
			want: map[string]Severity{"lang.invalid": SeverityError},
		},
		{
			name: "product without variants",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants = nil
				return p
			}()},
			want: map[string]Severity{"variants.empty": SeverityError},
		},
		{
			name: "duplicate variant codes",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants = append(p.Variants, p.Variants[0])
				return p
			}()},
			want: map[string]Severity{"variant.code.duplicate": SeverityError},
		},
		{
			name: "main category not member",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.CategoryCodes = []string{"a"}
				p.MainCategoryCode = strp("b")
				return p
			}()},
			want: map[string]Severity{"category.main_not_member": SeverityError},
		},
		{
			name: "negative price",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants[0].Prices[0].Amount = dec("-1")
				return p
			}()},
			want: map[string]Severity{"price.negative": SeverityError},
		},
		{
			name: "inverted price validity",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants[0].Prices[0].ValidFrom = &now
				p.Variants[0].Prices[0].ValidTo = &earlier
				return p
			}()},
			want: map[string]Severity{"price.validity_inverted": SeverityError},
		},
		{
			name: "VAT out of range",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants[0].VAT = canonical.VATRate{Percent: decp("121")}
				return p
			}()},
			want: map[string]Severity{"vat.out_of_range": SeverityError},
		},
		{
			name: "valid EAN-13 passes",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants[0].EANs = []string{"8594033190156"} // valid check digit
				return p
			}()},
			want: map[string]Severity{},
		},
		{
			name: "bad EAN checksum is a warning only",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants[0].EANs = []string{"8594033190158"}
				return p
			}()},
			want: map[string]Severity{"ean.checksum": SeverityWarning},
		},
		{
			name: "non-digit EAN is a warning",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants[0].EANs = []string{"ABC123"}
				return p
			}()},
			want: map[string]Severity{"ean.format": SeverityWarning},
		},
		{
			name: "parameter value with no value set",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Parameters = []canonical.ParameterValue{{ParameterCode: "color"}}
				return p
			}()},
			want: map[string]Severity{"parameter.value_count": SeverityError},
		},
		{
			name: "parameter value with two values set",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Parameters = []canonical.ParameterValue{{
					ParameterCode: "color",
					Text:          canonical.LocalizedString{"cs": "červená"},
					Bool:          new(bool),
				}}
				return p
			}()},
			want: map[string]Severity{"parameter.value_count": SeverityError},
		},
		{
			name: "two main images",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Media = []canonical.Media{
					{Type: canonical.MediaImage, URL: "https://x/1.jpg", Main: true},
					{Type: canonical.MediaImage, URL: "https://x/2.jpg", Main: true},
				}
				return p
			}()},
			want: map[string]Severity{"media.multiple_main": SeverityError},
		},
		{
			name: "relative media URL is a warning",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Media = []canonical.Media{{Type: canonical.MediaImage, URL: "/img/1.jpg"}}
				return p
			}()},
			want: map[string]Severity{"media.url_not_absolute": SeverityWarning},
		},
		{
			name: "kit component with zero quantity",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Kind = canonical.ProductSet
				p.Variants[0].Components = []canonical.KitComponent{{VariantCode: "X", Quantity: dec("0")}}
				return p
			}()},
			want: map[string]Severity{"component.quantity_not_positive": SeverityError},
		},
		{
			name: "alternative unit with zero coefficient",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants[0].AlternativeUnits = []canonical.AlternativeUnit{{Unit: "krt", Coefficient: dec("0")}}
				return p
			}()},
			want: map[string]Severity{"unit.coefficient_not_positive": SeverityError},
		},
		{
			name: "stock without warehouse code",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants[0].Stock = []canonical.Stock{{Quantity: decp("5")}}
				return p
			}()},
			want: map[string]Severity{"stock.warehouse_empty": SeverityError},
		},
		{
			name: "duplicate EAN across variants",
			rec: canonical.Record{Object: func() *canonical.Product {
				p := validProduct()
				p.Variants[0].EANs = []string{"8594033190156"}
				v2 := p.Variants[0]
				v2.Code = "P1-V2"
				p.Variants = append(p.Variants, v2)
				return p
			}()},
			want: map[string]Severity{"ean.duplicate": SeverityWarning},
		},
		{
			name: "valid price list",
			rec: canonical.Record{Object: &canonical.PriceList{
				Code: "default", Currency: "CZK",
			}},
			want: map[string]Severity{},
		},
		{
			name: "price list with bad currency",
			rec:  canonical.Record{Object: &canonical.PriceList{Code: "default", Currency: "Kč"}},
			want: map[string]Severity{"currency.invalid": SeverityError},
		},
		{
			name: "category own parent",
			rec: canonical.Record{Object: &canonical.Category{
				Code: "c1", Name: canonical.LocalizedString{"cs": "Kat"}, ParentCode: strp("c1"),
			}},
			want: map[string]Severity{"category.parent_self": SeverityError},
		},
		{
			name: "manufacturer without name",
			rec:  canonical.Record{Object: &canonical.Manufacturer{Code: "m1"}},
			want: map[string]Severity{"name.missing": SeverityError},
		},
		{
			name: "parameter definition with unknown type",
			rec: canonical.Record{Object: &canonical.ParameterDefinition{
				Code: "p1", Type: "fancy",
			}},
			want: map[string]Severity{"parameter.type.unknown": SeverityError},
		},
		{
			name: "list parameter without values warns",
			rec: canonical.Record{Object: &canonical.ParameterDefinition{
				Code: "p1", Type: canonical.ParamList,
			}},
			want: map[string]Severity{"parameter.list_values_empty": SeverityWarning},
		},
	}

	v := Default()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := codes(v.Validate(context.Background(), tt.rec))
			for code, sev := range tt.want {
				if got[code] != sev {
					t.Errorf("want issue %s with severity %s, got %v", code, sev, got)
				}
			}
			for code := range got {
				if _, ok := tt.want[code]; !ok {
					t.Errorf("unexpected issue %s (all: %v)", code, got)
				}
			}
		})
	}
}

func TestChainAndForKind(t *testing.T) {
	custom := ForKind(func(_ context.Context, p *canonical.Product) Issues {
		if p.URL == nil {
			return Issues{{Severity: SeverityWarning, Path: "url", Code: "custom.url_missing", Message: "no url"}}
		}
		return nil
	})
	v := Chain(Default(), custom)

	got := codes(v.Validate(context.Background(), canonical.Record{Object: validProduct()}))
	if got["custom.url_missing"] != SeverityWarning {
		t.Errorf("custom rule not applied: %v", got)
	}

	// ForKind must skip other kinds and deletes.
	if is := custom.Validate(context.Background(), canonical.Record{Object: &canonical.Category{Code: "c", Name: canonical.LocalizedString{"cs": "x"}}}); len(is) != 0 {
		t.Errorf("ForKind ran on wrong kind: %v", is)
	}
	if is := custom.Validate(context.Background(), canonical.Record{Op: canonical.OpDelete, Object: validProduct()}); len(is) != 0 {
		t.Errorf("ForKind ran on delete: %v", is)
	}
}

func TestRefChecker(t *testing.T) {
	rc := NewRefChecker()
	rc.Observe(canonical.Record{Object: &canonical.Category{Code: "root", Name: canonical.LocalizedString{"cs": "Root"}}})
	p := validProduct()
	p.CategoryCodes = []string{"root", "missing-cat"}
	p.Variants[0].Stock = []canonical.Stock{{WarehouseCode: "w1"}}
	rc.Observe(canonical.Record{Object: p})

	got := codes(rc.Finish())
	if got["ref.unresolved"] != SeverityWarning {
		t.Fatalf("expected ref.unresolved warning, got %v", got)
	}
	is := rc.Finish()
	// missing-cat, w1 and the "default" price list are unresolved; root is fine.
	if len(is) != 3 {
		t.Errorf("expected 3 unresolved refs, got %d: %v", len(is), is)
	}
}
