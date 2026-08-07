package onix

import (
	"context"
	"fmt"
	"iter"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"

	"integrace.local"
	"integrace.local/canonical"
	"integrace.local/internal/xmlstream"
)

// Records implements integrace.Source.
func (s *Source) Records(ctx context.Context, run integrace.RunInfo) iter.Seq2[canonical.Record, error] {
	return func(yield func(canonical.Record, error) bool) {
		var zero canonical.Record
		if run.Mode == integrace.ModeDelta {
			yield(zero, integrace.ErrUnsupportedMode)
			return
		}
		if err := ctx.Err(); err != nil {
			yield(zero, err)
			return
		}

		rc, err := s.open(ctx)
		if err != nil {
			yield(zero, fmt.Errorf("onix: open message: %w", err))
			return
		}
		defer rc.Close()

		r, err := xmlstream.MaybeDecompress(rc)
		if err != nil {
			yield(zero, fmt.Errorf("onix: decompress: %w", err))
			return
		}

		st := &stream{cfg: &s.cfg, run: run, yield: yield,
			seenPriceLists: map[string]struct{}{},
			seenWarehouses: map[string]struct{}{},
			seenCategories: map[string]struct{}{},
			seenBrands:     map[string]struct{}{},
			seenParams:     map[string]struct{}{},
		}

		cur := xmlstream.New(r)
		var rp rawProduct
		for cur.Seek("Product") {
			if err := ctx.Err(); err != nil {
				yield(zero, err)
				return
			}
			offset := cur.InputOffset()
			if err := decodeProduct(cur, &rp); err != nil {
				yield(zero, fmt.Errorf("onix: parse at byte %d: %w", offset, err))
				return
			}
			if !st.product(&rp, offset) {
				return
			}
		}
		if err := cur.Err(); err != nil {
			yield(zero, fmt.Errorf("onix: parse: %w", err))
		}
	}
}

type stream struct {
	cfg   *Config
	run   integrace.RunInfo
	yield func(canonical.Record, error) bool

	seenPriceLists map[string]struct{}
	seenWarehouses map[string]struct{}
	seenCategories map[string]struct{}
	seenBrands     map[string]struct{}
	seenParams     map[string]struct{}
}

func (st *stream) source(code string) canonical.Source {
	return canonical.Source{System: st.cfg.SystemName, Code: code}
}

func (st *stream) emit(rec canonical.Record) bool {
	if rec.Object == nil || !st.run.Includes(rec.Object.ObjectKind()) {
		return true
	}
	return st.yield(rec, nil)
}

func (st *stream) recordErr(id string, offset int64, err error) bool {
	return st.yield(canonical.Record{}, &integrace.RecordError{
		Kind:   canonical.KindProduct,
		ID:     id,
		Source: fmt.Sprintf("%s@byte:%d", st.cfg.Location, offset),
		Err:    err,
	})
}

// changeOp maps ONIX NotificationType (List 1) to canonical change ops.
func changeOp(notificationType string) canonical.ChangeOp {
	switch notificationType {
	case "01", "02", "03": // early / advance / confirmed notification
		return canonical.OpInsert
	case "04":
		return canonical.OpUpdate
	case "05":
		return canonical.OpDelete
	default:
		return canonical.OpUpsert
	}
}

func (st *stream) product(rp *rawProduct, offset int64) bool {
	if rp.recordReference == "" {
		return st.recordErr("", offset, fmt.Errorf("Product has empty RecordReference"))
	}
	op := changeOp(rp.notificationType)

	// Deletes carry identity only — no mapping, no definitions.
	if op == canonical.OpDelete {
		return st.emit(canonical.Record{Op: op, Object: &canonical.Product{
			Code:   rp.recordReference,
			Source: canonical.Source{System: st.cfg.SystemName, ID: rp.recordReference, Code: rp.recordReference},
		}})
	}

	p, defs, err := st.build(rp)
	if err != nil {
		return st.recordErr(rp.recordReference, offset, err)
	}
	for _, d := range defs {
		if !st.emit(canonical.Record{Object: d}) {
			return false
		}
	}
	return st.emit(canonical.Record{Op: op, Object: p})
}

