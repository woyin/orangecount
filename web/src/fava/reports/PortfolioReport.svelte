<!-- OrangeCount original component. Native portfolio summary and positions report. -->
<script lang="ts">
  import { onMount } from "svelte";
  import { formatAmount, type DecimalWire } from "./types";

  type Cell = string | number | DecimalWire | null | undefined;

  interface SummaryRow {
    currency?: string;
    total_cost?: Cell;
    total_market_value?: Cell;
    unrealized_gain?: Cell;
    return_pct?: Cell;
    positions_count?: number;
    missing_prices?: number;
  }

  interface PositionRow {
    commodity?: string;
    quantity?: Cell;
    cost_basis?: Cell;
    cost_currency?: string;
    market_price?: Cell;
    price_date?: string;
    market_value?: Cell;
    unrealized_gain?: Cell;
    return_pct?: Cell;
    allocation_pct?: Cell;
    price_status?: string;
  }

  interface PortfolioPayload {
    summary?: SummaryRow | SummaryRow[] | { rows?: SummaryRow[] } | null;
    positions?: PositionRow[] | { rows?: PositionRow[] } | null;
    data?: PortfolioPayload;
    tables?: unknown;
  }

  let date = "";
  let currency = "";
  let account = "";
  let summary: SummaryRow = {};
  let positions: PositionRow[] = [];
  let loading = false;
  let loaded = false;
  let error = "";

  function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
  }

  function rowsFrom(value: unknown): Record<string, unknown>[] {
    if (Array.isArray(value)) return value.filter(isRecord);
    if (isRecord(value)) {
      if (Array.isArray(value.rows)) return value.rows.filter(isRecord);
      if (Array.isArray(value.tables)) {
        for (const table of value.tables) {
          if (isRecord(table) && Array.isArray(table.rows)) return table.rows.filter(isRecord);
        }
      }
    }
    return [];
  }

  function normalize(payload: unknown): { summary: SummaryRow; positions: PositionRow[] } {
    if (!isRecord(payload)) throw new Error("Invalid portfolio response");
    const root: Record<string, unknown> = isRecord(payload.data) ? payload.data : payload;
    let summaryRows = rowsFrom(root.summary);
    let positionRows = rowsFrom(root.positions);
    if (Array.isArray(root.tables)) {
      for (const table of root.tables) {
        if (!isRecord(table)) continue;
        const id = typeof table.id === "string" ? table.id : "";
        if (id === "summary" && summaryRows.length === 0) summaryRows = rowsFrom(table);
        if (id === "positions" && positionRows.length === 0) positionRows = rowsFrom(table);
      }
    }
    return {
      summary: (summaryRows[0] ?? {}) as SummaryRow,
      positions: positionRows as PositionRow[],
    };
  }

  async function readPayload<T>(response: Response): Promise<T> {
    const raw = await response.text();
    let payload: unknown = {};
    if (raw.trim() !== "") {
      try {
        payload = JSON.parse(raw);
      } catch {
        if (!response.ok) throw new Error(`Request failed (${response.status})`);
        throw new Error("Expected a JSON response");
      }
    }
    if (!response.ok) {
      const message = isRecord(payload) && typeof payload.error === "string"
        ? payload.error
        : `Request failed (${response.status}${response.statusText ? " " + response.statusText : ""})`;
      throw new Error(message);
    }
    return payload as T;
  }

  async function loadPortfolio(): Promise<void> {
    loading = true;
    error = "";
    try {
      const params = new URLSearchParams();
      if (date.trim() !== "") params.set("date", date.trim());
      if (currency.trim() !== "") params.set("currency", currency.trim());
      if (account.trim() !== "") params.set("account", account.trim());
      const query = params.toString();
      const init: RequestInit = { headers: { Accept: "application/json" } };
      const response = query === ""
        ? await fetch("/api/v1/reports/portfolio", init)
        : await fetch(`/api/v1/reports/portfolio?${query}`, init);
      const payload = await readPayload<PortfolioPayload>(response);
      const parsed = normalize(payload);
      summary = parsed.summary;
      positions = parsed.positions;
      loaded = true;
    } catch (e) {
      error = e instanceof Error ? e.message : "Portfolio could not load";
    } finally {
      loading = false;
    }
  }

  function display(value: Cell): string {
    if (value === null || value === undefined) return "";
    if (isRecord(value) && typeof value.display === "string" && typeof value.exact === "string" && typeof value.approximate === "boolean") {
      return formatAmount(value as unknown as DecimalWire, true);
    }
    return String(value);
  }

  function numberDisplay(value: Cell): string {
    if (value === null || value === undefined) return "";
    if (isRecord(value) && typeof value.display === "string") return formatAmount(value as unknown as DecimalWire, true);
    return String(value);
  }

  onMount(() => {
    void loadPortfolio();
  });
