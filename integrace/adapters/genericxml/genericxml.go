// Package genericxml is an adapter for flat product XML feeds in the
// Heureka/Zboží.cz convention: a repeating item element (SHOPITEM) with
// flat child fields. Element names are configurable, so most "custom XML
// export" feeds map onto it without writing a new adapter.
//
// The adapter synthesises definition entities on the fly: categories from
// textual paths (CATEGORYTEXT "Elektronika | Televize"), manufacturers,
// text parameter definitions, one "default" price list and one "default"
// warehouse — each emitted before the first product referencing it.
//
// Adjacent items sharing the group field (ITEMGROUP_ID) merge into one
// product with multiple variants. Non-adjacent groups are NOT merged — the
// feed convention is to list variants together and merging across the whole
// stream would require buffering millions of records.
package genericxml

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"integrace.local"
	"integrace.local/canonical"
)

// Version of the adapter, reported via Describe.
const Version = "0.1.0"

// Fields maps feed element names to canonical roles. Zero values fall back
// to the Heureka convention.
type Fields struct {
	Code         string `yaml:"code"`          // default ITEM_ID
	GroupID      string `yaml:"group_id"`      // default ITEMGROUP_ID
	Name         string `yaml:"name"`          // default PRODUCTNAME
	Description  string `yaml:"description"`   // default DESCRIPTION
	URL          string `yaml:"url"`           // default URL
	Image        string `yaml:"image"`         // default IMGURL
	ImageAlt     string `yaml:"image_alt"`     // default IMGURL_ALTERNATIVE
	Price        string `yaml:"price"`         // default PRICE_VAT
	VATPercent   string `yaml:"vat_percent"`   // default VAT
	Manufacturer string `yaml:"manufacturer"`  // default MANUFACTURER
	CategoryText string `yaml:"category_text"` // default CATEGORYTEXT
	EAN          string `yaml:"ean"`           // default EAN
	PartNumber   string `yaml:"part_number"`   // default PRODUCTNO
	Param        string `yaml:"param"`         // default PARAM
	ParamName    string `yaml:"param_name"`    // default PARAM_NAME
	ParamValue   string `yaml:"param_value"`   // default VAL
	DeliveryDays string `yaml:"delivery_days"` // default DELIVERY_DATE
}

func (f *Fields) applyDefaults() {
	def := func(p *string, v string) {
		if *p == "" {
			*p = v
		}
	}
	def(&f.Code, "ITEM_ID")
	def(&f.GroupID, "ITEMGROUP_ID")
	def(&f.Name, "PRODUCTNAME")
	def(&f.Description, "DESCRIPTION")
	def(&f.URL, "URL")
	def(&f.Image, "IMGURL")
	def(&f.ImageAlt, "IMGURL_ALTERNATIVE")
	def(&f.Price, "PRICE_VAT")
	def(&f.VATPercent, "VAT")
	def(&f.Manufacturer, "MANUFACTURER")
	def(&f.CategoryText, "CATEGORYTEXT")
	def(&f.EAN, "EAN")
	def(&f.PartNumber, "PRODUCTNO")
	def(&f.Param, "PARAM")
	def(&f.ParamName, "PARAM_NAME")
	def(&f.ParamValue, "VAL")
	def(&f.DeliveryDays, "DELIVERY_DATE")
}

// Config is the adapter configuration. Only Location is required.
type Config struct {
	// Location of the feed: a file path or an http(s) URL. The feed may be
	// gzip-compressed; this is detected automatically.
	Location string `yaml:"location"`
	// ItemElement is the repeating element name. Default "SHOPITEM".
	ItemElement string `yaml:"item_element"`
	// Fields overrides feed element names; zero values use the Heureka
	// convention.
	Fields Fields `yaml:"fields"`
	// Language tag for localized strings. Default "cs".
	Language string `yaml:"language"`
	// Currency of the price field. Default "CZK".
	Currency string `yaml:"currency"`
	// PriceIncludesVAT describes the price field. Default true (PRICE_VAT).
	PriceIncludesVAT *bool `yaml:"price_includes_vat"`
	// PriceListCode of the emitted price list. Default "default".
	PriceListCode string `yaml:"price_list_code"`
	// WarehouseCode of the synthetic warehouse used for availability
	// information. Default "default".
	WarehouseCode string `yaml:"warehouse_code"`
	// SystemName identifies the source in canonical.Source.System; useful
	// when one project consumes several feeds. Default "genericxml".
	SystemName string `yaml:"system_name"`
}

