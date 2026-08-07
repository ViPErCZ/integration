package integration

import (
	"fmt"

	"github.com/ViPErCZ/integration/canonical"
)

// RecordError marks an error tied to a single record. The pipeline's error
// policy may skip such records and continue; any other error is fatal and
// aborts the run. This convention is the entire error taxonomy — adapters,
// transforms, validators and consumers all use it.
type RecordError struct {
	// Kind of the affected record, if known.
	Kind canonical.Kind
	// ID is the external identifier (code, SKU) of the record, if known.
	ID string
	// Source is an adapter-defined locator: "file.xml:1234", an XML path,
	// an API page... — whatever helps an operator find the record.
	Source string
	// Err is the underlying cause.
	Err error
}

func (e *RecordError) Error() string {
	switch {
	case e.ID != "" && e.Source != "":
		return fmt.Sprintf("record %s %q (%s): %v", e.Kind, e.ID, e.Source, e.Err)
	case e.ID != "":
		return fmt.Sprintf("record %s %q: %v", e.Kind, e.ID, e.Err)
	case e.Source != "":
		return fmt.Sprintf("record %s (%s): %v", e.Kind, e.Source, e.Err)
	default:
		return fmt.Sprintf("record %s: %v", e.Kind, e.Err)
	}
}

func (e *RecordError) Unwrap() error { return e.Err }
