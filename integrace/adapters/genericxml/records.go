package genericxml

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
			yield(zero, fmt.Errorf("genericxml: open feed: %w", err))
			return
		}
		defer rc.Close()

		r, err := xmlstream.MaybeDecompress(rc)
		if err != nil {
			yield(zero, fmt.Errorf("genericxml: decompress: %w", err))
			return
		}

		st := &stream{cfg: &s.cfg, run: run, yield: yield,
			seenCategories: map[string]struct{}{},
			seenBrands:     map[string]struct{}{},
			seenParams:     map[string]struct{}{},
			vatCache:       map[string]decimal.Decimal{},
		}
		if !st.prelude() {
			return
		}

		cur := xmlstream.New(r)
		roles := buildRoles(&s.cfg.Fields)
		var it rawItem
		for cur.Seek(s.cfg.ItemElement) {
			if err := ctx.Err(); err != nil {
				yield(zero, err)
				return
			}
			offset := cur.InputOffset()
			if err := decodeItem(cur, roles, &s.cfg.Fields, &it); err != nil {
				yield(zero, fmt.Errorf("genericxml: parse at byte %d: %w", offset, err))
				return
			}
			if !st.item(&it, offset) {
				return
			}
		}
		if err := cur.Err(); err != nil {
			yield(zero, fmt.Errorf("genericxml: parse: %w", err))
			return
		}
		st.flushPending()
	}
}

// stream carries the per-run state: dedup sets for synthesised definition
// entities and the pending variant group.
type stream struct {
	cfg   *Config
	run   integrace.RunInfo
	yield func(canonical.Record, error) bool

	seenCategories map[string]struct{}
	seenBrands     map[string]struct{}
	seenParams     map[string]struct{}
	// vatCache avoids re-parsing the handful of VAT strings repeated on
	// every item of large feeds. decimal.Decimal is immutable by API, so
	// sharing the parsed value between records is safe.
	vatCache map[string]decimal.Decimal

	pendingGroup string
	pending      *canonical.Product
}

func (st *stream) src(code string) canonical.Source {
	return canonical.Source{System: st.cfg.SystemName, Code: code}
}

// emit yields a record if its kind is requested by the run.
func (st *stream) emit(obj canonical.Object) bool {
	if !st.run.Includes(obj.ObjectKind()) {
		return true
	}
	return st.yield(canonical.Record{Object: obj}, nil)
}

func (st *stream) recordErr(id string, offset int64, err error) bool {
	return st.yield(canonical.Record{}, &integrace.RecordError{
		Kind:   canonical.KindProduct,
		ID:     id,
		Source: fmt.Sprintf("%s@byte:%d", st.cfg.Location, offset),
		Err:    err,
	})
}

// prelude emits the synthetic price list and warehouse definitions.
func (st *stream) prelude() bool {
	lang := st.cfg.Language
	if !st.emit(&canonical.PriceList{
		Code:        st.cfg.PriceListCode,
		Source:      st.src(st.cfg.PriceListCode),
		Name:        canonical.LocalizedString{lang: "Feed price"},
		Currency:    st.cfg.Currency,
		IncludesVAT: *st.cfg.PriceIncludesVAT,
	}) {
		return false
	}
	return st.emit(&canonical.Warehouse{
		Code:   st.cfg.WarehouseCode,
		Source: st.src(st.cfg.WarehouseCode),
		Name:   canonical.LocalizedString{lang: "Feed availability"},
	})
}

// item processes one decoded feed item: synthesises referenced definition
// entities, builds the variant and flushes finished products.
func (st *stream) item(it *rawItem, offset int64) bool {
	if it.code == "" {
		return st.recordErr("", offset, fmt.Errorf("item has empty %s", st.cfg.Fields.Code))
	}

	// Definition entities first, so they always precede the product.
	var categoryCodes []string
	for _, text := range it.categoryText {
		code, ok := st.emitCategoryPath(text)
		if !ok {
			return false
		}
		if code != "" {
			categoryCodes = append(categoryCodes, code)
		}
	}
	var manufacturerCode *string
	if it.manufacturer != "" {
		code := slug(it.manufacturer)
		if _, seen := st.seenBrands[code]; !seen {
			st.seenBrands[code] = struct{}{}
			if !st.emit(&canonical.Manufacturer{
				Code:   code,
				Source: st.src(it.manufacturer),
				Name:   it.manufacturer,
			}) {
				return false
			}
		}
		manufacturerCode = &code
	}
	params, ok := st.emitParamDefs(it)
	if !ok {
		return false
	}

	variant, verr := st.buildVariant(it, params)
	if verr != nil {
		return st.recordErr(it.code, offset, verr)
	}

	// Grouping: adjacent items with the same group id merge into one product.
	if it.group != "" && st.pending != nil && st.pendingGroup == it.group {
		st.pending.Variants = append(st.pending.Variants, variant)
		return true
	}
	if !st.flushPending() {
		return false
	}

	p := &canonical.Product{
		Code:             productCode(it),
		Source:           st.src(it.code),
		Name:             localized(st.cfg.Language, it.name),
		Description:      localized(st.cfg.Language, it.desc),
		ManufacturerCode: manufacturerCode,
		CategoryCodes:    categoryCodes,
		Variants:         []canonical.Variant{variant},
	}
	if len(categoryCodes) > 0 {
		main := categoryCodes[0]
		p.MainCategoryCode = &main
	}
	if it.url != "" {
		u := it.url
		p.URL = &u
	}

	if it.group == "" {
		st.pending, st.pendingGroup = p, ""
		return st.flushPending() // no grouping → flush immediately
	}
	st.pending, st.pendingGroup = p, it.group
	return true
}

