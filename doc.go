// Package integration is a framework for inbound catalog-data integrations:
// adapters load data from external systems (ERPs such as Money S5, or
// arbitrary XML/CSV feeds), map it to the canonical model in
// package canonical, and the pipeline validates the records and hands them
// to a Consumer. Persistence is the consumer's job.
//
// # Architecture
//
//	Source (adapter, owns transport)
//	   │  iter.Seq2[canonical.Record, error]   — streaming, O(1) memory/record
//	   ▼
//	pipeline.Run: transforms → validation → Consumer
//
// The root package defines only the contracts (Source, Consumer, Factory,
// RecordError). Orchestration lives in package pipeline, the data model in
// package canonical, validation rules in package validate, reusable
// consumers in package consumer and the adapter test kit in package
// adaptertest.
//
// # Writing an adapter
//
// An adapter is a package under adapters/ that implements Source. The
// contract, in full:
//
//  1. Transport belongs to the adapter. Fetch your data however the source
//     requires (HTTP, file, FTP, SOAP, mServer) inside Records; start I/O
//     lazily on first iteration, never in the constructor or Describe.
//
//  2. Construction is a plain typed constructor:
//     New(cfg Config, opts ...Option) (*Source, error). Expose a
//     Factory() integration.Factory for generic runners (the CLI).
//
//  3. Records returns a single-use stream. Yield (rec, nil) for data,
//     (Record{}, *RecordError) for skippable per-record problems — fill in
//     Kind, ID and Source so operators can locate the record — and any
//     other error to abort. Check ctx between records and yield ctx.Err()
//     when cancelled. Release all resources when the iterator returns,
//     including after an early break (use defer inside the seq function).
//
//  4. Map into canonical types completely: identity from the source's
//     natural key into Code, technical keys into Source.ID, leftovers into
//     Custom under a namespaced key ("moneys5.cleneni"). Emit definition
//     entities before products, parents before children, when the format
//     allows.
//
//  5. Report change semantics when the source has them: set Record.Op
//     (insert/update/delete); deletes carry a skeleton object with identity
//     only. Otherwise leave Op zero (upsert).
//
//  6. Determinism: a fixed input must produce an identical stream (no map
//     iteration order leaks). The contract suite in package adaptertest
//     checks this, along with cancellation and resource handling — run it:
//
//     func TestContract(t *testing.T) {
//     adaptertest.RunContract(t, func(t *testing.T) integration.Source { ... })
//     }
//
// Performance expectations: feeds reach millions of records. Decode XML
// with streaming token cursors (internal/xmlstream), avoid reflection-based
// DecodeElement on hot paths, allocate maps and slices only when the source
// provides data. Once a record is yielded it belongs to the consumer —
// never reuse or mutate it afterwards.
package integration