</script>

<section class="portfolio-report">
  <div class="headerline">
    <h2>Portfolio</h2>
    <label>
      Date
      <input type="date" bind:value={date} />
    </label>
    <label>
      Currency
      <input type="text" bind:value={currency} placeholder="USD" />
    </label>
    <label>
      Account
      <input type="text" bind:value={account} placeholder="Assets:Broker" />
    </label>
    <button type="button" onclick={loadPortfolio} disabled={loading}>Refresh</button>
  </div>

  {#if error}
    <section class="state-panel error-panel" role="alert">{error}</section>
  {:else if loading && !loaded}
    <section class="state-panel" role="status" aria-live="polite">Loading…</section>
  {:else}
    <h3>Summary</h3>
    <div class="table-scroll">
      <table class="report-table portfolio-summary-table">
        <thead>
          <tr>
            <th scope="col">Currency</th>
            <th scope="col" class="num">Total Cost</th>
            <th scope="col" class="num">Total Market Value</th>
            <th scope="col" class="num">Unrealized Gain</th>
            <th scope="col" class="num">Return %</th>
            <th scope="col" class="num">Positions</th>
            <th scope="col" class="num">Missing Prices</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>{summary.currency ?? ""}</td>
            <td class="num">{numberDisplay(summary.total_cost)}</td>
            <td class="num">{numberDisplay(summary.total_market_value)}</td>
            <td class="num">{numberDisplay(summary.unrealized_gain)}</td>
            <td class="num">{numberDisplay(summary.return_pct)}</td>
            <td class="num">{summary.positions_count ?? ""}</td>
            <td class="num">{summary.missing_prices ?? ""}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <h3>Positions</h3>
    <div class="table-scroll">
      <table class="report-table portfolio-positions-table">
        <thead>
          <tr>
            <th scope="col">Commodity</th>
            <th scope="col" class="num">Quantity</th>
            <th scope="col" class="num">Cost Basis</th>
            <th scope="col">Cost Currency</th>
            <th scope="col" class="num">Market Price</th>
            <th scope="col">Price Date</th>
            <th scope="col" class="num">Market Value</th>
            <th scope="col" class="num">Unrealized Gain</th>
            <th scope="col" class="num">Return %</th>
            <th scope="col" class="num">Allocation %</th>
            <th scope="col">Price Status</th>
          </tr>
        </thead>
        <tbody>
          {#each positions as position, index (position.commodity ?? index)}
            <tr>
              <td>{position.commodity ?? ""}</td>
              <td class="num">{display(position.quantity)}</td>
              <td class="num">{display(position.cost_basis)}</td>
              <td>{position.cost_currency ?? ""}</td>
              <td class="num">{display(position.market_price)}</td>
              <td>{position.price_date ?? ""}</td>
              <td class="num">{display(position.market_value)}</td>
              <td class="num">{display(position.unrealized_gain)}</td>
              <td class="num">{display(position.return_pct)}</td>
              <td class="num">{display(position.allocation_pct)}</td>
              <td>{position.price_status ?? ""}</td>
            </tr>
          {:else}
            <tr><td colspan="11" class="empty-state">No positions.</td></tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

<style>
  .table-scroll {
    max-width: 100%;
    overflow-x: auto;
  }

  .report-table {
    width: max-content;
    min-width: 100%;
  }

  .report-table .num {
    text-align: right;
  }

  .empty-state {
    color: var(--text-color-lightest);
    text-align: center;
  }
</style>