func (c *Config) applyDefaults() {
	if c.ItemElement == "" {
		c.ItemElement = "SHOPITEM"
	}
	if c.Language == "" {
		c.Language = "cs"
	}
	if c.Currency == "" {
		c.Currency = "CZK"
	}
	if c.PriceIncludesVAT == nil {
		t := true
		c.PriceIncludesVAT = &t
	}
	if c.PriceListCode == "" {
		c.PriceListCode = "default"
	}
	if c.WarehouseCode == "" {
		c.WarehouseCode = "default"
	}
	if c.SystemName == "" {
		c.SystemName = "genericxml"
	}
	c.Fields.applyDefaults()
}

// Validate checks the configuration.
func (c *Config) Validate() error {
	if c.Location == "" {
		return errors.New("genericxml: config.location is required")
	}
	return nil
}

// Option customises the adapter beyond Config.
type Option func(*Source)

// WithHTTPClient replaces http.DefaultClient for http(s) locations.
func WithHTTPClient(hc *http.Client) Option {
	return func(s *Source) { s.httpClient = hc }
}

// WithOpener replaces the transport entirely — the adapter reads the feed
// from the returned reader. Used by tests and by callers that already have
// the data (queue message, S3 object...).
func WithOpener(open func(ctx context.Context) (io.ReadCloser, error)) Option {
	return func(s *Source) { s.open = open }
}

// Source implements integrace.Source for generic XML feeds.
type Source struct {
	cfg        Config
	httpClient *http.Client
	open       func(ctx context.Context) (io.ReadCloser, error)
}

// New builds the adapter. cfg.Location must be set unless WithOpener is used.
func New(cfg Config, opts ...Option) (*Source, error) {
	cfg.applyDefaults()
	s := &Source{cfg: cfg, httpClient: http.DefaultClient}
	for _, o := range opts {
		o(s)
	}
	if s.open == nil {
		if err := cfg.Validate(); err != nil {
			return nil, err
		}
		s.open = s.defaultOpen
	}
	return s, nil
}

func (s *Source) defaultOpen(ctx context.Context) (io.ReadCloser, error) {
	loc := s.cfg.Location
	if strings.HasPrefix(loc, "http://") || strings.HasPrefix(loc, "https://") {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc, nil)
		if err != nil {
			return nil, err
		}
		resp, err := s.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("genericxml: GET %s: unexpected status %s", loc, resp.Status)
		}
		return resp.Body, nil
	}
	return os.Open(loc)
}

func info(systemName string) integrace.Info {
	return integrace.Info{
		Name:    systemName,
		Version: Version,
		Entities: []canonical.Kind{
			canonical.KindPriceList, canonical.KindWarehouse, canonical.KindCategory,
			canonical.KindManufacturer, canonical.KindParameterDef, canonical.KindProduct,
		},
		SupportsDelta: false,
	}
}

// Describe implements integrace.Source.
func (s *Source) Describe() integrace.Info {
	return info(s.cfg.SystemName)
}

// Factory exposes the adapter to generic runners (the CLI).
func Factory() integrace.Factory {
	return integrace.Factory{
		Name:      "genericxml",
		Info:      func() integrace.Info { return info("genericxml") },
		NewConfig: func() any { return &Config{} },
		Open: func(_ context.Context, cfg any) (integrace.Source, error) {
			c, ok := cfg.(*Config)
			if !ok {
				return nil, fmt.Errorf("genericxml: unexpected config type %T", cfg)
			}
			return New(*c)
		},
	}
}
