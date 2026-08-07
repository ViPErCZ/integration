# integration

Go nástroje pro **inbound integrace katalogových dat** — od načtení a validace
zdrojů až po prioritní slučování polí z více zdrojů při zápisu do databáze.

**🇨🇿 [Česky](#česky) · 🇬🇧 [English](#english)**

---

## Česky

Jeden Go modul `github.com/ViPErCZ/integration` se třemi částmi:

| Adresář | Co dělá |
|---|---|
| **kořen modulu** (framework) | **Čistě abstraktní framework** pro inbound integrace: kontrakty (`Source`, `Consumer`, `Factory`), kanonický model, validace a streamovací pipeline. **Bez jakýchkoli přibalených adapterů** — adapter i konzument si napíšeš sám. Streaming, O(1) paměť na záznam. |
| [`example/`](example/) | **Referenční konzument** postavený nad frameworkem (mapuje kanonické záznamy na vlastní entity a ukládá je — paralelně, dávkově, s plochou pamětí i při milionech produktů) **plus jeden ukázkový adapter (Money S5)**, který ukazuje, jak implementovat rozhraní `Source`. Skeleton, kde dodáš jen SQL (`Storage`). |
| [`prioritymerge/`](prioritymerge/) | **Prioritní slučování polí**: generuje PostgreSQL merge SQL (staging → `INSERT … ON CONFLICT DO UPDATE`), které per pole rozhoduje, který zdroj smí přepsat hodnotu — priorita, tvrdý zámek, provenance a historie. Čistá abstrakce, žádný DB driver. |

### Tok dat (framework)

```
Source (adapter, vlastní transport)
   │  iter.Seq2[canonical.Record, error]     ← streaming, O(1) paměti na záznam
   ▼
pipeline.Run:  transformy → validace → Consumer
```

Framework sám žádné adaptery nepřibaluje — adapter je implementace
`integration.Source` ve tvém modulu. Referenční adapter (Money S5) a CLI runner
najdeš v [`example/`](example/); persistence je věcí konzumenta.
Podrobnosti v `doc.go` a průvodcích [docs/](docs).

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
- **Jeden modul** `github.com/ViPErCZ/integration` — `go get` funguje přímo,
  žádné `replace` berličky. Import cesty: `github.com/ViPErCZ/integration`,
  `.../prioritymerge`, `.../example/...`.

```bash
go test ./...                 # celý modul (framework + prioritymerge + example)
go test ./prioritymerge/...   # jen generátor merge SQL
```

### Licence

MIT — viz [LICENSE](LICENSE).

---

## English

A single Go module `github.com/ViPErCZ/integration` in three parts:

| Directory | What it does |
|---|---|
| **module root** (framework) | **Purely abstract framework** for inbound catalog integrations: contracts (`Source`, `Consumer`, `Factory`), a canonical model, validation and a streaming pipeline. **No bundled adapters** — you write the adapter and the consumer yourself. Streaming, O(1) memory per record. |
| [`example/`](example/) | **Reference consumer** built on the framework (maps canonical records onto your own entities and persists them — parallel, batched, with flat memory even at millions of products) **plus one example adapter (Money S5)** showing how to implement the `Source` interface. A skeleton where you supply only the SQL (`Storage`). |
| [`prioritymerge/`](prioritymerge/) | **Per-field priority merge**: generates PostgreSQL merge SQL (staging → `INSERT … ON CONFLICT DO UPDATE`) that decides, per field, which source may overwrite a value — priority, a hard lock, provenance and history. A pure abstraction, no DB driver. |

### Data flow (framework)

```
Source (adapter, own transport)
   │  iter.Seq2[canonical.Record, error]      ← streaming, O(1) memory per record
   ▼
pipeline.Run:  transforms → validation → Consumer
```

The framework bundles no adapters — an adapter is an implementation of
`integration.Source` in your own module. The reference adapter (Money S5) and the
CLI runner live in [`example/`](example/); persistence is the
consumer's job. See `doc.go` and the guides in [docs/](docs) for details.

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
- **A single module** `github.com/ViPErCZ/integration` — `go get` works
  directly, no `replace` shims. Import paths: `github.com/ViPErCZ/integration`,
  `.../prioritymerge`, `.../example/...`.

```bash
go test ./...                 # the whole module (framework + prioritymerge + example)
go test ./prioritymerge/...   # just the merge-SQL generator
```

### License

MIT — see [LICENSE](LICENSE).
