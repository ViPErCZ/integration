package consumer

import (
	"context"
	"encoding/json"
	"io"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/canonical"
)

// JSONL writes one JSON object per record: {"op","kind","object"}. It is
// the debug/inspection consumer used by the reference CLI; the output is
// deterministic (encoding/json sorts map keys), which also makes it the
// serialisation behind golden-file tests.
type JSONL struct {
	enc *json.Encoder
}

// NewJSONL writes JSON Lines to w. The caller owns w (closing, buffering).
func NewJSONL(w io.Writer) *JSONL {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return &JSONL{enc: enc}
}

type jsonlEnvelope struct {
	Op     canonical.ChangeOp `json:"op"`
	Kind   canonical.Kind     `json:"kind"`
	Object canonical.Object   `json:"object"`
}

func (j *JSONL) Begin(context.Context, integration.Info, integration.RunInfo) error { return nil }

func (j *JSONL) Consume(_ context.Context, rec canonical.Record) error {
	op := rec.Op
	if op == canonical.OpUpsert {
		op = "upsert" // explicit in output; zero value is for Go code only
	}
	return j.enc.Encode(jsonlEnvelope{Op: op, Kind: rec.Object.ObjectKind(), Object: rec.Object})
}

func (j *JSONL) End(context.Context, integration.Summary) error { return nil }
