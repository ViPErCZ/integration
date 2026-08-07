package onix

import (
	"encoding/xml"

	"integrace.local/internal/xmlstream"
)

// rawProduct is the scratch decoding target for one <Product>, reused
// between records.
type rawProduct struct {
	recordReference  string
	notificationType string
	identifiers      []rawIdentifier
	form             string
	titleText        string
	subtitle         string
	contributors     []rawContributor
	languageCode     string // role 01
	subjects         []rawSubject
	weightGrams      string // Measure type 08, unit gr
	descriptions     []rawText
	resources        []rawResource
	publisher        string
	imprint          string
	supplies         []rawSupply
}

type rawIdentifier struct{ idType, value string }
type rawContributor struct{ role, name string }
type rawSubject struct{ scheme, code, heading string }
type rawText struct{ textType, text string }
type rawResource struct{ contentType, link string }

type rawSupply struct {
	supplier     string
	availability string
	onHand       string
	orderTime    string // days from order to delivery
	prices       []rawPrice
}

type rawPrice struct {
	priceType string
	amount    string
	currency  string
	taxRate   string
}

func (p *rawProduct) reset() {
	*p = rawProduct{
		identifiers:  p.identifiers[:0],
		contributors: p.contributors[:0],
		subjects:     p.subjects[:0],
		descriptions: p.descriptions[:0],
		resources:    p.resources[:0],
		supplies:     p.supplies[:0],
	}
}

// decodeProduct consumes one <Product> element (ONIX 3.x reference tags).
func decodeProduct(cur *xmlstream.Cursor, p *rawProduct) error {
	p.reset()
	text := func(dst *string) error {
		s, err := cur.Text()
		*dst = s
		return err
	}
	return cur.EachChild(func(name string, _ xml.StartElement) error {
		switch name {
		case "RecordReference":
			return text(&p.recordReference)
		case "NotificationType":
			return text(&p.notificationType)
		case "ProductIdentifier":
			var id rawIdentifier
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "ProductIDType":
					return text(&id.idType)
				case "IDValue":
					return text(&id.value)
				default:
					return cur.Skip()
				}
			})
			if err == nil && id.value != "" {
				p.identifiers = append(p.identifiers, id)
			}
			return err
		case "DescriptiveDetail":
			return decodeDescriptive(cur, p)
		case "CollateralDetail":
			return decodeCollateral(cur, p)
		case "PublishingDetail":
			return decodePublishing(cur, p)
		case "ProductSupply":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n != "SupplyDetail" {
					return cur.Skip()
				}
				return decodeSupply(cur, p)
			})
		default:
			return cur.Skip()
		}
	})
}

func decodeDescriptive(cur *xmlstream.Cursor, p *rawProduct) error {
	text := func(dst *string) error {
		s, err := cur.Text()
		*dst = s
		return err
	}
	return cur.EachChild(func(name string, _ xml.StartElement) error {
		switch name {
		case "ProductForm":
			return text(&p.form)
		case "TitleDetail":
			var titleType string
			var titleText, subtitle string
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "TitleType":
					return text(&titleType)
				case "TitleElement":
					return cur.EachChild(func(m string, _ xml.StartElement) error {
						switch m {
						case "TitleText":
							return text(&titleText)
						case "Subtitle":
							return text(&subtitle)
						default:
							return cur.Skip()
						}
					})
				default:
					return cur.Skip()
				}
			})
			// 01 = distinctive title; take it (or the first one seen).
			if err == nil && (titleType == "01" || p.titleText == "") && titleText != "" {
				p.titleText, p.subtitle = titleText, subtitle
			}
			return err
		case "Contributor":
			var c rawContributor
			var person, corporate string
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "ContributorRole":
					return text(&c.role)
				case "PersonName", "PersonNameInverted":
					if person == "" {
						return text(&person)
					}
					return cur.Skip()
				case "CorporateName":
					return text(&corporate)
				default:
					return cur.Skip()
				}
			})
			if err == nil {
				c.name = person
				if c.name == "" {
					c.name = corporate
				}
				if c.name != "" {
					p.contributors = append(p.contributors, c)
				}
			}
			return err
		case "Language":
			var role, code string
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "LanguageRole":
					return text(&role)
				case "LanguageCode":
					return text(&code)
				default:
					return cur.Skip()
				}
			})
			if err == nil && (role == "01" || p.languageCode == "") && code != "" {
				p.languageCode = code
			}
			return err
		case "Subject":
			var s rawSubject
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "SubjectSchemeIdentifier":
					return text(&s.scheme)
				case "SubjectCode":
					return text(&s.code)
				case "SubjectHeadingText":
					return text(&s.heading)
				default:
					return cur.Skip()
				}
			})
			if err == nil && (s.code != "" || s.heading != "") {
				p.subjects = append(p.subjects, s)
			}
			return err
		case "Measure":
			var mType, value, unit string
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "MeasureType":
					return text(&mType)
				case "Measurement":
					return text(&value)
				case "MeasureUnitCode":
					return text(&unit)
				default:
					return cur.Skip()
				}
			})
			if err == nil && mType == "08" && unit == "gr" {
				p.weightGrams = value
			}
			return err
		default:
			return cur.Skip()
		}
	})
}

