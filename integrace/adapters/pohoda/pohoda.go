// Package pohoda is an adapter for Stormware Pohoda via mServer (HTTP +
// dataPack XML) or via exported agenda XML files.
//
// In mServer mode the adapter issues two requests inside Records: a
// listCategoryRequest for the e-shop category tree (optional) and a
// listStockRequest for stock cards (skladové karty). In file mode it parses
// an exported response file with the same structure.
//
// Mapping notes (Pohoda realities):
//   - One stock card = one canonical Product with one Variant. ADJACENT
//     cards sharing the same code (the same item in several warehouses)
//     merge into one product with multiple Stock rows.
//   - VAT is symbolic (high/low/third/none); Config.VATRates resolves the
//     percentage — legislation changes, so it is configuration, never code.
//   - Price levels (prodejní ceny) become PriceList definitions emitted on
//     first sighting; the base selling price goes to list "default".
//   - Komplety/soupravy carry their kusovník as KitComponents.
//   - Pictures are local file names in Pohoda; Config.PictureBaseURL turns
//     them into URLs.
//
// Responses are decoded with charset awareness (mServer answers in
// Windows-1250).
package pohoda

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

// Config is the adapter configuration. Exactly one of URL (mServer) or
// Location (exported XML file) must be set.
type Config struct {
	// URL of the mServer endpoint, e.g. "http://server:444". The adapter
	// POSTs dataPack requests to URL + "/xml".
	URL string `yaml:"url"`
	// Username/Password for mServer HTTP basic auth.
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	// ICO is the company registration number used in dataPack envelopes.
	ICO string `yaml:"ico"`
	// Application identifies this client in dataPack envelopes.
	Application string `yaml:"application"`

	// Location of an exported XML file (alternative to URL).
	Location string `yaml:"location"`

	// FetchCategories controls the listCategoryRequest in mServer mode.
	// Default true.
	FetchCategories *bool `yaml:"fetch_categories"`

	// VATRates maps Pohoda symbolic rates to percentages. Default:
	// high=21, low=12, third=0, none=0 (CZ as of 2025 — verify per
	// deployment and date).
	VATRates map[string]string `yaml:"vat_rates"`

	// PictureBaseURL prefixes Pohoda picture file names to form URLs.
	PictureBaseURL string `yaml:"picture_base_url"`
	// PriceIncludesVAT describes selling prices. Default true (Pohoda
	// selling prices are commonly maintained VAT-inclusive).
	PriceIncludesVAT *bool `yaml:"price_includes_vat"`

	// Language tag for localized strings. Default "cs".
	Language string `yaml:"language"`
	// Currency for prices. Default "CZK".
	Currency string `yaml:"currency"`
	// SystemName for canonical.Source.System. Default "pohoda".
	SystemName string `yaml:"system_name"`
}

func (c *Config) applyDefaults() {
	if c.Language == "" {
		c.Language = "cs"
	}
	if c.Currency == "" {
		c.Currency = "CZK"
	}
	if c.SystemName == "" {
		c.SystemName = "pohoda"
	}
	if c.Application == "" {
		c.Application = "integrace.local"
	}
	if c.FetchCategories == nil {
		t := true
		c.FetchCategories = &t
	}
	if c.PriceIncludesVAT == nil {
		t := true
		c.PriceIncludesVAT = &t
	}
	if c.VATRates == nil {
		c.VATRates = map[string]string{"high": "21", "low": "12", "third": "0", "none": "0"}
	}
}

// Validate checks the configuration.
func (c *Config) Validate() error {
	if c.URL == "" && c.Location == "" {
		return errors.New("pohoda: one of config.url (mServer) or config.location (export file) is required")
	}
	if c.URL != "" && c.Location != "" {
		return errors.New("pohoda: config.url and config.location are mutually exclusive")
	}
	return nil
}

// Option customises the adapter beyond Config.
type Option func(*Source)

// WithHTTPClient replaces http.DefaultClient for mServer mode.
func WithHTTPClient(hc *http.Client) Option {
	return func(s *Source) { s.httpClient = hc }
}

// Source implements integrace.Source for Pohoda.
type Source struct {
	cfg        Config
	httpClient *http.Client
}

// New builds the adapter.
func New(cfg Config, opts ...Option) (*Source, error) {
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := &Source{cfg: cfg, httpClient: http.DefaultClient}
	for _, o := range opts {
		o(s)
	}
	return s, nil
}

// openStock returns the reader with the stock (or full export) response.
func (s *Source) openStock(ctx context.Context) (io.ReadCloser, error) {
	if s.cfg.Location != "" {
		return os.Open(s.cfg.Location)
	}
	return s.mserverRequest(ctx, listStockRequest(s.cfg.ICO, s.cfg.Application))
}

// openCategories returns the category tree response, or nil when categories
// are not fetched (file mode parses categories from the same file).
func (s *Source) openCategories(ctx context.Context) (io.ReadCloser, error) {
	if s.cfg.Location != "" || !*s.cfg.FetchCategories {
		return nil, nil
	}
	return s.mserverRequest(ctx, listCategoryRequest(s.cfg.ICO, s.cfg.Application))
}

func info(systemName string) integrace.Info {
	return integrace.Info{
		Name:    systemName,
		Version: Version,
		Entities: []canonical.Kind{
			canonical.KindCategory, canonical.KindPriceList, canonical.KindWarehouse,
			canonical.KindManufacturer, canonical.KindParameterDef, canonical.KindUnit,
			canonical.KindProduct,
		},
		SupportsDelta: false,
	}
}

// Describe implements integrace.Source.
func (s *Source) Describe() integrace.Info { return info(s.cfg.SystemName) }

// Factory exposes the adapter to generic runners (the CLI).
func Factory() integrace.Factory {
	return integrace.Factory{
		Name:      "pohoda",
		Info:      func() integrace.Info { return info("pohoda") },
		NewConfig: func() any { return &Config{} },
		Open: func(_ context.Context, cfg any) (integrace.Source, error) {
			c, ok := cfg.(*Config)
			if !ok {
				return nil, fmt.Errorf("pohoda: unexpected config type %T", cfg)
			}
			return New(*c)
		},
	}
}

// vatRate resolves the symbolic Pohoda rate to a canonical VATRate.
func (s *Source) vatRate(symbolic string) canonical.VATRate {
	var level canonical.VATLevel
	switch strings.ToLower(symbolic) {
	case "high":
		level = canonical.VATStandard
	case "low", "third":
		level = canonical.VATReduced
	case "none":
		level = canonical.VATZero
	default:
		return canonical.VATRate{}
	}
	r := canonical.VATRate{Level: level}
	if pct, ok := s.cfg.VATRates[strings.ToLower(symbolic)]; ok {
		if d, err := parseDec(pct); err == nil {
			r.Percent = &d
		}
	}
	return r
}
