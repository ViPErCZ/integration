package main

import (
	"fmt"
	"os"
	"regexp"

	"gopkg.in/yaml.v3"
)

// fileConfig mirrors the YAML configuration file:
//
//	source:
//	  adapter: genericxml
//	  config:            # adapter-specific, decoded into Factory.NewConfig()
//	    location: https://example.cz/feed.xml
//	pipeline:
//	  error_policy:
//	    type: collect    # collect | fail_fast
//	    max_errors: 100
//	    max_ratio: 0     # 0..1
//	  log_level: info    # debug | info | warn | error
//	  reference_check: false
//	output:
//	  path: "-"          # JSONL output: "-" = stdout, empty = discard
//	errors:
//	  path: ""           # JSONL error report file; empty = log only
//
// ${VAR} placeholders anywhere in the file expand from the environment
// before parsing.
type fileConfig struct {
	Source struct {
		Adapter string    `yaml:"adapter"`
		Config  yaml.Node `yaml:"config"`
	} `yaml:"source"`
	Pipeline struct {
		ErrorPolicy struct {
			Type      string  `yaml:"type"`
			MaxErrors int     `yaml:"max_errors"`
			MaxRatio  float64 `yaml:"max_ratio"`
		} `yaml:"error_policy"`
		LogLevel       string `yaml:"log_level"`
		ReferenceCheck bool   `yaml:"reference_check"`
	} `yaml:"pipeline"`
	Output struct {
		Path string `yaml:"path"`
	} `yaml:"output"`
	Errors struct {
		Path string `yaml:"path"`
	} `yaml:"errors"`
}

var envPattern = regexp.MustCompile(`\$\{(\w+)\}`)

func loadConfig(path string) (*fileConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	expanded := envPattern.ReplaceAllStringFunc(string(raw), func(m string) string {
		return os.Getenv(m[2 : len(m)-1])
	})

	var cfg fileConfig
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if cfg.Source.Adapter == "" {
		return nil, fmt.Errorf("%s: source.adapter is required", path)
	}
	if cfg.Output.Path == "" {
		cfg.Output.Path = "-"
	}
	return &cfg, nil
}
