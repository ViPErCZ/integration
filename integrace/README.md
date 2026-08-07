# integrace

Go framework pro **inbound integrace katalogových dat**: adaptery načtou data
z externích systémů (Money S5, Pohoda/mServer, XML feedy, ONIX 3.0), namapují
je na kanonický model, framework je zvaliduje a předá konzumentovi.
Persistence (DB, API, fronta) je věcí konzumenta.

```
Source (adapter, vlastní transport)
   │  iter.Seq2[canonical.Record, error]      ← streaming, O(1) paměti na záznam
   ▼
pipeline.Run:  transformy → validace → Consumer
```

## Vlastnosti

- **Streaming od začátku do konce** — feedy s miliony záznamů tečou přes
  pull-iterátory (`iter.Seq2`), bez bufferování celého souboru. Ověřeno
  benchmarkem: 2M záznamů ~ 58 000 položek/s na běžném notebooku.
- **Kanonický model** (`canonical`) — produkty s variantami, parametry,
  ceníky s množstevními cenami a platnostmi, vícesklad, kusovník, DPH
  symbolicky i procentem. Navržen podle reálií českých ERP.
- **Change semantika** — `Record{Op, Object}`: zdroj může hlásit
  insert/update/delete (ONIX `NotificationType`); delete nese jen identitu.
- **Validace** (`validate`) — výchozí pravidla (kódy, ceny, EAN checksum jako
  warning, jazyky, …), rozšiřitelné řetězením vlastních validátorů.
- **Error handling pro provoz** — přeskočitelné chyby per záznam
  (`RecordError`), politiky FailFast / CollectAndContinue s limity, JSONL
  report „kterých 37 záznamů selhalo a proč".
- **Adaptery se přidávají snadno** — implementace `integrace.Source` +
  1 řádek v registru CLI. Kontraktní testovací sada hlídá všechny adaptery
  (`adaptertest.RunContract`), golden testy hlídají mapování.

## Rychlý start (CLI)

Z kořene **framework** repa (`integrace/integrace/`):

```bash
go build ./cmd/integrace

# seznam adapterů
./integrace adapters

# import feedu → kanonické JSONL na stdout
./integrace run -c examples/genericxml.yaml -o -

# jen validace (exit 1 při chybách)
./integrace validate -c examples/genericxml.yaml

# jen produkty a kategorie, chybový report do souboru
./integrace run -c config.yaml -only products,categories -errors errors.jsonl
```

Konfigurace (YAML, `${ENV}` se expanduje) — **kompletní reference všech
voleb včetně configů adapterů: [docs/cli-config.md](docs/cli-config.md)**:

```yaml
source:
  adapter: pohoda            # genericxml | moneys5 | onix | pohoda
  config:                    # typovaný config konkrétního adapteru
    url: http://server:444
    username: ${POHODA_USER}
    password: ${POHODA_PASSWORD}
pipeline:
  error_policy: { type: collect, max_errors: 100 }
  log_level: info
output:
  path: "-"
errors:
  path: errors.jsonl
```

## Použití jako knihovna

```go
src, err := pohoda.New(pohoda.Config{
    URL: "http://server:444", Username: "u", Password: "p",
})
if err != nil { ... }

sum, err := pipeline.Run(ctx, src, mujConsumer,
    pipeline.WithValidator(validate.Chain(validate.Default(), mojePravidla)),
    pipeline.WithTransform(pipeline.FilterKinds(canonical.KindProduct)),
    pipeline.WithErrorPolicy(pipeline.CollectAndContinue{MaxErrors: 50}),
    pipeline.WithProgress(logProgress, 10*time.Second),
)
```

Konzument implementuje tři metody — `Begin` / `Consume` / `End` (transakční
životní cyklus; `End` dostane souhrn vč. `Summary.Err` a hodí se pro
commit/rollback). Pro hromadné zápisy je k dispozici `consumer.NewBatch`, pro
směrování podle druhu entity `consumer.Mux`, pro ladění `consumer.NewJSONL`.

Mapování na vlastní (SQL) entity, generování slugu, dedup a ukládání s logikou
insert/update/delete patří do **vlastního konzumenta v samostatné aplikaci**.
Referenční implementaci s paralelním dávkovým zápisem (plochá paměť i při
milionech produktů) najdeš v samostatném repu **`example`** (vedle tohoto repa);
framework si dotahuje přes `go.mod` (`require integrace.local` + při vývoji
`replace => ../integrace`). Jak je konzument postavený a jak si dodat `Storage`
pro svou DB vysvětluje [docs/consumer-guide.md](docs/consumer-guide.md).

## Adaptery

| Adapter      | Zdroj                                  | Transport            | Change ops |
|--------------|----------------------------------------|----------------------|-----------|
| `genericxml` | Heureka/Zboží-style XML feedy          | soubor / HTTP / gzip | ne        |
| `moneys5`    | Money S5 export (S5Data XML) ⚠         | soubor / HTTP(auth)  | ne        |
| `pohoda`     | Stormware Pohoda (mServer / export)    | mServer POST / soubor| ne        |
| `onix`       | ONIX for Books 3.x (reference tags)    | soubor / HTTP / gzip | **ano** (insert/update/delete) |

⚠ `moneys5`: názvy elementů odpovídají běžnému exportnímu profilu S5 — před
nasazením **ověřit proti reálnému exportu** (profily jsou konfigurovatelné),
viz doc komentář balíku.

Jak napsat nový adapter: [docs/adapter-guide.md](docs/adapter-guide.md).

## Struktura repozitáře

```
integrace.go, errors.go    kontrakty: Source, Consumer, Factory, RecordError
canonical/                 kanonický model (Product, Variant, Price, Stock, …)
validate/                  výchozí pravidla + Chain/ForKind + RefChecker
pipeline/                  Run, transformy, error policy, progress, metriky
consumer/                  jsonl, mux, multi, discard, batch
adapters/                  genericxml, moneys5, pohoda, onix
adaptertest/               kontraktní sada, golden harness, fakes
internal/xmlstream/        rychlý streamovací XML kurzor (RawToken, bez reflexe)
cmd/integrace/             referenční CLI
```

Modul frameworku má cestu `integrace.local` (placeholder — přejmenovatelný na
reálnou VCS cestu jedním sedem před publikací). Referenční konzument žije
v **samostatném repu `example`** (vedle tohoto), který framework importuje přes
`go.mod`; při lokálním vývoji propojeno `replace integrace.local => ../integrace`.

## Testy a benchmarky

Z kořene **framework** repa (`integrace/integrace/`):

```bash
go test ./...                 # vše včetně 2M zátěžového testu (~35 s)
go test ./... -short          # bez zátěžového testu
go test ./adapters/genericxml -bench BenchmarkRecords -run '^$'
go test ./adapters/... -update   # přegenerování golden souborů
```
