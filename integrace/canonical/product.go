package canonical

import (
	"github.com/shopspring/decimal"
)

// ProductKind distinguishes sellable goods from services and sets
// (Pohoda: komplet/souprava, Money S5: sada) which carry a bill of
// materials (kusovník) in Variant.Components.
type ProductKind string

const (
	ProductGoods   ProductKind = "goods"
	ProductService ProductKind = "service"
	ProductSet     ProductKind = "set"
	ProductVirtual ProductKind = "virtual"
)

// Product is the marketing-level catalog entity: name, descriptions,
// categorisation, brand, shared parameters and media. Commercial data
// (codes, prices, stock) lives on its Variants.
//
// Every product has at least one variant; a "simple" product is a product
// with exactly one variant. Consumers therefore handle a single shape.
type Product struct {
	// Code is the canonical natural key, stable across runs.
	Code   string
	Source Source

	Kind             ProductKind // zero value "" is treated as ProductGoods
	Name             LocalizedString
	ShortDescription LocalizedString
	Description      LocalizedString // may contain HTML; sanitisation policy is the consumer's

	ManufacturerCode *string
	CategoryCodes    []string
	MainCategoryCode *string // must be a member of CategoryCodes when set

	Parameters []ParameterValue // shared by all variants
	Media      []Media          // shared media
	Related    []Relation

	Variants []Variant // len >= 1

	URL    *string // source e-shop URL (feeds); informational
	Active *bool

	Custom map[string]any
}

func (p *Product) ObjectKind() Kind   { return KindProduct }
func (p *Product) ObjectCode() string { return p.Code }
func (p *Product) sealedObject()      {}

// EffectiveKind returns Kind, defaulting to ProductGoods.
func (p *Product) EffectiveKind() ProductKind {
	if p.Kind == "" {
		return ProductGoods
	}
	return p.Kind
}

// Variant is the commercial unit of sale: identification codes, unit of
// measure, prices, stock and the parameters that distinguish it from its
// siblings (colour, size...).
type Variant struct {
	// Code is unique across the whole catalog (it is the sellable SKU
	// identity), not just within the product.
	Code   string
	Source Source

	Name       LocalizedString // optional override/suffix of the product name
	SKU        *string         // order code if distinct from Code
	PartNumber *string         // manufacturer part number (PRODUCTNO)
	PLU        *string
	EANs       []string // primary first; Money S5 allows several per item

	Unit             string // base unit code, references Unit; "" = source default
	AlternativeUnits []AlternativeUnit
	MinOrderQuantity *decimal.Decimal
	Weight           *decimal.Decimal // kg
	Dimensions       *Dimensions

	VAT           VATRate
	Prices        []Price
	PurchasePrice *Money // nákupní cena

	Stock []Stock

	Parameters []ParameterValue // distinguishing parameters
	Media      []Media          // variant-specific media

	Components []KitComponent // kusovník; for ProductSet and goods with BOM

	Active *bool
	Custom map[string]any
}

// Dimensions are outer dimensions in millimetres.
type Dimensions struct {
	Width  *decimal.Decimal
	Height *decimal.Decimal
	Depth  *decimal.Decimal
}

// AlternativeUnit is a package-level unit (balení: karton, paleta) with a
// conversion to the base unit and optionally its own barcodes.
type AlternativeUnit struct {
	Unit        string          // unit code, e.g. "krt"
	Coefficient decimal.Decimal // 1 Unit = Coefficient × base unit
	EANs        []string        // package-level barcodes
}

// KitComponent is one line of a bill of materials (kusovník).
type KitComponent struct {
	VariantCode string
	Quantity    decimal.Decimal
}

// RelationType classifies product-to-product relations.
type RelationType string

const (
	RelationRelated     RelationType = "related"
	RelationAlternative RelationType = "alternative"
	RelationAccessory   RelationType = "accessory"
	RelationGift        RelationType = "gift"
)

// Relation links a product to another product by code.
type Relation struct {
	Type              RelationType
	TargetProductCode string
	Position          *int
}
