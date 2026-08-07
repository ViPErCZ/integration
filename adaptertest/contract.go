package adaptertest

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/consumer"
	"github.com/ViPErCZ/integration/validate"
)

// ContractOption tweaks the contract suite for sources that legitimately
// deviate from a default expectation.
type ContractOption func(*contractCfg)

type contractCfg struct {
	run                   integration.RunInfo
	allowValidationErrors bool
}

// WithContractRunInfo sets the RunInfo used by the suite (default: full run).
func WithContractRunInfo(run integration.RunInfo) ContractOption {
	return func(c *contractCfg) { c.run = run }
}

// AllowValidationErrors skips the "every record passes validate.Default()"
// check, for fixtures that intentionally contain broken records.
func AllowValidationErrors() ContractOption {
	return func(c *contractCfg) { c.allowValidationErrors = true }
}

// RunContract asserts the documented Source contract. Every adapter should
// have a test calling it with a fixture-backed source:
//
//	func TestContract(t *testing.T) {
//	    adaptertest.RunContract(t, func(t *testing.T) integration.Source {
//	        return newFixtureSource(t)
//	    })
//	}
//
// open is called once per subtest so each check gets a fresh source.
func RunContract(t *testing.T, open func(t *testing.T) integration.Source, opts ...ContractOption) {
	t.Helper()
	cfg := contractCfg{run: integration.RunInfo{Mode: integration.ModeFull}}
	for _, o := range opts {
		o(&cfg)
	}

	t.Run("describe", func(t *testing.T) {
		src := open(t)
		info := src.Describe()
		if info.Name == "" {
			t.Error("Describe().Name is empty")
		}
		if len(info.Entities) == 0 {
			t.Error("Describe().Entities is empty")
		}
	})

	t.Run("deterministic", func(t *testing.T) {
		first := drainSerialized(t, open(t), cfg.run)
		second := drainSerialized(t, open(t), cfg.run)
		if !bytes.Equal(first, second) {
			t.Error("two runs over the same input produced different streams; adapters must not leak map iteration order or other nondeterminism")
		}
	})

	t.Run("record errors are typed and identified", func(t *testing.T) {
		src := open(t)
		var yields []error
		for _, err := range src.Records(context.Background(), cfg.run) {
			yields = append(yields, err)
		}
		// Every error after which iteration continued must be a *RecordError
		// with at least one locator field filled.
		for i, err := range yields {
			if err == nil {
				continue
			}
			terminal := i == len(yields)-1
			var recErr *integration.RecordError
			if errors.As(err, &recErr) {
				if recErr.ID == "" && recErr.Source == "" {
					t.Errorf("yield %d: *RecordError without ID or Source — operators cannot locate the record: %v", i, err)
				}
				continue
			}
			if !terminal {
				t.Errorf("yield %d: iteration continued after a non-*RecordError error: %v", i, err)
			}
		}
	})

	t.Run("emitted records are valid", func(t *testing.T) {
		if cfg.allowValidationErrors {
			t.Skip("validation errors allowed by option")
		}
		src := open(t)
		v := validate.Default()
		ctx := context.Background()
		i := -1
		for rec, err := range src.Records(ctx, cfg.run) {
			i++
			if err != nil {
				continue
			}
			if issues := v.Validate(ctx, rec).Errors(); len(issues) > 0 {
				t.Errorf("record %d (%s %q) fails default validation: %v",
					i, rec.Object.ObjectKind(), rec.Object.ObjectCode(), issues)
			}
		}
	})

	t.Run("early break releases the iterator", func(t *testing.T) {
		src := open(t)
		// Breaking after the first yield must return control promptly; a
		// hang here fails via the test timeout. Cleanup is the adapter's
		// defer duty inside the seq function.
		for range src.Records(context.Background(), cfg.run) {
			break
		}
	})

	t.Run("cancellation stops the stream", func(t *testing.T) {
		src := open(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var last error
		n := 0
		for _, err := range src.Records(ctx, cfg.run) {
			last = err
			n++
			if n > 1000 {
				t.Fatal("stream keeps yielding after context cancellation")
			}
		}
		if n == 0 {
			t.Error("cancelled stream yielded nothing; contract requires yielding ctx.Err() as the final error")
		} else if !errors.Is(last, context.Canceled) {
			t.Errorf("final yield after cancellation should be context.Canceled, got: %v", last)
		}
	})
}

func drainSerialized(t *testing.T, src integration.Source, run integration.RunInfo) []byte {
	t.Helper()
	var buf bytes.Buffer
	jl := consumer.NewJSONL(&buf)
	ctx := context.Background()
	for rec, err := range src.Records(ctx, run) {
		if err != nil {
			buf.WriteString("error: " + err.Error() + "\n")
			continue
		}
		if cerr := jl.Consume(ctx, rec); cerr != nil {
			t.Fatalf("serialising record: %v", cerr)
		}
	}
	return buf.Bytes()
}
