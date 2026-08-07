package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
	"github.com/ViPErCZ/integration/consumer"
	"github.com/ViPErCZ/integration/pipeline"
	"github.com/ViPErCZ/integration/validate"
)

func cmdRun(ctx context.Context, args []string, validateOnly bool) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	configPath := fs.String("c", "", "cesta ke konfiguračnímu YAML (povinné)")
	mode := fs.String("mode", "full", "režim běhu: full | delta")
	since := fs.String("since", "", "pro delta: RFC3339 čas poslední synchronizace")
	only := fs.String("only", "", "omezit na druhy entit, čárkou oddělené (products,categories,...)")
	outPath := fs.String("o", "", "JSONL výstup: cesta nebo '-' pro stdout (přepíše config)")
	errPath := fs.String("errors", "", "JSONL report chyb (přepíše config)")
	verbose := fs.Bool("v", false, "podrobné logování (debug)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *configPath == "" {
		return fmt.Errorf("chybí -c config.yaml")
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	if *outPath != "" {
		cfg.Output.Path = *outPath
	}
	if *errPath != "" {
		cfg.Errors.Path = *errPath
	}

	// Logger to stderr; stdout stays clean for JSONL data.
	level := parseLevel(cfg.Pipeline.LogLevel)
	if *verbose {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	// Source from the registry.
	factory, err := findFactory(cfg.Source.Adapter)
	if err != nil {
		return err
	}
	adapterCfg := factory.NewConfig()
	if cfg.Source.Config.Kind != 0 {
		if err := cfg.Source.Config.Decode(adapterCfg); err != nil {
			return fmt.Errorf("source.config pro %s: %w", factory.Name, err)
		}
	}
	src, err := factory.Open(ctx, adapterCfg)
	if err != nil {
		return err
	}

	// RunInfo from flags.
	run := integration.RunInfo{Mode: integration.Mode(*mode)}
	if run.Mode != integration.ModeFull && run.Mode != integration.ModeDelta {
		return fmt.Errorf("neplatný -mode %q", *mode)
	}
	if *since != "" {
		t, err := time.Parse(time.RFC3339, *since)
		if err != nil {
			return fmt.Errorf("neplatný -since: %w", err)
		}
		run.Since = t
	}
	if *only != "" {
		for _, k := range strings.Split(*only, ",") {
			kind, err := parseKind(strings.TrimSpace(k))
			if err != nil {
				return err
			}
			run.Include = append(run.Include, kind)
		}
	}

	// Output consumer.
	var cons integration.Consumer = consumer.Discard{}
	if !validateOnly && cfg.Output.Path != "" {
		w, closeFn, err := openOutput(cfg.Output.Path)
		if err != nil {
			return err
		}
		defer closeFn()
		cons = consumer.NewJSONL(w)
	}

	// Error sinks: slog always, JSONL report when configured.
	var sink pipeline.ErrorSink = pipeline.SlogSink{Logger: logger}
	if cfg.Errors.Path != "" {
		f, err := os.Create(cfg.Errors.Path)
		if err != nil {
			return fmt.Errorf("errors report: %w", err)
		}
		defer f.Close()
		sink = pipeline.MultiSink{sink, newJSONLSink(f)}
	}

	opts := []pipeline.Option{
		pipeline.WithRunInfo(run),
		pipeline.WithLogger(logger),
		pipeline.WithErrorSink(sink),
		pipeline.WithErrorPolicy(buildPolicy(cfg)),
		pipeline.WithProgress(func(p pipeline.Progress) {
			logger.Info("progress", "processed", p.Processed, "skipped", p.Skipped, "elapsed", p.Elapsed.Round(time.Second))
		}, 10*time.Second),
	}
	if cfg.Pipeline.ReferenceCheck {
		opts = append(opts, pipeline.WithReferenceCheck())
	}

	sum, runErr := pipeline.Run(ctx, src, cons, opts...)

	status := "ok"
	if sum.Aborted {
		status = "aborted"
	}
	fmt.Fprintf(os.Stderr, "\n%s: %s processed=%d skipped=%d dropped=%d issues=%d in %s\n",
		factory.Name, status, sum.Processed, sum.Skipped, sum.Dropped, sum.Issues,
		sum.Finished.Sub(sum.Started).Round(time.Millisecond))

	if runErr != nil {
		return runErr
	}
	if validateOnly && sum.Skipped > 0 {
		return fmt.Errorf("validace: %d záznamů s chybami", sum.Skipped)
	}
	return nil
}

func buildPolicy(cfg *fileConfig) pipeline.ErrorPolicy {
	switch cfg.Pipeline.ErrorPolicy.Type {
	case "fail_fast":
		return pipeline.FailFast{}
	case "collect", "":
		p := pipeline.CollectAndContinue{
			MaxErrors: cfg.Pipeline.ErrorPolicy.MaxErrors,
			MaxRatio:  cfg.Pipeline.ErrorPolicy.MaxRatio,
		}
		if p.MaxErrors == 0 && p.MaxRatio == 0 {
			p.MaxErrors = 100
		}
		return p
	default:
		return pipeline.CollectAndContinue{MaxErrors: 100}
	}
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

var kindAliases = map[string]canonical.Kind{
	"products": canonical.KindProduct, "product": canonical.KindProduct,
	"categories": canonical.KindCategory, "category": canonical.KindCategory,
	"manufacturers": canonical.KindManufacturer, "manufacturer": canonical.KindManufacturer,
	"parameters": canonical.KindParameterDef, "parameter_definitions": canonical.KindParameterDef,
	"price_lists": canonical.KindPriceList, "pricelists": canonical.KindPriceList,
	"warehouses": canonical.KindWarehouse, "warehouse": canonical.KindWarehouse,
	"units": canonical.KindUnit, "unit": canonical.KindUnit,
}

func parseKind(s string) (canonical.Kind, error) {
	if k, ok := kindAliases[strings.ToLower(s)]; ok {
		return k, nil
	}
	return "", fmt.Errorf("neznámý druh entity %q", s)
}

func openOutput(path string) (io.Writer, func(), error) {
	if path == "-" {
		return os.Stdout, func() {}, nil
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, nil, err
	}
	return f, func() { f.Close() }, nil
}

// jsonlSink writes the machine-readable error report: one JSON object per
// skipped record or validation issue.
type jsonlSink struct {
	enc *json.Encoder
}

func newJSONLSink(w io.Writer) *jsonlSink {
	return &jsonlSink{enc: json.NewEncoder(w)}
}

func (s *jsonlSink) RecordError(_ context.Context, err *integration.RecordError) {
	s.enc.Encode(map[string]any{
		"type": "record_error", "kind": err.Kind, "id": err.ID,
		"source": err.Source, "error": err.Err.Error(),
	})
}

func (s *jsonlSink) ValidationIssue(_ context.Context, rec canonical.Record, issue validate.Issue) {
	var kind canonical.Kind
	var id string
	if rec.Object != nil {
		kind = rec.Object.ObjectKind()
		id = rec.Object.ObjectCode()
	}
	s.enc.Encode(map[string]any{
		"type": "validation_issue", "severity": issue.Severity, "kind": kind, "id": id,
		"path": issue.Path, "code": issue.Code, "message": issue.Message,
	})
}
