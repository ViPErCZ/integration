# Jak napsat consumer (mapování na vlastní entity + ukládání)

Framework končí u **zvalidovaného streamu** `canonical.Record`. Mapování na
tvoje (SQL) entity, byznys logika (slug, dedup) a ukládání s logikou
insert/update/delete jsou prací **konzumenta** — `integrace.Consumer`. Ten
žije ve **vlastním repu/modulu**, který si framework dotahuje jako závislost
(`require integrace.local` + při vývoji `replace => ../integrace`).

Referenční implementaci najdeš v samostatném repu **`example`** (modul `example`,
balík `example`). Tenhle dokument vysvětluje, jak je postavená a proč.

## Kde co je

```
ONIX/Heureka → Source (adapter) → pipeline (transform → validace)
   → canonical.Record{Op, Object}  →  Consumer:
        Begin   – start importu (runID, otevření writerů)
        Consume – jeden záznam: map → slug → zařadit k zápisu
        End     – dokončení: rekonciliace mazání (jen při úspěchu)
```

`Consumer` má tři metody (`integrace.go`):

```go
type Consumer interface {
    Begin(ctx, src Info, run RunInfo) error
    Consume(ctx, rec canonical.Record) error
    End(ctx, sum Summary) error
}
```

Pro směrování podle druhu entity jde použít `consumer.Mux`, pro hromadné
zápisy `consumer.NewBatch`. Referenční `Importer` ale dělá obojí sám
(type-switch + vlastní dávkování), protože potřebuje sdílený stav (worker
pool, runID) napříč životním cyklem.

## Tři byznys problémy a jak je řešit

### Dedup definic (parametry, kategorie, ceníky…) — skoro zadarmo

Adapter emituje `ParameterDefinition`, `Category`, `PriceList`, `Warehouse`,
`Manufacturer`, `Unit` jako **samostatné záznamy před produkty** a každou
definici v běhu jen jednou. Consumer je jen idempotentně upsertne. „Už
takový parametr mám → nezakládám" tedy řeší **unikátní klíč v DB**
(`INSERT … ON CONFLICT DO UPDATE`), ne dotaz-pak-insert. V `Importer` jdou
definice do `Storage.UpsertDefinitions`.

### Slug — vlastnost tvojí entity, ne kanonického modelu

Kanonický model slug nemá; generuješ ho v konzumentu. `example.Slugify`
transliteruje diakritiku (`Dějiny → dejiny`) — pozor, to je něco jiného než
„code-slug" v adapterech, který diakritiku **drží** (stabilní zdrojový kód).

Unikátnost slugu má dvě úrovně:
- **DB UNIQUE index** (doporučeno pro miliony produktů) — `Importer` přidělí
  holý slug a o jeho unikátnost se stará databáze. Žádná paměť navíc.
- **In-memory dedup v běhu** (`Options.SlugDedupInMemory`) — přesný suffix
  `-2`/`-3` už při dispatchi. Zapínej jen pro malé/střední katalogy; u 3M by
  množina slugů stála stovky MB.

### insert / update / delete

- **ONIX** nese operaci přímo: `rec.Op` (z `NotificationType` — 03 insert,
  04 update, 05 delete). Delete je „kostra" jen s `Code`+`Source` →
  `ProductWriter.DeleteByCode`. Ostatní → upsert.
- **Feedy bez operací** (Heureka) mají `rec.Op == OpUpsert`; mazání se řeší
  **rekonciliací** podle `RunInfo.Mode`: ve `ModeFull` platí „co ve feedu
  nepřišlo, smaž". Škáluje přes **run-stamp** — každý upsert orazítkuje řádek
  `runID`, na konci jediné `DELETE WHERE last_run <> runID`
  (`Storage.DeleteProductsNotSeen`). Žádný seznam milionů kódů v paměti.

## Výkonový model (proč to vypadá, jak to vypadá)

Úzké hrdlo importu **není XML parser, ale zápis do DB**. Návrh `Importer`u:

1. **Serijní dispatcher + paralelní workeři.** `Consume` (volá pipeline
   serijně) jen levně zařadí záznam do bufferovaného kanálu a vrátí se →
   parsování běží souběžně se zápisem. Plný kanál = **backpressure**, takže
   paměť zůstane omezená.
