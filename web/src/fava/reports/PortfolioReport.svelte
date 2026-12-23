<!-- OrangeCount original component. Native portfolio summary and positions report. -->
<script lang="ts">
  import { onMount, onDestroy } from "svelte";
  import * as echarts from "echarts/core";
  import { LineChart, PieChart } from "echarts/charts";
  import {
    GridComponent,
    TooltipComponent,
    LegendComponent,
    DataZoomComponent,
    MarkPointComponent,
    MarkLineComponent,
    ToolboxComponent,
  } from "echarts/components";
  import { CanvasRenderer } from "echarts/renderers";
  import { formatAmount, type DecimalWire } from "./types";

  echarts.use([
    LineChart,
    PieChart,
    GridComponent,
    TooltipComponent,
    LegendComponent,
    DataZoomComponent,
    MarkPointComponent,
    MarkLineComponent,
    ToolboxComponent,
    CanvasRenderer,
  ]);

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

  interface LotDetail {
    account?: string;
    acquisition_date?: string;
    holding_days?: number;
    quantity?: string;
    unit_cost?: string;
    cost_currency?: string;
    cost_basis?: string;
    market_value?: string;
    unrealized_gain?: string;
    return_pct?: number | null;
    label?: string;
  }

  interface ActivityEvent {
    date?: string;
    type?: string;
    account?: string;
    quantity?: string;
    amount?: string;
    currency?: string;
    narration?: string;
  }

  interface AnalyticsPosition {
    commodity?: string;
    realized_gain?: string;
    xirr?: number | null;
    asset_class?: string;
    dividends_income?: string;
    unrealized_gain?: string;
    total_gain?: string;
    total_return_pct?: number | null;
    lots?: LotDetail[];
    recent_events?: ActivityEvent[];
  }

  interface AnalyticsHistoryPoint {
    date?: string;
    cost_basis?: string;
    market_value?: string;
    unrealized_gain?: string;
    twrr_nav?: number | null;
  }

  interface AssetClassRow {
    asset_class?: string;
    count?: number;
    cost_basis?: string;
    market_value?: string;
    unrealized_gain?: string;
    realized_gain?: string;
    dividends_income?: string;
    total_gain?: string;
    allocation_pct?: number | null;
    target_pct?: number | null;
    drift_pct?: number | null;
    rebalance_delta?: number | null;
  }

  interface Contributor {
    commodity?: string;
    asset_class?: string;
    total_gain?: string;
    total_return_pct?: number | null;
  }

  interface Analytics {
    currency?: string;
    as_of?: string;
    total_realized_gain?: string;
    total_xirr?: number | null;
    total_cost?: string;
    total_market_value?: string;
    total_unrealized_gain?: string;
    total_dividends_income?: string;
    total_gain?: string;
    total_return_pct?: number | null;
    twrr?: number | null;
    max_drawdown_pct?: number | null;
    max_drawdown_peak_date?: string;
    max_drawdown_trough_date?: string;
    exclude_cash?: boolean;
    fallback?: string;
    asset_classes?: AssetClassRow[];
    top_gainers?: Contributor[];
    top_detractors?: Contributor[];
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

  interface CommodityStatus {
    commodity?: string;
    quote_currency?: string;
    source?: string;
    last_price?: string;
    last_date?: string;
    age_days?: number;
    status?: string;
  }

  interface PriceStatusResponse {
    snapshot_id?: string;
    date?: string;
    default_quote?: string;
    max_age_days?: number;
    has_config?: boolean;
    items?: CommodityStatus[];
  }

  interface BatchFailedItem {
    commodity?: string;
    quote?: string;
    source?: string;
    error?: string;
  }

  interface BatchPreviewResponse {
    valid?: boolean;
    preview_id?: string;
    token?: string;
    snapshot_id?: string;
    target?: string;
    count?: number;
    updates?: unknown[];
    skipped?: unknown[];
    failed?: BatchFailedItem[];
    directive?: string;
  }

  interface BatchCommitResponse {
    published?: boolean;
    snapshot_id?: string;
    target?: string;
    backup?: string;
    count?: number;
  }

  interface StagedBatch {
    preview_id: string;
    snapshot_id: string;
    target: string;
    count: number;
    failedCount: number;
    skippedCount: number;
    directive: string;
  }

  type ChartMode = "value" | "twrr";

  interface HistoryRow {
    date: string;
    cost: number | null;
    market: number | null;
    nav: number | null;
  }

  const BLUE = "#2563eb";
  const BLUE_LIGHT = "#60a5fa";
  const AMBER = "#f59e0b";
  const EMERALD = "#10b981";
  const SLATE = "#94a3b8";
  const DONUT_PALETTE = ["#2563eb", "#10b981", "#f59e0b", "#8b5cf6", "#ec4899", "#06b6d4", "#ef4444", "#84cc33", "#f97316", "#6366f1"];

  let mainChartEl: HTMLDivElement | undefined;
  let donutChartEl: HTMLDivElement | undefined;
  let mainInstance: echarts.ECharts | null = null;
  let donutInstance: echarts.ECharts | null = null;
  let chartResizeObserver: ResizeObserver | null = null;

  let date = "";
  let currency = "";
  let account = "";
  let excludeCash = false;
  let costFallback = false;
  let targets = "";
  let summary: SummaryRow = {};
  let positions: PositionRow[] = [];
  let analytics: Analytics = {};
  let loading = false;
  let loaded = false;
  let error = "";
  let chartMode: ChartMode = "value";
  let expandedCommodity: string | null = null;

  let priceStatus: PriceStatusResponse | null = null;
  let priceStatusError = "";
  let batchBusy = "";
  let batchError = "";
  let batchMessage = "";
  let stagedBatch: StagedBatch | null = null;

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
        if (!response.ok) throw new Error("Request failed (" + response.status + ")");
        throw new Error("Expected a JSON response");
      }
    }
    if (!response.ok) {
      const message = isRecord(payload) && typeof payload.error === "string"
        ? payload.error
        : "Request failed (" + response.status + (response.statusText ? " " + response.statusText : "") + ")";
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
      if (excludeCash) params.set("exclude_cash", "true");
      if (costFallback) params.set("fallback", "cost");
      if (targets.trim() !== "") params.set("targets", targets.trim());
      const query = params.toString();
      const init: RequestInit = { headers: { Accept: "application/json" } };
      const response = query === ""
        ? await fetch("/api/v1/reports/portfolio", init)
        : await fetch("/api/v1/reports/portfolio?" + query, init);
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

  async function loadPriceStatus(): Promise<void> {
    priceStatusError = "";
    try {
      const trimmed = date.trim();
      const init: RequestInit = { headers: { Accept: "application/json" } };
      const response = trimmed === ""
        ? await fetch("/api/v1/prices/status", init)
        : await fetch("/api/v1/prices/status?date=" + encodeURIComponent(trimmed), init);
      if (!response.ok) {
        // Price status is optional: stay silent for 400 and other failures.
        priceStatus = null;
        return;
      }
      const payload = await readPayload<PriceStatusResponse>(response);
      if (!Array.isArray(payload.items)) {
        priceStatus = null;
        return;
      }
      priceStatus = payload;
    } catch {
      priceStatus = null;
    }
  }

  async function postJson<T>(urls: string[], body: unknown): Promise<T> {
    let lastError = "";
    for (const url of urls) {
      const response = await fetch(url, {
        method: "POST",
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      if (response.status === 404 && url !== urls[urls.length - 1]) {
        lastError = "Request failed (404)";
        continue;
      }
      return await readPayload<T>(response);
    }
    throw new Error(lastError === "" ? "Request failed" : lastError);
  }

  async function refreshPricesPreview(): Promise<void> {
    if (batchBusy !== "") return;
    batchBusy = "preview";
    batchError = "";
    batchMessage = "";
    try {
      const body: Record<string, string> = { date: date.trim() || today() };
      const result = await postJson<BatchPreviewResponse>(
        ["/api/v1/prices/batch/preview", "/api/v1/prices/batch-preview"],
        body,
      );
      const previewID = result.preview_id || result.token || "";
      const snapshotID = result.snapshot_id || priceStatus?.snapshot_id || "";
      if (previewID === "" || snapshotID === "") throw new Error("Batch preview response is missing preview_id or snapshot_id");
      const updates = Array.isArray(result.updates) ? result.updates.length : 0;
      const failedCount = Array.isArray(result.failed) ? result.failed.length : 0;
      const skippedCount = Array.isArray(result.skipped) ? result.skipped.length : 0;
      const count = typeof result.count === "number" && Number.isFinite(result.count) ? result.count : updates;
      stagedBatch = {
        preview_id: previewID,
        snapshot_id: snapshotID,
        target: result.target || "",
        count,
        failedCount,
        skippedCount,
        directive: result.directive || "",
      };
      batchMessage = "Price preview ready: " + String(count) + " update(s), " + String(failedCount) + " failure(s), " + String(skippedCount) + " skipped.";
    } catch (e) {
      batchError = e instanceof Error ? e.message : "Price refresh preview failed";
    } finally {
      batchBusy = "";
    }
  }

  async function commitPrices(): Promise<void> {
    if (batchBusy !== "") return;
    if (!stagedBatch) {
      batchError = "Run Refresh Prices before committing";
      return;
    }
    batchBusy = "commit";
    batchError = "";
    batchMessage = "";
    try {
      const result = await postJson<BatchCommitResponse>(
        ["/api/v1/prices/batch-commit", "/api/v1/prices/batch/commit"],
        { preview_id: stagedBatch.preview_id, snapshot_id: stagedBatch.snapshot_id },
      );
      if (result.published === false) throw new Error("Price batch could not be committed");
      const count = typeof result.count === "number" ? result.count : stagedBatch.count;
      stagedBatch = null;
      batchMessage = "Committed " + String(count) + " price update(s).";
      await Promise.all([loadPortfolio(), loadPriceStatus()]);
    } catch (e) {
      batchError = e instanceof Error ? e.message : "Price commit failed";
    } finally {
      batchBusy = "";
    }
  }

  function today(): string {
    return new Date().toISOString().slice(0, 10);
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
    return (value * 100).toFixed(2) + "%";
  }

  function percentPoints(value: number | null | undefined): string {
    if (value === null || value === undefined || !Number.isFinite(value)) return "—";
    return value.toFixed(2) + "%";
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

  function escapeHtml(value: string): string {
    return value.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
  }

  function hexToRgba(hex: string, alpha: number): string {
    const clean = hex.replace("#", "");
    const num = parseInt(clean, 16);
    const r = (num >> 16) & 255;
    const g = (num >> 8) & 255;
    const b = num & 255;
    return "rgba(" + r + ", " + g + ", " + b + ", " + alpha + ")";
  }

  const compactFmt = new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 2 });
  const valueFmt = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });

  function renderPerformanceChart(): void {
    if (!mainInstance) return;
    const rows = historyRows;
    const mode = chartMode;
    if (rows.length < 2) {
      mainInstance.clear();
      return;
    }
    const dates = rows.map((row) => row.date);
    const axisCommon = {
      axisLine: { lineStyle: { color: hexToRgba(SLATE, 0.4) } },
      axisTick: { show: false },
      axisLabel: { color: "#64748b", fontSize: 11, hideOverlap: true },
      splitLine: { lineStyle: { color: hexToRgba(SLATE, 0.18), type: "dashed" as const } },
    };
    const zoom = [
      { type: "inside" as const, start: 0, end: 100 },
      {
        type: "slider" as const,
        height: 18,
        bottom: 8,
        start: 0,
        end: 100,
        borderColor: hexToRgba(SLATE, 0.25),
        fillerColor: hexToRgba(mode === "twrr" ? EMERALD : BLUE, 0.18),
        backgroundColor: hexToRgba(SLATE, 0.08),
        handleStyle: { color: mode === "twrr" ? EMERALD : BLUE },
        dataBackground: {
          lineStyle: { color: hexToRgba(mode === "twrr" ? EMERALD : BLUE, 0.35) },
          areaStyle: { color: hexToRgba(mode === "twrr" ? EMERALD : BLUE, 0.12) },
        },
      },
    ];
    const toolbox = {
      right: 10,
      top: 2,
      itemSize: 14,
      iconStyle: { borderColor: "#64748b" },
      feature: {
        saveAsImage: {
          title: "PNG",
          pixelRatio: 2,
          backgroundColor: "#ffffff",
          name: mode === "twrr" ? "twrr-net-value" : "market-value-vs-cost",
        },
        restore: { title: "Reset" },
      },
    };
    const base: echarts.EChartsCoreOption = {
      animationDuration: 480,
      animationEasing: "cubicOut",
      backgroundColor: "transparent",
      grid: { top: 36, right: 24, bottom: 62, left: 64, containLabel: false },
      legend: {
        top: 4,
        left: 8,
        itemWidth: 14,
        itemHeight: 8,
        textStyle: { color: "#475569", fontSize: 11 },
      },
      toolbox,
      tooltip: {
        trigger: "axis",
        confine: true,
        backgroundColor: "rgba(255, 255, 255, 0.96)",
        borderColor: "rgba(148, 163, 184, 0.35)",
        borderWidth: 1,
        padding: [10, 12],
        textStyle: { color: "#0f172a", fontSize: 12 },
        extraCssText:
          "backdrop-filter: blur(10px); -webkit-backdrop-filter: blur(10px); border-radius: 10px; box-shadow: 0 8px 28px rgba(0, 0, 0, 0.22);",
        axisPointer: { type: "line", lineStyle: { color: hexToRgba(SLATE, 0.6), type: "dashed", width: 1 } },
      },
      xAxis: { type: "category", boundaryGap: false, data: dates, ...axisCommon },
      yAxis: {
        type: "value",
        scale: true,
        axisLabel: {
          color: "#64748b",
          fontSize: 11,
          formatter: (val: number) => (mode === "twrr" ? val.toFixed(3) : compactFmt.format(val)),
        },
        splitLine: axisCommon.splitLine,
      },
      dataZoom: zoom,
    };

    if (mode === "twrr") {
      const navValues = rows.map((row) => row.nav);
      const navSeries = rows.map((row) => row.nav);
      const hasNav = navSeries.filter((v): v is number => v !== null).length >= 2;
      if (!hasNav) {
        mainInstance.clear();
        return;
      }
      let maxIdx = -1;
      let minIdx = -1;
      for (let i = 0; i < navValues.length; i += 1) {
        const value = navValues[i];
        if (value === null) continue;
        if (maxIdx < 0 || value > (navValues[maxIdx] as number)) maxIdx = i;
        if (minIdx < 0 || value < (navValues[minIdx] as number)) minIdx = i;
      }
      const markPointData: Array<Record<string, unknown>> = [];
      if (maxIdx >= 0) {
        markPointData.push({
          name: "High",
          coord: [dates[maxIdx], navValues[maxIdx]],
          value: navValues[maxIdx],
          itemStyle: { color: EMERALD, borderColor: "#ffffff", borderWidth: 2, shadowBlur: 10, shadowColor: hexToRgba(EMERALD, 0.6) },
          label: { position: "top", color: "#047857", fontSize: 10, formatter: "High " + (navValues[maxIdx] as number).toFixed(4) },
        });
      }
      if (minIdx >= 0) {
        markPointData.push({
          name: "Low",
          coord: [dates[minIdx], navValues[minIdx]],
          value: navValues[minIdx],
          itemStyle: { color: "#ef4444", borderColor: "#ffffff", borderWidth: 2, shadowBlur: 10, shadowColor: hexToRgba("#ef4444", 0.6) },
          label: { position: "bottom", color: "#b91c1c", fontSize: 10, formatter: "Low " + (navValues[minIdx] as number).toFixed(4) },
        });
      }
      base.tooltip = {
        ...(base.tooltip as Record<string, unknown>),
        formatter: (params: unknown) => {
          const items = Array.isArray(params) ? params : [params];
          const first = items[0] as { dataIndex?: number } | undefined;
          const idx = first && typeof first.dataIndex === "number" ? first.dataIndex : -1;
          if (idx < 0 || idx >= rows.length) return "";
          const nav = rows[idx].nav;
          const navText = nav === null ? "—" : nav.toFixed(4);
          return `<div style="min-width:170px;font-variant-numeric:tabular-nums">
            <div style="display:flex;align-items:center;gap:6px;margin-bottom:5px">
              <span style="display:inline-block;width:8px;height:8px;border-radius:50%;background:${EMERALD};box-shadow:0 0 8px ${hexToRgba(EMERALD, 0.8)}"></span>
              <span style="font-weight:600;color:#0f172a">${escapeHtml(rows[idx].date)}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.5">
              <span style="color:#64748b">TWRR Net Value</span>
              <span style="font-weight:600;color:#047857">${navText}</span>
            </div>
          </div>`;
        },
      };
      base.series = [
        {
          name: "TWRR Net Value",
          type: "line",
          smooth: true,
          smoothMonotone: "x",
          connectNulls: true,
          symbol: "circle",
          symbolSize: 6,
          showSymbol: false,
          lineStyle: { width: 2.5, color: EMERALD, shadowBlur: 12, shadowColor: hexToRgba(EMERALD, 0.45), shadowOffsetY: 4 },
          itemStyle: { color: EMERALD, borderColor: "#ffffff", borderWidth: 2 },
          areaStyle: {
            color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: hexToRgba(EMERALD, 0.35) },
              { offset: 0.6, color: hexToRgba(EMERALD, 0.12) },
              { offset: 1, color: hexToRgba(EMERALD, 0.01) },
            ]),
          },
          markPoint: { symbol: "circle", symbolSize: 9, data: markPointData },
          markLine: {
            silent: true,
            symbol: "none",
            lineStyle: { color: hexToRgba(SLATE, 0.8), type: "dashed", width: 1.2 },
            label: { formatter: "1.0000", color: "#64748b", fontSize: 10, position: "insideEndTop" },
            data: [{ yAxis: 1 }],
          },
          data: navSeries,
        },
      ];
    } else {
      const marketSeries = rows.map((row) => row.market);
      const costSeries = rows.map((row) => row.cost);
      const hasData =
        marketSeries.filter((v): v is number => v !== null).length >= 2 ||
        costSeries.filter((v): v is number => v !== null).length >= 2;
      if (!hasData) {
        mainInstance.clear();
        return;
      }
      base.tooltip = {
        ...(base.tooltip as Record<string, unknown>),
        formatter: (params: unknown) => {
          const items = Array.isArray(params) ? params : [params];
          const first = items[0] as { dataIndex?: number } | undefined;
          const idx = first && typeof first.dataIndex === "number" ? first.dataIndex : -1;
          if (idx < 0 || idx >= rows.length) return "";
          const row = rows[idx];
          const market = row.market;
          const cost = row.cost;
          const gain = market !== null && cost !== null ? market - cost : null;
          const returnPct = market !== null && cost !== null && Math.abs(cost) > 1e-12 ? (gain as number) / cost : null;
          const gainColor = gain === null ? "#64748b" : gain > 0 ? "#059669" : gain < 0 ? "#dc2626" : "#64748b";
          const gainText = gain === null ? "—" : (gain > 0 ? "+" : "") + valueFmt.format(gain);
          const returnText = returnPct === null ? "—" : (returnPct > 0 ? "+" : "") + (returnPct * 100).toFixed(2) + "%";
          const marketText = market === null ? "—" : valueFmt.format(market);
          const costText = cost === null ? "—" : valueFmt.format(cost);
          return `<div style="min-width:200px;font-variant-numeric:tabular-nums">
            <div style="display:flex;align-items:center;gap:6px;margin-bottom:6px">
              <span style="display:inline-block;width:8px;height:8px;border-radius:50%;background:${BLUE};box-shadow:0 0 8px ${hexToRgba(BLUE, 0.8)}"></span>
              <span style="font-weight:600;color:#0f172a">${escapeHtml(row.date)}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">Market Value</span>
              <span style="font-weight:600;color:${BLUE}">${marketText}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">Cost Basis</span>
              <span style="font-weight:600;color:${AMBER}">${costText}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">Unrealized Gain</span>
              <span style="font-weight:600;color:${gainColor}">${gainText}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">Return %</span>
              <span style="font-weight:600;color:${gainColor}">${returnText}</span>
            </div>
          </div>`;
        },
      };
      base.series = [
        {
          name: "Market Value",
          type: "line",
          smooth: true,
          smoothMonotone: "x",
          connectNulls: true,
          symbol: "circle",
          symbolSize: 6,
          showSymbol: false,
          z: 3,
          lineStyle: { width: 2.5, color: BLUE, shadowBlur: 14, shadowColor: hexToRgba(BLUE_LIGHT, 0.55), shadowOffsetY: 4 },
          itemStyle: { color: BLUE, borderColor: "#ffffff", borderWidth: 2 },
          emphasis: { focus: "series", scale: 1.4 },
          areaStyle: {
            color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: hexToRgba(BLUE, 0.38) },
              { offset: 0.55, color: hexToRgba(BLUE_LIGHT, 0.14) },
              { offset: 1, color: hexToRgba(BLUE, 0.01) },
            ]),
          },
          data: marketSeries,
        },
        {
          name: "Cost Basis",
          type: "line",
          smooth: true,
          smoothMonotone: "x",
          connectNulls: true,
          symbol: "circle",
          symbolSize: 5,
          showSymbol: false,
          z: 2,
          lineStyle: { width: 2, color: AMBER, type: "dashed", shadowBlur: 6, shadowColor: hexToRgba(AMBER, 0.3) },
          itemStyle: { color: AMBER, borderColor: "#ffffff", borderWidth: 2 },
          emphasis: { focus: "series", scale: 1.3 },
          areaStyle: {
            color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: hexToRgba(AMBER, 0.12) },
              { offset: 1, color: hexToRgba(AMBER, 0.01) },
            ]),
          },
          data: costSeries,
        },
      ];
    }

    mainInstance.setOption(base, true);
  }

  function renderDonutChart(): void {
    if (!donutInstance) return;
    const items = assetClasses
      .map((row) => ({
        name: row.asset_class ?? "Unclassified",
        value: parseNumeric(row.market_value) ?? 0,
      }))
      .filter((item) => item.value > 0);
    if (items.length === 0) {
      donutInstance.clear();
      return;
    }
    const total = items.reduce((sum, item) => sum + item.value, 0);
    const totalText = valueFmt.format(total);
    const option: echarts.EChartsCoreOption = {
      animationDuration: 520,
      animationEasing: "cubicOut",
      backgroundColor: "transparent",
      color: DONUT_PALETTE,
      title: {
        text: totalText,
        subtext: "Total Market Value",
        left: "center",
        top: "43%",
        textStyle: { color: "#0f172a", fontSize: 18, fontWeight: 700 },
        subtextStyle: { color: "#64748b", fontSize: 11 },
      },
      tooltip: {
        trigger: "item",
        confine: true,
        backgroundColor: "rgba(255, 255, 255, 0.96)",
        borderColor: "rgba(148, 163, 184, 0.35)",
        borderWidth: 1,
        padding: [10, 12],
        textStyle: { color: "#0f172a", fontSize: 12 },
        extraCssText:
          "backdrop-filter: blur(10px); -webkit-backdrop-filter: blur(10px); border-radius: 10px; box-shadow: 0 8px 28px rgba(0, 0, 0, 0.22);",
        formatter: (params: unknown) => {
          const p = params as { name?: string; value?: number; percent?: number; color?: string };
          const name = escapeHtml(p.name ?? "");
          const value = typeof p.value === "number" ? valueFmt.format(p.value) : "—";
          const pct = typeof p.percent === "number" ? p.percent.toFixed(2) + "%" : "—";
          const color = p.color ?? BLUE;
          return `<div style="min-width:150px;font-variant-numeric:tabular-nums">
            <div style="display:flex;align-items:center;gap:6px;margin-bottom:5px">
              <span style="display:inline-block;width:8px;height:8px;border-radius:50%;background:${color}"></span>
              <span style="font-weight:600;color:#0f172a">${name}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">Market Value</span>
              <span style="font-weight:600">${value}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">Allocation</span>
              <span style="font-weight:600;color:${color}">${pct}</span>
            </div>
          </div>`;
        },
      },
      legend: {
        type: "scroll",
        orient: "horizontal",
        bottom: 4,
        left: "center",
        itemWidth: 10,
        itemHeight: 10,
        textStyle: { color: "#475569", fontSize: 11 },
      },
      series: [
        {
          name: "Asset Allocation",
          type: "pie",
          radius: ["56%", "78%"],
          center: ["50%", "47%"],
          avoidLabelOverlap: true,
          padAngle: 2,
          itemStyle: {
            borderRadius: 8,
            borderColor: "#ffffff",
            borderWidth: 2,
            shadowBlur: 8,
            shadowColor: "rgba(15, 23, 42, 0.12)",
          },
          label: { show: false },
          labelLine: { show: false },
          emphasis: {
            scale: true,
            scaleSize: 9,
            itemStyle: { shadowBlur: 16, shadowColor: "rgba(15, 23, 42, 0.28)" },
          },
          data: items,
        },
      ],
    };
    donutInstance.setOption(option, true);
  }

  function toggleRow(commodity: string | undefined): void {
    const key = commodity ?? "";
    expandedCommodity = expandedCommodity === key ? null : key;
  }

  function clampPct(value: number | null | undefined): number {
    if (value === null || value === undefined || !Number.isFinite(value)) return 0;
    return Math.max(0, Math.min(100, value));
  }

  $: analyticsPositions = new Map<string, AnalyticsPosition>(
    (analytics.positions ?? [])
      .filter((item): item is AnalyticsPosition => isRecord(item) && typeof item.commodity === "string")
      .map((item) => [item.commodity as string, item]),
  );

  $: historyRows = (analytics.history ?? []).map((point): HistoryRow => ({
    date: typeof point.date === "string" ? point.date : "",
    cost: parseNumeric(point.cost_basis),
    market: parseNumeric(point.market_value),
    nav: typeof point.twrr_nav === "number" && Number.isFinite(point.twrr_nav) ? point.twrr_nav : null,
  }));

  $: hasPerformanceChart =
    chartMode === "twrr"
      ? historyRows.filter((row) => row.nav !== null).length >= 2
      : historyRows.filter((row) => row.market !== null).length >= 2 ||
        historyRows.filter((row) => row.cost !== null).length >= 2;

  let mainBoundEl: HTMLDivElement | undefined;
  let donutBoundEl: HTMLDivElement | undefined;

  $: if (mainChartEl !== mainBoundEl) {
    if (mainInstance) {
      mainInstance.dispose();
      mainInstance = null;
    }
    mainBoundEl = mainChartEl;
    if (mainChartEl) {
      mainInstance = echarts.init(mainChartEl, undefined, { renderer: "canvas" });
      chartResizeObserver?.observe(mainChartEl);
    }
  }

  $: if (donutChartEl !== donutBoundEl) {
    if (donutInstance) {
      donutInstance.dispose();
      donutInstance = null;
    }
    donutBoundEl = donutChartEl;
    if (donutChartEl) {
      donutInstance = echarts.init(donutChartEl, undefined, { renderer: "canvas" });
      chartResizeObserver?.observe(donutChartEl);
    }
  }

  $: if (mainInstance) {
    void historyRows;
    void chartMode;
    renderPerformanceChart();
  }

  $: if (donutInstance) {
    void assetClasses;
    renderDonutChart();
  }

  $: statusCounts = (() => {
    const items = priceStatus?.items ?? [];
    let fresh = 0;
    let stale = 0;
    let missing = 0;
    for (const item of items) {
      const kind = (item.status ?? "").toUpperCase();
      if (kind === "OK" || kind === "FRESH") fresh += 1;
      else if (kind === "MISSING" || kind === "UNROUTED") missing += 1;
      else stale += 1;
    }
    return { total: items.length, fresh, stale, missing };
  })();

  $: assetClasses = analytics.asset_classes ?? [];
  $: topGainers = analytics.top_gainers ?? [];
  $: topDetractors = analytics.top_detractors ?? [];
  $: hasDonutData = assetClasses.some((row) => (parseNumeric(row.market_value) ?? 0) > 0);

  onMount(() => {
    chartResizeObserver = new ResizeObserver(() => {
      mainInstance?.resize();
      donutInstance?.resize();
    });
    if (mainChartEl) {
      if (!mainInstance) {
        mainInstance = echarts.init(mainChartEl, undefined, { renderer: "canvas" });
        mainBoundEl = mainChartEl;
      }
      chartResizeObserver.observe(mainChartEl);
    }
    if (donutChartEl) {
      if (!donutInstance) {
        donutInstance = echarts.init(donutChartEl, undefined, { renderer: "canvas" });
        donutBoundEl = donutChartEl;
      }
      chartResizeObserver.observe(donutChartEl);
    }
    renderPerformanceChart();
    renderDonutChart();
    void loadPortfolio();
    void loadPriceStatus();
  });

  onDestroy(() => {
    chartResizeObserver?.disconnect();
    chartResizeObserver = null;
    mainInstance?.dispose();
    mainInstance = null;
    donutInstance?.dispose();
    donutInstance = null;
  });
