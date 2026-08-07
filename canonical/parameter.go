package canonical

import (
	"time"

	"github.com/shopspring/decimal"
)

// ParameterType is the value type of a parameter definition. ERP "internetové
// parametry" typically map 1:1; feed adapters synthesise ParamText
// definitions from name/value pairs.
type ParameterType string

const (
	ParamText      ParameterType = "text"
	ParamNumber    ParameterType = "number"
	ParamBool      ParameterType = "bool"
	ParamDate      ParameterType = "date"
	ParamList      ParameterType = "list"      // exactly one of ListValues
	ParamMultiList ParameterType = "multilist" // any number of ListValues
)

// ParameterDefinition is a definition entity describing one parameter
// (attribute) including its type and, for list types, the allowed values.
type ParameterDefinition struct {
	Code   string
	Source Source

	Name LocalizedString
	Type ParameterType
	// Unit is a display unit ("cm", "W"). Informational only — the
	// framework never converts values.
	Unit       *string
	ListValues []ParameterListValue

	Custom map[string]any
}

func (p *ParameterDefinition) ObjectKind() Kind   { return KindParameterDef }
func (p *ParameterDefinition) ObjectCode() string { return p.Code }
func (p *ParameterDefinition) sealedObject()      {}

// ParameterListValue is one allowed value of a list-typed parameter.
type ParameterListValue struct {
	Code     string
	Label    LocalizedString
	Position *int
}

// ParameterValue assigns a value to a parameter on a product or variant.
// Exactly one value field must be set, matching the definition's Type.
type ParameterValue struct {
	ParameterCode string

	Text           LocalizedString  // ParamText
	Number         *decimal.Decimal // ParamNumber
	Bool           *bool            // ParamBool
	Date           *time.Time       // ParamDate
	ListValueCodes []string         // ParamList (len 1) / ParamMultiList
}