2. **Bulk dávky.** Každý worker plní dávku (default 500) a zapisuje ji
   `ProductWriter.UpsertBatch` — multi-row `INSERT`/`COPY`, ne řádek po řádku.
3. **Partition `hash(Code) % N`** do nezávislých „lanes". Stejný kód jde vždy
   ke stejnému workerovi → zachované pořadí update/delete a žádné zamykání
   mezi workery.
4. **Plochá paměť.** `O(workers × batch + buffery kanálů)`, nezávislá na
   velikosti katalogu. Ověřeno: 3M ONIX produktů → ~18 MB růstu haldy.
5. **Definice se neparalelizují** — je jich málo a produkty je referencují;
   upsertují se serijně a flushnou **dřív**, než se zařadí produkt, který je
   následuje (jinak hrozí porušení cizích klíčů).

Doladění: `Options.Workers` (default `runtime.NumCPU()`; nastav DB pool
alespoň na tolik), `Options.BatchSize`, `Options.QueueSize`.

### Žádná jedna velká transakce

Při milionech řádků je „otevři tx v `Begin`, commitni v `End`" anti-pattern
(obří WAL, zámky, paměť). `Importer` proto spoléhá na **idempotentní
průběžné commity per dávka** + run-stamp. Když běh spadne v půlce, část je
zapsaná a re-run je bezpečný (vše je upsert podle klíče).

Pojistka mazání: `End` dostává `Summary.Err`. Destruktivní rekonciliace
(`DeleteProductsNotSeen`) se spustí **jen když `sum.Err == nil`** a žádný
worker neselhal. Aborted import nikdy nepokácí katalog.

## Co musíš dodat ty: `Storage`

`Importer` dělá veškerou souběžnost; tvoje `Storage` dělá **jen SQL**:

```go
type Storage interface {
    BeginRun(ctx, runID string, mode integrace.Mode) error
    UpsertDefinitions(ctx, objs []canonical.Object) error      // ON CONFLICT DO UPDATE
    NewProductWriter(ctx) (ProductWriter, error)               // 1 spojení / worker
    DeleteProductsNotSeen(ctx, system, runID string) (int, error)
}
type ProductWriter interface {
    UpsertBatch(ctx, batch []ProductWrite) error               // multi-row upsert, razítko runID
    DeleteByCode(ctx, system string, codes []string) error
    Close(ctx) error
}
```

Doporučení k SQL implementaci:
- Upsert produktů přes `INSERT ... ON CONFLICT (system, code) DO UPDATE`,
  sloupec `last_run` nastavený na `runID`.
- `slug` s `UNIQUE` indexem; kolizi řeš v `UpsertBatch` (suffix) nebo
  zapni `Options.SlugDedupInMemory` pro menší katalogy.
- `DeleteProductsNotSeen` = `DELETE FROM products WHERE system = $1 AND last_run <> $2`
  (nebo `UPDATE … SET active=false`).
- Resoluci kódů na cizí klíče (kategorie, parametry) dělej uvnitř implementace
  — `Importer` ti předává kanonické objekty s kódy.

Referenční `MemStore` (`memstore.go` v repu example) je in-memory, mutexem
chráněná implementace pro testy a demo.

## Spuštění a testování

```bash
# v repu example:
go run ./cmd/example                  # demo nad ONIX fixturou → MemStore
go test -race -short ./...          # -race je u souběžného consumeru povinný
go test -bench . -benchmem ./...    # propustnost a alokace
go test -run Test3MProducts ./...   # 3M import: throughput + plochá paměť
```

Testy používají `adaptertest.FakeSource`/`FakeConsumer` z frameworku pro
řízené scénáře (slug dedup, rekonciliace, abort) a reálný `onix` adapter pro
end-to-end mapování.

## Wiring v kostce

```go
src, _ := onix.New(onix.Config{Location: "katalog.xml"})
store := mystore.New(db)                       // tvoje SQL implementace Storage
im := example.New(store, example.Options{Workers: 8, BatchSize: 1000})
sum, err := pipeline.Run(ctx, src, im,
    pipeline.WithRunInfo(integrace.RunInfo{Mode: integrace.ModeFull}))
```
