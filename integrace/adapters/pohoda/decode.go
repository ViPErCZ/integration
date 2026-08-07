package pohoda

import (
	"encoding/xml"

	"integrace.local/internal/xmlstream"
)

// rawStock is the scratch decoding target for one stk:stock element.
// Namespace prefixes are ignored — the cursor matches local names.
type rawStock struct {
	id, stockType                string
	code, ean, plu               string
	name, nameComplement         string
	unit                         string
	storage                      string // sklad / členění
	sellingRateVAT               string
	sellingPrice                 string
	purchasingPrice              string
	count, reservation           string
	ordersIssued, ordersReceived string
	limitMin, limitMax, mass     string
	producer                     string
	description, description2    string
	pictures                     []rawPicture
	categories                   []string
	intParams                    []rawIntParam
	priceItems                   []rawPriceLevel
	components                   []rawComponent
}

type rawPicture struct {
	filepath  string
	isDefault bool
}

type rawIntParam struct {
	id, name, typ, value string
}

type rawPriceLevel struct {
	ids, price string
}

type rawComponent struct {
	code, count string
}

func (r *rawStock) reset() {
	*r = rawStock{
		pictures:   r.pictures[:0],
		categories: r.categories[:0],
		intParams:  r.intParams[:0],
		priceItems: r.priceItems[:0],
		components: r.components[:0],
	}
}

// decodeStock consumes one <stock> element (header + optional detail with
// kusovník components).
func decodeStock(cur *xmlstream.Cursor, r *rawStock) error {
	r.reset()
	return cur.EachChild(func(name string, _ xml.StartElement) error {
		switch name {
		case "stockHeader":
			return decodeStockHeader(cur, r)
		case "stockDetail":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "stockItem" {
					return cur.Skip()
				}
				var c rawComponent
				err := cur.EachChild(func(m string, _ xml.StartElement) error {
					switch m {
					case "code":
						s, err := cur.Text()
						c.code = s
						return err
					case "count", "quantity":
						s, err := cur.Text()
						c.count = s
						return err
					default:
						return cur.Skip()
					}
				})
				if err == nil && c.code != "" {
					r.components = append(r.components, c)
				}
				return err
			})
		default:
			return cur.Skip()
		}
	})
}

func decodeStockHeader(cur *xmlstream.Cursor, r *rawStock) error {
	text := func(dst *string) error {
		s, err := cur.Text()
		*dst = s
		return err
	}
	return cur.EachChild(func(name string, start xml.StartElement) error {
		switch name {
		case "id":
			return text(&r.id)
		case "stockType":
			return text(&r.stockType)
		case "code":
			return text(&r.code)
		case "EAN":
			return text(&r.ean)
		case "PLU":
			return text(&r.plu)
		case "name":
			return text(&r.name)
		case "nameComplement":
			return text(&r.nameComplement)
		case "unit":
			return text(&r.unit)
		case "storage":
			// <storage><ids>HLAVNÍ</ids></storage>
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n == "ids" {
					return text(&r.storage)
				}
				return cur.Skip()
			})
		case "sellingRateVAT":
			return text(&r.sellingRateVAT)
		case "sellingPrice":
			return text(&r.sellingPrice)
		case "purchasingPrice":
			return text(&r.purchasingPrice)
		case "count":
			return text(&r.count)
		case "reservation":
			return text(&r.reservation)
		case "countIssuedOrders":
			return text(&r.ordersIssued)
		case "countReceivedOrders":
			return text(&r.ordersReceived)
		case "limitMin":
			return text(&r.limitMin)
		case "limitMax":
			return text(&r.limitMax)
		case "mass":
			return text(&r.mass)
		case "producer":
			return text(&r.producer)
		case "description":
			return text(&r.description)
		case "description2":
			return text(&r.description2)
		case "pictures":
			return cur.EachChild(func(n string, st xml.StartElement) error {
				if n != "picture" {
					return cur.Skip()
				}
				pic := rawPicture{isDefault: attr(st, "default") == "true"}
				err := cur.EachChild(func(m string, _ xml.StartElement) error {
					if m == "filepath" {
						s, err := cur.Text()
						pic.filepath = s
						return err
					}
					return cur.Skip()
				})
				if err == nil && pic.filepath != "" {
					r.pictures = append(r.pictures, pic)
				}
				return err
			})
		case "categories":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "idCategory" {
					return cur.Skip()
				}
				s, err := cur.Text()
				if s != "" {
					r.categories = append(r.categories, s)
				}
				return err
			})
		case "intParameters":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "intParameter" {
					return cur.Skip()
				}
				var p rawIntParam
				err := cur.EachChild(func(m string, _ xml.StartElement) error {
					switch m {
					case "intParameterID":
						s, err := cur.Text()
						p.id = s
						return err
					case "intParameterName":
						s, err := cur.Text()
						p.name = s
						return err
					case "intParameterType":
						s, err := cur.Text()
						p.typ = s
						return err
					case "intParameterValues":
						// <intParameterValues><intParameterValue>
						//   <parameterValue>…</parameterValue>…
						return cur.EachChild(func(l string, _ xml.StartElement) error {
							if l != "intParameterValue" {
								return cur.Skip()
							}
							return cur.EachChild(func(k string, _ xml.StartElement) error {
								if k == "parameterValue" && p.value == "" {
									s, err := cur.Text()
									p.value = s
									return err
								}
								return cur.Skip()
							})
						})
					default:
						return cur.Skip()
					}
				})
				if err == nil && (p.name != "" || p.id != "") {
					r.intParams = append(r.intParams, p)
				}
				return err
			})
		case "stockPriceItem":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "stockPrice" {
					return cur.Skip()
				}
				var pl rawPriceLevel
				err := cur.EachChild(func(m string, _ xml.StartElement) error {
					switch m {
					case "ids":
						s, err := cur.Text()
						pl.ids = s
						return err
					case "price":
						s, err := cur.Text()
						pl.price = s
						return err
					default:
						return cur.Skip()
					}
				})
				if err == nil && pl.ids != "" {
					r.priceItems = append(r.priceItems, pl)
				}
				return err
			})
		default:
			return cur.Skip()
		}
	})
}

// rawCategory is one node of the e-shop category tree (lCat response).
// Trees are small (thousands of nodes), so they are decoded whole.
type rawCategory struct {
	id, name, description, sequence string
	children                        []rawCategory
}

// decodeCategory consumes one <category> element recursively.
func decodeCategory(cur *xmlstream.Cursor) (rawCategory, error) {
	var c rawCategory
	err := cur.EachChild(func(name string, _ xml.StartElement) error {
		switch name {
		case "id":
			s, err := cur.Text()
			c.id = s
			return err
		case "name":
			s, err := cur.Text()
			c.name = s
			return err
		case "description":
			s, err := cur.Text()
			c.description = s
			return err
		case "sequence":
			s, err := cur.Text()
			c.sequence = s
			return err
		case "subCategories":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "category" {
					return cur.Skip()
				}
				child, err := decodeCategory(cur)
				if err != nil {
					return err
				}
				c.children = append(c.children, child)
				return nil
			})
		default:
			return cur.Skip()
		}
	})
	return c, err
}

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
