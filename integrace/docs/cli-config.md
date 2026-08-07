# Konfigurace CLI (config.yaml)

Konfigurační soubor pro `integrace run` / `integrace validate`. Kdekoli
v souboru lze použít `${PROMENNA}` — před parsováním se nahradí hodnotou
z prostředí (vhodné pro hesla).

```yaml
source:      # CO a ODKUD číst (povinné)
pipeline:    # JAK se chovat za běhu (vše volitelné)
output:      # KAM psát výsledná data (jen pro `run`)
errors:      # KAM psát strojový report problémů
```

---

## source

```yaml
source:
  adapter: genericxml        # genericxml | moneys5 | onix | pohoda
  config:                    # klíče specifické pro zvolený adapter, viz níže
    location: feed.xml
```

`adapter` vybírá z registru (`integrace adapters` vypíše seznam), `config` se
dekóduje do typovaného configu adapteru — neznámý klíč je chyba.

## pipeline

```yaml
pipeline:
  error_policy:
    type: collect            # collect (výchozí) | fail_fast
    max_errors: 100          # jen pro collect; výchozí 100
    max_ratio: 0             # jen pro collect; 0 = vypnuto
  log_level: info            # debug | info (výchozí) | warn | error
  reference_check: false     # výchozí false
```

### error_policy — co s vadnými záznamy

Fatální chyby (nedostupný soubor/server, rozbité XML) **vždy** ukončí běh.
Politika řeší jen chyby jednotlivých záznamů (položka bez kódu,
neparsovatelná cena…):

| | chování |
|---|---|
| `type: collect` | Vadný záznam přeskočí, zapíše do error reportu a pokračuje. |
| `type: fail_fast` | Skončí u prvního vadného záznamu. Hodí se pro vývoj/CI, ne pro produkci. |

- **`max_errors`** — pojistka proti rozbitému feedu: pokud počet
  přeskočených záznamů překročí tuto hodnotu, běh se zastaví s chybou.
  Logika: pár vadných položek je normální provoz, tisíce vadných položek
  znamenají rozbitý celý feed (dodavatel změnil formát, useknutý soubor) —
  a to je lepší zastavit, než naimportovat poloprázdný katalog. `0` = bez
  limitu.
- **`max_ratio`** — totéž poměrově: `0.5` zastaví běh, je-li vadných víc
  než 50 % dosud zpracovaných záznamů. Vyhodnocuje se až od 100 záznamů
  (aby vadný první kus nezabil běh na startu). `0` = vypnuto.

Obě pojistky lze kombinovat; zastaví dřívější z nich.

### log_level

Úroveň logu na stderr. `info` zobrazuje start/konec běhu a progress
(co 10 s), `warn` přeskočené záznamy a validační chyby, `debug` detaily
adapterů. Pro velké katalogy s mnoha warningy se hodí `error` + error
report do souboru (sekce `errors`).

### reference_check

`true` = po doběhnutí zkontroluje, že každý odkazovaný kód (kategorie,
ceník, sklad, výrobce, definice parametru, cíl relace/kusovníku) byl během
běhu definovaný. Nálezy jsou **warningy** (kód `ref.unresolved`) — běh
neshodí. Vypnuté ve výchozím stavu: u částečných běhů (`-only products`)
definice z principu chybí.

## output (jen příkaz `run`)

```yaml
output:
  path: "-"        # "-" = stdout (výchozí); jinak cesta k souboru
```

Výstup je JSONL — jeden kanonický záznam na řádek:
`{"op":"upsert|insert|update|delete","kind":"product|category|...","object":{...}}`.
Flag `-o` má přednost před configem. Příkaz `validate` výstup nikdy nepíše.

## errors

```yaml
errors:
  path: errors.jsonl    # prázdné = problémy jen do logu
```

Strojový report problémů, jeden JSON na řádek, dva typy:

```json
{"type":"record_error","kind":"product","id":"SKU-1","source":"feed.xml@byte:123","error":"..."}
{"type":"validation_issue","severity":"error|warning","kind":"product","id":"SKU-1","path":"variants[0].eans[0]","code":"ean.format","message":"..."}
```

