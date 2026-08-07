package canonical

// Category is a node of the category tree. The tree is built by reference:
// adapters SHOULD emit parents before children.
type Category struct {
	Code   string
	Source Source

	ParentCode  *string // nil = root
	Name        LocalizedString
	Description LocalizedString
	Position    *int

	Custom map[string]any
}

func (c *Category) ObjectKind() Kind   { return KindCategory }
func (c *Category) ObjectCode() string { return c.Code }
func (c *Category) sealedObject()      {}

// Manufacturer is a brand/producer definition entity.
type Manufacturer struct {
	Code   string
	Source Source

	Name    string // brand names are not localized
	URL     *string
	LogoURL *string

	Custom map[string]any
}

func (m *Manufacturer) ObjectKind() Kind   { return KindManufacturer }
func (m *Manufacturer) ObjectCode() string { return m.Code }
func (m *Manufacturer) sealedObject()      {}

// Unit is a unit-of-measure definition entity ("ks", "kg", "m").
type Unit struct {
	Code   string
	Source Source

	Name LocalizedString

	Custom map[string]any
}

func (u *Unit) ObjectKind() Kind   { return KindUnit }
func (u *Unit) ObjectCode() string { return u.Code }
func (u *Unit) sealedObject()      {}
