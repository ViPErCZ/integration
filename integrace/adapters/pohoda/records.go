package pohoda

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"iter"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"

	"integrace.local"
	"integrace.local/canonical"
	"integrace.local/internal/xmlstream"
)

// Records implements integrace.Source. In mServer mode it issues the
// category request first, then streams the stock response; in file mode it
// makes one pass over the export, handling category trees and stock cards
// in document order.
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

		st := &stream{src: s, run: run, yield: yield,
			seenPriceLists: map[string]struct{}{},
			seenWarehouses: map[string]struct{}{},
			seenBrands:     map[string]struct{}{},
			seenParams:     map[string]struct{}{},
			seenUnits:      map[string]struct{}{},
		}

		// Categories first (separate mServer request; nil in file mode).
		catRC, err := s.openCategories(ctx)
		if err != nil {
			yield(zero, fmt.Errorf("pohoda: categories: %w", err))
			return
		}
		if catRC != nil {
			ok := func() bool {
				defer catRC.Close()
				return st.scan(ctx, catRC, true, false)
			}()
			if !ok {
				return
			}
		}

		stockRC, err := s.openStock(ctx)
		if err != nil {
			yield(zero, fmt.Errorf("pohoda: stock: %w", err))
			return
		}
		defer stockRC.Close()
		// File mode parses categories and stock from the same document.
		st.scan(ctx, stockRC, s.cfg.Location != "", true)
	}
}

type stream struct {
	src   *Source
	run   integrace.RunInfo
	yield func(canonical.Record, error) bool

	seenPriceLists map[string]struct{}
	seenWarehouses map[string]struct{}
	seenBrands     map[string]struct{}
	seenParams     map[string]struct{}
	seenUnits      map[string]struct{}

	pending *canonical.Product // adjacent same-code cards merge here
}

// scan walks one XML document and processes category trees and/or stock
// cards. Returns false when the consumer stopped the iteration.
func (st *stream) scan(ctx context.Context, rc io.Reader, wantCategories, wantStock bool) bool {
	var zero canonical.Record
	cur := xmlstream.New(rc)
	cur.Decoder().CharsetReader = charsetReader

	var names []string
	if wantCategories {
		names = append(names, "categoryDetail")
	}
	if wantStock {
		names = append(names, "stock")
	}

	var rs rawStock
	for {
		se, ok := cur.SeekAny(names...)
		if !ok {
			break
		}
		if err := ctx.Err(); err != nil {
			st.yield(zero, err)
			return false
		}
		switch se.Name.Local {
		case "categoryDetail":
			if !st.categoryTree(cur) {
				return false
			}
		case "stock":
			offset := cur.InputOffset()
			if err := decodeStock(cur, &rs); err != nil {
				st.yield(zero, fmt.Errorf("pohoda: parse at byte %d: %w", offset, err))
				return false
			}
			if !st.stock(&rs, offset) {
				return false
			}
		}
	}
	if err := cur.Err(); err != nil {
		st.yield(zero, fmt.Errorf("pohoda: parse: %w", err))
		return false
	}
	return st.flushPending()
}

func (st *stream) source(code string) canonical.Source {
	return canonical.Source{System: st.src.cfg.SystemName, Code: code}
}

func (st *stream) emit(obj canonical.Object) bool {
	if !st.run.Includes(obj.ObjectKind()) {
		return true
	}
	return st.yield(canonical.Record{Object: obj}, nil)
}

func (st *stream) recordErr(id string, offset int64, err error) bool {
	locator := st.src.cfg.Location
	if locator == "" {
		locator = "mserver:listStock"
	}
	return st.yield(canonical.Record{}, &integrace.RecordError{
		Kind:   canonical.KindProduct,
		ID:     id,
		Source: fmt.Sprintf("%s@byte:%d", locator, offset),
		Err:    err,
	})
}

