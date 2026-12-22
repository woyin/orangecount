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

  interface AnalyticsPosition {
    commodity?: string;
    realized_gain?: string;
    xirr?: number | null;
  }

  interface AnalyticsHistoryPoint {
    date?: string;
    cost_basis?: string;
    market_value?: string;
    unrealized_gain?: string;
  }

  interface Analytics {
    currency?: string;
    as_of?: string;
    total_realized_gain?: string;
    total_xirr?: number | null;
    positions?: AnalyticsPosition[];
    history?: AnalyticsHistoryPoint[];
  }

  interface PortfolioPayload {
    summary?: SummaryRow | SummaryRow[] | { rows?: SummaryRow[] } | null;
    positions?: PositionRow[] | { rows?: PositionRow[] } | null;
    analytics?: Analytics | null;
    data?: PortfolioPayload;
    tables?: unknown;
  }

  const CHART_WIDTH = 640;
  const CHART_HEIGHT = 220;
  const CHART_PAD_LEFT = 14;
  const CHART_PAD_RIGHT = 14;
  const CHART_PAD_TOP = 16;
  const CHART_PAD_BOTTOM = 26;

  interface ChartModel {
    cost: string;
    market: string;
    start: string;
    end: string;
    minLabel: string;
    maxLabel: string;
  }

  let date = "";
  let currency = "";
  let account = "";
  let summary: SummaryRow = {};
  let positions: PositionRow[] = [];
  let analytics: Analytics = {};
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

  function normalize(payload: unknown): { summary: SummaryRow; positions: PositionRow[]; analytics: Analytics } {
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
    const rawAnalytics = isRecord(root.analytics) ? root.analytics : {};
    return {
      summary: (summaryRows[0] ?? {}) as SummaryRow,
      positions: positionRows as PositionRow[],
      analytics: rawAnalytics as Analytics,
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
      analytics = parsed.analytics;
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

  function percent(value: number | null | undefined): string {
    if (value === null || value === undefined || !Number.isFinite(value)) return "—";
    return `${(value * 100).toFixed(2)}%`;
  }

  function gainText(value: string | null | undefined): string {
    if (value === null || value === undefined || value.trim() === "") return "—";
    return value;
  }

  function parseNumeric(value: string | null | undefined): number | null {
    if (value === null || value === undefined) return null;
    const cleaned = value.replace(/,/g, "").trim();
    if (cleaned === "") return null;
    const parsed = Number(cleaned);
    return Number.isFinite(parsed) ? parsed : null;
  }

  function axisLabel(value: number): string {
    return value.toLocaleString(undefined, { maximumFractionDigits: 2 });
  }

  function buildChart(history: AnalyticsHistoryPoint[] | undefined): ChartModel | null {
    if (!Array.isArray(history) || history.length < 2) return null;
    const rows = history.map((point) => ({
      date: typeof point.date === "string" ? point.date : "",
      cost: parseNumeric(point.cost_basis),
      market: parseNumeric(point.market_value),
    }));
    const values = rows.flatMap((row) => [row.cost, row.market]).filter((v): v is number => v !== null);
    if (values.length < 2) return null;
    const min = Math.min(...values);
    const max = Math.max(...values);
    const span = max - min || Math.abs(max) || 1;
    const innerWidth = CHART_WIDTH - CHART_PAD_LEFT - CHART_PAD_RIGHT;
    const innerHeight = CHART_HEIGHT - CHART_PAD_TOP - CHART_PAD_BOTTOM;
    const xAt = (index: number) =>
      rows.length < 2 ? CHART_PAD_LEFT + innerWidth / 2 : CHART_PAD_LEFT + (innerWidth * index) / (rows.length - 1);
    const yAt = (value: number) => CHART_PAD_TOP + innerHeight - ((value - min) / span) * innerHeight;
    const polyline = (key: "cost" | "market"): string =>
      rows
        .map((row, index) => {
          const value = row[key];
          if (value === null) return null;
          return `${xAt(index).toFixed(2)},${yAt(value).toFixed(2)}`;
        })
        .filter((point): point is string => point !== null)
        .join(" ");
    const cost = polyline("cost");
    const market = polyline("market");
    if (cost === "" && market === "") return null;
    return {
      cost,
      market,
      start: rows[0].date,
      end: rows[rows.length - 1].date,
      minLabel: axisLabel(min),
      maxLabel: axisLabel(max),
    };
  }

  $: analyticsPositions = new Map<string, AnalyticsPosition>(
    (analytics.positions ?? [])
      .filter((item): item is AnalyticsPosition => isRecord(item) && typeof item.commodity === "string")
      .map((item) => [item.commodity as string, item]),
  );

  $: chart = buildChart(analytics.history);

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
    <div class="analytics-cards">
      <div class="analytics-card">
        <div class="analytics-label">Realized P&amp;L</div>
        <div class="analytics-value">{gainText(analytics.total_realized_gain)}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">Portfolio XIRR</div>
        <div class="analytics-value">{percent(analytics.total_xirr)}</div>
      </div>
    </div>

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
            <th scope="col" class="num">Realized P&amp;L</th>
            <th scope="col" class="num">XIRR</th>
          </tr>
        </thead>
        <tbody>
          {#each positions as position, index (position.commodity ?? index)}
            {@const analyticsPosition = analyticsPositions.get(position.commodity ?? "")}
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
              <td class="num">{gainText(analyticsPosition?.realized_gain)}</td>
              <td class="num">{percent(analyticsPosition?.xirr)}</td>
            </tr>
          {:else}
            <tr><td colspan="13" class="empty-state">No positions.</td></tr>
          {/each}
        </tbody>
      </table>
    </div>

    {#if chart}
      <h3>Performance</h3>
      <figure class="analytics-chart">
        <figcaption class="chart-legend">
          <span class="legend-item">
            <span class="legend-swatch swatch-market" aria-hidden="true"></span>Market Value
          </span>
          <span class="legend-item">
            <span class="legend-swatch swatch-cost" aria-hidden="true"></span>Cost Basis
          </span>
        </figcaption>
        <div class="table-scroll">
          <svg
            class="chart-svg"
            viewBox={`0 0 ${CHART_WIDTH} ${CHART_HEIGHT}`}
            role="img"
            aria-label="Market value versus cost basis over time"
            preserveAspectRatio="none"
          >
            <line
              class="chart-axis-line"
              x1={CHART_PAD_LEFT}
              y1={CHART_HEIGHT - CHART_PAD_BOTTOM}
              x2={CHART_WIDTH - CHART_PAD_RIGHT}
              y2={CHART_HEIGHT - CHART_PAD_BOTTOM}
            />
            <line
              class="chart-grid-line"
              x1={CHART_PAD_LEFT}
              y1={CHART_PAD_TOP}
              x2={CHART_WIDTH - CHART_PAD_RIGHT}
              y2={CHART_PAD_TOP}
            />
            <text class="chart-tick" x={CHART_PAD_LEFT} y={CHART_PAD_TOP - 4}>{chart.maxLabel}</text>
            <text class="chart-tick" x={CHART_PAD_LEFT} y={CHART_HEIGHT - CHART_PAD_BOTTOM + 16}>{chart.minLabel}</text>
            {#if chart.market !== ""}
              <polyline class="chart-line swatch-market" points={chart.market} fill="none" />
            {/if}
            {#if chart.cost !== ""}
              <polyline class="chart-line swatch-cost" points={chart.cost} fill="none" />
            {/if}
          </svg>
        </div>
        <div class="chart-dates">
          <span>{chart.start}</span>
          <span>{chart.end}</span>
        </div>
      </figure>
    {/if}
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

  .analytics-cards {
    display: flex;
    flex-wrap: wrap;
    gap: var(--flex-gap, 12px);
    margin: 0 0 1rem;
  }

  .analytics-card {
    flex: 1 1 12rem;
    min-width: 10rem;
    padding: 0.75rem 1rem;
    border: 1px solid var(--border, #d0d0d0);
    border-radius: 4px;
    background: var(--background-darker, #f5f5f5);
  }

  .analytics-label {
    color: var(--text-color-lighter, #666);
    font-size: 0.85em;
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }

  .analytics-value {
    margin-top: 0.25rem;
    font-size: 1.35em;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    color: var(--text-color, #222);
  }

  .analytics-chart {
    margin: 0 0 1rem;
    padding: 0.5rem 0.75rem 0.25rem;
    border: 1px solid var(--border, #d0d0d0);
    border-radius: 4px;
    background: var(--background, #fff);
  }

  .chart-legend {
    display: flex;
    gap: 1rem;
    margin-bottom: 0.25rem;
    font-size: 0.85em;
    color: var(--text-color-lighter, #666);
  }

  .legend-item {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
  }

  .legend-swatch {
    display: inline-block;
    width: 0.85rem;
    height: 0.2rem;
    border-radius: 1px;
  }

  .swatch-market {
    background: var(--series-0, #1f77b4);
    stroke: var(--series-0, #1f77b4);
  }

  .swatch-cost {
    background: var(--series-1, #ff7f0e);
    stroke: var(--series-1, #ff7f0e);
  }

  .chart-svg {
    display: block;
    width: 100%;
    height: 220px;
  }

  .chart-line {
    stroke-width: 2;
    stroke-linejoin: round;
    stroke-linecap: round;
    vector-effect: non-scaling-stroke;
  }

  .chart-axis-line {
    stroke: var(--border-darker, #b0b0b0);
    stroke-width: 1;
    vector-effect: non-scaling-stroke;
  }

  .chart-grid-line {
    stroke: var(--border-lighter, #e0e0e0);
    stroke-width: 1;
    stroke-dasharray: 4 4;
    vector-effect: non-scaling-stroke;
  }

  .chart-tick {
    font-size: 10px;
    fill: var(--text-color-lightest, #888);
  }

  .chart-dates {
    display: flex;
    justify-content: space-between;
    font-size: 0.8em;
    color: var(--text-color-lightest, #888);
  }
</style>
