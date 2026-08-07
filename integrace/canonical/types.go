// Package canonical defines the canonical catalog data model of the
// integrace framework. Every adapter maps source data INTO these types and
// every consumer reads FROM them; the package is the stable contract between
// the two sides.
//
// Design rules:
//   - Optional fields are pointers; nil means "the source did not provide it".
//   - Money and quantities use decimal.Decimal, never floats.
//   - Cross-entity references are string codes, never nested structs. The
//     only embedding is Product → Variant (a variant has no own lifecycle).
//   - Identity of an object is (Kind, Code) within one source system.
//   - Source-specific data that has no canonical field goes into Custom maps
//     with namespaced keys (e.g. "pohoda.cleneni", "moneys5.guid").
package canonical

import (
	"github.com/shopspring/decimal"
)

// Kind identifies the type of a top-level streamed entity.
type Kind string

const (
	KindCategory     Kind = "category"
	KindManufacturer Kind = "manufacturer"
	KindParameterDef Kind = "parameter_definition"
	KindPriceList    Kind = "price_list"
	KindWarehouse    Kind = "warehouse"
	KindUnit         Kind = "unit"
	KindProduct      Kind = "product"
)

// Object is the sealed interface implemented by every top-level entity
// (*Product, *Category, *Manufacturer, *ParameterDefinition, *PriceList,
// *Warehouse, *Unit). The unexported method keeps the implementation set
// closed so consumers can type-switch exhaustively.
type Object interface {
	ObjectKind() Kind
	// ObjectCode is the entity's identity within (source system, Kind).
	ObjectCode() string

	sealedObject()
}

// ChangeOp tells the consumer what the source says about a record. It is
// stream metadata, not catalog data — hence the Record envelope.
//
// Consumers that do not distinguish inserts from updates MUST treat both as
// upserts. For OpDelete the object is a skeleton carrying identity only
// (Code and Source); all other fields are zero.
type ChangeOp string

const (
	// OpUpsert is the default: a full snapshot of the record. Sources
	// without change information emit everything as OpUpsert.
	OpUpsert ChangeOp = ""
	// OpInsert means the source guarantees the record is new
	// (e.g. ONIX NotificationType 01–03).
	OpInsert ChangeOp = "insert"
	// OpUpdate means the source guarantees the record already exists
	// (e.g. ONIX NotificationType 04).
	OpUpdate ChangeOp = "update"
	// OpDelete means the record was removed at the source
	// (e.g. ONIX NotificationType 05). The object carries identity only.
	OpDelete ChangeOp = "delete"
)

// Record is the envelope flowing through the pipeline: one canonical object
// plus the change operation the source reported for it.
type Record struct {
	Op     ChangeOp
	Object Object
}

// Source identifies where a record came from. It is embedded in every
// entity so consumers can trace data back and detect renames (same
// Source.ID, new Code).
type Source struct {
	// System is the adapter identifier, e.g. "pohoda", "moneys5", "genericxml".
	System string
	// ID is the technical primary key in the source system (Pohoda <id>,
	// Money S5 GUID). May be empty when the source has none.
	ID string
	// Code is the human-readable code in the source system (kód karty).
	// Usually equals the entity's canonical Code.
	Code string
}

// LocalizedString maps ISO 639-1 language tags ("cs", "sk", "en") to text.
// Single-language sources emit one key. A nil map means "not provided".
type LocalizedString map[string]string

// Get returns the text for lang, falling back to fallback, then to any
// present language, then to "".
func (l LocalizedString) Get(lang, fallback string) string {
	if len(l) == 0 {
		return ""
	}
	if s, ok := l[lang]; ok {
		return s
	}
	if s, ok := l[fallback]; ok {
		return s
	}
	for _, s := range l {
		return s
	}
	return ""
}

// Money is an amount in a single currency.
type Money struct {
	Amount   decimal.Decimal
	Currency string // ISO 4217, e.g. "CZK"
}

// VATLevel is a symbolic VAT rate as used by Czech ERPs (Pohoda: high/low/
// third/none). The mapping to a percentage depends on legislation and date,
// so it is adapter configuration, never hardcoded here.
type VATLevel string

const (
	VATUnknown  VATLevel = ""
	VATStandard VATLevel = "standard" // CZ: 21 %
	VATReduced  VATLevel = "reduced"  // CZ: 12 %
	VATZero     VATLevel = "zero"
)

// VATRate carries both the symbolic level (what ERPs export) and the
// resolved percentage (what feeds export). Adapters fill whichever the
// source provides — ideally both.
type VATRate struct {
	Level   VATLevel
	Percent *decimal.Decimal // e.g. 21, 12
}
