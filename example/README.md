# example

Aplikace, která pomocí frameworku [`integrace`](../integrace) importuje
katalogová data (ONIX, Heureka, …) do vlastního úložiště. Implementuje
`integrace.Consumer`: mapuje kanonické záznamy na vlastní entity, generuje
SEO slug, deduplikuje a ukládá s logikou insert/update/delete — paralelně,
dávkově a s plochou pamětí i při milionech produktů.

## Vztah k frameworku

`example` importuje framework jako modul `integrace.local`. Dokud framework
není publikovaný na gitu, propojení zajišťuje `replace` v `go.mod`:

```
require integrace.local v0.0.0
replace integrace.local => ../integrace
```

Oba adresáře proto musí zůstat **sourozenci** (`../integrace`). Až framework
půjde na git pod reálnou cestou, přepne se `require` na tu cestu + verzi a
`replace` se odstraní.

> **Rozložení na disku** (každá složka je samostatný git repo):
> ```
> integrace/            ← pracovní složka (není git repo)
>   integrace/          ← framework  (go příkazy spouštěj odsud)
>   example/              ← tahle aplikace (go příkazy spouštěj odsud)
> ```
> Go příkazy vždy spouštěj **z kořene příslušného repa**, ne z pracovní složky.

## Co dodat pro reálné nasazení

Framework + tenhle skeleton řeší vše kromě samotného SQL. Stačí implementovat
rozhraní `Storage` / `ProductWriter` (`storage.go`) pro svou databázi:
bulk upsert (`INSERT … ON CONFLICT`), `slug` s UNIQUE indexem, run-stamp pro
rekonciliaci mazání. Detailní návod: `docs/consumer-guide.md` ve frameworku.
`MemStore` (`memstore.go`) je in-memory implementace pro testy a demo.

## Spuštění

Z kořene **example** repa (`integrace/example/`):

```bash
go run ./cmd/example                  # demo nad testdata/onix-sample.xml → MemStore
go test -race -short ./...          # testy vč. race detektoru
go test -run Test3MProducts ./...   # 3M import: throughput + plochá paměť
```
