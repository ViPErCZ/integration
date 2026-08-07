package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunEndToEnd exercises config loading, the registry, the pipeline and
// JSONL output over the genericxml fixture feed.
func TestRunEndToEnd(t *testing.T) {
	dir := t.TempDir()

	feed := filepath.Join(dir, "feed.xml")
	mustCopy(t, "../../adapters/genericxml/testdata/heureka.xml", feed)

	out := filepath.Join(dir, "out.jsonl")
	errs := filepath.Join(dir, "errors.jsonl")
	cfgPath := filepath.Join(dir, "config.yaml")
	cfg := `
source:
  adapter: genericxml
  config:
    location: ${FEED_LOCATION}
pipeline:
  log_level: error
output:
  path: ` + out + `
errors:
  path: ` + errs + `
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FEED_LOCATION", feed) // also covers ${ENV} expansion

	if err := cmdRun(context.Background(), []string{"-c", cfgPath}, false); err != nil {
		t.Fatalf("cmdRun: %v", err)
	}

	lines := readLines(t, out)
	if len(lines) == 0 {
		t.Fatal("no JSONL output")
	}
	kinds := map[string]int{}
	for _, ln := range lines {
		var env struct {
			Op   string `json:"op"`
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal([]byte(ln), &env); err != nil {
			t.Fatalf("invalid JSONL line: %v\n%s", err, ln)
		}
		if env.Op != "upsert" {
			t.Errorf("op = %q", env.Op)
		}
		kinds[env.Kind]++
	}
	if kinds["product"] != 2 || kinds["category"] != 4 {
		t.Errorf("kinds = %v", kinds)
	}

	errLines := readLines(t, errs)
	if len(errLines) != 2 { // missing ITEM_ID + unparsable price
		t.Errorf("error report has %d lines, want 2:\n%s", len(errLines), strings.Join(errLines, "\n"))
	}
}

func TestValidateFailsOnBrokenFeed(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfg := `
source:
  adapter: genericxml
  config:
    location: ../../adapters/genericxml/testdata/heureka.xml
pipeline:
  log_level: error
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	err := cmdRun(context.Background(), []string{"-c", cfgPath}, true)
	if err == nil || !strings.Contains(err.Error(), "validace") {
		t.Fatalf("validate should fail on the fixture's broken records, got: %v", err)
	}
}

func TestUnknownAdapter(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte("source:\n  adapter: nope\n"), 0o644)
	err := cmdRun(context.Background(), []string{"-c", cfgPath}, false)
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("got: %v", err)
	}
}

func mustCopy(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		if len(sc.Bytes()) > 0 {
			lines = append(lines, sc.Text())
		}
	}
	return lines
}
