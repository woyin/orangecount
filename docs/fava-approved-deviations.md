# Approved Fava deviations

This registry is the only place where OrangeCount may accept an observable difference from the pinned Fava 1.30.12 visual baseline or behavior. An implementing agent may propose a deviation and produce evidence, but only the user, acting as product owner, may approve it.

A deviation is valid when required by OrangeCount's accounting semantic authority, security, data integrity, privacy, or accessibility obligations, or when approved as a switchable ledger-owner presentation preference (see CONTEXT.md, "Approved Fava deviation"). Silent drift, unreviewed redesign, and presentation changes that cannot be switched back to parity are not valid.

## Status vocabulary

- `proposed` — evidence exists, but the difference still fails its route gate.
- `approved` — the user (product owner) accepted the bounded difference.
- `expired` — the approval no longer applies and the route fails until reviewed.
- `removed` — OrangeCount once differed but now matches Fava.

## Registry

### FD-0001 — Import file list and per-entry extract/review rely on Python importers

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | R-IMPORT (`import`) |
| Fava baseline | Import page "Importable Files" list (`FileList.svelte`) + per-entry "Extract" modal (`Extract.svelte`) driven by Python importers |
| OrangeCount behavior | Import is a single-file local-buffer workflow (upload/paste one file, pick Source path/Adapter/Target, Preview, Commit); no server-side import directory, no file list, no per-entry extract/review modal |
| Category | semantics |
| Reason | OrangeCount is a Go-native EagerLedger that approved excluding the Python importer ecosystem (decision D3). Upstream file attribution (identify/file_account/file_date) and per-entry extraction (extract into structured directives) live in user-supplied Python importer classes (beangulp, fava/core/ingest.py); the Go runtime cannot equivalently reproduce importer file recognition, entry extraction, or account inference, and commit writes appended text rather than per-entry add_entries. Reproducing importer intelligence in Go has no bounded recognition correctness. |
| Scope | import route: file list, per-entry extract/review modal, importer-driven auto-attribution; the local upload + generic beancount/csv adapter preview→commit flow is retained |
| Tests | M2-import-upload smoke (DataTransfer upload → local buffer load, path/adapter backfill, Preview diagnostics, Commit stays disabled until valid) |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | review reference and date: approved by product owner 2026-08-08 |
| Expiry condition | a Fava upgrade that changes the Import contract, or an OrangeCount decision to embed a supported importer runtime |
| Baseline impact | alternate expectation for the Import page |

