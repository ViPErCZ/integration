package genericxml

import (
	"encoding/xml"
	"strings"
	"unicode"

	"integrace.local/internal/xmlstream"
)

// role indexes the dispatch table for hand-written decoding: no reflection
// on the per-item hot path.
type role int

const (
	rIgnore role = iota
	rCode
	rGroup
	rName
	rDesc
	rURL
	rImage
	rImageAlt
	rPrice
	rVAT
	rManufacturer
	rCategoryText
	rEAN
	rPartNumber
	rParam
	rDeliveryDays
)

func buildRoles(f *Fields) map[string]role {
	return map[string]role{
		f.Code:         rCode,
		f.GroupID:      rGroup,
		f.Name:         rName,
		f.Description:  rDesc,
		f.URL:          rURL,
		f.Image:        rImage,
		f.ImageAlt:     rImageAlt,
		f.Price:        rPrice,
		f.VATPercent:   rVAT,
		f.Manufacturer: rManufacturer,
		f.CategoryText: rCategoryText,
		f.EAN:          rEAN,
		f.PartNumber:   rPartNumber,
		f.Param:        rParam,
		f.DeliveryDays: rDeliveryDays,
	}
}

type rawParam struct{ name, value string }

// rawItem is the scratch decoding target, reused between items. Builders
// must copy everything out before the next decodeItem call.
type rawItem struct {
	code, group  string
	name, desc   string
	url          string
	image        string
	imageAlts    []string
	price, vat   string
	manufacturer string
	categoryText []string
	ean          string
	partNumber   string
	deliveryDays string
	params       []rawParam
}

func (it *rawItem) reset() {
	*it = rawItem{
		imageAlts:    it.imageAlts[:0],
		categoryText: it.categoryText[:0],
		params:       it.params[:0],
	}
}

// decodeItem consumes one item element. The cursor must be positioned just
// past the item's start tag (after Seek).
func decodeItem(cur *xmlstream.Cursor, roles map[string]role, f *Fields, it *rawItem) error {
	it.reset()
	return cur.EachChild(func(name string, _ xml.StartElement) error {
		r := roles[name]
		if r == rIgnore {
			return cur.Skip()
		}
		if r == rParam {
			var pname, pval string
			err := cur.EachChild(func(n string, _ xml.StartElement) error {
				switch n {
				case f.ParamName:
					s, err := cur.Text()
					pname = s
					return err
				case f.ParamValue:
					s, err := cur.Text()
					pval = s
					return err
				default:
					return cur.Skip()
				}
			})
			if err != nil {
				return err
			}
			if pname != "" {
				it.params = append(it.params, rawParam{name: pname, value: pval})
			}
			return nil
		}

		s, err := cur.Text()
		if err != nil {
			return err
		}
		switch r {
		case rCode:
			it.code = s
		case rGroup:
			it.group = s
		case rName:
			it.name = s
		case rDesc:
			it.desc = s
		case rURL:
			it.url = s
		case rImage:
			it.image = s
		case rImageAlt:
			if s != "" {
				it.imageAlts = append(it.imageAlts, s)
			}
		case rPrice:
			it.price = s
		case rVAT:
			it.vat = s
		case rManufacturer:
			it.manufacturer = s
		case rCategoryText:
			if s != "" {
				it.categoryText = append(it.categoryText, s)
			}
		case rEAN:
			it.ean = s
		case rPartNumber:
			it.partNumber = s
		case rDeliveryDays:
			it.deliveryDays = s
		}
		return nil
	})
}

// slug turns free text into a code: lowercased, non-alphanumeric runs become
// single dashes. Unicode letters (diacritics) are kept — canonical codes
// only forbid whitespace and control characters.
func slug(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	dash := true // suppress leading dash
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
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

// splitCategoryPath splits "Elektronika | Televize" (or "A > B") into
// trimmed segments.
func splitCategoryPath(text string) []string {
	sep := "|"
	if !strings.Contains(text, "|") && strings.Contains(text, ">") {
		sep = ">"
	}
	parts := strings.Split(text, sep)
	out := parts[:0]
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// normalizeNumber prepares Czech-formatted numbers for decimal parsing:
// strips spaces (thousands separators), NBSP and "%" and turns a decimal
// comma into a dot.
func normalizeNumber(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case ' ', ' ', '%':
		case ',':
			b.WriteByte('.')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
