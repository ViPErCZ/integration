package moneys5

import (
	"encoding/xml"

	"github.com/ViPErCZ/integration/example/internal/xmlstream"
)

// rawArtikl is the scratch decoding target for one <Artikl>, reused between
// items. Builders must copy everything out before the next decode.
type rawArtikl struct {
	id, kod   string
	nazev     string
	popis     string
	poznamka  string
	typ       string // zbozi | sluzba | sada | ...
	vyrobce   string
	jednotka  string
	sazbaDPH  string
	hmotnost  string
	eany      []string
	baleni    []rawBaleni
	ceny      []rawCena
	nakupCena string
	zasoby    []rawZasoba
	skupiny   []rawSkupina
	parametry []rawParametr
	obrazky   []string
	slozeni   []rawPolozka
	plu       string
	katalog   string // katalogové číslo výrobce
	minObjem  string // minimální objednací množství
}

type rawBaleni struct {
	jednotka string
	pomer    string
	ean      string
}

type rawCena struct {
	hladina    string
	castka     string
	mena       string
	vcetneDPH  string
	mnozstviOd string
	platiOd    string
	platiDo    string
}

type rawZasoba struct {
	sklad       string
	mnozstvi    string
	rezervovano string
	objednano   string
	minLimit    string
}

type rawSkupina struct {
	kod, nazev, parent string
}

type rawParametr struct {
	nazev, hodnota string
}

type rawPolozka struct {
	kod, mnozstvi string
}

func (a *rawArtikl) reset() {
	*a = rawArtikl{
		eany:      a.eany[:0],
		baleni:    a.baleni[:0],
		ceny:      a.ceny[:0],
		zasoby:    a.zasoby[:0],
		skupiny:   a.skupiny[:0],
		parametry: a.parametry[:0],
		obrazky:   a.obrazky[:0],
		slozeni:   a.slozeni[:0],
	}
}

// decodeArtikl consumes one <Artikl> element. The cursor must be positioned
// just past the start tag. Element names: see the package doc warning —
// verify against a real S5 export.
func decodeArtikl(cur *xmlstream.Cursor, a *rawArtikl) error {
	a.reset()
	text := func(dst *string) error {
		s, err := cur.Text()
		*dst = s
		return err
	}
	return cur.EachChild(func(name string, _ xml.StartElement) error {
		switch name {
		case "ID":
			return text(&a.id)
		case "Kod":
			return text(&a.kod)
		case "Nazev":
			return text(&a.nazev)
		case "Popis":
			return text(&a.popis)
		case "Poznamka":
			return text(&a.poznamka)
		case "TypArtiklu":
			return text(&a.typ)
		case "Vyrobce":
			return text(&a.vyrobce)
		case "HlavniJednotka":
			return text(&a.jednotka)
		case "SazbaDPH":
			return text(&a.sazbaDPH)
		case "Hmotnost":
			return text(&a.hmotnost)
		case "PLU":
			return text(&a.plu)
		case "KatalogoveCislo":
			return text(&a.katalog)
		case "MinimalniMnozstvi":
			return text(&a.minObjem)
		case "NakupniCena":
			return text(&a.nakupCena)
		case "CarovyKod":
			s, err := cur.Text()
			if s != "" {
				a.eany = append(a.eany, s)
			}
			return err
		case "Obrazky":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "Obrazek" {
					return cur.Skip()
				}
				s, err := cur.Text()
				if s != "" {
					a.obrazky = append(a.obrazky, s)
				}
				return err
			})
		case "Baleni":
			var b rawBaleni
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "Jednotka":
					return text(&b.jednotka)
				case "Pomer":
					return text(&b.pomer)
				case "CarovyKod":
					return text(&b.ean)
				default:
					return cur.Skip()
				}
			})
			if err == nil && b.jednotka != "" {
				a.baleni = append(a.baleni, b)
			}
			return err
		case "Ceny":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "Cena" {
					return cur.Skip()
				}
				var c rawCena
				err := cur.EachChild(func(m string, _ xml.StartElement) error {
					switch m {
					case "Hladina":
						return text(&c.hladina)
					case "Castka":
						return text(&c.castka)
					case "Mena":
						return text(&c.mena)
					case "VcetneDPH":
						return text(&c.vcetneDPH)
					case "MnozstviOd":
						return text(&c.mnozstviOd)
					case "PlatiOd":
						return text(&c.platiOd)
					case "PlatiDo":
						return text(&c.platiDo)
					default:
						return cur.Skip()
					}
				})
				if err == nil {
					a.ceny = append(a.ceny, c)
				}
				return err
			})
		case "Zasoby":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "Zasoba" {
					return cur.Skip()
				}
				var z rawZasoba
				err := cur.EachChild(func(m string, _ xml.StartElement) error {
					switch m {
					case "Sklad":
						return text(&z.sklad)
					case "Mnozstvi":
						return text(&z.mnozstvi)
					case "Rezervovano":
						return text(&z.rezervovano)
					case "Objednano":
						return text(&z.objednano)
					case "MinimalniLimit":
						return text(&z.minLimit)
					default:
						return cur.Skip()
					}
				})
				if err == nil {
					a.zasoby = append(a.zasoby, z)
				}
				return err
			})
		case "Skupiny":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "Skupina" {
					return cur.Skip()
				}
				var sk rawSkupina
				err := cur.EachChild(func(m string, _ xml.StartElement) error {
					switch m {
					case "Kod":
						return text(&sk.kod)
					case "Nazev":
						return text(&sk.nazev)
					case "Nadrazena":
						return text(&sk.parent)
					default:
						return cur.Skip()
					}
				})
				if err == nil && sk.kod != "" {
					a.skupiny = append(a.skupiny, sk)
				}
				return err
			})
		case "Parametry":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "Parametr" {
					return cur.Skip()
				}
				var p rawParametr
				err := cur.EachChild(func(m string, _ xml.StartElement) error {
					switch m {
					case "Nazev":
						return text(&p.nazev)
					case "Hodnota":
						return text(&p.hodnota)
					default:
						return cur.Skip()
					}
				})
				if err == nil && p.nazev != "" {
					a.parametry = append(a.parametry, p)
				}
				return err
			})
		case "Slozeni":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "Polozka" {
					return cur.Skip()
				}
				var pol rawPolozka
				err := cur.EachChild(func(m string, _ xml.StartElement) error {
					switch m {
					case "Kod":
						return text(&pol.kod)
					case "Mnozstvi":
						return text(&pol.mnozstvi)
					default:
						return cur.Skip()
					}
				})
				if err == nil && pol.kod != "" {
					a.slozeni = append(a.slozeni, pol)
				}
				return err
			})
		default:
			return cur.Skip()
		}
	})
}