// categoryTree decodes one categoryDetail element and emits the tree,
// parents before children. Category codes are "cat-<id>" — the same form
// stock cards reference via idCategory.
func (st *stream) categoryTree(cur *xmlstream.Cursor) bool {
	var roots []rawCategory
	err := cur.EachChild(func(n string, _ xml.StartElement) error {
		if n != "category" {
			return cur.Skip()
		}
		c, err := decodeCategory(cur)
		if err != nil {
			return err
		}
		roots = append(roots, c)
		return nil
	})
	if err != nil {
		st.yield(canonical.Record{}, fmt.Errorf("pohoda: category tree: %w", err))
		return false
	}

	lang := st.src.cfg.Language
	var emit func(c *rawCategory, parent string) bool
	emit = func(c *rawCategory, parent string) bool {
		code := "cat-" + c.id
		if c.id == "" {
			code = slug(c.name)
		}
		if code == "" || code == "cat-" {
			return true
		}
		cat := &canonical.Category{
			Code:   code,
			Source: canonical.Source{System: st.src.cfg.SystemName, ID: c.id, Code: c.name},
			Name:   localized(lang, c.name),
		}
		if cat.Name == nil {
			cat.Name = canonical.LocalizedString{lang: code}
		}
		if c.description != "" {
			cat.Description = localized(lang, c.description)
		}
		if parent != "" {
			par := parent
			cat.ParentCode = &par
		}
		if c.sequence != "" {
			if pos, err := strconv.Atoi(c.sequence); err == nil {
				cat.Position = &pos
			}
		}
		if !st.emit(cat) {
			return false
		}
		for i := range c.children {
			if !emit(&c.children[i], code) {
				return false
			}
		}
		return true
	}
	for i := range roots {
		if !emit(&roots[i], "") {
			return false
		}
	}
	return true
}

func (st *stream) stock(r *rawStock, offset int64) bool {
	if r.code == "" {
		return st.recordErr(r.id, offset, fmt.Errorf("stock card has empty code"))
	}

	// Adjacent cards with the same code are the same item in another
	// warehouse: merge the stock rows, keep the first card's master data.
	if st.pending != nil && st.pending.Code == r.code {
		stockRow, defs, err := st.buildStockRow(r)
		if err != nil {
			return st.recordErr(r.code, offset, err)
		}
		for _, d := range defs {
			if !st.emit(d) {
				return false
			}
		}
		if stockRow != nil {
			v := &st.pending.Variants[0]
			v.Stock = append(v.Stock, *stockRow)
		}
		return true
	}
	if !st.flushPending() {
		return false
	}

	p, defs, err := st.build(r)
	if err != nil {
		return st.recordErr(r.code, offset, err)
	}
	for _, d := range defs {
		if !st.emit(d) {
			return false
		}
	}
	st.pending = p
	return true
}

func (st *stream) flushPending() bool {
	if st.pending == nil {
		return true
	}
	p := st.pending
	st.pending = nil
	return st.emit(p)
}

