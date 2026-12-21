<!--
Copyright 2026 OrangeCount contributors
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
http://www.apache.org/licenses/LICENSE-2.0
-->

# OrangeCount

OrangeCount is an offline, Go-native reader and validator for compatible
Beancount v3 ledgers. The source ledger remains a user-owned `.bean` include
graph; OrangeCount builds an immutable snapshot and exposes read-only reports,
queries, and diagnostics alongside explicit reviewed authoring workflows in a
local web workbench.

To use it, read the [user guide](docs/user-guide.md): validate a ledger, run a
query, read a report, record an entry, or export a portable v3 snapshot.

## Upgrading from legacy accounting

`check`, `query`, `serve` and `export` now default to `v3`. Before upgrading an
existing ledger, run `orangecount compare-semantics --details main.bean` and
review inventory costs, gains and balances. Use `--semantics legacy` to keep
the previous calculation rules during migration. This comparison covers the
two OrangeCount profiles. Verify important totals against Beancount separately.

For an invalid ledger, `orangecount serve --repair main.bean` opens a restricted
source editor. Reports and imports stay unavailable until the entire ledger
validates. See the [recovery instructions](docs/user-guide.md#8-报表与工作台). The repair page keeps reports unavailable until the full ledger validates.

## Scope

The v0.1 implementation covers the v3 core syntax and accounting needed for a
personal ledger, including:

- includes, options, metadata, tags and links, amounts, exact decimal
  arithmetic, transactions and postings;
- account lifecycle, currencies, balance assertions and tolerances, pads,
  prices, costs/lots, and deterministic inventory booking; and
- current query workbench behavior, deterministic account/journal/trial
  balance, balance sheet, income statement, holdings, price, event, document,
  and diagnostic reports.

The embedded UI provides read-only overview, account, journal, report,
holdings, price, document, source, diagnostics, and query views, plus explicit
reviewed workflows for editing and adding entries. English (`en`) and
Simplified Chinese (`zh-CN`) are shipped locales; changing the display locale
does not change ledger semantics.

## Deliberate boundaries

OrangeCount is intentionally Go-native. It supports local, single-ledger
workflows in a self-contained binary. Python plugins, Fava extensions and its
HTTP API, automated bank or broker ingestion, Fava budgets and v2-only
extensions are outside the product boundary. For differences in imports, error
handling, filters and rendering, see the [Fava deviations](docs/fava-approved-deviations.md).

Python plugin declarations stop validation with `E-PLUGIN-UNSUPPORTED`. This
is an intentional product boundary, not a missing Python runtime. Migrate the
plugin effect into standard ledger directives, a Go-native importer or an
OrangeCount authoring workflow before opening the workbench. Attachments are
served only from explicitly supplied, normalized document roots.

## Requirements and build

Building requires Go 1.22 or newer and `make`. The binary has no Python, Node,
database, or network service dependency at runtime; the checked-in browser
assets are embedded in the Go binary.

```sh
make fmt       # require gofmt-clean source
make vet       # static analysis
make test      # unit and package tests
make race      # race detector tests
make license   # Apache/notice and dependency policy checks
make build     # bin/orangecount

# Release-style local gate:
make fmt vet test race license build
```

## Compatibility checks

OrangeCount supports a tested subset of Beancount v3 plus shorthand entries.
The [inventory](docs/compatibility/upstream-inventory.json) tracks individual
capabilities. Use separate checks for combinations and actual accounting results.

```sh
make parity-full query-parity paritygates favagates
make example-parity query-oracle-check  # requires uv and the locked reference environment
```

`example-parity` generates three multi-year ledgers with Beancount 3.2.3,
checks them with the default CLI and compares normalized entries, inventories
and monthly income and expense totals against Beancount and BeanQuery.
The Fava gate checks contract and baseline artifacts. Browser interaction and
pixel comparisons require separate runs.

## Dialect shorthand

```text
2026-08-12 28 CNY @WeChat -> @Food "美团" : 工作午餐 #food   full form
2026-08-13 ! 15 @Cash -> @Food                              flag, currency and narration omitted
6 @Cash -> @Food "地铁"                                     date inherited from the block anchor
```

- The grammar occupies a syntactic gap: a date followed by a number (or a
  top-level line starting with a number) is invalid v3, so no standard line
  can be misread as dialect.
- Endpoints resolve as full account name, then declared
  `orangecount.quick-account.v1` alias (date-effective), then unique
  account tail; ambiguity is an error listing candidates, never a guess.
- Omitted narration defaults to `消费`; omitted currency requires a single
  `operating_currency`; omitted dates anchor to the nearest preceding dated
  dialect line in the same file, so every rebuild is reproducible.
- The dialect source is the canonical ledger. `orangecount export -out x.bean
  entry.bean` writes a disposable pure-v3 snapshot for external tools — never
  hand-edit an export. `orangecount dialectize` is the reverse filter: it
  rewrites only transactions the dialect can represent exactly (two plain
  postings, no cost/price/metadata, non-empty narration) and preserves every
  other byte; balance equality and a byte-stable round-trip fixpoint are
  enforced by property tests. Targets must be outside the source directory;
  include graphs require a new output directory. Effective AVERAGE and
  unproven extensions are refused before publication. See
  the [export guide](docs/user-guide.md#11-导出) for the supported subset.

## Performance

OrangeCount builds a fully evaluated snapshot of a large personal ledger in
well under a second, loads warm ledgers without a persistent cache file, and
watches for changes with stat-only polling (ADR-0044), so an idle session
re-reads no file contents. The module itself stays dependency-free: pure Go
standard library, `go.sum` does not exist.

Reference shape: a deterministic 52,500-transaction ledger (161,510 lines,
≈5.6 MB, mixed currencies, 2,000 unique-cost lot purchases and 500
reductions, zero diagnostics in both implementations), generated by
`tools/perfbench` with a fixed seed. Same machine (Apple M4), same file,
three timed loads each:

| Implementation            | Cold first load | Warm reload (best of 2) |
| ------------------------- | --------------- | ----------------------- |
| OrangeCount (go1.26.6)    | ≈0.39 s         | ≈0.38 s                 |
| Beancount 3.2.3 (Python)  | ≈2.6 s          | ≈0.73 s                 |

Reproduce on any machine with:

```sh
go run ./tools/perfbench                    # OrangeCount only
go run ./tools/perfbench -python /path/to/python-with-beancount   # + comparison
```

The comparison runs only when the given interpreter can `import beancount`;
otherwise it is skipped with a note. Numbers vary by machine; the published
table exists to be re-measured, not quoted from elsewhere.

## CLI

Build first with `make build`, then point commands at an entry ledger:

```sh
./bin/orangecount check --locale en ledger/main.bean
./bin/orangecount check --locale zh-CN --json ledger/main.bean

./bin/orangecount query --format json ledger/main.bean \
  "SELECT account, sum(number) AS total FROM postings \
   WHERE currency = 'USD' GROUP BY account ORDER BY total DESC"

./bin/orangecount serve --locale en ledger/main.bean
```

`check` returns a non-zero status for an invalid snapshot. `query` also
supports `--format csv` (or `--csv`). `serve` is loopback-only and defaults
to `http://127.0.0.1:5000`; use `--addr` to choose another loopback address.
When the requested port already has a listener, OrangeCount identifies its
PID and command, then asks before sending it a termination signal. Non-loopback
addresses are rejected. Stop the local session with Ctrl-C.

The explicit `--format typed-json` query format uses ordered columns and
positional typed cells, supports the default postings source, and preserves
duplicate titles, exact decimals, integer strings and NULL. Legacy JSON/CSV
now reject duplicate output titles instead of discarding a value. The typed
format also carries Amount, Position and Inventory values with full cost keys,
supports their declared units/cost/sum overloads, and preserves empty inventories.
The explicit v3 profile also expands file-local metadata stacks before date
evaluation; typed metadata distinguishes posting and entry sources, including
pad-generated values. The typed query subset also supports declared object inference, NULL tests,
unary expressions and ordered short-circuit boolean evaluation. See the
[query guide](docs/user-guide.md#7-查询) for format-specific behavior.

```sh
go run ./cmd/orangecount query --format typed-json --semantics v3 \
  testdata/fixtures/query/default-source.bean \
  'SELECT account, sum(number) AS total GROUP BY account ORDER BY total DESC'
make query-parity        # reviewed public golden, no Python or writes
make query-oracle-check  # fixed local Python oracle, read-only comparison
```

The web UI has an English/Simplified Chinese selector (or `?locale=zh-CN`),
and the CLI accepts `--locale en|zh-CN` for rendered diagnostics.

## Reports, prices, plugins, and Web API

### Core report CLI

`orangecount report` builds the same native report IR that the web workbench uses:

```sh
./bin/orangecount report --semantics v3 --format text --account Assets:Bank ledger/main.bean balance-sheet
./bin/orangecount report --format csv --from 2026-01-01 --to 2026-01-31 ledger/main.bean journal
```

Report names are `accounts`, `balance-sheet`, `commodities`, `documents`, `events`, `holdings`, `income-statement`, `journal`, `prices`, `statistics`, and `trial-balance`. `--format` accepts `json` (default), `csv`, or `text`; `--json`, `--csv`, and `--text` are aliases and cannot be combined. Shared filters are `--account`, `--filter` (FQL), `--period` (`all|year|quarter|month`), and `--time` (`all|YYYY|YYYY-MM|YYYY-Qn`). `journal` adds `--from`/`--to`; `holdings` adds `--as-of`/`--as_of`, `--valuation` (`at-cost|market-value`), `--currency`, and `--aggregation` (`all|by_account|by_currency|by_root_account|by_cost_currency|by_commodity`); `--param key=value` may be repeated for provider parameters such as `--param view=tree`. JSON output is a `Report` object (`id`, `title`, `tables`) with ordered fields and exact cell values; CSV and text render each table with a blank line between tables. Invalid ledgers or parameters exit non-zero with diagnostics on stderr.

### Price CLI (offline and experimental online sources)

Offline sources `manual`, `fixed`, and `csv` read local data only and never make network requests. Online sources `ecb`, `eastmoney`, `yahoo`, and `sge` are explicit opt-in; omitting `--source` or using any other source such as `http` is rejected without network access.

```sh
./bin/orangecount price fetch --source fixed --base EUR --quote USD --date 2026-08-06 --rate 1.10
./bin/orangecount price fetch --source manual --base USD --quote EUR --date 2026-01-20 \
  --quote-row 2026-01-01,USD,EUR,0.90
./bin/orangecount price fetch --source csv --base USD --quote EUR --date 2026-02-15 --csv prices.csv
./bin/orangecount price fetch --source eastmoney --base FUND_019305 --quote CNY --date 2026-12-18
```

`fixed` answers only its configured pair at the requested date; `manual` and `csv` select the latest quote on or before the requested date. CSV files use the exact header `date,base,quote,rate`; rates are strict positive decimal strings. `price fetch` prints `{"quote":{...},"cache":{...}}` and needs no ledger; `cache` is additive diagnostics and the `quote` object itself is unchanged.

Online `fetch` and `preview` (CLI and Web API) keep a persistent JSON cache of resolved quotes outside the ledger, under the OS user cache directory by default (`--cache-dir <dir>` on the CLI, `--price-cache-dir <dir>` on `serve`; an empty value disables caching). Entries are keyed by source identity and request, expire after six hours, are capped at 1024, and are written atomically. CLI and Web `fetch`/`preview` responses include an explicit `cache` object (`status` = `hit`/`miss`/`bypass`, `hit`, `source`, `kind`, optional `reason`, `stored`/`store_failed`, and hit timestamps) without changing the `quote` JSON or the `FetchCached` API. `price apply` never reads the cache: it re-fetches and rejects a quote that drifts from the preview. Web `commit` neither reads the cache nor re-fetches; it writes the quote bound to the preview token, so a later upstream change cannot drift into the ledger.

`eastmoney` is an **experimental** online source for Chinese fund historical unit NAV via the undocumented Eastmoney F10 JSON endpoint `https://api.fund.eastmoney.com/f10/lsjz` (request fields `fundCode`, `pageIndex=1`, `pageSize=20`, `startDate=`, `endDate=<date>`, plus `Referer: https://fundf10.eastmoney.com/`; response `ErrCode=0` and `Data.LSJZList[].FSRQ`/`DWJZ`). It requires `--base FUND_XXXXXX` and `--quote CNY`, returns the latest `DWJZ` on or before the requested date, rejects money-market/income-display funds, and does not model accumulated NAV, distributions, or fees. The endpoint has no stable contract and may rate-limit or change; it stays explicitly selected and never affects default ledger behavior. `--endpoint` overrides `ecb`/`eastmoney`/`yahoo`/`sge` endpoints for tests or mirrors. See the [user guide](docs/user-guide.md#15-价格-cli离线与实验性在线源) for limits and retry/cache behavior.

`price preview` and `price apply` take an entry ledger and optional `--target <file>` (must be a display path in the include graph; default is the entry). Preview is read-only and prints `valid`, `snapshot_id`, `target`, `quote`, `entry`, and `directive`:

```sh
./bin/orangecount price preview --source fixed --base EUR --quote USD --date 2026-08-06 \
  --rate 1.10 ledger/main.bean
./bin/orangecount price apply --source fixed --base EUR --quote USD --date 2026-08-06 \
  --rate 1.10 --snapshot-id <snapshot-id> \
  --expected-directive "2026-08-06 price EUR 1.10 USD" ledger/main.bean
```

Apply re-fetches the source, requires `--snapshot-id` matching the current snapshot, and appends the `price` directive through the reviewed writer (atomic write, backup, full revalidation).

The experimental `tencent` online source fetches unadjusted daily close prices for China A-shares/ETFs (`sh`/`sz`/`bj`, including `STOCKA_XXXXXX`) and Hong Kong stocks (`hk`, including `STOCKHK_XXXXX`) via Tencent's public fqkline JSON endpoint with weekend/holiday fallback.

For whole-ledger workflows, `orangecount price status [--json] entry.bean` (and `GET /api/v1/prices/status`) inspects non-zero Assets/Liabilities holdings locally without network access, `orangecount report <entry.bean> portfolio` renders per-commodity cost, market value, unrealized gain, return percentage, and allocation percentage, (`OK`, `STALE`, `MISSING`, `UNROUTED`), `orangecount price update [--dry-run | --apply] entry.bean` and `orangecount price backfill --from YYYY-MM-DD --to YYYY-MM-DD [--step daily|weekly|monthly] entry.bean` use an explicit `orangecount.prices.json` (version 1 or 2) to batch-fetch routed holdings with bounded concurrency (`1..16`), skipping unchanged quotes and requiring `--snapshot-id` plus `--expected-directive` on `--apply`. The previewed `directive` is the quote-binding token: online sources (`ecb`, `eastmoney`, `yahoo`, `sge`) require it via `--expected-directive`, so a quote that changes between preview and apply is rejected instead of written silently; offline sources (`manual`, `fixed`, `csv`) keep the snapshot-id-only flow and validate the directive only when supplied. It prints `published`, `snapshot_id`, `backup`, `target`, `directive`, `quote`, and `entry`. A stale snapshot or failed validation exits non-zero without publishing.

### Go-only plugins

Plugins are compiled into the Go binary: nothing is loaded at runtime, no external interpreter runs, and there is no network plugin discovery. Every descriptor declares `name`, `version`, `kind` (`validator`, `report`, `pricesource`, `authoring`, `importer`), and `capabilities` (`read-only`, `source-write`). Built-ins register explicitly, while default ledger builds keep an empty plugin set so existing results do not change.

```sh
./bin/orangecount plugin list
./bin/orangecount plugin describe builtin.report.accounts
./bin/orangecount plugin describe builtin.importer.csv
```

`plugin list` prints the sorted JSON manifest `{"plugins":[...]}`; `plugin describe <name>` prints one descriptor JSON and exits 1 for an unknown name (exit 2 for usage errors). The manifest covers `builtin.validator.core`, every core report (`builtin.report.<id>`), price sources (`builtin.pricesource.csv|eastmoney|ecb|fixed|manual|sge|yahoo`), authoring entries (`builtin.authoring.balance|note|price|transaction`), and importers (`builtin.importer.beancount|csv`).

### Importer registry

Go importers live in `internal/importer`. `Registry` maps normalized adapter IDs (lowercase, trimmed) to compiled-in implementations: an empty `Registry` is usable, `NewRegistry` registers implementations and rejects nil, invalid, or duplicate IDs, and `NewCoreRegistry` registers `beancount` and `csv`. `Lookup`/`Resolve` fetch one adapter, `IDs`/`Descriptors` return sorted views, `Detect` asks adapters in sorted ID order and returns the first match, and `Convert` requires each result to carry either standard Beancount source (`Source`) or structured authoring entries (`Entries`), never both. Importers are deterministic and side-effect free; they never write ledger files, because publication stays with the reviewed preview/commit writer.

Core adapters are `beancount` (`.bean`, `.beancount`, pass-through source; directive-shape detection when the name has no extension) and `csv` (`.csv`; required header columns `date`, `account`, `amount`; optional `payee`, `currency`, `narration`; `mapping.offset_account` defaults to `Equity:Imported`, `mapping.currency` to `USD`; optional `date_layout` strftime layout, blank means `%Y-%m-%d`; output is named `.bean`). `GET /api/v1/import/adapters` is a direct projection of this registry, and import previews auto-detect through it when `adapter` is omitted.

### Web API

`orangecount serve` binds loopback only. Read-only endpoints include:

```text
GET /api/v1/status
GET /api/v1/diagnostics
GET /api/v1/source
GET /api/v1/options
GET /api/v1/reports/<name>?format=json|csv
GET /api/v1/query?q=<query>&format=json|csv|xlsx|ods
GET /api/v1/import/targets
GET /api/v1/import/adapters
GET /api/v1/prices
```

Report names accept hyphen, underscore, or compact aliases (for example `balance-sheet`, `balance_sheet`, `balancesheet`), plus the extra web reports `pivot` and `errors`. See the [user guide](docs/user-guide.md#8-报表与工作台) for report parameters and curl examples.

Reviewed write endpoints enforce same-origin when `Origin` or `Referer` is present and stage a single-use preview before commit:

- Imports: `POST /api/v1/import/preview` accepts `path` (a single file name matching the adapter extension), `content`, optional `adapter`, `mapping`, and `date_layout` (CSV only); it returns `preview_id`, `valid`, `diagnostics`, `rows`, and `diff`. `POST /api/v1/import/commit` accepts `preview_id`, optional `target` (default entry), and `expected_snapshot_id`; expired previews or snapshot changes are rejected.
- Prices: `POST /api/v1/prices/fetch` accepts a source spec (`source`, `base`, `quote`, `date`, plus `rate`, `quotes`, or `csv` as appropriate) and returns `{"quote":{...}}`. `POST /api/v1/prices/preview` also accepts `target` and `expected_snapshot_id`, returning `valid`, `preview_id`/`token`, `snapshot_id`, `target`, `quote`, `entry`, and `directive` without writing. `POST /api/v1/prices/commit` accepts `preview_id` (or `token`) and `expected_snapshot_id` (or `snapshot_id`), then appends the price directive with backup and full revalidation.

## Quick Entry

Quick Entry is a fast capture path for the most common daily bookkeeping:
two-posting expenses, income, and transfers. It compiles a compact shorthand
into canonical Beancount transactions through the same reviewed write path
(preview, atomic write, backup, revalidate) as the Editor and Add Entry modal.

The shorthand has two forms. The compact template form:

```text
午餐 28 @微信
```

expands using aliases and templates defined in your ledger as dated Beancount
`custom` directives.
The explicit form:

```text
28 CNY @微信 -> @餐饮 : 工作午餐 #trip
```

compiles directly without any template. In both cases, amounts are always
positive; the arrow `->` expresses value flow from source to destination.
Press Ctrl+Enter to preview, then Ctrl+Enter again to commit. The last batch
can be undone while the snapshot is still current.

Open Quick Entry from the sidebar Quick button, the Add Entry modal's Quick
tab, or the keyboard shortcut `a q`. Manage aliases and templates under
`/quick-profile` in the web UI.

## Privacy and offline behavior

The runtime reads source files locally and never edits source files without an
explicit reviewed write action; failed writes restore the prior source and
snapshot. It makes no outbound requests, loads no remote scripts, and binds the
web server only to loopback. Diagnostics and structured logs redact sensitive
fields by default; the `serve --sensitive-logs` flag is an explicit local
debugging choice. A failed reload leaves the last valid snapshot available.

The optional development differential harness under `tools/reference/` uses
`uv` and Beancount v3 only as an external oracle. Install `uv`, then set
`ORANGECOUNT_PRIVATE_LEDGER` to an absolute ledger path outside this checkout:

```sh
ORANGECOUNT_PRIVATE_LEDGER=/absolute/path/to/main.bean \
  ./tools/reference/differential.sh
```

The harness is never a runtime dependency, refuses repository paths, keeps
intermediate files temporary, and emits only normalized counts and diagnostic
classes—not ledger text, paths, accounts, or amounts. Known intentional
boundaries are tracked in `docs/compatibility-ledger.json`.

## License and clean-room statement

OrangeCount is released under the Apache License 2.0; see [LICENSE](LICENSE)
and [NOTICE](NOTICE). It is an independent clean-room Go implementation of
the public Beancount v3 language and accounting behavior. Beancount is a
separate project and is used only as an optional development-time reference;
its source is not copied, linked, or bundled into OrangeCount.