// iso639_2to1 maps the bibliographic codes common in ONIX to ISO 639-1.
var iso639_2to1 = map[string]string{
	"cze": "cs", "ces": "cs", "slo": "sk", "slk": "sk",
	"eng": "en", "ger": "de", "deu": "de", "pol": "pl",
	"fre": "fr", "fra": "fr", "ita": "it", "spa": "es",
	"hun": "hu", "ukr": "uk", "rus": "ru",
}

func (st *stream) build(rp *rawProduct) (*canonical.Product, []canonical.Object, error) {
	lang := st.cfg.Language
	if l, ok := iso639_2to1[strings.ToLower(rp.languageCode)]; ok {
		lang = l
	}

	var defs []canonical.Object
	def := func(seen map[string]struct{}, key string, make func() canonical.Object) {
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		defs = append(defs, make())
	}

	v := canonical.Variant{
		Code:   rp.recordReference,
		Source: canonical.Source{System: st.cfg.SystemName, ID: rp.recordReference, Code: rp.recordReference},
	}
	var isbn10 string
	for _, id := range rp.identifiers {
		switch id.idType {
		case "03", "15": // GTIN-13 / ISBN-13 — the same digits
			dup := false
			for _, e := range v.EANs {
				if e == id.value {
					dup = true
					break
				}
			}
			if !dup {
				v.EANs = append(v.EANs, id.value)
			}
		case "02":
			isbn10 = id.value
		}
	}
	if rp.weightGrams != "" {
		g, err := decimal.NewFromString(rp.weightGrams)
		if err != nil {
			return nil, nil, fmt.Errorf("Measure 08: %w", err)
		}
		kg := g.Div(decimal.NewFromInt(1000))
		v.Weight = &kg
	}

	for _, sup := range rp.supplies {
		warehouse := slug(sup.supplier)
		if warehouse == "" {
			warehouse = "default"
		}
		supplier := sup.supplier

		for _, pr := range sup.prices {
			amount, err := decimal.NewFromString(pr.amount)
			if err != nil {
				return nil, nil, fmt.Errorf("PriceAmount %q: %w", pr.amount, err)
			}
			listCode := "onix-" + pr.priceType
			if pr.priceType == "" {
				listCode = "default"
			}
			v.Prices = append(v.Prices, canonical.Price{PriceListCode: listCode, Amount: amount})
			if pr.taxRate != "" && v.VAT.Percent == nil {
				pct, err := decimal.NewFromString(pr.taxRate)
				if err != nil {
					return nil, nil, fmt.Errorf("TaxRatePercent %q: %w", pr.taxRate, err)
				}
				v.VAT = canonical.VATRate{Percent: &pct}
			}
			currency := pr.currency
			if currency == "" {
				currency = "CZK"
			}
			priceType := pr.priceType
			def(st.seenPriceLists, listCode, func() canonical.Object {
				return &canonical.PriceList{
					Code: listCode, Source: st.source(listCode),
					Name:     canonical.LocalizedString{"en": "ONIX price type " + priceType},
					Currency: currency,
					// ONIX List 58: even RRP/FRP codes are tax-inclusive.
					IncludesVAT: priceType == "02" || priceType == "04",
				}
			})
		}

		if sup.onHand != "" || sup.availability != "" || sup.orderTime != "" {
			row := canonical.Stock{WarehouseCode: warehouse}
			if sup.onHand != "" {
				q, err := decimal.NewFromString(sup.onHand)
				if err != nil {
					return nil, nil, fmt.Errorf("OnHand %q: %w", sup.onHand, err)
				}
				row.Quantity = &q
			}
			row.Availability = availability(sup.availability)
			if sup.orderTime != "" {
				days, err := strconv.Atoi(strings.TrimSpace(sup.orderTime))
				if err != nil || days < 0 {
					return nil, nil, fmt.Errorf("OrderTime %q: not a day count", sup.orderTime)
				}
				row.LeadTimeDays = &days
			}
			v.Stock = append(v.Stock, row)
			def(st.seenWarehouses, warehouse, func() canonical.Object {
				name := supplier
				if name == "" {
					name = "default"
				}
				return &canonical.Warehouse{
					Code: warehouse, Source: st.source(name),
					Name: canonical.LocalizedString{lang: name},
				}
			})
		}
	}

	name := rp.titleText
	p := &canonical.Product{
		Code:   rp.recordReference,
		Source: canonical.Source{System: st.cfg.SystemName, ID: rp.recordReference, Code: rp.recordReference},
		Kind:   canonical.ProductGoods,
		Name:   localized(lang, name),
	}
	if rp.subtitle != "" {
		p.ShortDescription = localized(lang, rp.subtitle)
	}
	for _, t := range rp.descriptions {
		// 03 = description, 02 = short description (List 153).
		switch t.textType {
		case "02":
			if p.ShortDescription == nil {
				p.ShortDescription = localized(lang, t.text)
			}
		default:
			if p.Description == nil {
				p.Description = localized(lang, t.text)
			}
		}
	}

	custom := map[string]any{}
	if rp.form != "" {
		custom["onix.product_form"] = rp.form
	}
	if isbn10 != "" {
		custom["onix.isbn10"] = isbn10
	}
	if rp.imprint != "" {
		custom["onix.imprint"] = rp.imprint
	}
	if len(custom) > 0 {
		p.Custom = custom
	}

	if rp.publisher != "" {
		code := slug(rp.publisher)
		publisher := rp.publisher
		p.ManufacturerCode = &code
		def(st.seenBrands, code, func() canonical.Object {
			return &canonical.Manufacturer{Code: code, Source: st.source(publisher), Name: publisher}
		})
	}

	for _, sub := range rp.subjects {
		subject := sub
		code := subjectCode(&subject)
		if code == "" {
			continue
		}
		p.CategoryCodes = append(p.CategoryCodes, code)
		def(st.seenCategories, code, func() canonical.Object {
			name := subject.heading
			if name == "" {
				name = subject.code
			}
			return &canonical.Category{
				Code: code, Source: st.source(subject.code),
				Name: canonical.LocalizedString{lang: name},
			}
		})
	}
	if len(p.CategoryCodes) > 0 {
		main := p.CategoryCodes[0]
		p.MainCategoryCode = &main
	}

	// Contributors become parameters: author (A01), translator (B06)...
	for _, c := range rp.contributors {
		contributor := c
		code := contributorParam(contributor.role)
		p.Parameters = append(p.Parameters, canonical.ParameterValue{
			ParameterCode: code,
			Text:          canonical.LocalizedString{lang: contributor.name},
		})
		def(st.seenParams, code, func() canonical.Object {
			return &canonical.ParameterDefinition{
				Code: code, Source: st.source(contributor.role),
				Name: canonical.LocalizedString{"en": code},
				Type: canonical.ParamText,
			}
		})
	}

	for i, r := range rp.resources {
		if r.contentType != "01" { // 01 = front cover
			continue
		}
		v.Media = append(v.Media, canonical.Media{
			Type: canonical.MediaImage, URL: r.link, Position: i, Main: len(v.Media) == 0,
		})
	}

	// Single-variant product: media live on the product.
	p.Media, v.Media = v.Media, nil
	p.Variants = []canonical.Variant{v}
	return p, defs, nil
}

