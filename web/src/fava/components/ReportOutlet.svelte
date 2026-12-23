<script lang="ts">
  import type { AdapterClient } from "../adapter-client";
  import AccountReport from "../reports/AccountReport.svelte";
  import GenericReport from "../reports/GenericReport.svelte";
  import HoldingsReport from "../reports/HoldingsReport.svelte";
  import ImportReport from "../reports/ImportReport.svelte";
  import JournalReport from "../reports/JournalReport.svelte";
  import StatisticsReport from "../reports/StatisticsReport.svelte";
  import QueryReport from "../reports/QueryReport.svelte";
  import EditorReport from "../reports/EditorReport.svelte";
  import DocumentsReport from "../reports/DocumentsReport.svelte";
  import ErrorsReport from "../reports/ErrorsReport.svelte";
  import CommoditiesReport from "../reports/CommoditiesReport.svelte";
  import EventsReport from "../reports/EventsReport.svelte";
  import TreeReport from "../reports/TreeReport.svelte";
  import UtilityReport from "../reports/UtilityReport.svelte";
  import QuickProfileReport from "../reports/QuickProfileReport.svelte";
  import PlanningReport from "../reports/PlanningReport.svelte";
  import PricesReport from "../reports/PricesReport.svelte";
  import PortfolioReport from "../reports/PortfolioReport.svelte";
  import DashboardReport from "../reports/DashboardReport.svelte";
  import BudgetReport from "../reports/BudgetReport.svelte";
  import ReconcileReport from "../reports/ReconcileReport.svelte";
  import QuickEntryReport from "../reports/QuickEntryReport.svelte";
  import { notify_err } from "../notifications";
  import { pageLabel } from "../router.mjs";
  import { parseJournalReport, parseTableReport, parseTreeReport, type JournalReport as JournalReportData, type TableReport, type TreeReport as TreeReportData } from "../reports/types";

  export let adapter: AdapterClient;
  export let route: string;
  export let helpPage = "";
  export let query: Record<string, string> = {};
  export let locale = "en";
  export let theme = "system";
  export let operatingCurrencies: string[] = [];
  export let renderCommas = false;
 export let accounts: string[] = [];
 export let accountDetails: Record<string, { balance_string: string; close_date?: string; uptodate_status?: string; last_entry?: string }> = {};
 export let onLocale: (value: string) => void = () => {};
 export let onTheme: (value: string) => void = () => {};
 // Conversion and interval belong to the chart control bar in Fava
 // (ConversionAndInterval inside Chart.svelte), not to the page header.
 export let conversion = "at_cost";
 export let interval = "month";
 export let onConversion: (value: string) => void = () => {};
 export let onInterval: (value: string) => void = () => {};

  let loadedKey = "";
  let loading = false;
  let error: string | null = null;
  let report: TreeReportData | null = null;
  let table: TableReport | null = null;
  let journal: JournalReportData | null = null;
  let statistics: { entriesByType: [string, number][]; postings: TableReport; updateActivity: { account: string; last_entry_date: string; entry_hash: string; balances: Record<string, string> }[] } | null = null;
  let commodityPrices: TableReport | null = null;

  function reportQuery(name: string, value: Record<string, string>): Record<string, string> {
    if (!["holdings", "holdings_by_account", "holdings_by_currency", "holdings_by_cost_currency", "holdings_by_root_account", "holdings_by_commodity", "commodities", "events", "documents", "statistics"].includes(name)) return value;
    const filtered = { ...value };
    delete filtered.time;
    delete filtered.account;
    delete filtered.filter;
    return filtered;
  }

 $: requestKey = `${route}?${new URLSearchParams(query).toString()}`;
  $: if (requestKey !== loadedKey) {
    loadedKey = requestKey;
    void load(requestKey);
  }

  // Fava's commodities page shows the price history chart per base/quote
  // pair on top of the commodity table. The adapter keeps those as two
  // separate reports, so the commodities route loads both and hands the
  // price rows to CommoditiesReport.

  async function load(key: string) {
    loading = true;
    error = null;
    report = null;
    table = null;
    journal = null;
    statistics = null;
    if (["query", "options", "help", "diagnostics", "source", "editor", "import", "quick-profile", "planning", "prices", "portfolio", "dashboard", "budget", "reconcile", "quick-entry"].includes(route) || !["income_statement", "balance_sheet", "trial_balance", "accounts", "journal", "holdings", "holdings_by_account", "holdings_by_currency", "holdings_by_cost_currency", "holdings_by_root_account", "holdings_by_commodity", "commodities", "events", "documents", "statistics", "errors"].includes(route)) {
      loading = false;
      return;
    }
    try {
      const [payload, prices] = await Promise.all([
        adapter.load(route, reportQuery(route, query)),
        route === "commodities" ? adapter.load("prices", reportQuery(route, query)).catch(() => null) : null,
      ]);
      if (key !== requestKey) return;
      if (["income_statement", "balance_sheet", "trial_balance"].includes(route)) {
        report = parseTreeReport(payload);
      } else if (route === "journal") {
        journal = parseJournalReport(payload);
      } else if (route === "statistics") {
        const composite = payload as { entries_by_type?: Record<string, number>; postings_per_account?: unknown; update_activity?: { account: string; last_entry_date: string; entry_hash: string; balances: Record<string, string> }[] };
        const entriesByType = Object.entries(composite.entries_by_type ?? {}).sort(([left], [right]) => left.localeCompare(right));
        statistics = { entriesByType, postings: parseTableReport(composite.postings_per_account), updateActivity: composite.update_activity ?? [] };
      } else {
        table = parseTableReport(payload);
        if (route === "commodities" && prices) commodityPrices = parseTableReport(prices);
        else commodityPrices = null;
      }
    } catch (value) {
      if (key !== requestKey) return;
      notify_err(value);
      error = value instanceof Error ? value.message : "The report could not be loaded.";
    } finally {
      if (key === requestKey) loading = false;
    }
  }
