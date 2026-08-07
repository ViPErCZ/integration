// Package onix is an adapter for ONIX for Books 3.x messages (reference
// tags, not short tags). It is the framework's first source with native
// change semantics: <NotificationType> maps to canonical.ChangeOp —
// 01/02/03 (early/advance/confirmed) → OpInsert, 04 (update) → OpUpdate,
// 05 (delete) → OpDelete with a skeleton record carrying identity only.
//
// Mapping overview (one <Product> = one canonical Product with one Variant):
//
//	RecordReference            → Code (Source.ID as well)
//	ProductIdentifier 03/15    → EANs (GTIN-13 / ISBN-13)
//	TitleDetail 01 TitleText   → Name (language from <Language> role 01)
//	Contributor A01 PersonName → parameter "author"
//	TextContent 03             → Description
//	SupportingResource 01      → front cover Media
//	Publisher                  → Manufacturer
//	Subject                    → flat Categories
//	Measure 08                 → Weight (grams → kg)
//	SupplyDetail Price         → Price rows; price list per ONIX PriceType
//	SupplyDetail Stock OnHand  → Stock.Quantity; warehouse per supplier
//	ProductAvailability        → Stock.Availability (List 65 condensed)
package onix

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

// Config is the adapter configuration. Only Location is required.
type Config struct {
	// Location of the ONIX message: file path or http(s) URL. Gzip is
	// detected automatically.
	Location string `yaml:"location"`
	// Username/Password add HTTP basic auth for URL locations.
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	// Language used when a product carries no <Language>. Default "cs".
	Language string `yaml:"language"`
	// SystemName for canonical.Source.System. Default "onix".
	SystemName string `yaml:"system_name"`
}

func (c *Config) applyDefaults() {
	if c.Language == "" {
		c.Language = "cs"
	}
	if c.SystemName == "" {
		c.SystemName = "onix"
	}
}

// Validate checks the configuration.
func (c *Config) Validate() error {
	if c.Location == "" {
		return errors.New("onix: config.location is required")
	}
	return nil
}

// Option customises the adapter beyond Config.
type Option func(*Source)

// WithHTTPClient replaces http.DefaultClient for http(s) locations.
func WithHTTPClient(hc *http.Client) Option {
	return func(s *Source) { s.httpClient = hc }
}

// WithOpener replaces the transport entirely.
func WithOpener(open func(ctx context.Context) (io.ReadCloser, error)) Option {
	return func(s *Source) { s.open = open }
}

// Source implements integrace.Source for ONIX messages.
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
		if s.cfg.Username != "" {
			req.SetBasicAuth(s.cfg.Username, s.cfg.Password)
		}
		resp, err := s.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("onix: GET %s: unexpected status %s", loc, resp.Status)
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
func (s *Source) Describe() integrace.Info { return info(s.cfg.SystemName) }

// Factory exposes the adapter to generic runners (the CLI).
func Factory() integrace.Factory {
	return integrace.Factory{
		Name:      "onix",
		Info:      func() integrace.Info { return info("onix") },
		NewConfig: func() any { return &Config{} },
		Open: func(_ context.Context, cfg any) (integrace.Source, error) {
			c, ok := cfg.(*Config)
			if !ok {
				return nil, fmt.Errorf("onix: unexpected config type %T", cfg)
			}
			return New(*c)
		},
	}
}