func decodeCollateral(cur *xmlstream.Cursor, p *rawProduct) error {
	text := func(dst *string) error {
		s, err := cur.Text()
		*dst = s
		return err
	}
	return cur.EachChild(func(name string, _ xml.StartElement) error {
		switch name {
		case "TextContent":
			var t rawText
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "TextType":
					return text(&t.textType)
				case "Text":
					return text(&t.text)
				default:
					return cur.Skip()
				}
			})
			if err == nil && t.text != "" {
				p.descriptions = append(p.descriptions, t)
			}
			return err
		case "SupportingResource":
			var r rawResource
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "ResourceContentType":
					return text(&r.contentType)
				case "ResourceVersion":
					return cur.EachChild(func(m string, _ xml.StartElement) error {
						if m == "ResourceLink" && r.link == "" {
							return text(&r.link)
						}
						return cur.Skip()
					})
				default:
					return cur.Skip()
				}
			})
			if err == nil && r.link != "" {
				p.resources = append(p.resources, r)
			}
			return err
		default:
			return cur.Skip()
		}
	})
}

func decodePublishing(cur *xmlstream.Cursor, p *rawProduct) error {
	text := func(dst *string) error {
		s, err := cur.Text()
		*dst = s
		return err
	}
	return cur.EachChild(func(name string, _ xml.StartElement) error {
		switch name {
		case "Imprint":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n == "ImprintName" {
					return text(&p.imprint)
				}
				return cur.Skip()
			})
		case "Publisher":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n == "PublisherName" {
					return text(&p.publisher)
				}
				return cur.Skip()
			})
		default:
			return cur.Skip()
		}
	})
}

func decodeSupply(cur *xmlstream.Cursor, p *rawProduct) error {
	text := func(dst *string) error {
		s, err := cur.Text()
		*dst = s
		return err
	}
	var s rawSupply
	err := cur.EachChild(func(name string, _ xml.StartElement) error {
		switch name {
		case "Supplier":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n == "SupplierName" {
					return text(&s.supplier)
				}
				return cur.Skip()
			})
		case "ProductAvailability":
			return text(&s.availability)
		case "OrderTime":
			return text(&s.orderTime)
		case "Stock":
			return cur.EachChild(func(n string, _ xml.StartElement) error {
				if n == "OnHand" {
					return text(&s.onHand)
				}
				return cur.Skip()
			})
		case "Price":
			var pr rawPrice
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case "PriceType":
					return text(&pr.priceType)
				case "PriceAmount":
					return text(&pr.amount)
				case "CurrencyCode":
					return text(&pr.currency)
				case "Tax":
					return cur.EachChild(func(m string, _ xml.StartElement) error {
						if m == "TaxRatePercent" {
							return text(&pr.taxRate)
						}
						return cur.Skip()
					})
				default:
					return cur.Skip()
				}
			})
			if err == nil && pr.amount != "" {
				s.prices = append(s.prices, pr)
			}
			return err
		default:
			return cur.Skip()
		}
	})
	if err == nil {
		p.supplies = append(p.supplies, s)
	}
	return err
}
