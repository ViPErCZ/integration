# example

Referenční balík postavený nad frameworkem v [kořeni modulu](..).
Ukazuje **obě strany** integrace:

- **Konzument** (`importer.go`, `storage.go`, `memstore.go`, `worker.go`,
  `slug.go`) — implementace `integration.Consumer`: mapuje kanonické záznamy na
  vlastní entity, generuje SEO slug, deduplikuje a ukládá s logikou
  insert/update/delete — paralelně, dávkově a s plochou pamětí i při milionech
  produktů.
- **Jeden referenční adapter** — Money S5 pod `adapters/moneys5` (plus
  pomocný `internal/xmlstream` pro proudové čtení XML) — ukazuje, jak
  implementovat rozhraní `integration.Source`.
- **CLI runner** pod `cmd/integration` (registr adapterů + `run`/`validate`) a
  ukázkové configy v `examples/moneys5.yaml`.

Demo `cmd/example` projede vzorový Money S5 export referenčním konzumentem do
in-memory úložiště.

## Vztah k frameworku

`example` je balík téhož modulu `github.com/ViPErCZ/integration` jako framework
(kořen modulu). Žádné `replace` — importuje se přímo:

```go
import "github.com/ViPErCZ/integration"
```

## Co dodat pro reálné nasazení

Framework + tenhle skeleton řeší vše kromě samotného SQL. Stačí implementovat
rozhraní `Storage` / `ProductWriter` (`storage.go`) pro svou databázi:
bulk upsert (`INSERT … ON CONFLICT`), `slug` s UNIQUE indexem, run-stamp pro
rekonciliaci mazání. Detailní návod: `docs/consumer-guide.md` ve frameworku.
`MemStore` (`memstore.go`) je in-memory implementace pro testy a demo.

## Spuštění

Demo a CLI čtou relativní cesty, proto je spouštěj z adresáře `example/`:

```bash
cd example
go run ./cmd/example                                      # demo Money S5 → MemStore
go run ./cmd/integration run -c examples/moneys5.yaml -o -   # CLI: Money S5 → kanonické JSONL
```

Testy z kořene repa:

```bash
go test ./...                              # celý modul
go test -race -short ./example/...         # jen example, s race detektorem
go test -run Test3MProducts ./example/     # 3M import: throughput + plochá paměť
```
