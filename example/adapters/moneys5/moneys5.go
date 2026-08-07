// Package moneys5 is an adapter for Money S5 (Seyfor) catalog exports in
// the S5Data XML format: a SeznamArtiklu list of Artikl entities with
// nested price levels (Ceny/Cena per cenová hladina), per-warehouse stock
// (Zasoby/Zasoba), packaging units (Baleni), categories (Skupiny/Skupina),
// parameters and bill-of-materials (Slozeni — sady/komplety).
//
// One Artikl maps to one canonical Product with one Variant; per-warehouse
// stock becomes multiple Stock rows on that variant. Price levels become
// PriceList definition entities emitted on first sighting, as do
// warehouses, manufacturers, categories and parameter definitions.
//
// ⚠ Element names follow the common S5 XML export profile and MUST be
// verified against a real export from the customer's installation — S5
// export profiles are customisable. Mapping lives in decode.go; adjust
// there or extend Config when a deployment differs.
package moneys5

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
)

// Version of the adapter, reported via Describe.
const Version = "0.1.0"

// Config is the adapter configuration. Only Location is required.
type Config struct {
	// Location of the S5Data XML export: file path or http(s) URL. Gzip is
	// detected automatically.
	Location string `yaml:"location"`
	// Username/Password add HTTP basic auth for URL locations.
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	// Language tag for localized strings. Default "cs".
	Language string `yaml:"language"`
	// Currency used when a price row carries none. Default "CZK".
	Currency string `yaml:"currency"`
	// SystemName identifies the source in canonical.Source.System.
	// Default "moneys5".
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
		c.SystemName = "moneys5"
	}
}

// Validate checks the configuration.
func (c *Config) Validate() error {
	if c.Location == "" {
		return errors.New("moneys5: config.location is required")
	}
	return nil
}

// Option customises the adapter beyond Config.
type Option func(*Source)

// WithHTTPClient replaces http.DefaultClient for http(s) locations.
func WithHTTPClient(hc *http.Client) Option {
	return func(s *Source) { s.httpClient = hc }
}

// WithOpener replaces the transport entirely; the adapter reads the export
// from the returned reader.
func WithOpener(open func(ctx context.Context) (io.ReadCloser, error)) Option {
	return func(s *Source) { s.open = open }
}

// Source implements integration.Source for Money S5 exports.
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
			return nil, fmt.Errorf("moneys5: GET %s: unexpected status %s", loc, resp.Status)
		}
		return resp.Body, nil
	}
	return os.Open(loc)
}

func info(systemName string) integration.Info {
	return integration.Info{
		Name:    systemName,
		Version: Version,
		Entities: []canonical.Kind{
			canonical.KindPriceList, canonical.KindWarehouse, canonical.KindCategory,
			canonical.KindManufacturer, canonical.KindParameterDef, canonical.KindUnit,
			canonical.KindProduct,
		},
		SupportsDelta: false,
	}
}

// Describe implements integration.Source.
func (s *Source) Describe() integration.Info { return info(s.cfg.SystemName) }

// Factory exposes the adapter to generic runners (the CLI).
func Factory() integration.Factory {
	return integration.Factory{
		Name:      "moneys5",
		Info:      func() integration.Info { return info("moneys5") },
		NewConfig: func() any { return &Config{} },
		Open: func(_ context.Context, cfg any) (integration.Source, error) {
			c, ok := cfg.(*Config)
			if !ok {
				return nil, fmt.Errorf("moneys5: unexpected config type %T", cfg)
			}
			return New(*c)
		},
	}
}
