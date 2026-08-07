package validate

import "fmt"

// Severity of a validation issue.
type Severity string

const (
	// SeverityError blocks the record: the pipeline routes it through the
	// error policy and the record does not reach the consumer.
	SeverityError Severity = "error"
	// SeverityWarning is reported to the error sink/log but the record
	// still reaches the consumer. Feed data is messy — warnings prevent
	// all-or-nothing pain.
	SeverityWarning Severity = "warning"
)

// Issue is one validation finding.
type Issue struct {
	Severity Severity
	// Path locates the offending field, e.g. "variants[2].prices[0].amount".
	Path string
	// Code is a stable machine-readable identifier, e.g. "price.negative".
	Code string
	// Message is human-readable text.
	Message string
}

func (i Issue) String() string {
	return fmt.Sprintf("%s %s at %s: %s", i.Severity, i.Code, i.Path, i.Message)
}

// Issues is a list of findings; nil or empty means valid.
type Issues []Issue

// HasErrors reports whether any issue has SeverityError.
func (is Issues) HasErrors() bool {
	for _, i := range is {
		if i.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Errors returns only the issues with SeverityError.
func (is Issues) Errors() Issues {
	var out Issues
	for _, i := range is {
		if i.Severity == SeverityError {
			out = append(out, i)
		}
	}
	return out
}
