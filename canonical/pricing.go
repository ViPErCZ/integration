package canonical

import (
	"time"

	"github.com/shopspring/decimal"
)

// PriceList is a definition entity. Currency and VAT-inclusiveness live
// here, not on each price row, which prevents contradictory data within one
// list. Heureka-style PRICE_VAT maps to IncludesVAT=true; ERP selling
// prices are usually VAT-exclusive.
//
// Convention: adapters emit at minimum a price list with code "default".
// Action prices, retail prices etc. are separate price lists, not special
// fields ("action", "retail").
type PriceList struct {
	Code   string
	Source Source

	Name        LocalizedString
	Currency    string // ISO 4217
	IncludesVAT bool
	// CustomerGroupCode assigns the list to a customer group (Money S5
	// cenová hladina). Opaque string; resolution is the consumer's job.
	CustomerGroupCode *string

	Custom map[string]any
}

func (p *PriceList) ObjectKind() Kind   { return KindPriceList }
func (p *PriceList) ObjectCode() string { return p.Code }
func (p *PriceList) sealedObject()      {}

// Price is one price row on a variant. Quantity tiers (množstevní ceny) and
// validity windows are additional rows in the same price list.
type Price struct {
	PriceListCode string
	Amount        decimal.Decimal  // per base unit, in PriceList.Currency
	MinQuantity   *decimal.Decimal // tier threshold; nil = from zero
	ValidFrom     *time.Time
	ValidTo       *time.Time
}
