// Command example is a runnable demo of the reference Importer: it reads a
// Money S5 (S5Data) export with the moneys5 adapter (the reference adapter
// shipped in this module) and persists it into an in-memory MemStore, so you
// can see definition and product upserts, slug generation and the parallel
// writer pool without a real database. Money S5 emits no explicit deletes, so
// the delete/reconcile paths are covered by the package tests instead.
//
// Run from the example repository root:
//
//	go run ./cmd/example
//	go run ./cmd/example -f path/to/export.xml -workers 8
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime"

	"github.com/ViPErCZ/integration"
	"github.com/ViPErCZ/integration/example"
	"github.com/ViPErCZ/integration/example/adapters/moneys5"
	"github.com/ViPErCZ/integration/pipeline"
)

func main() {
	file := flag.String("f", "adapters/moneys5/testdata/export.xml", "Money S5 (S5Data) export")
	workers := flag.Int("workers", runtime.NumCPU(), "počet paralelních writerů")
	flag.Parse()

	src, err := moneys5.New(moneys5.Config{Location: *file})
	if err != nil {
		fmt.Fprintln(os.Stderr, "moneys5:", err)
		os.Exit(1)
	}

	store := example.NewMemStore()
	im := example.New(store, example.Options{
		Workers:           *workers,
		BatchSize:         500,
		SlugDedupInMemory: true, // demo katalog je malý
	})

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	sum, err := pipeline.Run(context.Background(), src, im,
		pipeline.WithLogger(logger),
		pipeline.WithRunInfo(integration.RunInfo{Mode: integration.ModeFull}),
	)

	fmt.Printf("processed=%d skipped=%d aborted=%v\n", sum.Processed, sum.Skipped, sum.Aborted)
	fmt.Printf("memstore: definice=%d produkty(upsert)=%d delete=%d reconcile-delete=%d\n",
		store.DefUpserts, store.ProductUpserts, store.Deletes, store.Reconciled)
	fmt.Printf("uloženo produktů=%d, unikátních slugů=%d\n", len(store.Products), len(store.SlugIndex))
	for key, sp := range store.Products {
		fmt.Printf("  %s → slug=%q\n", key, sp.Slug)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "chyba:", err)
		os.Exit(1)
	}
}