</script>

{#if loading}
  <section class="state-panel" role="status" aria-live="polite">Loading report…</section>
{:else if error}
  <section class="state-panel error-panel" role="alert">{error}</section>
{:else if route === "query"}
  <QueryReport {adapter} query={query} />
{:else if route === "account"}
 <AccountReport adapter={adapter} {query} {locale} {renderCommas} {accountDetails} />
{:else if route === "editor"}
  <EditorReport {adapter} query={query} />
{:else if route === "import"}
  <ImportReport {adapter} />
{:else if ["options", "help", "diagnostics", "source"].includes(route)}
  <UtilityReport {adapter} {route} query={query} helpPage={helpPage} {locale} {theme} {onLocale} {onTheme} />
{:else if route === "quick-profile"}
  <QuickProfileReport {locale} onSaved={() => {}} />
{:else if route === "planning"}
  <PlanningReport {adapter} {locale} />
{:else if route === "prices"}
  <PricesReport {locale} />
{:else if route === "portfolio"}
  <PortfolioReport {locale} />
{:else if route === "dashboard"}
  <DashboardReport {locale} />
{:else if route === "budget"}
  <BudgetReport {adapter} {locale} />
{:else if route === "reconcile"}
  <ReconcileReport {locale} />
{:else if route === "quick-entry"}
  <QuickEntryReport {locale} />
{:else if report}
 <TreeReport {report} {locale} {operatingCurrencies} {renderCommas} {conversion} {interval} {onConversion} {onInterval} singleColumn={route === "trial_balance"} />
{:else if journal}
  <JournalReport report={journal} {renderCommas} />
{:else if statistics}
  <StatisticsReport entriesByType={statistics.entriesByType} postings={statistics.postings} updateActivity={statistics.updateActivity} {locale} {renderCommas} />
{:else if table && (route === "holdings" || route.startsWith("holdings_by_"))}
  <HoldingsReport report={table} {route} {locale} {renderCommas} />
{:else if table && route === "commodities"}
  <CommoditiesReport report={table} prices={commodityPrices} {locale} {renderCommas} />
{:else if table && route === "events"}
  <EventsReport report={table} {locale} />
{:else if table && route === "documents"}
  <DocumentsReport report={table} {locale} adapter={adapter} query={reportQuery(route, query)} {accounts} />
{:else if table && route === "errors"}
  <ErrorsReport report={table} {locale} />
{:else if table}
  <GenericReport report={table} title={pageLabel(route)} {route} {locale} {renderCommas} />
{:else}
  <section class="route-placeholder">
    <p class="headerline"><strong>Fava-aligned shell</strong></p>
    <h2>{route}</h2>
    <p>This route is staged until its OrangeCount adapter contract is implemented.</p>
  </section>
{/if}
