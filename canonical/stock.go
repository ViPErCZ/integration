package canonical

import (
	"github.com/shopspring/decimal"
)

// Warehouse is a definition entity referenced by Stock rows.
type Warehouse struct {
	Code   string
	Source Source

	Name LocalizedString

	Custom map[string]any
}

func (w *Warehouse) ObjectKind() Kind   { return KindWarehouse }
func (w *Warehouse) ObjectCode() string { return w.Code }
func (w *Warehouse) sealedObject()      {}

// AvailabilityStatus is a source-reported availability, independent of the
// numeric quantity: feeds typically provide only a status (DELIVERY_DATE),
// ERPs provide quantities. Adapters derive the status when absent.
type AvailabilityStatus string

const (
	AvailUnknown    AvailabilityStatus = ""
	AvailInStock    AvailabilityStatus = "in_stock"
	AvailOutOfStock AvailabilityStatus = "out_of_stock"
	AvailOnOrder    AvailabilityStatus = "on_order" // dostupné na objednávku
	AvailPreorder   AvailabilityStatus = "preorder"
)

// Stock is one warehouse row on a variant. All quantities are optional —
// nil means the source did not report the figure. Computing "sellable"
// availability (Quantity − Reserved vs source-provided Available) is a
// consumer-side policy.
type Stock struct {
	WarehouseCode string

	Quantity  *decimal.Decimal // physical on hand (stav zásoby)
	Reserved  *decimal.Decimal // rezervace
	Ordered   *decimal.Decimal // objednáno u dodavatele (incoming)
	Available *decimal.Decimal // source-computed availability, if provided

	Availability AvailabilityStatus
	LeadTimeDays *int // e.g. Heureka DELIVERY_DATE > 0

	MinLimit *decimal.Decimal // skladový limit; useful for low-stock logic
	MaxLimit *decimal.Decimal
}
