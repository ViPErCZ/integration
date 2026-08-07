package adaptertest

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/consumer"
)

var update = flag.Bool("update", false, "rewrite golden files with current output")

// Golden drains the source and compares its JSONL serialisation with the
// golden file. Run tests with -update to (re)generate the file. Errors
// yielded by the stream are serialised too, so mapping regressions AND
// error-behaviour regressions are both caught.
func Golden(t *testing.T, src integration.Source, run integration.RunInfo, goldenPath string) {
	t.Helper()

	var buf bytes.Buffer
	jl := consumer.NewJSONL(&buf)
	ctx := context.Background()
	for rec, err := range src.Records(ctx, run) {
		if err != nil {
			fmt.Fprintf(&buf, "{\"error\":%q}\n", err.Error())
			continue
		}
		if cerr := jl.Consume(ctx, rec); cerr != nil {
			t.Fatalf("serialising record: %v", cerr)
		}
	}

	if *update {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatalf("creating golden dir: %v", err)
		}
		if err := os.WriteFile(goldenPath, buf.Bytes(), 0o644); err != nil {
			t.Fatalf("writing golden file: %v", err)
		}
		t.Logf("golden file updated: %s", goldenPath)
		return
	}

	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("reading golden file (run with -update to create it): %v", err)
	}
	if bytes.Equal(want, buf.Bytes()) {
		return
	}

	wantLines := bytes.Split(want, []byte("\n"))
	gotLines := bytes.Split(buf.Bytes(), []byte("\n"))
	for i := 0; i < len(wantLines) || i < len(gotLines); i++ {
		var w, g []byte
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if !bytes.Equal(w, g) {
			t.Fatalf("golden mismatch at line %d:\n want: %s\n got:  %s\n(run with -update to accept the new output)", i+1, w, g)
		}
	}
	t.Fatalf("golden mismatch (lengths differ: want %d, got %d bytes)", len(want), buf.Len())
}
