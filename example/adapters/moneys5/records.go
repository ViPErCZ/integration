package moneys5

import (
	"context"
	"fmt"
	"iter"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
	"github.com/ViPErCZ/integration/example/internal/xmlstream"
)

// Records implements integration.Source.
func (s *Source) Records(ctx context.Context, run integration.RunInfo) iter.Seq2[canonical.Record, error] {
	return func(yield func(canonical.Record, error) bool) {
		var zero canonical.Record
		if run.Mode == integration.ModeDelta {
			yield(zero, integration.ErrUnsupportedMode)
			return
		}
		if err := ctx.Err(); err != nil {
			yield(zero, err)
			return
		}

		rc, err := s.open(ctx)
		if err != nil {
			yield(zero, fmt.Errorf("moneys5: open export: %w", err))
			return
		}
		defer rc.Close()

		r, err := xmlstream.MaybeDecompress(rc)
		if err != nil {
			yield(zero, fmt.Errorf("moneys5: decompress: %w", err))
			return
		}

		st := &stream{cfg: &s.cfg, run: run, yield: yield,
			seenPriceLists: map[string]struct{}{},
			seenWarehouses: map[string]struct{}{},
			seenCategories: map[string]struct{}{},
			seenBrands:     map[string]struct{}{},
			seenParams:     map[string]struct{}{},
			seenUnits:      map[string]struct{}{},
		}

		cur := xmlstream.New(r)
		var a rawArtikl
		for cur.Seek("Artikl") {
			if err := ctx.Err(); err != nil {
				yield(zero, err)
				return
			}
			offset := cur.InputOffset()
			if err := decodeArtikl(cur, &a); err != nil {
				yield(zero, fmt.Errorf("moneys5: parse at byte %d: %w", offset, err))
				return
			}
			if !st.artikl(&a, offset) {
				return
			}
		}
		if err := cur.Err(); err != nil {
			yield(zero, fmt.Errorf("moneys5: parse: %w", err))
		}
	}
}

type stream struct {
	cfg   *Config
	run   integration.RunInfo
	yield func(canonical.Record, error) bool

	seenPriceLists map[string]struct{}
	seenWarehouses map[string]struct{}
	seenCategories map[string]struct{}
	seenBrands     map[string]struct{}
	seenParams     map[string]struct{}
	seenUnits      map[string]struct{}
}

func (st *stream) src(code string) canonical.Source {
	return canonical.Source{System: st.cfg.SystemName, Code: code}
}

func (st *stream) emit(obj canonical.Object) bool {
	if !st.run.Includes(obj.ObjectKind()) {
		return true
	}
	return st.yield(canonical.Record{Object: obj}, nil)
}

func (st *stream) recordErr(id string, offset int64, err error) bool {
	return st.yield(canonical.Record{}, &integration.RecordError{
		Kind:   canonical.KindProduct,
		ID:     id,
		Source: fmt.Sprintf("%s@byte:%d", st.cfg.Location, offset),
		Err:    err,
	})
}

// artikl maps one decoded Artikl onto canonical entities and emits them,
// definitions first.
func (st *stream) artikl(a *rawArtikl, offset int64) bool {
	if a.kod == "" {
		return st.recordErr(a.id, offset, fmt.Errorf("Artikl has empty Kod"))
	}

	p, defs, err := st.build(a)
	if err != nil {
		return st.recordErr(a.kod, offset, err)
	}
	for _, d := range defs {
		if !st.emit(d) {
			return false
		}
	}
	return st.emit(p)
}

