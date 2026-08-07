package validate

import (
	"context"
	"fmt"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/ViPErCZ/integration/canonical"
)

// Default returns the built-in rule set. It enforces the canonical model's
// structural invariants as errors and flags data-quality problems as
// warnings (notably EAN checksums — internal pseudo-EANs are common in
// Czech catalogs, so they must not block a run).
func Default() Validator {
	return Func(defaultRules)
}

func defaultRules(_ context.Context, rec canonical.Record) Issues {
	if rec.Object == nil {
		return Issues{{Severity: SeverityError, Path: "object", Code: "object.nil", Message: "record carries no object"}}
	}

	var is Issues
	is = checkCode(is, "code", rec.Object.ObjectCode())

	// Delete records are skeletons: identity is all we can ask of them.
	if rec.Op == canonical.OpDelete {
		return is
	}

	switch o := rec.Object.(type) {
	case *canonical.Product:
		is = checkProduct(is, o)
	case *canonical.Category:
		is = checkCategory(is, o)
	case *canonical.Manufacturer:
		if o.Name == "" {
			is = issue(is, SeverityError, "name", "name.missing", "manufacturer name is empty")
		}
	case *canonical.ParameterDefinition:
		is = checkParameterDefinition(is, o)
	case *canonical.PriceList:
		is = checkPriceList(is, o)
	case *canonical.Warehouse:
		is = checkLocalized(is, "name", o.Name)
	case *canonical.Unit:
		is = checkLocalized(is, "name", o.Name)
	}
	return is
}

func issue(is Issues, sev Severity, path, code, msg string) Issues {
	return append(is, Issue{Severity: sev, Path: path, Code: code, Message: msg})
}

// --- shared field checks ---

const maxCodeLen = 255

func checkCode(is Issues, path, code string) Issues {
	if code == "" {
		return issue(is, SeverityError, path, "code.empty", "code is empty")
	}
	if len(code) > maxCodeLen {
		return issue(is, SeverityError, path, "code.too_long", fmt.Sprintf("code exceeds %d bytes", maxCodeLen))
	}
	for _, r := range code {
		if r <= ' ' || r == 0x7f {
			return issue(is, SeverityError, path, "code.invalid_chars", fmt.Sprintf("code %q contains whitespace or control characters", code))
		}
	}
	return is
}

func validLangTag(tag string) bool {
	// ^[a-z]{2}(-[A-Z]{2})?$ without the regexp cost.
	if len(tag) != 2 && len(tag) != 5 {
		return false
	}
	if tag[0] < 'a' || tag[0] > 'z' || tag[1] < 'a' || tag[1] > 'z' {
		return false
	}
	if len(tag) == 5 {
		if tag[2] != '-' {
			return false
		}
		if tag[3] < 'A' || tag[3] > 'Z' || tag[4] < 'A' || tag[4] > 'Z' {
			return false
		}
	}
	return true
}

func checkLocalized(is Issues, path string, l canonical.LocalizedString) Issues {
	for tag := range l {
		if !validLangTag(tag) {
			is = issue(is, SeverityError, path, "lang.invalid", fmt.Sprintf("invalid language tag %q", tag))
		}
	}
	return is
}

func validCurrency(c string) bool {
	if len(c) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if c[i] < 'A' || c[i] > 'Z' {
			return false
		}
	}
	return true
}

// --- entity rules ---

func checkProduct(is Issues, p *canonical.Product) Issues {
	if len(p.Name) == 0 {
		is = issue(is, SeverityError, "name", "name.missing", "product has no name in any language")
	}
	is = checkLocalized(is, "name", p.Name)
	is = checkLocalized(is, "shortDescription", p.ShortDescription)
	is = checkLocalized(is, "description", p.Description)

	switch p.Kind {
	case "", canonical.ProductGoods, canonical.ProductService, canonical.ProductSet, canonical.ProductVirtual:
	default:
		is = issue(is, SeverityError, "kind", "product.kind.unknown", fmt.Sprintf("unknown product kind %q", p.Kind))
	}

	if p.MainCategoryCode != nil {
		found := false
		for _, c := range p.CategoryCodes {
			if c == *p.MainCategoryCode {
				found = true
				break
			}
		}
		if !found {
			is = issue(is, SeverityError, "mainCategoryCode", "category.main_not_member",
				fmt.Sprintf("main category %q is not among categoryCodes", *p.MainCategoryCode))
		}
	}

	for i, r := range p.Related {
		if r.TargetProductCode == "" {
			is = issue(is, SeverityError, fmt.Sprintf("related[%d].targetProductCode", i), "relation.target_empty", "relation target code is empty")
		}
	}

	is = checkParameterValues(is, "parameters", p.Parameters)
	is = checkMedia(is, "media", p.Media)

	if len(p.Variants) == 0 {
		is = issue(is, SeverityError, "variants", "variants.empty", "product has no variants (a simple product is a product with one variant)")
		return is
	}

	seen := make(map[string]struct{}, len(p.Variants))
	allEANs := make(map[string]string) // ean -> first variant code
	for i := range p.Variants {
		v := &p.Variants[i]
		prefix := fmt.Sprintf("variants[%d]", i)
		is = checkCode(is, prefix+".code", v.Code)
		if _, dup := seen[v.Code]; dup {
			is = issue(is, SeverityError, prefix+".code", "variant.code.duplicate",
				fmt.Sprintf("variant code %q is duplicated within the product", v.Code))
		}
		seen[v.Code] = struct{}{}
		is = checkVariant(is, prefix, v, allEANs)
	}
	return is
}

