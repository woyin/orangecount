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
  import type { DecimalWire } from "./types";

  export let locale = "en";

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

  const EN = {
    portfolio: "Portfolio",
    date: "Date",
    currency: "Currency",
    account: "Account",
    excludeCash: "Exclude Cash",
    costFallback: "Cost Fallback",
    targets: "Targets",
    apply: "Apply",
    priceFreshness: "Price freshness",
    fresh: "Fresh",
    stale: "Stale",
    missing: "Missing",
    asOf: "As of",
    quote: "Quote",
    maxAge: "Max age",
    dayUnit: "d",
    noRouteConfig: "No route config",
    priceStatusUnavailable: "Price status unavailable.",
    refreshPrices: "Refresh Prices",
    commitPrices: "Commit Prices",
    previewId: "preview_id",
    updates: "updates",
    failures: "failures",
    skipped: "skipped",
    target: "target",
    loading: "Loading…",
    totalMarketValue: "Total Market Value",
    totalCost: "Total Cost",
    totalGain: "Total Gain",
    unrealized: "Unrealized",
    realized: "Realized",
    dividends: "Dividends",
    totalReturnPct: "Total Return %",
    portfolioXirr: "Portfolio XIRR",
    twrr: "TWRR",
    maxDrawdownPct: "Max Drawdown %",
    positionsMissing: "Positions / Missing Prices",
    assetClassesRebalancing: "Asset Classes & Rebalancing",
    allocationAria: "Asset allocation donut chart",
    noAllocation: "No allocation data.",
    assetClass: "Asset Class",
    count: "Count",
    cost: "Cost",
    marketValue: "Market Value",
    allocationPct: "Allocation %",
    targetPct: "Target %",
    driftPct: "Drift %",
    rebalanceDelta: "Rebalance Delta",
    buy: "Buy",
    sell: "Sell",
    noAssetClassData: "No asset class data.",
    unclassified: "Unclassified",
    summary: "Summary",
    unrealizedGain: "Unrealized Gain",
    returnPct: "Return %",
    positionsTitle: "Positions",
    positionsCount: "Positions",
    missingPrices: "Missing Prices",
    commodity: "Commodity",
    qty: "Qty",
    price: "Price",
    unrealizedShort: "Unrealized",
    status: "Status",
    lots: "Lots",
    acquisitionDate: "Acquisition Date",
    holdingDays: "Holding Days",
    unitCost: "Unit Cost",
    costBasis: "Cost Basis",
    label: "Label",
    noOpenLots: "No open lots.",
    recentEvents: "Recent Events",
    type: "Type",
    amount: "Amount",
    narration: "Narration",
    noRecentEvents: "No recent events.",
    noPositions: "No positions.",
    performance: "Performance",
    marketValueVsCost: "Market Value vs Cost",
    twrrNetValue: "TWRR Net Value",
    topGainers: "Top Gainers",
    topDetractors: "Top Detractors",
    chartAriaValue: "Market value versus cost basis over time",
    chartAriaTwrr: "TWRR net value over time",
    notEnoughHistory: "Not enough history to draw a chart.",
    reset: "Reset",
    high: "High",
    low: "Low",
    assetAllocation: "Asset Allocation",
    allocation: "Allocation",
    errInvalidResponse: "Invalid portfolio response",
    errExpectedJson: "Expected a JSON response",
    errPortfolioLoad: "Portfolio could not load",
    errPreviewMissingIds: "Batch preview response is missing preview_id or snapshot_id",
    errPreviewFailed: "Price refresh preview failed",
    errRunRefreshFirst: "Run Refresh Prices before committing",
    errBatchNotCommitted: "Price batch could not be committed",
    errCommitFailed: "Price commit failed",
    errRequestFailed: "Request failed",
  };

  type MessageKey = keyof typeof EN;
  const ZH: Record<MessageKey, string> = {
    portfolio: "投资组合",
    date: "日期",
    currency: "币种",
    account: "账户",
    excludeCash: "排除现金",
    costFallback: "成本回退",
    targets: "目标配置",
    apply: "应用",
    priceFreshness: "价格新鲜度",
    fresh: "新鲜",
    stale: "过期",
    missing: "缺失",
    asOf: "截至",
    quote: "报价",
    maxAge: "最长有效期",
    dayUnit: "天",
    noRouteConfig: "未配置价格路由",
    priceStatusUnavailable: "价格状态不可用。",
    refreshPrices: "刷新价格",
    commitPrices: "提交价格",
    previewId: "预览 ID",
    updates: "更新",
    failures: "失败",
    skipped: "跳过",
    target: "目标",
    loading: "加载中…",
    totalMarketValue: "总市值",
    totalCost: "总成本",
    totalGain: "总收益",
    unrealized: "浮动盈亏",
    realized: "已实现",
    dividends: "股息",
    totalReturnPct: "总收益率",
    portfolioXirr: "组合 XIRR",
    twrr: "TWRR",
    maxDrawdownPct: "最大回撤",
    positionsMissing: "持仓 / 缺失价格",
    assetClassesRebalancing: "资产类别与再平衡",
    allocationAria: "资产配置环形图",
    noAllocation: "暂无配置数据。",
    assetClass: "资产类别",
    count: "数量",
    cost: "成本",
    marketValue: "市值",
    allocationPct: "配置比例",
    targetPct: "目标比例",
    driftPct: "偏离",
    rebalanceDelta: "再平衡差额",
    buy: "买入",
    sell: "卖出",
    noAssetClassData: "暂无资产类别数据。",
    unclassified: "未分类",
    summary: "汇总",
    unrealizedGain: "浮动盈亏",
    returnPct: "收益率",
    positionsTitle: "持仓明细",
    positionsCount: "持仓",
    missingPrices: "缺失价格",
    commodity: "标的",
    qty: "数量",
    price: "价格",
    unrealizedShort: "浮动盈亏",
    status: "状态",
    lots: "持仓批次",
    acquisitionDate: "买入日期",
    holdingDays: "持有天数",
    unitCost: "单位成本",
    costBasis: "成本基础",
    label: "标签",
    noOpenLots: "暂无未平仓批次。",
    recentEvents: "近期事件",
    type: "类型",
    amount: "金额",
    narration: "备注",
    noRecentEvents: "暂无近期事件。",
    noPositions: "暂无持仓。",
    performance: "业绩表现",
    marketValueVsCost: "市值与成本",
    twrrNetValue: "TWRR 净值",
    topGainers: "涨幅贡献",
    topDetractors: "跌幅拖累",
    chartAriaValue: "市值与成本随时间变化",
    chartAriaTwrr: "TWRR 净值随时间变化",
    notEnoughHistory: "历史数据不足，无法绘制图表。",
    reset: "重置",
    high: "最高",
    low: "最低",
    assetAllocation: "资产配置",
    allocation: "配置比例",
    errInvalidResponse: "投资组合响应数据无效",
    errExpectedJson: "响应不是有效的 JSON",
    errPortfolioLoad: "投资组合数据加载失败",
    errPreviewMissingIds: "批量预览响应缺少 preview_id 或 snapshot_id",
    errPreviewFailed: "价格刷新预览失败",
    errRunRefreshFirst: "请先刷新价格再提交",
    errBatchNotCommitted: "价格批量更新未能提交",
    errCommitFailed: "价格提交失败",
    errRequestFailed: "请求失败",
  };

  $: intlTag = locale === "zh-CN" ? "zh-CN" : "en-US";
  $: tr = (key: MessageKey): string => (locale === "zh-CN" ? ZH[key] : EN[key]);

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
    if (!isRecord(payload)) throw new Error(tr("errInvalidResponse"));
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
        if (!response.ok) {
          throw new Error(
            locale === "zh-CN"
              ? "请求失败（" + response.status + "）"
              : "Request failed (" + response.status + ")",
          );
        }
        throw new Error(tr("errExpectedJson"));
      }
    }
    if (!response.ok) {
      const fallbackMessage =
        locale === "zh-CN"
          ? "请求失败（" + response.status + (response.statusText ? " " + response.statusText : "") + "）"
          : "Request failed (" + response.status + (response.statusText ? " " + response.statusText : "") + ")";
      const message = isRecord(payload) && typeof payload.error === "string"
        ? payload.error
        : fallbackMessage;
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
      error = e instanceof Error ? e.message : tr("errPortfolioLoad");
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
        lastError = locale === "zh-CN" ? "请求失败（404）" : "Request failed (404)";
        continue;
      }
      return await readPayload<T>(response);
    }
    throw new Error(lastError === "" ? tr("errRequestFailed") : lastError);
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
      if (previewID === "" || snapshotID === "") throw new Error(tr("errPreviewMissingIds"));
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
      batchMessage =
        locale === "zh-CN"
          ? "价格预览已生成：" + String(count) + " 条更新，" + String(failedCount) + " 条失败，" + String(skippedCount) + " 条跳过。"
          : "Price preview ready: " + String(count) + " update(s), " + String(failedCount) + " failure(s), " + String(skippedCount) + " skipped.";
    } catch (e) {
      batchError = e instanceof Error ? e.message : tr("errPreviewFailed");
    } finally {
      batchBusy = "";
    }
  }

  async function commitPrices(): Promise<void> {
    if (batchBusy !== "") return;
    if (!stagedBatch) {
      batchError = tr("errRunRefreshFirst");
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
      if (result.published === false) throw new Error(tr("errBatchNotCommitted"));
      const count = typeof result.count === "number" ? result.count : stagedBatch.count;
      stagedBatch = null;
      batchMessage =
        locale === "zh-CN"
          ? "已提交 " + String(count) + " 条价格更新。"
          : "Committed " + String(count) + " price update(s).";
      await Promise.all([loadPortfolio(), loadPriceStatus()]);
    } catch (e) {
      batchError = e instanceof Error ? e.message : tr("errCommitFailed");
    } finally {
      batchBusy = "";
    }
  }

  function today(): string {
    return new Date().toISOString().slice(0, 10);
  }

  function rawText(value: Cell): string {
    if (value === null || value === undefined) return "";
    if (isRecord(value)) {
      if (typeof value.exact === "string" && value.exact !== "") return value.exact;
      if (typeof value.display === "string") return value.display;
      return "";
    }
    return String(value);
  }

  function groupInteger(intPart: string): string {
    return intPart.replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  }

  function formatFraction(raw: string, digits: number, tag: string): string | null {
    const parts = raw.split("/");
    if (parts.length !== 2) return null;
    const numStr = parts[0].trim();
    const denStr = parts[1].trim();
    if (!/^[+-]?\d+$/.test(numStr) || !/^\d+$/.test(denStr)) return null;
    const den = BigInt(denStr);
    if (den === 0n) return null;
    let num = BigInt(numStr);
    const negative = num < 0n;
    if (negative) num = -num;
    const scale = 10n ** BigInt(Math.max(0, digits));
    const product = num * scale;
    let scaled = product / den;
    const remainder = product % den;
    if (remainder * 2n >= den) scaled += 1n;
    const padded = scaled.toString().padStart(digits + 1, "0");
    const intPart = padded.slice(0, padded.length - digits);
    const fracPart = digits > 0 ? padded.slice(padded.length - digits) : "";
    const sign = negative && scaled !== 0n ? "-" : "";
    const decimalString = sign + intPart + (digits > 0 ? "." + fracPart : "");
    const numeric = Number(decimalString);
    if (Number.isFinite(numeric) && intPart.length <= 15) {
      try {
        return new Intl.NumberFormat(tag, {
          minimumFractionDigits: digits,
          maximumFractionDigits: digits,
        }).format(numeric);
      } catch {
        // fall through to manual grouping
      }
    }
    return sign + groupInteger(intPart) + (digits > 0 ? "." + fracPart : "");
  }

  function formatMoney(value: Cell, digits = 2, tag = "en-US"): string {
    const raw = rawText(value).trim();
    if (raw === "") return "—";
    if (raw.includes("/")) {
      const fromFraction = formatFraction(raw, digits, tag);
      if (fromFraction !== null) return fromFraction;
    }
    const cleaned = raw.replace(/,/g, "");
    const parsed = Number(cleaned);
    if (!Number.isFinite(parsed)) return raw;
    try {
      return new Intl.NumberFormat(tag, {
        minimumFractionDigits: digits,
        maximumFractionDigits: digits,
      }).format(parsed);
    } catch {
      return raw;
    }
  }

  function formatPercentCell(value: Cell, tag = "en-US"): string {
    const raw = rawText(value).trim();
    if (raw === "") return "—";
    const formatted = formatMoney(value, 2, tag);
    if (formatted === "—") return "—";
    return formatted + "%";
  }

  function percent(value: number | null | undefined): string {
    if (value === null || value === undefined || !Number.isFinite(value)) return "—";
    return (value * 100).toFixed(2) + "%";
  }

  function percentPoints(value: number | null | undefined): string {
    if (value === null || value === undefined || !Number.isFinite(value)) return "—";
    return value.toFixed(2) + "%";
  }

  function parseNumeric(value: string | null | undefined): number | null {
    if (value === null || value === undefined) return null;
    const trimmed = value.trim();
    if (trimmed === "") return null;
    if (trimmed.includes("/")) {
      const parts = trimmed.split("/");
      if (parts.length === 2) {
        const numStr = parts[0].trim();
        const denStr = parts[1].trim();
        if (/^[+-]?\d+$/.test(numStr) && /^\d+$/.test(denStr)) {
          const den = BigInt(denStr);
          if (den === 0n) return null;
          const num = BigInt(numStr);
          const scale = 10n ** 12n;
          return Number((num * scale) / den) / 1e12;
        }
      }
      return null;
    }
    const cleaned = trimmed.replace(/,/g, "");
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

  $: compactFmt = new Intl.NumberFormat(intlTag, { notation: "compact", maximumFractionDigits: 2 });
  $: valueFmt = new Intl.NumberFormat(intlTag, { maximumFractionDigits: 2 });
  $: money = (value: Cell, digits = 2): string => formatMoney(value, digits, intlTag);
  $: pctCell = (value: Cell): string => formatPercentCell(value, intlTag);
  $: rawValue = (value: Cell): string => rawText(value);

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
        restore: { title: tr("reset") },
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
          label: { position: "top", color: "#047857", fontSize: 10, formatter: tr("high") + " " + (navValues[maxIdx] as number).toFixed(4) },
        });
      }
      if (minIdx >= 0) {
        markPointData.push({
          name: "Low",
          coord: [dates[minIdx], navValues[minIdx]],
          value: navValues[minIdx],
          itemStyle: { color: "#ef4444", borderColor: "#ffffff", borderWidth: 2, shadowBlur: 10, shadowColor: hexToRgba("#ef4444", 0.6) },
          label: { position: "bottom", color: "#b91c1c", fontSize: 10, formatter: tr("low") + " " + (navValues[minIdx] as number).toFixed(4) },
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
              <span style="color:#64748b">${escapeHtml(tr("twrrNetValue"))}</span>
              <span style="font-weight:600;color:#047857">${navText}</span>
            </div>
          </div>`;
        },
      };
      base.series = [
        {
          name: tr("twrrNetValue"),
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
              <span style="color:#64748b">${escapeHtml(tr("marketValue"))}</span>
              <span style="font-weight:600;color:${BLUE}">${marketText}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">${escapeHtml(tr("costBasis"))}</span>
              <span style="font-weight:600;color:${AMBER}">${costText}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">${escapeHtml(tr("unrealizedGain"))}</span>
              <span style="font-weight:600;color:${gainColor}">${gainText}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">${escapeHtml(tr("returnPct"))}</span>
              <span style="font-weight:600;color:${gainColor}">${returnText}</span>
            </div>
          </div>`;
        },
      };
      base.series = [
        {
          name: tr("marketValue"),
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
          name: tr("costBasis"),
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
        name: row.asset_class ?? tr("unclassified"),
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
        subtext: tr("totalMarketValue"),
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
              <span style="color:#64748b">${escapeHtml(tr("marketValue"))}</span>
              <span style="font-weight:600">${value}</span>
            </div>
            <div style="display:flex;justify-content:space-between;gap:18px;line-height:1.55">
              <span style="color:#64748b">${escapeHtml(tr("allocation"))}</span>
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
          name: tr("assetAllocation"),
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
    void locale;
    renderPerformanceChart();
  }

  $: if (donutInstance) {
    void assetClasses;
    void locale;
    renderDonutChart();
  }

  $: kpiMarketValue = (analytics.total_market_value ?? "") !== "" ? analytics.total_market_value : summary.total_market_value;
  $: kpiTotalCost = (analytics.total_cost ?? "") !== "" ? analytics.total_cost : summary.total_cost;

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

  $: displayPositionsCount = (() => {
    const fromSummary =
      typeof summary.positions_count === "number" && summary.positions_count > 0 ? summary.positions_count : 0;
    const fromRows = positions.length;
    const fromAnalytics = Array.isArray(analytics.positions) ? analytics.positions.length : 0;
    return fromSummary || fromRows || fromAnalytics;
  })();

  $: displayMissingPrices = (() => {
    const fromSummary =
      typeof summary.missing_prices === "number" && summary.missing_prices > 0 ? summary.missing_prices : 0;
    if (fromSummary > 0) return fromSummary;
    const fromPositions = positions.filter((item) => {
      const kind = (item.price_status ?? "").toUpperCase();
      return kind === "MISSING" || kind === "UNROUTED";
    }).length;
    if (fromPositions > 0) return fromPositions;
    if (statusCounts.total > 0 && statusCounts.missing > 0) return statusCounts.missing;
    return typeof summary.missing_prices === "number" ? summary.missing_prices : 0;
  })();

  $: statusLabel = (value: string | undefined): string => {
    const raw = (value ?? "").trim();
    const key = raw.toLowerCase();
    const zh = locale === "zh-CN";
    if (key === "ok" || key === "fresh") return zh ? "正常" : "OK";
    if (key === "missing") return zh ? "缺失" : "Missing";
    if (key === "cost_fallback") return zh ? "成本回退" : "Cost fallback";
    if (key === "stale" || key === "old") return zh ? "过期" : "Stale";
    if (key === "unrouted") return zh ? "未路由" : "Unrouted";
    return raw;
  };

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
    <h2>{tr("portfolio")}</h2>
    <label>
      {tr("date")}
      <input type="date" bind:value={date} onchange={loadPortfolio} />
    </label>
    <label>
      {tr("currency")}
      <input type="text" bind:value={currency} placeholder="USD" onchange={loadPortfolio} />
    </label>
    <label>
      {tr("account")}
      <input type="text" bind:value={account} placeholder="Assets:Broker" onchange={loadPortfolio} />
    </label>
    <label class="checkbox-label">
      <input type="checkbox" bind:checked={excludeCash} onchange={loadPortfolio} />
      {tr("excludeCash")}
    </label>
    <label class="checkbox-label">
      <input type="checkbox" bind:checked={costFallback} onchange={loadPortfolio} />
      {tr("costFallback")}
    </label>
    <label>
      {tr("targets")}
      <input type="text" bind:value={targets} placeholder="A-Shares=40,Funds=30" onchange={loadPortfolio} />
    </label>
    <button type="button" onclick={loadPortfolio} disabled={loading}>{tr("apply")}</button>
  </div>

  <section class="price-freshness" aria-label={tr("priceFreshness")}>
    <div class="freshness-stats">
      {#if priceStatus}
        <span class="freshness-chip chip-fresh">{tr("fresh")} {statusCounts.fresh}</span>
        <span class="freshness-chip chip-stale">{tr("stale")} {statusCounts.stale}</span>
        <span class="freshness-chip chip-missing">{tr("missing")} {statusCounts.missing}</span>
        <span class="muted">
          {tr("asOf")} {priceStatus.date || date || today()}{#if priceStatus.default_quote} · {tr("quote")} {priceStatus.default_quote}{/if}{#if typeof priceStatus.max_age_days === "number"} · {tr("maxAge")} {priceStatus.max_age_days}{tr("dayUnit")}{/if}{#if priceStatus.has_config === false} · {tr("noRouteConfig")}{/if}
        </span>
      {:else}
        <span class="muted">{tr("priceStatusUnavailable")}</span>
      {/if}
    </div>
    <div class="freshness-actions">
      <button type="button" onclick={refreshPricesPreview} disabled={batchBusy !== ""}>{tr("refreshPrices")}</button>
      <button type="button" onclick={commitPrices} disabled={batchBusy !== "" || !stagedBatch}>{tr("commitPrices")}</button>
    </div>
    {#if batchError}<p class="error-panel" role="alert">{batchError}</p>{/if}
    {#if batchMessage}<p class="muted" role="status">{batchMessage}</p>{/if}
    {#if stagedBatch}
      <p class="batch-summary">
        {tr("previewId")} <code>{stagedBatch.preview_id}</code> · {tr("updates")} {stagedBatch.count} · {tr("failures")} {stagedBatch.failedCount} · {tr("skipped")} {stagedBatch.skippedCount}{#if stagedBatch.target} · {tr("target")} {stagedBatch.target}{/if}
      </p>
    {/if}
  </section>

  {#if error}
    <section class="state-panel error-panel" role="alert">{error}</section>
  {:else if loading && !loaded}
    <section class="state-panel" role="status" aria-live="polite">{tr("loading")}</section>
  {:else}
    <div class="analytics-cards kpi-cards">
      <div class="analytics-card">
        <div class="analytics-label">{tr("totalMarketValue")}</div>
        <div class="analytics-value" title={rawValue(kpiMarketValue)}>{money(kpiMarketValue)}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">{tr("totalCost")}</div>
        <div class="analytics-value" title={rawValue(kpiTotalCost)}>{money(kpiTotalCost)}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">{tr("totalGain")}</div>
        <div class="analytics-value" title={rawValue(analytics.total_gain)}>{money(analytics.total_gain)}</div>
        <div class="analytics-breakdown">
          <span>{tr("unrealized")} <span class="breakdown-value" title={rawValue(analytics.total_unrealized_gain)}>{money(analytics.total_unrealized_gain)}</span></span>
          <span>{tr("realized")} <span class="breakdown-value" title={rawValue(analytics.total_realized_gain)}>{money(analytics.total_realized_gain)}</span></span>
          <span>{tr("dividends")} <span class="breakdown-value" title={rawValue(analytics.total_dividends_income)}>{money(analytics.total_dividends_income)}</span></span>
        </div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">{tr("totalReturnPct")}</div>
        <div class="analytics-value">{percentPoints(analytics.total_return_pct)}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">{tr("portfolioXirr")}</div>
        <div class="analytics-value">{percent(analytics.total_xirr)}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">{tr("twrr")}</div>
        <div class="analytics-value">{percent(analytics.twrr)}</div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">{tr("maxDrawdownPct")}</div>
        <div class="analytics-value">{percentPoints(analytics.max_drawdown_pct)}</div>
        <div class="analytics-breakdown">
          <span>{analytics.max_drawdown_peak_date || "—"} → {analytics.max_drawdown_trough_date || "—"}</span>
        </div>
      </div>
      <div class="analytics-card">
        <div class="analytics-label">{tr("positionsMissing")}</div>
        <div class="analytics-value">{displayPositionsCount} / {displayMissingPrices}</div>
      </div>
    </div>

    <h3>{tr("assetClassesRebalancing")}</h3>
    <div class="allocation-layout">
      <div class="allocation-donut-card" class:chart-empty={!hasDonutData}>
        <div
          class="echarts-host donut-chart"
          bind:this={donutChartEl}
          role="img"
          aria-label={tr("allocationAria")}
        ></div>
        {#if !hasDonutData}
          <p class="chart-empty-note">{tr("noAllocation")}</p>
        {/if}
      </div>
      <div class="table-scroll allocation-table">
      <table class="report-table portfolio-asset-class-table">
        <thead>
          <tr>
            <th scope="col">{tr("assetClass")}</th>
            <th scope="col" class="num">{tr("count")}</th>
            <th scope="col" class="num">{tr("cost")}</th>
            <th scope="col" class="num">{tr("marketValue")}</th>
            <th scope="col" class="num">{tr("totalGain")}</th>
            <th scope="col" class="num">{tr("allocationPct")}</th>
            <th scope="col" class="num">{tr("targetPct")}</th>
            <th scope="col" class="num">{tr("driftPct")}</th>
            <th scope="col" class="num">{tr("rebalanceDelta")}</th>
          </tr>
        </thead>
        <tbody>
          {#each assetClasses as row, index (row.asset_class ?? index)}
            <tr>
              <td>{row.asset_class ?? ""}</td>
              <td class="num">{row.count ?? ""}</td>
              <td class="num" title={rawValue(row.cost_basis)}>{money(row.cost_basis)}</td>
              <td class="num" title={rawValue(row.market_value)}>{money(row.market_value)}</td>
              <td class="num" title={rawValue(row.total_gain)}>{money(row.total_gain)}</td>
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
                    {row.rebalance_delta >= 0 ? tr("buy") + " " : tr("sell") + " "}{row.rebalance_delta.toFixed(2)}
                  </span>
                {/if}
              </td>
            </tr>
          {:else}
            <tr><td colspan="9" class="empty-state">{tr("noAssetClassData")}</td></tr>
          {/each}
        </tbody>
      </table>
      </div>
    </div>

    <h3>{tr("summary")}</h3>
    <div class="table-scroll">
      <table class="report-table portfolio-summary-table">
        <thead>
          <tr>
            <th scope="col">{tr("currency")}</th>
            <th scope="col" class="num">{tr("totalCost")}</th>
            <th scope="col" class="num">{tr("totalMarketValue")}</th>
            <th scope="col" class="num">{tr("unrealizedGain")}</th>
            <th scope="col" class="num">{tr("returnPct")}</th>
            <th scope="col" class="num">{tr("positionsCount")}</th>
            <th scope="col" class="num">{tr("missingPrices")}</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>{summary.currency ?? ""}</td>
            <td class="num" title={rawValue(summary.total_cost)}>{money(summary.total_cost)}</td>
            <td class="num" title={rawValue(summary.total_market_value)}>{money(summary.total_market_value)}</td>
            <td class="num" title={rawValue(summary.unrealized_gain)}>{money(summary.unrealized_gain)}</td>
            <td class="num" title={rawValue(summary.return_pct)}>{money(summary.return_pct)}</td>
            <td class="num">{displayPositionsCount}</td>
            <td class="num">{displayMissingPrices}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <h3>{tr("positionsTitle")}</h3>
    <div class="table-scroll">
      <table class="report-table portfolio-positions-table">
        <thead>
          <tr>
            <th scope="col">{tr("commodity")}</th>
            <th scope="col" class="num">{tr("qty")}</th>
            <th scope="col" class="num">{tr("cost")}</th>
            <th scope="col" class="num">{tr("price")}</th>
            <th scope="col" class="num">{tr("marketValue")}</th>
            <th scope="col" class="num">{tr("unrealizedShort")}</th>
            <th scope="col" class="num">{tr("realized")}</th>
            <th scope="col" class="num">{tr("dividends")}</th>
            <th scope="col" class="num">{tr("totalGain")}</th>
            <th scope="col" class="num">{tr("returnPct")}</th>
            <th scope="col" class="num">XIRR</th>
            <th scope="col" class="num">{tr("allocationPct")}</th>
            <th scope="col">{tr("status")}</th>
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
              <td class="num" title={rawValue(position.quantity)}>{money(position.quantity)}</td>
              <td class="num" title={rawValue(position.cost_basis)}>{money(position.cost_basis)}</td>
              <td class="num" title={rawValue(position.market_price)}>
                {money(position.market_price)}
                {#if position.price_date}<span class="price-date">{position.price_date}</span>{/if}
              </td>
              <td class="num" title={rawValue(position.market_value)}>{money(position.market_value)}</td>
              <td class="num" title={rawValue(position.unrealized_gain)}>{money(position.unrealized_gain)}</td>
              <td class="num" title={rawValue(analyticsPosition?.realized_gain)}>{money(analyticsPosition?.realized_gain)}</td>
              <td class="num" title={rawValue(analyticsPosition?.dividends_income)}>{money(analyticsPosition?.dividends_income)}</td>
              <td class="num" title={rawValue(analyticsPosition?.total_gain)}>{money(analyticsPosition?.total_gain)}</td>
              <td class="num" title={rawValue(position.return_pct)}>{(analyticsPosition?.total_return_pct ?? null) !== null ? percentPoints(analyticsPosition?.total_return_pct ?? null) : pctCell(position.return_pct)}</td>
              <td class="num">{percent(analyticsPosition?.xirr)}</td>
              <td class="num" title={rawValue(position.allocation_pct)}>{pctCell(position.allocation_pct)}</td>
              <td><span class={"status-tag status-" + (position.price_status ?? "").toLowerCase()}>{statusLabel(position.price_status)}</span></td>
            </tr>
            {#if isOpen}
              <tr class="detail-row">
                <td colspan="13">
                  <div class="detail-panel">
                    <h4>{tr("lots")} — {key}</h4>
                    <div class="table-scroll">
                      <table class="report-table lots-table">
                        <thead>
                          <tr>
                            <th scope="col">{tr("account")}</th>
                            <th scope="col">{tr("acquisitionDate")}</th>
                            <th scope="col" class="num">{tr("holdingDays")}</th>
                            <th scope="col" class="num">{tr("qty")}</th>
                            <th scope="col" class="num">{tr("unitCost")}</th>
                            <th scope="col" class="num">{tr("costBasis")}</th>
                            <th scope="col" class="num">{tr("marketValue")}</th>
                            <th scope="col" class="num">{tr("unrealizedShort")}</th>
                            <th scope="col" class="num">{tr("returnPct")}</th>
                            <th scope="col">{tr("label")}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {#each analyticsPosition?.lots ?? [] as lot, lotIndex (lotIndex)}
                            <tr>
                              <td>{lot.account ?? ""}</td>
                              <td>{lot.acquisition_date ?? ""}</td>
                              <td class="num">{lot.holding_days ?? ""}</td>
                              <td class="num" title={lot.quantity ?? ""}>{money(lot.quantity)}</td>
                              <td class="num" title={lot.unit_cost ?? ""}>{money(lot.unit_cost)}{#if lot.cost_currency} {lot.cost_currency}{/if}</td>
                              <td class="num" title={lot.cost_basis ?? ""}>{money(lot.cost_basis)}</td>
                              <td class="num" title={lot.market_value ?? ""}>{money(lot.market_value)}</td>
                              <td class="num" title={lot.unrealized_gain ?? ""}>{money(lot.unrealized_gain)}</td>
                              <td class="num">{percentPoints(lot.return_pct ?? null)}</td>
                              <td>{lot.label ?? ""}</td>
                            </tr>
                          {:else}
                            <tr><td colspan="10" class="empty-state">{tr("noOpenLots")}</td></tr>
                          {/each}
                        </tbody>
                      </table>
                    </div>
                    <h4>{tr("recentEvents")} — {key}</h4>
                    <div class="table-scroll">
                      <table class="report-table events-table">
                        <thead>
                          <tr>
                            <th scope="col">{tr("date")}</th>
                            <th scope="col">{tr("type")}</th>
                            <th scope="col">{tr("account")}</th>
                            <th scope="col" class="num">{tr("qty")}</th>
                            <th scope="col" class="num">{tr("amount")}</th>
                            <th scope="col">{tr("narration")}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {#each analyticsPosition?.recent_events ?? [] as event, eventIndex (eventIndex)}
                            <tr>
                              <td>{event.date ?? ""}</td>
                              <td>{event.type ?? ""}</td>
                              <td>{event.account ?? ""}</td>
                              <td class="num" title={event.quantity ?? ""}>{money(event.quantity)}</td>
                              <td class="num" title={event.amount ?? ""}>{money(event.amount)}{#if event.currency} {event.currency}{/if}</td>
                              <td>{event.narration ?? ""}</td>
                            </tr>
                          {:else}
                            <tr><td colspan="6" class="empty-state">{tr("noRecentEvents")}</td></tr>
                          {/each}
                        </tbody>
                      </table>
                    </div>
                  </div>
                </td>
              </tr>
            {/if}
          {:else}
            <tr><td colspan="13" class="empty-state">{tr("noPositions")}</td></tr>
          {/each}
        </tbody>
      </table>
    </div>

    <h3>{tr("performance")}</h3>
    <div class="chart-controls">
      <button type="button" class:active={chartMode === "value"} onclick={() => (chartMode = "value")}>{tr("marketValueVsCost")}</button>
      <button type="button" class:active={chartMode === "twrr"} onclick={() => (chartMode = "twrr")}>{tr("twrrNetValue")}</button>
    </div>

    {#if topGainers.length > 0 || topDetractors.length > 0}
      <div class="contributors">
        {#if topGainers.length > 0}
          <div class="contributor-group">
            <span class="contributor-label">{tr("topGainers")}</span>
            {#each topGainers as item, index (item.commodity ?? index)}
              <span class="contributor-badge badge-gain" title={rawValue(item.total_gain)}>
                {item.commodity ?? ""} {money(item.total_gain)}{#if item.total_return_pct !== null && item.total_return_pct !== undefined} ({percentPoints(item.total_return_pct)}){/if}
              </span>
            {/each}
          </div>
        {/if}
        {#if topDetractors.length > 0}
          <div class="contributor-group">
            <span class="contributor-label">{tr("topDetractors")}</span>
            {#each topDetractors as item, index (item.commodity ?? index)}
              <span class="contributor-badge badge-loss" title={rawValue(item.total_gain)}>
                {item.commodity ?? ""} {money(item.total_gain)}{#if item.total_return_pct !== null && item.total_return_pct !== undefined} ({percentPoints(item.total_return_pct)}){/if}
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
        aria-label={chartMode === "value" ? tr("chartAriaValue") : tr("chartAriaTwrr")}
      ></div>
      {#if !hasPerformanceChart}
        <p class="chart-empty-note">{tr("notEnoughHistory")}</p>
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
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }

  .report-table td,
  .report-table th {
    overflow-wrap: anywhere;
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
    padding: 0.1rem 0.55rem;
    border-radius: 999px;
    font-size: 0.8em;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    border: 1px solid transparent;
  }

  .chip-fresh {
    background: rgba(16, 185, 129, 0.18);
    border-color: rgba(16, 185, 129, 0.35);
    color: #047857;
  }

  .chip-stale {
    background: rgba(245, 158, 11, 0.18);
    border-color: rgba(245, 158, 11, 0.38);
    color: #b45309;
  }

  .chip-missing {
    background: rgba(239, 68, 68, 0.18);
    border-color: rgba(239, 68, 68, 0.38);
    color: #b91c1c;
  }

  @media (prefers-color-scheme: dark) {
    .chip-fresh { color: #34d399; }
    .chip-stale { color: #fbbf24; }
    .chip-missing { color: #f87171; }
  }

  :global(html[data-theme="dark"]) .chip-fresh,
  :global(body[data-theme="dark"]) .chip-fresh {
    color: #34d399;
  }

  :global(html[data-theme="dark"]) .chip-stale,
  :global(body[data-theme="dark"]) .chip-stale {
    color: #fbbf24;
  }

  :global(html[data-theme="dark"]) .chip-missing,
  :global(body[data-theme="dark"]) .chip-missing {
    color: #f87171;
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
    flex: 1 1 11rem;
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    padding: 0.75rem 1rem;
    border: 1px solid var(--border, #d0d0d0);
    border-radius: 4px;
    background: var(--background-darker, #f5f5f5);
  }

  .analytics-label {
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
    color: var(--text-color-lighter, #666);
    font-size: 0.85em;
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }

  .analytics-value {
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    overflow-wrap: anywhere;
    margin-top: 0.25rem;
    font-size: clamp(1.05rem, 1.6vw, 1.35rem);
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    color: var(--text-color, #222);
  }

  .analytics-breakdown {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem 0.5rem;
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    margin-top: 0.25rem;
    font-size: 0.78em;
    color: var(--text-color-lighter, #666);
    font-variant-numeric: tabular-nums;
  }

  .analytics-breakdown > span {
    min-width: 0;
    max-width: 100%;
    overflow-wrap: anywhere;
  }

  .breakdown-value {
    font-weight: 600;
    overflow-wrap: anywhere;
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
    font-weight: 600;
    border: 1px solid var(--border, #d0d0d0);
    background: rgba(148, 163, 184, 0.16);
    color: var(--text-color, #222);
  }

  .status-ok {
    background: rgba(16, 185, 129, 0.18);
    border-color: rgba(16, 185, 129, 0.35);
    color: #047857;
  }

  .status-cost_fallback {
    background: rgba(245, 158, 11, 0.18);
    border-color: rgba(245, 158, 11, 0.38);
    color: #b45309;
  }

  .status-missing {
    background: rgba(239, 68, 68, 0.18);
    border-color: rgba(239, 68, 68, 0.38);
    color: #b91c1c;
  }

  @media (prefers-color-scheme: dark) {
    .status-ok { color: #34d399; }
    .status-cost_fallback { color: #fbbf24; }
    .status-missing { color: #f87171; }
  }

  :global(html[data-theme="dark"]) .status-ok,
  :global(body[data-theme="dark"]) .status-ok {
    color: #34d399;
  }

  :global(html[data-theme="dark"]) .status-cost_fallback,
  :global(body[data-theme="dark"]) .status-cost_fallback {
    color: #fbbf24;
  }

  :global(html[data-theme="dark"]) .status-missing,
  :global(body[data-theme="dark"]) .status-missing {
    color: #f87171;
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
    max-width: 100%;
    overflow-wrap: anywhere;
    padding: 0.1rem 0.5rem;
    border-radius: 999px;
    font-size: 0.8em;
    font-variant-numeric: tabular-nums;
  }

  .badge-gain {
    background: rgba(16, 185, 129, 0.18);
    color: #047857;
  }

  .badge-loss {
    background: rgba(239, 68, 68, 0.18);
    color: #b91c1c;
  }

  @media (prefers-color-scheme: dark) {
    .badge-gain { color: #34d399; }
    .badge-loss { color: #f87171; }
  }

  :global(html[data-theme="dark"]) .badge-gain,
  :global(body[data-theme="dark"]) .badge-gain {
    color: #34d399;
  }

  :global(html[data-theme="dark"]) .badge-loss,
  :global(body[data-theme="dark"]) .badge-loss {
    color: #f87171;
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
