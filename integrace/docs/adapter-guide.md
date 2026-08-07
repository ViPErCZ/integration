# Jak napsat adapter

Adapter je balík v `adapters/<nazev>/`, který implementuje
`integrace.Source`. Nic víc framework nevyžaduje — transport (HTTP, soubor,
FTP, SOAP, mServer…) je plně ve vaší režii uvnitř adapteru.

## 1. Kontrakt

```go
type Source interface {
    Describe() Info                       // statická metadata, žádné I/O
    Records(ctx context.Context, run RunInfo) iter.Seq2[canonical.Record, error]
}
```

Pravidla pro `Records` (vynucuje je `adaptertest.RunContract`):

1. **Stream je jednorázový**; I/O začíná líně při první iteraci, nikdy
   v konstruktoru ani v `Describe`.
2. **Přeskočitelná chyba záznamu** = yield `(canonical.Record{}, *integrace.RecordError)`
   s vyplněným `Kind`, `ID` a `Source` (lokátor — `soubor@byte:1234`,
   stránka API…), pak pokračujte. Jakákoli jiná chyba je fatální: yieldněte
   ji a skončete.
3. **Kontext**: mezi záznamy kontrolujte `ctx.Err()`; při zrušení yieldněte
   `ctx.Err()` jako poslední chybu.
4. **Úklid zdrojů** přes `defer` uvnitř seq funkce — iterace může skončit
   předčasným `break` konzumenta.
5. **Determinismus**: stejný vstup ⇒ identický stream (pozor na iteraci map).
6. **Pořadí**: definiční entity (ceníky, sklady, kategorie, výrobci,
   definice parametrů, jednotky) emitujte před produkty, rodiče kategorií
   před potomky — pokud to formát zdroje dovolí.
7. **Change semantika**: pokud zdroj umí rozlišit insert/update/delete,
   nastavte `Record.Op`. Delete nese „kostru“ — jen `Code` a `Source`.
   Jinak `Op` nechte nulový (upsert) a sémantiku mazání řeší
   `RunInfo.Mode` (full = absence znamená smazání).

## 2. Konstrukce a konfigurace

Vzor (viz `adapters/genericxml`):

```go
type Config struct {            // typovaný, s yaml tagy, s defaulty
    Location string `yaml:"location"`
    ...
}
func (c *Config) Validate() error { ... }

func New(cfg Config, opts ...Option) (*Source, error)   // plain konstruktor
func WithHTTPClient(*http.Client) Option                 // functional options
func WithOpener(...) Option                              // testovací šev pro transport

func Factory() integrace.Factory   // most pro CLI: Name, Info, NewConfig, Open
```

Registrace v CLI = 1 import + 1 řádek v `cmd/integrace/registry.go`.

## 3. Mapování na kanonický model

- Identita: přirozený klíč zdroje → `Code`; technický klíč (GUID, číselné
  id) → `Source.ID`. Konzument tak pozná přejmenování.
- **Každý produkt má ≥ 1 variantu** — jednoduchý produkt = 1 varianta.
  Marketing (název, popisy, kategorie, značka) na Product, obchodní data
  (EANy, ceny, sklady, jednotky) na Variant. U jednovariantních produktů
  patří parametry a media na Product.
- Peníze a množství vždy `decimal.Decimal`, volitelná pole jako pointery
  (`nil` = zdroj neposkytl).
- Co nemá kanonické pole, patří do `Custom` s namespacovaným klíčem
  (`"pohoda.description2"`). Až bude pole potřebovat druhý adapter,
  povýší se do schématu.
- Jednou yieldnutý objekt **patří konzumentovi** — nikdy ho nerecyklujte.

## 4. Výkon

Feedy mívají miliony záznamů; cílová propustnost je ≥ 50 000 záznamů/s.

- Parsujte přes `internal/xmlstream` (`Seek` + `EachChild` + `Text`) —
  ruční switch nad názvy elementů, žádný reflection `DecodeElement` na hot
  path.
- Scratch struktura (`rawItem`) se resetuje a recykluje mezi záznamy;
  builder z ní všechno zkopíruje před dalším dekódováním.
- Mapy a slices alokujte jen když zdroj data má (`nil` mapa = nic).
- Opakované hodnoty (sazby DPH) kešujte — viz `vatCache` v genericxml.
- `xmlstream.MaybeDecompress` řeší gzip transparentně.
- Přidejte benchmark (`BenchmarkRecords` v genericxml je vzor) a změřte.

## 5. Testy

Minimální sada pro každý adapter:

```go
func TestContract(t *testing.T) {           // kontraktní sada frameworku
    adaptertest.RunContract(t, func(t *testing.T) integrace.Source {
        return newFixtureSource(t)
    })
}

func TestGolden(t *testing.T) {             // regrese mapování
    adaptertest.Golden(t, newFixtureSource(t),
        integrace.RunInfo{Mode: integrace.ModeFull}, "testdata/feed.golden.jsonl")
}
```

- Fixtures v `testdata/` — reálná anonymizovaná data, včetně rozbitých
  záznamů (chybějící kód, vadná cena), ať se testuje i error cesta.
- Golden soubor vygenerujete `go test ./adapters/<nazev> -update`.
- HTTP transport testujte přes `httptest.Server` (vzor: `moneys5`,
  mServer stub vč. windows-1250: `pohoda`).
- K dispozici jsou `adaptertest.FakeSource` / `FakeConsumer` pro testy
  navazující logiky.