func checkVariant(is Issues, prefix string, v *canonical.Variant, allEANs map[string]string) Issues {
	is = checkLocalized(is, prefix+".name", v.Name)

	for i, ean := range v.EANs {
		path := fmt.Sprintf("%s.eans[%d]", prefix, i)
		is = checkEAN(is, path, ean)
		if first, dup := allEANs[ean]; dup && first != v.Code {
			is = issue(is, SeverityWarning, path, "ean.duplicate",
				fmt.Sprintf("EAN %q is also used by variant %q", ean, first))
		} else if !dup {
			allEANs[ean] = v.Code
		}
	}

	if v.VAT.Percent != nil {
		p := *v.VAT.Percent
		if p.IsNegative() || p.GreaterThan(decimal.NewFromInt(100)) {
			is = issue(is, SeverityError, prefix+".vat.percent", "vat.out_of_range",
				fmt.Sprintf("VAT percent %s is outside [0, 100]", p))
		}
	}

	for i, pr := range v.Prices {
		ppath := fmt.Sprintf("%s.prices[%d]", prefix, i)
		if pr.PriceListCode == "" {
			is = issue(is, SeverityError, ppath+".priceListCode", "price.list_empty", "price list code is empty")
		}
		if pr.Amount.IsNegative() {
			is = issue(is, SeverityError, ppath+".amount", "price.negative",
				fmt.Sprintf("price %s is negative", pr.Amount))
		}
		if pr.MinQuantity != nil && !pr.MinQuantity.IsPositive() {
			is = issue(is, SeverityError, ppath+".minQuantity", "price.min_quantity_not_positive",
				fmt.Sprintf("minQuantity %s must be > 0", pr.MinQuantity))
		}
		if pr.ValidFrom != nil && pr.ValidTo != nil && pr.ValidFrom.After(*pr.ValidTo) {
			is = issue(is, SeverityError, ppath+".validFrom", "price.validity_inverted", "validFrom is after validTo")
		}
	}

	if v.PurchasePrice != nil {
		if v.PurchasePrice.Amount.IsNegative() {
			is = issue(is, SeverityError, prefix+".purchasePrice.amount", "price.negative", "purchase price is negative")
		}
		if !validCurrency(v.PurchasePrice.Currency) {
			is = issue(is, SeverityError, prefix+".purchasePrice.currency", "currency.invalid",
				fmt.Sprintf("currency %q does not match ^[A-Z]{3}$", v.PurchasePrice.Currency))
		}
	}

	for i, au := range v.AlternativeUnits {
		if !au.Coefficient.IsPositive() {
			is = issue(is, SeverityError, fmt.Sprintf("%s.alternativeUnits[%d].coefficient", prefix, i),
				"unit.coefficient_not_positive", fmt.Sprintf("coefficient %s must be > 0", au.Coefficient))
		}
	}

	if v.MinOrderQuantity != nil && !v.MinOrderQuantity.IsPositive() {
		is = issue(is, SeverityError, prefix+".minOrderQuantity", "variant.min_order_not_positive", "minOrderQuantity must be > 0")
	}

	for i, c := range v.Components {
		cpath := fmt.Sprintf("%s.components[%d]", prefix, i)
		if c.VariantCode == "" {
			is = issue(is, SeverityError, cpath+".variantCode", "component.target_empty", "kit component variant code is empty")
		}
		if !c.Quantity.IsPositive() {
			is = issue(is, SeverityError, cpath+".quantity", "component.quantity_not_positive",
				fmt.Sprintf("kit component quantity %s must be > 0", c.Quantity))
		}
	}

	for i, s := range v.Stock {
		spath := fmt.Sprintf("%s.stock[%d]", prefix, i)
		if s.WarehouseCode == "" {
			is = issue(is, SeverityError, spath+".warehouseCode", "stock.warehouse_empty", "warehouse code is empty")
		}
		if s.LeadTimeDays != nil && *s.LeadTimeDays < 0 {
			is = issue(is, SeverityError, spath+".leadTimeDays", "stock.lead_time_negative", "leadTimeDays is negative")
		}
	}

	is = checkParameterValues(is, prefix+".parameters", v.Parameters)
	is = checkMedia(is, prefix+".media", v.Media)
	return is
}