</script>

<section class="portfolio-report">
  <div class="headerline">
    <h2>Portfolio</h2>
    <label>
      Date
      <input type="date" bind:value={date} onchange={loadPortfolio} />
    </label>
    <label>
      Currency
      <input type="text" bind:value={currency} placeholder="USD" onchange={loadPortfolio} />
    </label>
    <label>
      Account
      <input type="text" bind:value={account} placeholder="Assets:Broker" onchange={loadPortfolio} />
    </label>
    <label class="checkbox-label">
      <input type="checkbox" bind:checked={excludeCash} onchange={loadPortfolio} />
      Exclude Cash
    </label>
    <label class="checkbox-label">
      <input type="checkbox" bind:checked={costFallback} onchange={loadPortfolio} />
      Cost Fallback
    </label>
    <label>
      Targets
      <input type="text" bind:value={targets} placeholder="A-Shares=40,Funds=30" onchange={loadPortfolio} />
    </label>
    <button type="button" onclick={loadPortfolio} disabled={loading}>Apply</button>
  </div>

  <section class="price-freshness" aria-label="Price freshness">
    <div class="freshness-stats">
      {#if priceStatus}
        <span class="freshness-chip chip-fresh">Fresh {statusCounts.fresh}</span>
        <span class="freshness-chip chip-stale">Stale {statusCounts.stale}</span>
        <span class="freshness-chip chip-missing">Missing {statusCounts.missing}</span>
        <span class="muted">
          As of {priceStatus.date || date || today()}{#if priceStatus.default_quote} · Quote {priceStatus.default_quote}{/if}{#if typeof priceStatus.max_age_days === "number"} · Max age {priceStatus.max_age_days}d{/if}{#if priceStatus.has_config === false} · No route config{/if}
        </span>
      {:else}
        <span class="muted">Price status unavailable.</span>
      {/if}
    </div>
    <div class="freshness-actions">
      <button type="button" onclick={refreshPricesPreview} disabled={batchBusy !== ""}>Refresh Prices</button>
      <button type="button" onclick={commitPrices} disabled={batchBusy !== "" || !stagedBatch}>Commit Prices</button>
    </div>
    {#if batchError}<p class="error-panel" role="alert">{batchError}</p>{/if}
    {#if batchMessage}<p class="muted" role="status">{batchMessage}</p>{/if}
    {#if stagedBatch}
      <p class="batch-summary">
        preview_id <code>{stagedBatch.preview_id}</code> · updates {stagedBatch.count} · failures {stagedBatch.failedCount} · skipped {stagedBatch.skippedCount}{#if stagedBatch.target} · target {stagedBatch.target}{/if}
      </p>
    {/if}
  </section>

  {#if error}
    <section class="state-panel error-panel" role="alert">{error}</section>
  {:else if loading && !loaded}
    <section class="state-panel" role="status" aria-live="polite">Loading…</section>
  {:else}
    <div class="analytics-cards kpi-cards">
      <div class="analytics-card">
        <div class="analytics-label">Total Market Value</div>
        <div class="analytics-value">{gainText(analytics.total_market_value) === "—" ? numberDisplay(summary.total_market_value) : analytics.total_market_value}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">Total Cost</div>
        <div class="analytics-value">{gainText(analytics.total_cost) === "—" ? numberDisplay(summary.total_cost) : analytics.total_cost}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">Total Gain</div>
        <div class="analytics-value">{gainText(analytics.total_gain)}</div>
        <div class="analytics-breakdown">
          <span>Unrealized {gainText(analytics.total_unrealized_gain)}</span>
          <span>Realized {gainText(analytics.total_realized_gain)}</span>
          <span>Dividends {gainText(analytics.total_dividends_income)}</span>
        </div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">Total Return %</div>
        <div class="analytics-value">{percentPoints(analytics.total_return_pct)}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">Portfolio XIRR</div>
        <div class="analytics-value">{percent(analytics.total_xirr)}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">TWRR</div>
        <div class="analytics-value">{percent(analytics.twrr)}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">Max Drawdown %</div>
        <div class="analytics-value">{percentPoints(analytics.max_drawdown_pct)}</div>
        <div class="analytics-breakdown">
          <span>{analytics.max_drawdown_peak_date || "—"} → {analytics.max_drawdown_trough_date || "—"}</span>
        </div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">Positions / Missing Prices</div>
        <div class="analytics-value">{summary.positions_count ?? positions.length} / {summary.missing_prices ?? 0}</div>
      </div>
    </div>

    <h3>Asset Classes &amp; Rebalancing</h3>
    <div class="allocation-layout">
      <div class="allocation-donut-card" class:chart-empty={!hasDonutData}>
        <div
          class="echarts-host donut-chart"
          bind:this={donutChartEl}
          role="img"
          aria-label="Asset allocation donut chart"
        ></div>
        {#if !hasDonutData}
          <p class="chart-empty-note">No allocation data.</p>
        {/if}
      </div>
      <div class="table-scroll allocation-table">
      <table class="report-table portfolio-asset-class-table">
        <thead>
          <tr>
            <th scope="col">Asset Class</th>
            <th scope="col" class="num">Count</th>
            <th scope="col" class="num">Cost</th>
            <th scope="col" class="num">Market Value</th>
            <th scope="col" class="num">Total Gain</th>
            <th scope="col" class="num">Allocation %</th>
            <th scope="col" class="num">Target %</th>
            <th scope="col" class="num">Drift %</th>
            <th scope="col" class="num">Rebalance Delta</th>
          </tr>
        </thead>
        <tbody>
          {#each assetClasses as row, index (row.asset_class ?? index)}
            <tr>
              <td>{row.asset_class ?? ""}</td>
              <td class="num">{row.count ?? ""}</td>
              <td class="num">{gainText(row.cost_basis)}</td>
              <td class="num">{gainText(row.market_value)}</td>
              <td class="num">{gainText(row.total_gain)}</td>
              <td class="num">
                <span class="allocation-cell">
                  <span class="allocation-bar" aria-hidden="true">
                    <span class="allocation-fill" style={"width: " + clampPct(row.allocation_pct).toFixed(1) + "%"}></span>
                  </span>
                  <span class="allocation-text">{percentPoints(row.allocation_pct)}</span>
                </span>
              </td>
              <td class="num">{row.target_pct === null || row.target_pct === undefined ? "—" : percentPoints(row.target_pct)}</td>
              <td class="num">{row.drift_pct === null || row.drift_pct === undefined ? "—" : (row.drift_pct > 0 ? "+" : "") + percentPoints(row.drift_pct)}</td>
              <td class="num">
                {#if row.rebalance_delta === null || row.rebalance_delta === undefined}
                  —
                {:else}
                  <span class={row.rebalance_delta >= 0 ? "delta-buy" : "delta-sell"}>
                    {row.rebalance_delta >= 0 ? "Buy " : "Sell "}{row.rebalance_delta.toFixed(2)}
                  </span>
                {/if}
              </td>
            </tr>
          {:else}
            <tr><td colspan="9" class="empty-state">No asset class data.</td></tr>
          {/each}
        </tbody>
      </table>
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
            <th scope="col" class="num">Qty</th>
            <th scope="col" class="num">Cost</th>
            <th scope="col" class="num">Price</th>
            <th scope="col" class="num">Market Value</th>
            <th scope="col" class="num">Unrealized</th>
            <th scope="col" class="num">Realized</th>
            <th scope="col" class="num">Dividends</th>
            <th scope="col" class="num">Total Gain</th>
            <th scope="col" class="num">Return %</th>
            <th scope="col" class="num">XIRR</th>
            <th scope="col" class="num">Allocation %</th>
            <th scope="col">Status</th>
          </tr>
        </thead>
        <tbody>
          {#each positions as position, index (position.commodity ?? index)}
            {@const key = position.commodity ?? ""}
            {@const analyticsPosition = analyticsPositions.get(key)}
            {@const isOpen = expandedCommodity === key}
            <tr class="position-row" class:expanded={isOpen} role="button" tabindex="0"
              onclick={() => toggleRow(position.commodity)}
              onkeydown={(event) => { if (event.key === "Enter" || event.key === " ") { event.preventDefault(); toggleRow(position.commodity); } }}>
              <td>
                <span class="commodity-name">{position.commodity ?? ""}</span>
                {#if analyticsPosition?.asset_class}
                  <span class="asset-class-tag">{analyticsPosition.asset_class}</span>
                {/if}
              </td>
              <td class="num">{display(position.quantity)}</td>
              <td class="num">{display(position.cost_basis)}</td>
              <td class="num">
                {display(position.market_price)}
                {#if position.price_date}<span class="price-date">{position.price_date}</span>{/if}
              </td>
              <td class="num">{display(position.market_value)}</td>
              <td class="num">{display(position.unrealized_gain)}</td>
              <td class="num">{gainText(analyticsPosition?.realized_gain)}</td>
              <td class="num">{gainText(analyticsPosition?.dividends_income)}</td>
              <td class="num">{gainText(analyticsPosition?.total_gain)}</td>
              <td class="num">{percentPoints(analyticsPosition?.total_return_pct ?? null) === "—" ? display(position.return_pct) : percentPoints(analyticsPosition?.total_return_pct ?? null)}</td>
              <td class="num">{percent(analyticsPosition?.xirr)}</td>
              <td class="num">{display(position.allocation_pct)}</td>
              <td><span class={"status-tag status-" + (position.price_status ?? "").toLowerCase()}>{position.price_status ?? ""}</span></td>
            </tr>
            {#if isOpen}
              <tr class="detail-row">
                <td colspan="13">
                  <div class="detail-panel">
                    <h4>Lots — {key}</h4>
                    <div class="table-scroll">
                      <table class="report-table lots-table">
                        <thead>
                          <tr>
                            <th scope="col">Account</th>
                            <th scope="col">Acquisition Date</th>
                            <th scope="col" class="num">Holding Days</th>
                            <th scope="col" class="num">Qty</th>
                            <th scope="col" class="num">Unit Cost</th>
                            <th scope="col" class="num">Cost Basis</th>
                            <th scope="col" class="num">Market Value</th>
                            <th scope="col" class="num">Unrealized</th>
                            <th scope="col" class="num">Return %</th>
                            <th scope="col">Label</th>
                          </tr>
                        </thead>
                        <tbody>
                          {#each analyticsPosition?.lots ?? [] as lot, lotIndex (lotIndex)}
                            <tr>
                              <td>{lot.account ?? ""}</td>
                              <td>{lot.acquisition_date ?? ""}</td>
                              <td class="num">{lot.holding_days ?? ""}</td>
                              <td class="num">{gainText(lot.quantity)}</td>
                              <td class="num">{gainText(lot.unit_cost)}{#if lot.cost_currency} {lot.cost_currency}{/if}</td>
                              <td class="num">{gainText(lot.cost_basis)}</td>
                              <td class="num">{gainText(lot.market_value)}</td>
                              <td class="num">{gainText(lot.unrealized_gain)}</td>
                              <td class="num">{percentPoints(lot.return_pct ?? null)}</td>
                              <td>{lot.label ?? ""}</td>
                            </tr>
                          {:else}
                            <tr><td colspan="10" class="empty-state">No open lots.</td></tr>
                          {/each}
                        </tbody>
                      </table>
                    </div>
                    <h4>Recent Events — {key}</h4>
                    <div class="table-scroll">
                      <table class="report-table events-table">
                        <thead>
                          <tr>
                            <th scope="col">Date</th>
                            <th scope="col">Type</th>
                            <th scope="col">Account</th>
                            <th scope="col" class="num">Qty</th>
                            <th scope="col" class="num">Amount</th>
                            <th scope="col">Narration</th>
                          </tr>
                        </thead>
                        <tbody>
                          {#each analyticsPosition?.recent_events ?? [] as event, eventIndex (eventIndex)}
                            <tr>
                              <td>{event.date ?? ""}</td>
                              <td>{event.type ?? ""}</td>
                              <td>{event.account ?? ""}</td>
                              <td class="num">{gainText(event.quantity)}</td>
                              <td class="num">{gainText(event.amount)}{#if event.currency} {event.currency}{/if}</td>
                              <td>{event.narration ?? ""}</td>
                            </tr>
                          {:else}
                            <tr><td colspan="6" class="empty-state">No recent events.</td></tr>
                          {/each}
                        </tbody>
                      </table>
                    </div>
                  </div>
                </td>
              </tr>
            {/if}
          {:else}
            <tr><td colspan="13" class="empty-state">No positions.</td></tr>
          {/each}
        </tbody>
      </table>
    </div>

    <h3>Performance</h3>
    <div class="chart-controls">
      <button type="button" class:active={chartMode === "value"} onclick={() => (chartMode = "value")}>Market Value vs Cost</button>
      <button type="button" class:active={chartMode === "twrr"} onclick={() => (chartMode = "twrr")}>TWRR Net Value</button>
    </div>

    {#if topGainers.length > 0 || topDetractors.length > 0}
      <div class="contributors">
        {#if topGainers.length > 0}
          <div class="contributor-group">
            <span class="contributor-label">Top Gainers</span>
            {#each topGainers as item, index (item.commodity ?? index)}
              <span class="contributor-badge badge-gain">
                {item.commodity ?? ""} {gainText(item.total_gain)}{#if item.total_return_pct !== null && item.total_return_pct !== undefined} ({percentPoints(item.total_return_pct)}){/if}
              </span>
            {/each}
          </div>
        {/if}
        {#if topDetractors.length > 0}
          <div class="contributor-group">
            <span class="contributor-label">Top Detractors</span>
            {#each topDetractors as item, index (item.commodity ?? index)}
              <span class="contributor-badge badge-loss">
                {item.commodity ?? ""} {gainText(item.total_gain)}{#if item.total_return_pct !== null && item.total_return_pct !== undefined} ({percentPoints(item.total_return_pct)}){/if}
              </span>
            {/each}
          </div>
        {/if}
      </div>
    {/if}

    <figure class="analytics-chart" class:chart-empty={!hasPerformanceChart}>
      <div
        class="echarts-host performance-chart"
        bind:this={mainChartEl}
        role="img"
        aria-label={chartMode === "value" ? "Market value versus cost basis over time" : "TWRR net value over time"}
      ></div>
      {#if !hasPerformanceChart}
        <p class="chart-empty-note">Not enough history to draw a chart.</p>
      {/if}
    </figure>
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

  .checkbox-label {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
  }

  .muted {
    color: var(--text-color-lighter, #666);
    font-size: 0.9em;
  }

  .price-freshness {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--flex-gap, 12px);
    margin: 0 0 1rem;
    padding: 0.5rem 0.75rem;
    border: 1px solid var(--border, #d0d0d0);
    border-radius: 4px;
    background: var(--background-darker, #f5f5f5);
  }

  .freshness-stats {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
    flex: 1 1 auto;
  }

  .freshness-actions {
    display: flex;
    gap: 0.5rem;
  }

  .freshness-chip {
    display: inline-block;
    padding: 0.1rem 0.5rem;
    border-radius: 999px;
    font-size: 0.8em;
    font-variant-numeric: tabular-nums;
  }

  .chip-fresh {
    background: var(--color-green, #d9f2e0);
    color: var(--text-color, #222);
  }

  .chip-stale {
    background: var(--color-yellow, #f7f0c6);
    color: var(--text-color, #222);
  }

  .chip-missing {
    background: var(--color-red, #f7d6d6);
    color: var(--text-color, #222);
  }

  .batch-summary {
    flex: 1 1 100%;
    margin: 0;
    font-size: 0.85em;
    color: var(--text-color-lighter, #666);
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

  .analytics-breakdown {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    margin-top: 0.25rem;
    font-size: 0.78em;
    color: var(--text-color-lighter, #666);
    font-variant-numeric: tabular-nums;
  }

  .allocation-cell {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    justify-content: flex-end;
  }

  .allocation-bar {
    display: inline-block;
    width: 4rem;
    height: 0.45rem;
    border-radius: 2px;
    background: var(--border-lighter, #e0e0e0);
    overflow: hidden;
  }

  .allocation-fill {
    display: block;
    height: 100%;
    background: var(--series-0, #1f77b4);
  }

  .allocation-text {
    font-variant-numeric: tabular-nums;
  }

  .delta-buy {
    color: var(--color-green, #1b7f3b);
    font-variant-numeric: tabular-nums;
  }

  .delta-sell {
    color: var(--color-red, #b3261e);
    font-variant-numeric: tabular-nums;
  }

  .position-row {
    cursor: pointer;
  }

  .position-row.expanded {
    background: var(--background-darker, #f5f5f5);
  }

  .commodity-name {
    font-weight: 600;
  }

  .asset-class-tag {
    display: inline-block;
    margin-left: 0.4rem;
    padding: 0.05rem 0.4rem;
    border: 1px solid var(--border, #d0d0d0);
    border-radius: 3px;
    font-size: 0.75em;
    color: var(--text-color-lighter, #666);
  }

  .price-date {
    display: block;
    font-size: 0.75em;
    color: var(--text-color-lightest, #888);
  }

  .status-tag {
    display: inline-block;
    padding: 0.05rem 0.4rem;
    border-radius: 3px;
    font-size: 0.78em;
    border: 1px solid var(--border, #d0d0d0);
  }

  .status-ok {
    background: var(--color-green, #d9f2e0);
  }

  .status-cost_fallback {
    background: var(--color-yellow, #f7f0c6);
  }

  .status-missing {
    background: var(--color-red, #f7d6d6);
  }

  .detail-row td {
    background: var(--background-darker, #f5f5f5);
    padding: 0.5rem 0.75rem;
  }

  .detail-panel h4 {
    margin: 0.5rem 0 0.25rem;
    font-size: 0.9em;
    color: var(--text-color-lighter, #666);
  }

  .chart-controls {
    display: flex;
    gap: 0.5rem;
    margin: 0 0 0.5rem;
  }

  .chart-controls button.active {
    font-weight: 600;
    border-color: var(--series-0, #1f77b4);
  }

  .contributors {
    display: flex;
    flex-wrap: wrap;
    gap: var(--flex-gap, 12px);
    margin: 0 0 0.75rem;
  }

  .contributor-group {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.4rem;
  }

  .contributor-label {
    font-size: 0.8em;
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: var(--text-color-lighter, #666);
  }

  .contributor-badge {
    display: inline-block;
    padding: 0.1rem 0.5rem;
    border-radius: 999px;
    font-size: 0.8em;
    font-variant-numeric: tabular-nums;
  }

  .badge-gain {
    background: var(--color-green, #d9f2e0);
  }

  .badge-loss {
    background: var(--color-red, #f7d6d6);
  }

  .allocation-layout {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: var(--flex-gap, 12px);
    margin: 0 0 1rem;
  }

  .allocation-donut-card {
    position: relative;
    flex: 0 0 300px;
    min-width: 240px;
    padding: 0.5rem 0.75rem;
    border: 1px solid var(--border, #d0d0d0);
    border-radius: 8px;
    background: var(--background, #fff);
    box-shadow: 0 2px 10px rgb(0 0 0 / 0.06);
  }

  .allocation-table {
    flex: 1 1 420px;
    min-width: 0;
  }

  .echarts-host {
    width: 100%;
  }

  .donut-chart {
    height: 300px;
  }

  .performance-chart {
    height: 340px;
  }

  .chart-empty .echarts-host {
    display: none;
  }

  .chart-empty-note {
    margin: 0;
    padding: 0.5rem 0;
    color: var(--text-color-lightest, #888);
    text-align: center;
    font-size: 0.9em;
  }

  .analytics-chart {
    margin: 0 0 1rem;
    padding: 0.5rem 0.75rem 0.25rem;
    border: 1px solid var(--border, #d0d0d0);
    border-radius: 8px;
    background: var(--background, #fff);
    box-shadow: 0 2px 10px rgb(0 0 0 / 0.06);
  }
</style>
