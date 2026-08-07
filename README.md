# integration

Go nástroje pro **inbound integrace katalogových dat** — od načtení a validace
zdrojů až po prioritní slučování polí z více zdrojů při zápisu do databáze.

**🇨🇿 [Česky](#česky) · 🇬🇧 [English](#english)**

---

## Česky

Monorepo se třemi Go moduly, každý použitelný samostatně:

| Modul | Co dělá |
|---|---|
| [`integrace/`](integrace/) | **Framework** pro inbound integrace: adaptery (Money S5, Pohoda, XML feedy, ONIX) načtou data, namapují je na kanonický model, framework je zvaliduje a předá konzumentovi. Streaming, O(1) paměť na záznam. |
| [`example/`](example/) | **Referenční konzument** postavený nad frameworkem: mapuje kanonické záznamy na vlastní entity a ukládá je — paralelně, dávkově, s plochou pamětí i při milionech produktů. Skeleton, kde dodáš jen SQL (`Storage`). |
| [`prioritymerge/`](prioritymerge/) | **Prioritní slučování polí**: generuje PostgreSQL merge SQL (staging → `INSERT … ON CONFLICT DO UPDATE`), které per pole rozhoduje, který zdroj smí přepsat hodnotu — priorita, tvrdý zámek, provenance a historie. Čistá abstrakce, žádný DB driver. |

### Tok dat (framework)

```
Source (adapter, vlastní transport)
   │  iter.Seq2[canonical.Record, error]     ← streaming, O(1) paměti na záznam
   ▼
pipeline.Run:  transformy → validace → Consumer
```

Adaptery: `genericxml` (Heureka/Zboží feedy), `moneys5`, `pohoda` (mServer/export),
`onix` (ONIX 3.0, včetně insert/update/delete). Persistence je věcí konzumenta.
Podrobnosti a CLI viz [`integrace/README.md`](integrace/README.md).

### prioritymerge — prioritizace a zamykání polí

Když jeden sdílený záznam plní **více zdrojů s různou důvěryhodností**, potřebuješ
per pole vědět, kdo ho smí přepsat. `prioritymerge` to řeší **množinově v jednom
merge statementu** — po hromadném `COPY` do staging tabulky se o celou dávku
rozhodne najednou, bez dotazování „smím zapsat tenhle produkt?" řádek po řádku.

Ke každému řízenému poli `<f>` patří sloupce `<f>_src` (kdo naposledy zapsal),
`<f>_prio` (s jakou prioritou), `<f>_at` (kdy), volitelně `<f>_locked` (tvrdý
zámek) a sdílený `prov_hist` (bounded historie předchozích zápisů).

```go
tbl := prioritymerge.Table{
    Name:        "product",
    Staging:     "stg_product",
    ConflictKey: []string{"code"},
    Managed: []prioritymerge.Field{
        {Column: "name", Lockable: true, HistoryN: 1}, // tvrdý zámek + historie
        {Column: "price"},
    },
    Touch: map[string]string{"updated_at": "now()"},
}

// SQL pro import ze zdroje s id=3 a prioritou 30 (nižší = silnější).
sql, _ := tbl.MergeSQL(prioritymerge.Source{ID: 3, Priority: 30})
// → COPY dávku do stg_product, pak spusť `sql`.
```

Priorita je vlastností **zdroje** (stejnou tabulku plní víc zdrojů); jednotlivé
pole ji může přebít fixní hodnotou nebo SQL výrazem závislým na datech řádku
(`{base}`, `{in}`, `{cur}`). Pole se přepíše, jen když **není zamčené**, příchozí
hodnota **není NULL** (NULL = „zdroj neposkytl", nikdy neklobrne) a příchozí
priorita porazí uloženou. Podrobně viz [`prioritymerge/`](prioritymerge/).

### Požadavky a vývoj

- Go **1.26+**.
- Moduly `integrace` (cesta `integrace.local`) a `example` jsou zatím
  nepublikované; při lokálním vývoji je propojuje `replace` v `go.mod`, proto
  musí zůstat sourozenci. `prioritymerge` je bez závislostí a samostatný.

```bash
cd integrace     && go test ./...   # framework + adaptery
cd example       && go test ./...   # referenční konzument
cd prioritymerge && go test ./...   # generátor merge SQL
```

### Licence

MIT — viz [LICENSE](LICENSE).

---

## English

A monorepo of three Go modules, each usable on its own:

| Module | What it does |
|---|---|
| [`integrace/`](integrace/) | **Framework** for inbound catalog integrations: adapters (Money S5, Pohoda, XML feeds, ONIX) read source data, map it to a canonical model, the framework validates it and hands it to a consumer. Streaming, O(1) memory per record. |
| [`example/`](example/) | **Reference consumer** built on the framework: maps canonical records onto your own entities and persists them — parallel, batched, with flat memory even at millions of products. A skeleton where you supply only the SQL (`Storage`). |
| [`prioritymerge/`](prioritymerge/) | **Per-field priority merge**: generates PostgreSQL merge SQL (staging → `INSERT … ON CONFLICT DO UPDATE`) that decides, per field, which source may overwrite a value — priority, a hard lock, provenance and history. A pure abstraction, no DB driver. |

### Data flow (framework)

```
Source (adapter, own transport)
   │  iter.Seq2[canonical.Record, error]      ← streaming, O(1) memory per record
   ▼
pipeline.Run:  transforms → validation → Consumer
```

Adapters: `genericxml` (Heureka/Zboží feeds), `moneys5`, `pohoda` (mServer/export),
`onix` (ONIX 3.0, incl. insert/update/delete). Persistence is the consumer's job.
See [`integrace/README.md`](integrace/README.md) for details and the CLI.

### prioritymerge — prioritizing and locking fields

When one shared record is fed by **several sources of differing trust**, you need
to know, per field, who may overwrite it. `prioritymerge` resolves this
**set-based in a single merge statement** — after a bulk `COPY` into a staging
table the whole batch is decided at once, never asking "may I write this product?"
row by row.

Each managed field `<f>` gets `<f>_src` (who wrote it last), `<f>_prio` (with what
priority), `<f>_at` (when), an optional `<f>_locked` (hard veto) and a shared
`prov_hist` (bounded ring of previous writers).

```go
tbl := prioritymerge.Table{
    Name:        "product",
    Staging:     "stg_product",
    ConflictKey: []string{"code"},
    Managed: []prioritymerge.Field{
        {Column: "name", Lockable: true, HistoryN: 1}, // hard lock + history
        {Column: "price"},
    },
    Touch: map[string]string{"updated_at": "now()"},
}

// SQL for an import from source id=3 with priority 30 (lower = stronger).
sql, _ := tbl.MergeSQL(prioritymerge.Source{ID: 3, Priority: 30})
// → COPY the batch into stg_product, then run `sql`.
```

Priority is a property of the **source** (the same table is fed by many sources);
a field may override it with a fixed value or a SQL expression that depends on the
row (`{base}`, `{in}`, `{cur}`). A field is overwritten only when it is **not
locked**, the incoming value is **not NULL** (NULL means "source did not provide
it" and never clobbers), and the incoming priority beats the stored one. See
[`prioritymerge/`](prioritymerge/) for the full API.

### Requirements & development

- Go **1.26+**.
- Modules `integrace` (path `integrace.local`) and `example` are not yet
  published; during local development a `go.mod` `replace` links them, so they
  must stay siblings. `prioritymerge` is standalone and dependency-free.

```bash
cd integrace     && go test ./...   # framework + adapters
cd example       && go test ./...   # reference consumer
cd prioritymerge && go test ./...   # merge-SQL generator
```

### License

MIT — see [LICENSE](LICENSE).
