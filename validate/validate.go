// Package validate checks canonical records against invariants. The
// framework ships a default rule set (Default); integrators extend it by
// chaining their own validators:
//
//	v := validate.Chain(validate.Default(), validate.ForKind(
//	    func(ctx context.Context, p *canonical.Product) validate.Issues { ... }))
//
// Validators are op-aware: records with canonical.OpDelete carry skeleton
// objects and are validated for identity only.
package validate

import (
	"context"

	"github.com/ViPErCZ/integration/canonical"
)

// Validator inspects one record and returns all issues found.
type Validator interface {
	Validate(ctx context.Context, rec canonical.Record) Issues
}

// Func adapts a plain function to a Validator.
type Func func(ctx context.Context, rec canonical.Record) Issues

func (f Func) Validate(ctx context.Context, rec canonical.Record) Issues {
	return f(ctx, rec)
}

// Chain combines validators; the result aggregates issues from all of them.
func Chain(vs ...Validator) Validator {
	return Func(func(ctx context.Context, rec canonical.Record) Issues {
		var all Issues
		for _, v := range vs {
			all = append(all, v.Validate(ctx, rec)...)
		}
		return all
	})
}

// ForKind builds a validator that runs only on objects of type T (one of
// the canonical entity pointer types) and skips delete records.
func ForKind[T canonical.Object](f func(ctx context.Context, obj T) Issues) Validator {
	return Func(func(ctx context.Context, rec canonical.Record) Issues {
		if rec.Op == canonical.OpDelete {
			return nil
		}
		obj, ok := rec.Object.(T)
		if !ok {
			return nil
		}
		return f(ctx, obj)
	})
}
