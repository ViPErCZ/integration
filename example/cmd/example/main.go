// Command example is a runnable demo of the reference Importer: it reads an
// ONIX file with the onix adapter (from the integrace framework) and persists
// it into an in-memory MemStore, so you can see upserts, an explicit delete
// (NotificationType 05), slug generation and the parallel writer pool without
// a real database.
//
// Run from the example repository root:
//
//	go run ./cmd/example
//	go run ./cmd/example -f path/to/onix.xml -workers 8
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime"

	"example"
	"integrace.local"
	"integrace.local/adapters/onix"
	"integrace.local/pipeline"
)

func main() {
	file := flag.String("f", "testdata/onix-sample.xml", "ONIX soubor")
	workers := flag.Int("workers", runtime.NumCPU(), "počet paralelních writerů")
	flag.Parse()

	src, err := onix.New(onix.Config{Location: *file})
	if err != nil {
		fmt.Fprintln(os.Stderr, "onix:", err)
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
		pipeline.WithRunInfo(integrace.RunInfo{Mode: integrace.ModeFull}),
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