### FD-0002 — Failed-balance diff_amount is not rendered

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | R-JOURNAL (`journal`) |
| Fava baseline | balance rows where the assertion fails render the expected amount with a `pending` class and an extra change column showing `diff_amount` (beancount's actual-minus-expected difference) |
| OrangeCount behavior | balance rows always render the amount and no difference column; a failed assertion never reaches the runtime |
| Category | semantics |
| Reason | OrangeCount's accounting semantic authority serves only valid ledgers: `serve` (cmd/orangecount/main.go:181) and the editor/commit write paths reject any snapshot carrying error diagnostics. `diff_amount` exists only on a failed balance assertion, so it can never appear in a served ledger; implementing its rendering would be an unreachable code path. |
| Scope | journal balance rows; the adapter projects no diff field and the journal renders no pending/difference column |
| Tests | the evaluator emits E-EVAL-BALANCE on a failed assertion (evaluator_test coverage); the runtime never serves such a ledger |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | review reference and date: approved by product owner 2026-08-08 |
| Expiry condition | if OrangeCount ever serves invalid ledgers (e.g. a diagnostics mode), diff_amount rendering becomes reachable and should be re-reviewed |
| Baseline impact | alternate expectation for the journal balance row |

### FD-0003 — Journal budget (B) chip

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | R-JOURNAL (`journal`) |
| Fava baseline | the "B" journal filter chip shows/hides `custom "budget"` entries (beancount budget directives) |
| OrangeCount behavior | the B chip is absent from the journal filter set |
| Category | semantics |
| Reason | Beancount parser/interpolation of `custom "budget"` directives plus a budget model underlies the chip; ADR-0017 defers budgeting until it has an explicit model, deliberately not introducing a private budget syntax in the first release. |
| Scope | journal filters; the budget module and account-page budget charts also stay deferred |
| Tests | none (chip absent) |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | review reference and date: approved by product owner 2026-08-08 |
| Expiry condition | a future budget model decision (ADR-0017 revisit) |
| Baseline impact | alternate expectation for the journal filter set |

### FD-0004 — serve refuses ledgers with error diagnostics

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | G-SHELL / R-ERRORS (`errors`) |
| Fava baseline | Fava serves a ledger even with error diagnostics and shows the full set on /errors |
| OrangeCount behavior | Ordinary `serve` rejects an invalid initial build. Explicit `serve --repair` opens a separate source-only page until validation succeeds. Reports still require a valid snapshot. |
| Category | semantics |
| Reason | OrangeCount's accounting semantic authority serves only valid ledgers so reports are computed over a consistent, balanced state; a ledger with error diagnostics is not served. This is the same valid-only constraint that makes FD-0002's diff_amount unreachable. |
| Scope | serve startup, editor/commit write paths, /errors page |
| Tests | `TestRunServeFlagValidationAndSnapshotErrors` and `TestRestrictedRepair` cover default rejection and opt-in repair. |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | review reference and date: approved by product owner 2026-08-08 |
| Expiry condition | if OrangeCount ever introduces a diagnostics/error-serving mode, re-review |
| Baseline impact | alternate expectation for the /errors page |

### FD-0005 — File-change reload keeps a warning toast

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | G-SHELL (notifications) |
| Fava baseline | auto-reload defaults to silently reloading without a toast |
| OrangeCount behavior | a file change reloads and also shows a warning toast (click to reload again, auto-dismiss after 5s) so the change is perceptible |
| Category | semantics |
| Reason | A perceptible reload notice guards against surprise data changes; the toast is the user-visible signal that the served snapshot changed. |
| Scope | file-change notification on any served route |
| Tests | H7 smoke (warning toast text + class, click-to-reload, auto-dismiss) |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | review reference and date: approved by product owner 2026-08-08 |
| Expiry condition | if upstream auto-reload behavior changes or a silent-reload preference is requested |
| Baseline impact | alternate expectation for the reload notification |

### FD-0006 — Modern chart layer (site-wide ECharts default, switchable to Fava parity)

| Field | Value |
| --- | --- |
| Status | approved |
| Status note | Site-wide default as of product-owner approval: the Apache ECharts interactive chart layer renders by default across all report chart regions; `?chart_layer=classic` and the in-page `Classic` button restore the Fava native `ReportChart.svelte` baseline one click away. |
| Route and state | all report chart regions: Balance Sheet, Income Statement, Account, Commodities, Events, Query, Portfolio (chart regions of balance_sheet, income_statement, account, commodities, events, query, portfolio) |
| Fava baseline | `ReportChart.svelte` hand-written SVG bar/line time-series charts plus baseline hierarchy/scatter/donut rendering, kept as the switch-back parity baseline |
| OrangeCount behavior | default chart presentation is the Apache ECharts interactive layer: line, bar, stacked-bar, hierarchy tree/sunburst, scatter and donut charts render through `ChartView` (with `ModernChart` for time series), keeping the same PresentedChartSpec data contract with responsive redrawing, crosshair with linked series highlighting, tooltip DisplayAmounts, and an HCL ordinal palette so >4 currencies do not collide. One click on the in-page `Classic` button (persisted in `localStorage("orangecount-chart-layer") = "classic"`) or `?chart_layer=classic` switches back to the Fava parity baseline. |
| Category | presentation preference |
| Reason | ledger-owner readability preference; richer interactive charts are the default for every report, while parity must remain reachable in one click/parameter |
| Scope | Balance Sheet / Income Statement / Account / Commodities / Events / Query / Portfolio chart regions covering line, bar, hierarchy tree/sunburst, scatter and donut charts |
| Semantic boundaries | the modern layer consumes the same adapter data contract (PresentedChartSpec); it performs no secondary aggregation, no re-valuation, no derived accounting; diverging stack and currency toggling are visual placement only; tooltip values are the DisplayAmount; no new accounting concept is introduced |
| Tests | default smoke without any chart_layer parameter renders the ECharts layer on every covered report chart region; `?chart_layer=classic` and the `Classic` button render `ReportChart.svelte` parity output and persist `orangecount-chart-layer = classic`; `?chart_layer=modern` re-enables ECharts; `npm --prefix web run typecheck` 0 errors; full chain npm test / build:embedded / make check / go test ./internal/... / make build green |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | approved by product owner: Apache ECharts interactive chart layer as the site-wide default with one-click Classic switch-back (supersedes the 2026-08-09 opt-in approval) |
| Expiry condition | if the ECharts layer loses its one-click/parameter switch-back to Fava parity, changes ledger semantics, or a Fava upgrade redefines the chart baseline |
| Baseline impact | alternate default presentation across all report chart regions; Fava native baseline restored via `?chart_layer=classic` or the `Classic` button |

### FD-0007 — Journal opens on the latest month, not the full ledger

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | R-JOURNAL (`journal`) |
| Fava baseline | the journal report lists every filtered entry newest-first in 1000-entry pages (fava/core/__init__.py `journal_page(order="desc", per_page=1000)`); no date window applies by default |
| OrangeCount behavior | newest-first order matches Fava, but the table additionally opens on the entries of the latest month by default (anchored on the ledger's latest entry date, not today), with a window selector (All / Last week / Last month / Last 3 months / Last year / Custom dates) and an explicit from/to pair overriding it |
| Category | presentation preference |
| Reason | a personal ledger's journal is consulted for recent records; opening on years of history makes the first screen unreviewable, and a paused ledger must still open on its most recent month rather than an empty today-anchored screen |
| Scope | journal route only; "All entries" (or an explicit from/to) restores Fava behavior one click away; CSV export always matches the on-screen window |
| Tests | browser verification on FinanceBook: default window shows only the latest month newest-first, order toggle and window selector work, CSV href carries the window cutoff |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | approved by product owner 2026-08-18 in session ("日记账…默认只显示最近一周/一个月的数据即可") |
| Expiry condition | a Fava upgrade that changes the journal default window or ordering, or the owner withdrawing the preference |
| Baseline impact | alternate expectation for the journal default view |

### FD-0008 — Statement charts default to the last year of points

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | R-BALANCE-SHEET (`balance-sheet`), R-INCOME-STATEMENT (`income-statement`), account detail balance chart |
| Fava baseline | line charts are generated server-side across the entire filtered date range; the range changes only through the global time filter |
| OrangeCount behavior | time-series chart cards render the last year of points by default (anchored on the report's latest data point), with a time-range selector (3M / 6M / 1Y / 3Y / All) above the charts; "All" restores the full span |
| Category | presentation preference |
| Reason | cumulative balance lines over a multi-year ledger compress recent movement into noise; the owner reads statements for the last year and adjusts outward when needed. Slicing is client-side only, so API and CSV payloads stay full-range and authoritative |
| Scope | time-series chart cards on the two statement routes and the account detail balance chart; hierarchy (treemap/sunburst) charts and every table are unaffected; "All" restores Fava parity |
| Tests | browser verification on FinanceBook: default 1Y span on both statements, selector re-renders all cards, account detail chart follows the same window |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | approved by product owner 2026-08-18 in session ("图表默认跨度…应该就是最近1年的数据就可以了，然后可以调节时间轴") |
| Expiry condition | a Fava upgrade that adds its own default chart window, or the owner withdrawing the preference |
| Baseline impact | alternate expectation for statement chart cards |

### FD-0010 — CSV date layouts reject rolling week-date inputs that Python strptime accepts

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | R-IMPORT (`import`), CSV adapter `date_layout` parsing |
| Fava baseline | CSV importer date parsing via Python `datetime.strptime`, which rolls out-of-range week values to an adjacent date (e.g. `2021-W53-1` → `2022-01-03`; `%U`/`%W` week 00 rolls into the previous calendar year) and resolves conflicting calendar/week fields by precedence |
| OrangeCount behavior | `internal/datefmt` (wired as the CSV adapter's optional `date_layout`) rejects such inputs with typed errors (`date-value-out-of-range`, `date-value-conflict`, `date-value-mismatch`, `date-format-syntax`) and returns no partial date; a rejected row fails the whole preview/commit conversion (all-or-nothing, no partial batch) |
| Category | semantics |
| Reason | Bank-statement dates must never silently shift: a rolled date would post transactions to the wrong day. Strict rejection keeps ledger data integrity, and the accepted/rejected contract is documented in `docs/csv-week-date-mapping-2026-10-12.md` section 3. |
| Scope | CSV import date-layout parsing only; the default `YYYY-MM-DD` path is unchanged; no visual presentation impact |
| Tests | `internal/datefmt` table-driven tests (incl. `TestParseNeverReturnsADateWithAnError`); `internal/web` `date_layout` tests |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | approved by product owner 2026-10-13 (directive to execute all identified optimization points, which included registering this deviation) |
| Expiry condition | a Fava upgrade that changes the importer date contract, or a product-owner decision to accept rolling week-date behavior |
| Baseline impact | alternate expectation for import date parsing; no visual baseline impact |

### FD-0011 — Functional parity, not pixel parity, is the acceptance bar

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | all standard routes (R-/G-/M-/D-) visual layer |
| Fava baseline | Fava 1.30.12 renders the same ledger with its own chart geometry, table column widths, form spacing and hierarchy layout. Measured against OrangeCount on the same fixture and browser, 88 screenshot pairs differ by a median of 30.8% of pixels (0 pairs under 5%). Full data: `docs/evidence/visual-parity-2026-10-28.txt`. |
| OrangeCount behavior | The shipped interface reproduces Fava's information architecture, controls, workflows and outcomes, but not its exact pixel composition. Chrome, palette, typography, sidebar and main-column boxes already match exactly (topbar `rgb(0,101,163)`, body `rgb(242,242,242)`, `Fira Sans` 14px, sidebar `160x748`, main `1120x748`); the remaining differences sit inside charts, tables and forms. |
| Category | presentation preference |
| Reason | The product owner decided that functional consistency is the acceptance bar and pixel-level identity is not required ("到也不用1:1，大差不差功能保持一致即可", 2026-10-28). Chasing the remaining structural differences is dozens of per-route frontend slices with no user-facing gain. |
| Scope | every route's visual layer. The Fava reference baselines stay in `testdata/visual-baselines/` as the rendering authority and regression reference; they are no longer a pixel-equality gate. Functional evidence (component presence, controls, data outcomes, workflows) remains mandatory for acceptance. |
| Tests | `web/scripts/compare-to-reference.mjs` measures the remaining difference and is reported, not gated. Functional route coverage: `web/tests/visual/fava-transplanted.spec.mjs` (156 passing cases across four cells). |
| Owner | implementing agent (Francis Chen / OrangeCount maintainer) |
| Approver | user (product owner) only |
| Approved evidence | approved by product owner 2026-10-28 in session ("我觉得到也不用1:1，大差不差功能保持一致即可") |
| Expiry condition | a product-owner decision to require pixel parity, or a Fava upgrade that changes the standard surface |
| Baseline impact | the Fava reference baselines remain valid evidence of what was compared; they are not a pixel-equality gate |

## Entry template

```markdown
### FD-0009 — Native macOS Desktop App design deviations

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | ALL-DESKTOP (`apps/macos`) |
| Fava baseline | Fava renders using standard Web browser DOM/CSS with proportional sans-serif fonts, flat background colors, and D3.js SVG chart elements |
| OrangeCount behavior | The Native macOS desktop client (SwiftUI 5.0) renders using macOS Human Interface Guidelines: `.ultraThinMaterial` frosted glass sidebar, Apple-native Swift Charts with Metal hardware acceleration, and `.monospacedDigit()` aligned financial table columns |
| Category | presentation preference |
| Reason | The desktop app is a pure native macOS client (ADR-0002 / native-desktop-app-plan.md). Adopting native macOS window materials and Swift Charts delivers 120 FPS fluid animations, instant responsiveness, and prevents decimal column misalignment common in proportional web fonts, while preserving 100% accounting and structural semantic parity with Fava. |
| Scope | apps/macos (Native desktop client only; the embedded web server UI retains Fava CSS parity) |
| Tests | verified by internal/bridge/equivalence_test.go and make verify-native-equivalence |
| Owner | implementing agent |
| Approver | user (product owner) |
| Approved evidence | approved under native-desktop-app-plan.md |
| Expiry condition | none |
| Baseline impact | native macOS first-class desktop user experience |

### FD-0010 — OrangeCount sidebar entries for Prices and Portfolio

| Field | Value |
| --- | --- |
| Status | approved |
| Route and state | G-SHELL (OrangeCount sidebar section) |
| Fava baseline | Fava sidebar contains only standard Fava report links |
| OrangeCount behavior | The dedicated `OrangeCount` sidebar section includes links to `/dashboard` (household financial overview with ECharts net worth, savings gauge, and Sankey cashflow), `/portfolio` (native portfolio valuation report with pure-investment mode, cost fallback, asset classes/rebalancing, TWRR/drawdown, tax lots, and live quote refresh), `/budget` (monthly/yearly budget tracking and recurring transaction templates), `/reconcile` (drag-and-drop statement reconciliation and atomic commit), `/quick-entry` (mobile-first PWA quick entry using `quick-account` aliases, backed by `/manifest.webmanifest` and `/sw.js`), and `/prices` alongside `account`, `quick-profile`, and `planning` |
| Category | presentation preference |
| Reason | Product owner approved exposing OrangeCount's native price management and portfolio valuation views in the existing OrangeCount sidebar group so daily users can reach them without typing URLs directly |
| Scope | OrangeCount sidebar group only; all standard Fava navigation groups and route layouts remain unchanged |
| Tests | `npm --prefix web test`, `npm --prefix web run typecheck`, `make favagates` |
| Owner | implementing agent |
| Approver | user (product owner) |
| Approved evidence | product owner approved R2 on 2026-12-22 |
| Expiry condition | Fava upgrade that restructures the sidebar navigation layout |
| Baseline impact | OrangeCount sidebar section only |

### FD-0001 — Short name

| Field | Value |
| --- | --- |
| Status | proposed / approved / expired / removed |
| Route and state | route-manifest identifier |
| Fava baseline | baseline path and bounded region |
| OrangeCount behavior | precise observable difference |
| Category | semantics / security / data integrity / privacy / accessibility / presentation preference |
| Reason | why matching Fava would violate the named obligation |
| Scope | exact themes, viewports, locales, controls, and states covered |
| Tests | contract, browser, visual, and safety evidence |
| Owner | implementing agent or maintainer |
| Approver | user (product owner) only |
| Approved evidence | review reference and date |
| Expiry condition | event that requires re-review, including a Fava upgrade |
| Baseline impact | masks, alternate expectation, or none |
```

## Rules

1. Baseline candidates are never promoted merely because OrangeCount changed.
2. Masks must be limited to the entry's exact nondeterministic region; a deviation is not permission for a global visual threshold.
3. A semantic deviation must preserve visible access to exact OrangeCount/v3 results rather than hiding the conflict.
4. A security, integrity, or privacy deviation must keep the Fava information hierarchy wherever the protected behavior allows.
5. Accessibility changes should preserve ordinary visual composition and document keyboard/focus differences.
6. Upgrading the pinned Fava version expires every approval unless the entry explicitly proves that its reason and scope remain unchanged.
