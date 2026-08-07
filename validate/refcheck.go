package validate

import (
	"fmt"

	"github.com/ViPErCZ/integration/canonical"
)

// RefChecker is an opt-in, end-of-run referential integrity check: it
// observes every record of a run and finally reports references that were
// never defined (category codes, price lists, warehouses, parameter
// definitions, manufacturers, units, relation and kit targets).
//
// It is opt-in because relations may legitimately point at products the
// consumer filtered out, and partial runs (RunInfo.Include) never see the
// definition entities. All findings are warnings.
type RefChecker struct {
	defined map[canonical.Kind]map[string]struct{}
	refs    []ref
}

type ref struct {
	kind canonical.Kind // referenced kind
	code string
	path string // where the reference was made
}

// NewRefChecker returns an empty checker.
func NewRefChecker() *RefChecker {
	return &RefChecker{defined: make(map[canonical.Kind]map[string]struct{})}
}

// Observe records definitions and references of one record. Delete records
// only remove nothing — their references are not checked.
func (r *RefChecker) Observe(rec canonical.Record) {
	if rec.Object == nil || rec.Op == canonical.OpDelete {
		return
	}
	kind := rec.Object.ObjectKind()
	m := r.defined[kind]
	if m == nil {
		m = make(map[string]struct{})
		r.defined[kind] = m
	}
	m[rec.Object.ObjectCode()] = struct{}{}

	switch o := rec.Object.(type) {
	case *canonical.Category:
		if o.ParentCode != nil {
			r.add(canonical.KindCategory, *o.ParentCode, fmt.Sprintf("category %q parentCode", o.Code))
		}
	case *canonical.Product:
		base := fmt.Sprintf("product %q", o.Code)
		if o.ManufacturerCode != nil {
			r.add(canonical.KindManufacturer, *o.ManufacturerCode, base+" manufacturerCode")
		}
		for _, c := range o.CategoryCodes {
			r.add(canonical.KindCategory, c, base+" categoryCodes")
		}
		for _, rel := range o.Related {
			r.add(canonical.KindProduct, rel.TargetProductCode, base+" related")
		}
		for _, pv := range o.Parameters {
			r.add(canonical.KindParameterDef, pv.ParameterCode, base+" parameters")
		}
		for vi := range o.Variants {
			v := &o.Variants[vi]
			vbase := fmt.Sprintf("%s variant %q", base, v.Code)
			if v.Unit != "" {
				r.add(canonical.KindUnit, v.Unit, vbase+" unit")
			}
			for _, p := range v.Prices {
				r.add(canonical.KindPriceList, p.PriceListCode, vbase+" prices")
			}
			for _, s := range v.Stock {
				r.add(canonical.KindWarehouse, s.WarehouseCode, vbase+" stock")
			}
			for _, pv := range v.Parameters {
				r.add(canonical.KindParameterDef, pv.ParameterCode, vbase+" parameters")
			}
		}
	}
}

func (r *RefChecker) add(kind canonical.Kind, code, path string) {
	if code == "" {
		return // emptiness is checked by Default() rules
	}
	r.refs = append(r.refs, ref{kind: kind, code: code, path: path})
}

// Finish returns one warning per unresolved (kind, code) pair, mentioning
// the first referencing site.
func (r *RefChecker) Finish() Issues {
	var is Issues
	reported := make(map[string]struct{})
	for _, rf := range r.refs {
		if _, ok := r.defined[rf.kind][rf.code]; ok {
			continue
		}
		key := string(rf.kind) + "\x00" + rf.code
		if _, dup := reported[key]; dup {
			continue
		}
		reported[key] = struct{}{}
		is = append(is, Issue{
			Severity: SeverityWarning,
			Path:     rf.path,
			Code:     "ref.unresolved",
			Message:  fmt.Sprintf("%s %q is referenced but never defined (first at %s)", rf.kind, rf.code, rf.path),
		})
	}
	return is
}