// checkEAN validates digit content and the EAN-8/EAN-13 check digit. Both
// findings are warnings: Czech catalogs are full of internal pseudo-EANs
// and a hard error would make the framework unusable on real data.
func checkEAN(is Issues, path, ean string) Issues {
	for i := 0; i < len(ean); i++ {
		if ean[i] < '0' || ean[i] > '9' {
			return issue(is, SeverityWarning, path, "ean.format",
				fmt.Sprintf("EAN %q contains non-digit characters", ean))
		}
	}
	switch len(ean) {
	case 8, 13:
		sum := 0
		// Weights alternate 1,3 from the right, excluding the check digit.
		for i := 0; i < len(ean)-1; i++ {
			d := int(ean[i] - '0')
			if (len(ean)-2-i)%2 == 0 {
				d *= 3
			}
			sum += d
		}
		check := (10 - sum%10) % 10
		if int(ean[len(ean)-1]-'0') != check {
			is = issue(is, SeverityWarning, path, "ean.checksum",
				fmt.Sprintf("EAN %q has an invalid check digit", ean))
		}
	case 12, 14:
		// UPC-A / GTIN-14 — accepted without checksum validation.
	default:
		is = issue(is, SeverityWarning, path, "ean.format",
			fmt.Sprintf("EAN %q has unexpected length %d", ean, len(ean)))
	}
	return is
}

func checkParameterValues(is Issues, prefix string, vals []canonical.ParameterValue) Issues {
	for i, pv := range vals {
		path := fmt.Sprintf("%s[%d]", prefix, i)
		if pv.ParameterCode == "" {
			is = issue(is, SeverityError, path+".parameterCode", "parameter.code_empty", "parameter code is empty")
		}
		set := 0
		if len(pv.Text) > 0 {
			set++
			is = checkLocalized(is, path+".text", pv.Text)
		}
		if pv.Number != nil {
			set++
		}
		if pv.Bool != nil {
			set++
		}
		if pv.Date != nil {
			set++
		}
		if len(pv.ListValueCodes) > 0 {
			set++
		}
		if set != 1 {
			is = issue(is, SeverityError, path, "parameter.value_count",
				fmt.Sprintf("parameter value must set exactly one value field, got %d", set))
		}
	}
	return is
}

func checkMedia(is Issues, prefix string, media []canonical.Media) Issues {
	mainSeen := false
	for i, m := range media {
		path := fmt.Sprintf("%s[%d]", prefix, i)
		if m.URL == "" {
			is = issue(is, SeverityError, path+".url", "media.url_empty", "media URL is empty")
		} else if !strings.HasPrefix(m.URL, "http://") && !strings.HasPrefix(m.URL, "https://") {
			is = issue(is, SeverityWarning, path+".url", "media.url_not_absolute",
				fmt.Sprintf("media URL %q is not absolute http(s)", m.URL))
		}
		if m.Main {
			if mainSeen {
				is = issue(is, SeverityError, path+".main", "media.multiple_main", "more than one media marked as main")
			}
			mainSeen = true
		}
	}
	return is
}

func checkCategory(is Issues, c *canonical.Category) Issues {
	is = checkLocalized(is, "name", c.Name)
	if len(c.Name) == 0 {
		is = issue(is, SeverityError, "name", "name.missing", "category has no name in any language")
	}
	if c.ParentCode != nil && *c.ParentCode == c.Code {
		is = issue(is, SeverityError, "parentCode", "category.parent_self", "category is its own parent")
	}
	return is
}

func checkParameterDefinition(is Issues, d *canonical.ParameterDefinition) Issues {
	is = checkLocalized(is, "name", d.Name)
	switch d.Type {
	case canonical.ParamText, canonical.ParamNumber, canonical.ParamBool,
		canonical.ParamDate, canonical.ParamList, canonical.ParamMultiList:
	default:
		is = issue(is, SeverityError, "type", "parameter.type.unknown",
			fmt.Sprintf("unknown parameter type %q", d.Type))
	}
	listTyped := d.Type == canonical.ParamList || d.Type == canonical.ParamMultiList
	if listTyped && len(d.ListValues) == 0 {
		is = issue(is, SeverityWarning, "listValues", "parameter.list_values_empty", "list-typed parameter has no list values")
	}
	for i, lv := range d.ListValues {
		is = checkCode(is, fmt.Sprintf("listValues[%d].code", i), lv.Code)
	}
	return is
}

func checkPriceList(is Issues, p *canonical.PriceList) Issues {
	if !validCurrency(p.Currency) {
		is = issue(is, SeverityError, "currency", "currency.invalid",
			fmt.Sprintf("currency %q does not match ^[A-Z]{3}$", p.Currency))
	}
	return is
}