// build constructs the product and the not-yet-seen definition entities it
// references. It does not emit anything, so a mapping error skips the whole
// item without leaking half of its definitions.
func (st *stream) build(a *rawArtikl) (*canonical.Product, []canonical.Object, error) {
	var defs []canonical.Object
	lang := st.cfg.Language

	def := func(seen map[string]struct{}, key string, make func() canonical.Object) {
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		defs = append(defs, make())
	}

	v := canonical.Variant{
		Code:   a.kod,
		Source: canonical.Source{System: st.cfg.SystemName, ID: a.id, Code: a.kod},
		EANs:   append([]string(nil), a.eany...),
		Unit:   a.jednotka,
	}
	if a.jednotka != "" {
		def(st.seenUnits, a.jednotka, func() canonical.Object {
			return &canonical.Unit{Code: a.jednotka, Source: st.src(a.jednotka), Name: canonical.LocalizedString{lang: a.jednotka}}
		})
	}
	if a.plu != "" {
		plu := a.plu
		v.PLU = &plu
	}
	if a.katalog != "" {
		pn := a.katalog
		v.PartNumber = &pn
	}

	if a.sazbaDPH != "" {
		pct, err := parseDec(a.sazbaDPH)
		if err != nil {
			return nil, nil, fmt.Errorf("SazbaDPH: %w", err)
		}
		v.VAT = canonical.VATRate{Percent: &pct}
	}
	if a.hmotnost != "" {
		w, err := parseDec(a.hmotnost)
		if err != nil {
			return nil, nil, fmt.Errorf("Hmotnost: %w", err)
		}
		v.Weight = &w
	}
	if a.minObjem != "" {
		m, err := parseDec(a.minObjem)
		if err != nil {
			return nil, nil, fmt.Errorf("MinimalniMnozstvi: %w", err)
		}
		v.MinOrderQuantity = &m
	}
	if a.nakupCena != "" {
		amount, err := parseDec(a.nakupCena)
		if err != nil {
			return nil, nil, fmt.Errorf("NakupniCena: %w", err)
		}
		v.PurchasePrice = &canonical.Money{Amount: amount, Currency: st.cfg.Currency}
	}

	for _, b := range a.baleni {
		coef, err := parseDec(b.pomer)
		if err != nil {
			return nil, nil, fmt.Errorf("Baleni %s Pomer: %w", b.jednotka, err)
		}
		au := canonical.AlternativeUnit{Unit: b.jednotka, Coefficient: coef}
		if b.ean != "" {
			au.EANs = []string{b.ean}
		}
		v.AlternativeUnits = append(v.AlternativeUnits, au)
		def(st.seenUnits, b.jednotka, func() canonical.Object {
			return &canonical.Unit{Code: b.jednotka, Source: st.src(b.jednotka), Name: canonical.LocalizedString{lang: b.jednotka}}
		})
	}

	for _, c := range a.ceny {
		hladina := c.hladina
		if hladina == "" {
			hladina = "default"
		}
		amount, err := parseDec(c.castka)
		if err != nil {
			return nil, nil, fmt.Errorf("Cena %s Castka: %w", hladina, err)
		}
		price := canonical.Price{PriceListCode: hladina, Amount: amount}
		if c.mnozstviOd != "" {
			mq, err := parseDec(c.mnozstviOd)
			if err != nil {
				return nil, nil, fmt.Errorf("Cena %s MnozstviOd: %w", hladina, err)
			}
			price.MinQuantity = &mq
		}
		if c.platiOd != "" {
			t, err := parseDate(c.platiOd)
			if err != nil {
				return nil, nil, fmt.Errorf("Cena %s PlatiOd: %w", hladina, err)
			}
			price.ValidFrom = &t
		}
		if c.platiDo != "" {
			t, err := parseDate(c.platiDo)
			if err != nil {
				return nil, nil, fmt.Errorf("Cena %s PlatiDo: %w", hladina, err)
			}
			price.ValidTo = &t
		}
		v.Prices = append(v.Prices, price)

		currency := c.mena
		if currency == "" {
			currency = st.cfg.Currency
		}
		includesVAT := c.vcetneDPH == "true" || c.vcetneDPH == "1"
		def(st.seenPriceLists, hladina, func() canonical.Object {
			return &canonical.PriceList{
				Code: hladina, Source: st.src(hladina),
				Name:        canonical.LocalizedString{lang: hladina},
				Currency:    currency,
				IncludesVAT: includesVAT,
			}
		})
	}

	for _, z := range a.zasoby {
		if z.sklad == "" {
			continue
		}
		stock := canonical.Stock{WarehouseCode: z.sklad}
		var err error
		if stock.Quantity, err = parseDecP(z.mnozstvi); err != nil {
			return nil, nil, fmt.Errorf("Zasoba %s Mnozstvi: %w", z.sklad, err)
		}
		if stock.Reserved, err = parseDecP(z.rezervovano); err != nil {
			return nil, nil, fmt.Errorf("Zasoba %s Rezervovano: %w", z.sklad, err)
		}
		if stock.Ordered, err = parseDecP(z.objednano); err != nil {
			return nil, nil, fmt.Errorf("Zasoba %s Objednano: %w", z.sklad, err)
		}
		if stock.MinLimit, err = parseDecP(z.minLimit); err != nil {
			return nil, nil, fmt.Errorf("Zasoba %s MinimalniLimit: %w", z.sklad, err)
		}
		if stock.Quantity != nil {
			if stock.Quantity.IsPositive() {
				stock.Availability = canonical.AvailInStock
			} else {
				stock.Availability = canonical.AvailOutOfStock
			}
		}
		v.Stock = append(v.Stock, stock)
		def(st.seenWarehouses, z.sklad, func() canonical.Object {
			return &canonical.Warehouse{Code: z.sklad, Source: st.src(z.sklad), Name: canonical.LocalizedString{lang: z.sklad}}
		})
	}

	for _, pol := range a.slozeni {
		q, err := parseDec(pol.mnozstvi)
		if err != nil {
			return nil, nil, fmt.Errorf("Slozeni %s Mnozstvi: %w", pol.kod, err)
		}
		v.Components = append(v.Components, canonical.KitComponent{VariantCode: pol.kod, Quantity: q})
	}

	for i, img := range a.obrazky {
		v.Media = append(v.Media, canonical.Media{
			Type: canonical.MediaImage, URL: img, Position: i, Main: i == 0,
		})
	}

	p := &canonical.Product{
		Code:        a.kod,
		Source:      canonical.Source{System: st.cfg.SystemName, ID: a.id, Code: a.kod},
		Kind:        productKind(a.typ),
		Name:        localized(lang, a.nazev),
		Description: localized(lang, a.popis),
		Variants:    []canonical.Variant{},
	}
	if a.poznamka != "" {
		p.ShortDescription = localized(lang, a.poznamka)
	}
	if p.Kind == "" && a.typ != "" {
		p.Custom = map[string]any{"moneys5.typ_artiklu": a.typ}
		p.Kind = canonical.ProductGoods
	}

	if a.vyrobce != "" {
		code := slug(a.vyrobce)
		name := a.vyrobce
		p.ManufacturerCode = &code
		def(st.seenBrands, code, func() canonical.Object {
			return &canonical.Manufacturer{Code: code, Source: st.src(name), Name: name}
		})
	}

	for _, sk := range a.skupiny {
		skupina := sk
		p.CategoryCodes = append(p.CategoryCodes, skupina.kod)
		def(st.seenCategories, skupina.kod, func() canonical.Object {
			cat := &canonical.Category{
				Code: skupina.kod, Source: st.src(skupina.kod),
				Name: localized(lang, skupina.nazev),
			}
			if cat.Name == nil {
				cat.Name = canonical.LocalizedString{lang: skupina.kod}
			}
			if skupina.parent != "" {
				par := skupina.parent
				cat.ParentCode = &par
			}
			return cat
		})
	}
	if len(p.CategoryCodes) > 0 {
		main := p.CategoryCodes[0]
		p.MainCategoryCode = &main
	}

	// Parameters: one Artikl = one variant, so parameters belong to the
	// product (the marketing level).
	for _, par := range a.parametry {
		parametr := par
		code := slug(parametr.nazev)
		if code == "" {
			continue
		}
		p.Parameters = append(p.Parameters, canonical.ParameterValue{
			ParameterCode: code,
			Text:          localized(lang, parametr.hodnota),
		})
		def(st.seenParams, code, func() canonical.Object {
			return &canonical.ParameterDefinition{
				Code: code, Source: st.src(parametr.nazev),
				Name: localized(lang, parametr.nazev), Type: canonical.ParamText,
			}
		})
	}

	p.Variants = append(p.Variants, v)
	return p, defs, nil
}

func productKind(typ string) canonical.ProductKind {
	switch strings.ToLower(typ) {
	case "", "zbozi", "zboží":
		return canonical.ProductGoods
	case "sluzba", "služba":
		return canonical.ProductService
	case "sada", "komplet", "souprava":
		return canonical.ProductSet
	default:
		return ""
	}
}

func parseDec(s string) (decimal.Decimal, error) {
	return decimal.NewFromString(normalizeNumber(s))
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

func parseDate(s string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}

func normalizeNumber(s string) string {
	s = strings.TrimSpace(s)
	if !strings.ContainsAny(s, ", ") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case ' ', '\u00a0': // space and NBSP (thousands separators)
		case ',':
			b.WriteByte('.')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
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