// build maps one stock card to a product with one variant, returning the
// not-yet-seen definition entities it references.
func (st *stream) build(r *rawStock) (*canonical.Product, []canonical.Object, error) {
	cfg := &st.src.cfg
	lang := cfg.Language
	var defs []canonical.Object

	def := func(seen map[string]struct{}, key string, make func() canonical.Object) {
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		defs = append(defs, make())
	}

	v := canonical.Variant{
		Code:   r.code,
		Source: canonical.Source{System: cfg.SystemName, ID: r.id, Code: r.code},
		Unit:   r.unit,
		VAT:    st.src.vatRate(r.sellingRateVAT),
	}
	if r.unit != "" {
		def(st.seenUnits, r.unit, func() canonical.Object {
			return &canonical.Unit{Code: r.unit, Source: st.source(r.unit), Name: canonical.LocalizedString{lang: r.unit}}
		})
	}
	if r.ean != "" {
		v.EANs = []string{r.ean}
	}
	if r.plu != "" {
		plu := r.plu
		v.PLU = &plu
	}
	if r.mass != "" {
		w, err := parseDec(r.mass)
		if err != nil {
			return nil, nil, fmt.Errorf("mass: %w", err)
		}
		v.Weight = &w
	}

	// Base selling price → "default" price list.
	if r.sellingPrice != "" {
		amount, err := parseDec(r.sellingPrice)
		if err != nil {
			return nil, nil, fmt.Errorf("sellingPrice: %w", err)
		}
		v.Prices = append(v.Prices, canonical.Price{PriceListCode: "default", Amount: amount})
		def(st.seenPriceLists, "default", func() canonical.Object {
			return &canonical.PriceList{
				Code: "default", Source: st.source("default"),
				Name:        canonical.LocalizedString{lang: "Prodejní cena"},
				Currency:    cfg.Currency,
				IncludesVAT: *cfg.PriceIncludesVAT,
			}
		})
	}
	// Price levels (prodejní ceny / cenové skupiny).
	for _, pl := range r.priceItems {
		code := slug(pl.ids)
		if code == "" {
			continue
		}
		amount, err := parseDec(pl.price)
		if err != nil {
			return nil, nil, fmt.Errorf("stockPrice %s: %w", pl.ids, err)
		}
		v.Prices = append(v.Prices, canonical.Price{PriceListCode: code, Amount: amount})
		level := pl.ids
		def(st.seenPriceLists, code, func() canonical.Object {
			return &canonical.PriceList{
				Code: code, Source: st.source(level),
				Name:        canonical.LocalizedString{lang: level},
				Currency:    cfg.Currency,
				IncludesVAT: *cfg.PriceIncludesVAT,
			}
		})
	}
	if r.purchasingPrice != "" {
		amount, err := parseDec(r.purchasingPrice)
		if err != nil {
			return nil, nil, fmt.Errorf("purchasingPrice: %w", err)
		}
		v.PurchasePrice = &canonical.Money{Amount: amount, Currency: cfg.Currency}
	}

	stockRow, stockDefs, err := st.buildStockRow(r)
	if err != nil {
		return nil, nil, err
	}
	defs = append(defs, stockDefs...)
	if stockRow != nil {
		v.Stock = append(v.Stock, *stockRow)
	}

	for _, c := range r.components {
		q := decimal.NewFromInt(1)
		if c.count != "" {
			var err error
			if q, err = parseDec(c.count); err != nil {
				return nil, nil, fmt.Errorf("stockItem %s count: %w", c.code, err)
			}
		}
		v.Components = append(v.Components, canonical.KitComponent{VariantCode: c.code, Quantity: q})
	}

	for i, pic := range r.pictures {
		url := pic.filepath
		if cfg.PictureBaseURL != "" {
			url = strings.TrimRight(cfg.PictureBaseURL, "/") + "/" + pic.filepath
		}
		v.Media = append(v.Media, canonical.Media{
			Type: canonical.MediaImage, URL: url, Position: i, Main: pic.isDefault || i == 0,
		})
	}
	// Guard against several default pictures: keep the first Main only.
	mainSeen := false
	for i := range v.Media {
		if v.Media[i].Main {
			if mainSeen {
				v.Media[i].Main = false
			}
			mainSeen = true
		}
	}

	name := r.name
	if r.nameComplement != "" {
		name = strings.TrimSpace(name + " " + r.nameComplement)
	}
	p := &canonical.Product{
		Code:        r.code,
		Source:      canonical.Source{System: cfg.SystemName, ID: r.id, Code: r.code},
		Kind:        productKind(r.stockType),
		Name:        localized(lang, name),
		Description: localized(lang, r.description),
	}
	if r.description2 != "" {
		p.Custom = map[string]any{"pohoda.description2": r.description2}
	}
	if p.Kind == "" {
		if r.stockType != "" {
			if p.Custom == nil {
				p.Custom = map[string]any{}
			}
			p.Custom["pohoda.stock_type"] = r.stockType
		}
		p.Kind = canonical.ProductGoods
	}

	if r.producer != "" {
		code := slug(r.producer)
		producer := r.producer
		p.ManufacturerCode = &code
		def(st.seenBrands, code, func() canonical.Object {
			return &canonical.Manufacturer{Code: code, Source: st.source(producer), Name: producer}
		})
	}

	for _, id := range r.categories {
		p.CategoryCodes = append(p.CategoryCodes, "cat-"+id)
	}
	if len(p.CategoryCodes) > 0 {
		main := p.CategoryCodes[0]
		p.MainCategoryCode = &main
	}

	for _, ip := range r.intParams {
		param := ip
		code := param.id
		if code == "" {
			code = slug(param.name)
		} else {
			code = "param-" + code
		}
		if code == "" {
			continue
		}
		pv, ptype, err := paramValue(code, &param, lang)
		if err != nil {
			return nil, nil, err
		}
		p.Parameters = append(p.Parameters, pv)
		def(st.seenParams, code, func() canonical.Object {
			return &canonical.ParameterDefinition{
				Code: code, Source: st.source(param.name),
				Name: localized(lang, param.name), Type: ptype,
			}
		})
	}

	p.Variants = []canonical.Variant{v}
	return p, defs, nil
}