`code` je stabilní identifikátor pravidla (např. `price.negative`,
`ean.checksum`) — dá se na něj filtrovat/alertovat. Flag `-errors` má
přednost před configem.

---

## Configy adapterů (source.config)

### genericxml — Heureka/Zboží-style XML feedy

| klíč | výchozí | význam |
|---|---|---|
| `location` | *(povinné)* | cesta k souboru nebo http(s) URL; gzip se pozná automaticky |
| `item_element` | `SHOPITEM` | název opakujícího se elementu položky |
| `fields` | Heureka konvence | přemapování názvů elementů, viz níže |
| `language` | `cs` | jazyk textů |
| `currency` | `CZK` | měna cen |
| `price_includes_vat` | `true` | zda je cena s DPH (PRICE_VAT → true) |
| `price_list_code` | `default` | kód emitovaného ceníku |
| `warehouse_code` | `default` | kód syntetického skladu pro dostupnost |
| `system_name` | `genericxml` | identifikace zdroje (Source.System) — odlište, máte-li víc feedů |

`fields` — když feed používá jiné názvy elementů než Heureka:

```yaml
fields:
  code: ITEM_ID            # group_id: ITEMGROUP_ID, name: PRODUCTNAME,
  price: PRICE_VAT         # description, url, image, image_alt, vat_percent,
  ean: EAN                 # manufacturer, category_text, part_number,
                           # param, param_name, param_value, delivery_days
```

### onix — ONIX for Books 3.x

| klíč | výchozí | význam |
|---|---|---|
| `location` | *(povinné)* | soubor nebo http(s) URL; gzip automaticky |
| `username`, `password` | — | HTTP basic auth pro URL |
| `language` | `cs` | záložní jazyk, když záznam nemá `<Language>` |
| `system_name` | `onix` | identifikace zdroje |

Adapter čte reference tags (ne short tags) a jako jediný plní `op`
insert/update/delete podle `<NotificationType>`.

### moneys5 — Money S5 export (S5Data XML)

| klíč | výchozí | význam |
|---|---|---|
| `location` | *(povinné)* | soubor nebo http(s) URL; gzip automaticky |
| `username`, `password` | — | HTTP basic auth pro URL |
| `language` | `cs` | jazyk textů |
| `currency` | `CZK` | měna, když ji cena nenese |
| `system_name` | `moneys5` | identifikace zdroje |

⚠ Názvy XML elementů odpovídají běžnému exportnímu profilu S5 — před
nasazením ověřit proti reálnému exportu (profily jsou konfigurovatelné).

### pohoda — Stormware Pohoda (mServer nebo export)

Právě jeden z `url` (mServer) / `location` (soubor exportu).

| klíč | výchozí | význam |
|---|---|---|
| `url` | — | mServer endpoint, např. `http://server:444` |
| `username`, `password` | — | basic auth mServeru |
| `ico` | — | IČO do dataPack obálek |
| `application` | `integrace` | identifikace klienta v dataPack |
| `location` | — | alternativně: exportovaný XML soubor |
| `fetch_categories` | `true` | v mServer režimu stáhnout i strom kategorií |
| `vat_rates` | `high: 21, low: 12, third: 0, none: 0` | převod symbolických sazeb DPH na procenta — legislativa se mění, proto konfigurace |
| `picture_base_url` | — | prefix pro názvy souborů obrázků z Pohody → URL |
| `price_includes_vat` | `true` | zda jsou prodejní ceny s DPH |
| `language` | `cs` | jazyk textů |
| `currency` | `CZK` | měna cen |
| `system_name` | `pohoda` | identifikace zdroje |

---

## Flagy příkazové řádky (přepisují config)

```
-c config.yaml      konfigurační soubor (povinné)
-mode full|delta    režim běhu; delta vyžaduje podporu adapteru (+ -since RFC3339)
-only products,...  omezit na druhy entit: products, categories, manufacturers,
                    parameters, price_lists, warehouses, units
-o out.jsonl | -    výstup (jen run)
-errors err.jsonl   error report
-v                  debug logování
```