// availability condenses ONIX List 65 to the canonical statuses.
func availability(code string) canonical.AvailabilityStatus {
	switch code {
	case "":
		return canonical.AvailUnknown
	case "10", "11", "12": // not yet available
		return canonical.AvailPreorder
	case "20", "21", "22", "23":
		return canonical.AvailInStock
	case "30", "31", "32", "33", "34": // temporarily unavailable
		return canonical.AvailOnOrder
	default: // 40+ not available / no longer supplied
		return canonical.AvailOutOfStock
	}
}

// contributorParam maps ONIX contributor roles (List 17) to parameter codes.
func contributorParam(role string) string {
	switch role {
	case "A01", "":
		return "author"
	case "A12":
		return "illustrator"
	case "B06":
		return "translator"
	case "E07":
		return "narrator"
	default:
		return "contributor-" + strings.ToLower(role)
	}
}

func subjectCode(s *rawSubject) string {
	switch {
	case s.code != "" && s.scheme != "":
		return "subj-" + slug(s.scheme) + "-" + slug(s.code)
	case s.code != "":
		return "subj-" + slug(s.code)
	case s.heading != "":
		return "subj-" + slug(s.heading)
	default:
		return ""
	}
}

func slug(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	dash := true
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127:
			b.WriteRune(r)
			dash = false
		default:
			if !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func localized(lang, s string) canonical.LocalizedString {
	if s == "" {
		return nil
	}
	return canonical.LocalizedString{lang: s}
}