// buildStockRow maps the warehouse figures of one card. Returns nil when
// the card carries no warehouse information at all.
func (st *stream) buildStockRow(r *rawStock) (*canonical.Stock, []canonical.Object, error) {
	if r.storage == "" && r.count == "" {
		return nil, nil, nil
	}
	cfg := &st.src.cfg
	warehouse := slug(r.storage)
	if warehouse == "" {
		warehouse = "default"
	}

	row := canonical.Stock{WarehouseCode: warehouse}
	var err error
	if row.Quantity, err = parseDecP(r.count); err != nil {
		return nil, nil, fmt.Errorf("count: %w", err)
	}
	if row.Reserved, err = parseDecP(r.reservation); err != nil {
		return nil, nil, fmt.Errorf("reservation: %w", err)
	}
	// countIssuedOrders = vydané objednávky (incoming from suppliers).
	if row.Ordered, err = parseDecP(r.ordersIssued); err != nil {
		return nil, nil, fmt.Errorf("countIssuedOrders: %w", err)
	}
	if row.MinLimit, err = parseDecP(r.limitMin); err != nil {
		return nil, nil, fmt.Errorf("limitMin: %w", err)
	}
	if row.MaxLimit, err = parseDecP(r.limitMax); err != nil {
		return nil, nil, fmt.Errorf("limitMax: %w", err)
	}
	if row.Quantity != nil {
		if row.Quantity.IsPositive() {
			row.Availability = canonical.AvailInStock
		} else {
			row.Availability = canonical.AvailOutOfStock
		}
	}

	var defs []canonical.Object
	if _, seen := st.seenWarehouses[warehouse]; !seen {
		st.seenWarehouses[warehouse] = struct{}{}
		name := r.storage
		if name == "" {
			name = "default"
		}
		defs = append(defs, &canonical.Warehouse{
			Code: warehouse, Source: st.source(name),
			Name: canonical.LocalizedString{cfg.Language: name},
		})
	}
	return &row, defs, nil
}

func paramValue(code string, ip *rawIntParam, lang string) (canonical.ParameterValue, canonical.ParameterType, error) {
	pv := canonical.ParameterValue{ParameterCode: code}
	switch strings.ToLower(ip.typ) {
	case "number", "currency":
		d, err := parseDec(ip.value)
		if err != nil {
			return pv, "", fmt.Errorf("intParameter %s: unparsable number %q", ip.name, ip.value)
		}
		pv.Number = &d
		return pv, canonical.ParamNumber, nil
	case "boolean":
		b := ip.value == "true" || ip.value == "1"
		pv.Bool = &b
		return pv, canonical.ParamBool, nil
	default: // text, list, datetime, unknown → text
		pv.Text = localized(lang, ip.value)
		if pv.Text == nil {
			pv.Text = canonical.LocalizedString{lang: ""}
		}
		return pv, canonical.ParamText, nil
	}
}

func productKind(stockType string) canonical.ProductKind {
	switch strings.ToLower(stockType) {
	case "", "goods", "material", "product", "semiproduct":
		return canonical.ProductGoods
	case "service":
		return canonical.ProductService
	case "set", "komplet", "souprava":
		return canonical.ProductSet
	case "text":
		return canonical.ProductVirtual
	default:
		return ""
	}
}

func parseDec(s string) (decimal.Decimal, error) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ",", ".")
	return decimal.NewFromString(s)
}

func parseDecP(s string) (*decimal.Decimal, error) {
	if s == "" {
		return nil, nil
	}
	d, err := parseDec(s)
	if err != nil {
		return nil, err
	}
	return &d, nil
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