func productCode(it *rawItem) string {
	if it.group != "" {
		return it.group
	}
	return it.code
}

// flushPending emits the buffered product. Single-variant products get the
// variant's parameters and media promoted to product level — that is where
// consumers expect them for simple products.
func (st *stream) flushPending() bool {
	p := st.pending
	if p == nil {
		return true
	}
	st.pending, st.pendingGroup = nil, ""

	if len(p.Variants) == 1 {
		v := &p.Variants[0]
		p.Parameters, v.Parameters = v.Parameters, nil
		p.Media, v.Media = v.Media, nil
		v.Name = nil // identical to product name
	}
	return st.emit(p)
}

// emitCategoryPath synthesises Category entities for every unseen segment
// of a textual path and returns the leaf category code.
func (st *stream) emitCategoryPath(text string) (string, bool) {
	segments := splitCategoryPath(text)
	if len(segments) == 0 {
		return "", true
	}
	var parent string
	for _, seg := range segments {
		code := slug(seg)
		if parent != "" {
			code = parent + "/" + code
		}
		if _, seen := st.seenCategories[code]; !seen {
			st.seenCategories[code] = struct{}{}
			cat := &canonical.Category{
				Code:   code,
				Source: st.src(code),
				Name:   localized(st.cfg.Language, seg),
			}
			if parent != "" {
				par := parent
				cat.ParentCode = &par
			}
			if !st.emit(cat) {
				return "", false
			}
		}
		parent = code
	}
	return parent, true
}

// emitParamDefs synthesises text ParameterDefinitions for unseen parameter
// names and returns the canonical parameter values for the item.
func (st *stream) emitParamDefs(it *rawItem) ([]canonical.ParameterValue, bool) {
	if len(it.params) == 0 {
		return nil, true
	}
	values := make([]canonical.ParameterValue, 0, len(it.params))
	for _, rp := range it.params {
		code := slug(rp.name)
		if code == "" {
			continue
		}
		if _, seen := st.seenParams[code]; !seen {
			st.seenParams[code] = struct{}{}
			if !st.emit(&canonical.ParameterDefinition{
				Code:   code,
				Source: st.src(rp.name),
				Name:   localized(st.cfg.Language, rp.name),
				Type:   canonical.ParamText,
			}) {
				return nil, false
			}
		}
		values = append(values, canonical.ParameterValue{
			ParameterCode: code,
			Text:          localized(st.cfg.Language, rp.value),
		})
	}
	return values, true
}

func (st *stream) buildVariant(it *rawItem, params []canonical.ParameterValue) (canonical.Variant, error) {
	v := canonical.Variant{
		Code:       it.code,
		Source:     st.src(it.code),
		Name:       localized(st.cfg.Language, it.name),
		Parameters: params,
	}
	if it.ean != "" {
		v.EANs = []string{it.ean}
	}
	if it.partNumber != "" {
		pn := it.partNumber
		v.PartNumber = &pn
	}

	if it.price != "" {
		amount, err := decimal.NewFromString(normalizeNumber(it.price))
		if err != nil {
			return v, fmt.Errorf("unparsable price %q: %w", it.price, err)
		}
		v.Prices = []canonical.Price{{PriceListCode: st.cfg.PriceListCode, Amount: amount}}
	}
	if it.vat != "" {
		pct, ok := st.vatCache[it.vat]
		if !ok {
			var err error
			pct, err = decimal.NewFromString(normalizeNumber(it.vat))
			if err != nil {
				return v, fmt.Errorf("unparsable VAT %q: %w", it.vat, err)
			}
			st.vatCache[it.vat] = pct
		}
		v.VAT = canonical.VATRate{Percent: &pct}
	}

	// Delivery field: "0" = in stock, a positive number = days until
	// dispatch. Dates and other formats are kept verbatim in Custom.
	if it.deliveryDays != "" {
		s := canonical.Stock{WarehouseCode: st.cfg.WarehouseCode}
		if days, err := strconv.Atoi(strings.TrimSpace(it.deliveryDays)); err == nil && days >= 0 {
			if days == 0 {
				s.Availability = canonical.AvailInStock
			} else {
				s.Availability = canonical.AvailOnOrder
				d := days
				s.LeadTimeDays = &d
			}
		} else {
			s.Availability = canonical.AvailOnOrder
			v.Custom = map[string]any{"genericxml.delivery_date": it.deliveryDays}
		}
		v.Stock = []canonical.Stock{s}
	}

	if it.image != "" {
		v.Media = append(v.Media, canonical.Media{Type: canonical.MediaImage, URL: it.image, Main: true})
	}
	for i, alt := range it.imageAlts {
		v.Media = append(v.Media, canonical.Media{Type: canonical.MediaImage, URL: alt, Position: i + 1})
	}
	return v, nil
}

func localized(lang, s string) canonical.LocalizedString {
	if s == "" {
		return nil
	}
	return canonical.LocalizedString{lang: s}
}
