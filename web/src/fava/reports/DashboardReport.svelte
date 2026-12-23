<!-- OrangeCount original component. One-screen family finance dashboard with ECharts net-worth trends, cash-flow Sankey, savings-rate gauge, top expenses and credit-card balances. -->
<script lang="ts">
  import { onMount, onDestroy, tick } from "svelte";
  import * as echarts from "echarts/core";
  import type { EChartsCoreOption } from "echarts/core";
  import { LineChart, BarChart, SankeyChart, GaugeChart } from "echarts/charts";
  import {
    GridComponent,
    TooltipComponent,
    LegendComponent,
    DataZoomComponent,
    ToolboxComponent,
  } from "echarts/components";
  import { CanvasRenderer } from "echarts/renderers";

  echarts.use([
    LineChart,
    BarChart,
    SankeyChart,
    GaugeChart,
    GridComponent,
    TooltipComponent,
    LegendComponent,
    DataZoomComponent,
    ToolboxComponent,
    CanvasRenderer,
  ]);

  export let locale = "en";

  type Numeric = number | string;

  interface DashboardKPIs {
    net_worth: Numeric;
    total_assets: Numeric;
    total_liabilities: Numeric;
    month_income: Numeric;
    month_expense: Numeric;
    month_savings: Numeric;
    savings_rate_pct: Numeric;
    prev_month_expense: Numeric;
    expense_mom_pct: Numeric;
    investment_market_value: Numeric;
    investment_total_gain: Numeric;
    investment_return_pct: Numeric;
  }

  interface DashboardAccountBalance {
    account: string;
    name: string;
    balance: Numeric;
    currency: string;
  }

  interface DashboardMonthPoint {
    month: string;
    assets: Numeric;
    liabilities: Numeric;
    net_worth: Numeric;
    income: Numeric;
    expense: Numeric;
    savings: Numeric;
  }

  interface SankeyNode {
    name: string;
    category: string;
  }

  interface SankeyLink {
    source: string;
    target: string;
    value: Numeric;
  }

  interface DashboardSankey {
    nodes: SankeyNode[];
    links: SankeyLink[];
  }

  interface DashboardCategoryItem {
    category: string;
    name: string;
    amount: Numeric;
    percentage: Numeric;
    pct: Numeric;
  }

  interface DashboardSummary {
    month: string;
    currency: string;
    period: string;
    kpis: DashboardKPIs;
    credit_cards: DashboardAccountBalance[];
    net_worth_history: DashboardMonthPoint[];
    sankey: DashboardSankey;
    top_expenses: DashboardCategoryItem[];
  }

  interface DashboardResponse {
    snapshot_id: string;
    dashboard: DashboardSummary;
  }

  type TrendView = "area" | "bars";
  type SankeyPeriod = "month" | "year";

  const EMPTY_KPIS: DashboardKPIs = {
    net_worth: 0,
    total_assets: 0,
    total_liabilities: 0,
    month_income: 0,
    month_expense: 0,
    month_savings: 0,
    savings_rate_pct: 0,
    prev_month_expense: 0,
    expense_mom_pct: 0,
    investment_market_value: 0,
    investment_total_gain: 0,
    investment_return_pct: 0,
  };

  function currentMonth(): string {
    const now = new Date();
    return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}`;
  }

  let month = currentMonth();
  let currency = "";
  let period: SankeyPeriod = "month";
  let trendView: TrendView = "area";
  let loading = false;
  let refreshing = false;
  let error = "";
  let data: DashboardResponse | null = null;
  let dark = false;
  let mounted = false;
  let isZh = locale === "zh-CN";

  let networthEl: HTMLDivElement | undefined;
  let sankeyEl: HTMLDivElement | undefined;
  let gaugeEl: HTMLDivElement | undefined;
  let networthChart: ReturnType<typeof echarts.init> | null = null;
  let sankeyChart: ReturnType<typeof echarts.init> | null = null;
  let gaugeChart: ReturnType<typeof echarts.init> | null = null;
  let resizeObserver: ResizeObserver | null = null;
  let themeObserver: MutationObserver | null = null;
  let mediaQuery: MediaQueryList | null = null;

  $: isZh = locale === "zh-CN";
  $: kpis = data?.dashboard.kpis ?? EMPTY_KPIS;
  $: summary = data?.dashboard ?? null;
  $: currencyCode = summary?.currency || currency || "";
  $: totalCardDebt = (summary?.credit_cards ?? []).reduce((acc, card) => acc + toNumber(card.balance), 0);
  $: topExpenses = (summary?.top_expenses ?? []).slice(0, 8);
  $: momPositive = toNumber(kpis.expense_mom_pct) > 0;
  $: momZero = Math.abs(toNumber(kpis.expense_mom_pct)) < 0.0001;

  function t(zh: string, en: string): string {
    return isZh ? zh : en;
  }

  function numericLocale(): string {
    return locale === "zh-CN" ? "zh-CN" : "en-US";
  }

  function toBigIntScaled(text: string): { value: bigint; scale: number } | null {
    const normalized = text.trim().replace(/,/g, "");
    const match = /^([+-])?(\d+)(?:\.(\d+))?$/.exec(normalized);
    if (!match) return null;
    const sign = match[1] === "-" ? -1n : 1n;
    const frac = match[3] ?? "";
    return { value: sign * BigInt(match[2] + frac), scale: frac.length };
  }

  function parseRational(text: string): number {
    const trimmed = text.trim();
    if (!trimmed) return 0;
    if (trimmed.includes("/")) {
      const parts = trimmed.split("/");
      const num = toBigIntScaled(parts[0] ?? "");
      const den = toBigIntScaled(parts[1] ?? "");
      if (!num || !den || den.value === 0n) return 0;
      const precision = 6;
      const numerator = num.value * 10n ** BigInt(den.scale + precision);
      const denominator = den.value * 10n ** BigInt(num.scale);
      const scaled = numerator / denominator;
      const result = Number(scaled) / 10 ** precision;
      return Number.isFinite(result) ? result : 0;
    }
    const parsed = Number(trimmed);
    return Number.isFinite(parsed) ? parsed : 0;
  }

  function toNumber(value: Numeric | undefined | null): number {
    if (typeof value === "number") return Number.isFinite(value) ? value : 0;
    if (typeof value === "string") return parseRational(value);
    return 0;
  }

  function rawTitle(value: Numeric | undefined | null): string {
    if (typeof value === "string") return value;
    if (typeof value === "number") return String(value);
    return "";
  }

  /** Safe number formatter: handles exact rational strings (e.g. "-149974527543963209/6673525000"). */
  function formatMoney(val: Numeric | undefined | null, digits = 2): string {
    const value = toNumber(val);
    return new Intl.NumberFormat(numericLocale(), {
      minimumFractionDigits: digits,
      maximumFractionDigits: digits,
    }).format(value);
  }

  function money(val: Numeric | undefined | null, digits = 2): string {
    const value = toNumber(val);
    const code = currencyCode;
    if (code) {
      try {
        return new Intl.NumberFormat(numericLocale(), {
          style: "currency",
          currency: code,
          currencyDisplay: "narrowSymbol",
          minimumFractionDigits: digits,
          maximumFractionDigits: digits,
        }).format(value);
      } catch {
        /* fall through to plain formatting for non-ISO currency codes */
      }
    }
    const formatted = formatMoney(val, digits);
    return code ? `${formatted} ${code}` : formatted;
  }

  function compactMoney(val: Numeric | undefined | null): string {
    const value = toNumber(val);
    const abs = Math.abs(value);
    if (isZh) {
      if (abs >= 100000000) return `${formatMoney(value / 100000000, 2)}亿`;
      if (abs >= 10000) return `${formatMoney(value / 10000, 2)}万`;
      return formatMoney(value, 0);
    }
    try {
      return new Intl.NumberFormat("en-US", {
        notation: "compact",
        maximumFractionDigits: 1,
      }).format(value);
    } catch {
      return formatMoney(value, 0);
    }
  }

  function percent(val: Numeric | undefined | null, digits = 1): string {
    return `${formatMoney(val, digits)}%`;
  }

  function detectDark(): boolean {
    const explicit = document.documentElement.dataset.theme;
    if (explicit === "dark") return true;
    if (explicit === "light") return false;
    return window.matchMedia("(prefers-color-scheme: dark)").matches;
  }

  function palette() {
    if (dark) {
      return {
        text: "#e5e7eb",
        subtext: "#9ca3af",
        axis: "#374151",
        split: "rgba(148,163,184,0.16)",
        tooltipBg: "rgba(15,23,42,0.94)",
        tooltipBorder: "rgba(96,165,250,0.35)",
        tooltipText: "#f8fafc",
        surface: "#111827",
      };
    }
    return {
      text: "#1f2937",
      subtext: "#6b7280",
      axis: "#d1d5db",
      split: "rgba(100,116,139,0.18)",
      tooltipBg: "rgba(255,255,255,0.96)",
      tooltipBorder: "rgba(59,130,246,0.28)",
      tooltipText: "#0f172a",
      surface: "#ffffff",
    };
  }

  function tooltipBase() {
    const p = palette();
    return {
      backgroundColor: p.tooltipBg,
      borderColor: p.tooltipBorder,
      borderWidth: 1,
      textStyle: { color: p.tooltipText, fontSize: 12 },
      extraCssText:
        "border-radius:12px;box-shadow:0 12px 32px rgba(15,23,42,0.22);backdrop-filter:blur(8px);padding:10px 12px;",
    };
  }

  async function load(): Promise<void> {
    if (loading) return;
    loading = true;
    refreshing = true;
    try {
      const params = new URLSearchParams();
      if (month.trim()) params.set("month", month.trim());
      if (currency.trim()) params.set("currency", currency.trim());
      params.set("period", period);
      const response = await fetch(`/api/v1/reports/dashboard?${params.toString()}`, {
        headers: { Accept: "application/json" },
      });
      if (!response.ok) {
        const body = await response.text().catch(() => "");
        throw new Error(body || `HTTP ${response.status}`);
      }
      const payload = (await response.json()) as DashboardResponse;
      if (!payload || !payload.dashboard) {
        throw new Error(t("响应缺少 dashboard 数据", "Response is missing dashboard data"));
      }
      data = payload;
      error = "";
      if (payload.dashboard.month) month = payload.dashboard.month;
      await tick();
      renderAll();
    } catch (err) {
      error = err instanceof Error ? err.message : t("仪表盘数据加载失败", "Failed to load dashboard data");
    } finally {
      loading = false;
      refreshing = false;
    }
  }

  function disposeCharts(): void {
    networthChart?.dispose();
    sankeyChart?.dispose();
    gaugeChart?.dispose();
    networthChart = null;
    sankeyChart = null;
    gaugeChart = null;
  }

  function ensureCharts(): void {
    if (!mounted) return;
    if (!networthChart && networthEl) {
      networthChart = echarts.init(networthEl, undefined, { renderer: "canvas" });
    }
    if (!sankeyChart && sankeyEl) {
      sankeyChart = echarts.init(sankeyEl, undefined, { renderer: "canvas" });
    }
    if (!gaugeChart && gaugeEl) {
      gaugeChart = echarts.init(gaugeEl, undefined, { renderer: "canvas" });
    }
  }

  function renderNetworth(): void {
    if (!networthChart || !summary) return;
    const p = palette();
    const history = summary.net_worth_history ?? [];
    const months = history.map((point) => point.month);

    const lineOption: EChartsCoreOption = {
      animationDuration: 750,
      animationEasing: "cubicOut",
      tooltip: {
        trigger: "axis",
        ...tooltipBase(),
        axisPointer: { type: "line", lineStyle: { color: "rgba(59,130,246,0.55)", width: 1.5 } },
        valueFormatter: (value: unknown) => money(Number(value ?? 0)),
      },
      legend: {
        top: 4,
        right: 12,
        icon: "roundRect",
        itemWidth: 10,
        itemHeight: 10,
        textStyle: { color: p.subtext, fontSize: 11 },
      },
      grid: { left: 14, right: 20, top: 42, bottom: 70, containLabel: true },
      toolbox: {
        top: 0,
        left: 4,
        feature: {
          saveAsImage: {
            title: t("导出 PNG", "Export PNG"),
            name: t(`净资产走势-${summary.month}`, `net-worth-trend-${summary.month}`),
            pixelRatio: 2,
            iconStyle: { borderColor: p.subtext },
          },
        },
        iconStyle: { borderColor: p.subtext },
      },
      xAxis: {
        type: "category",
        boundaryGap: false,
        data: months,
        axisLine: { lineStyle: { color: p.axis } },
        axisLabel: { color: p.subtext, fontSize: 11 },
        axisTick: { show: false },
      },
      yAxis: {
        type: "value",
        axisLabel: {
          color: p.subtext,
          fontSize: 11,
          formatter: (value: number) => compactMoney(value),
        },
        splitLine: { lineStyle: { color: p.split, type: "dashed" } },
      },
      dataZoom: [
        { type: "inside", start: months.length > 12 ? 40 : 0, end: 100 },
        {
          type: "slider",
          height: 16,
          bottom: 8,
          borderColor: "transparent",
          backgroundColor: dark ? "rgba(148,163,184,0.10)" : "rgba(148,163,184,0.16)",
          fillerColor: "rgba(59,130,246,0.22)",
          handleStyle: { color: "#3b82f6", borderColor: "#3b82f6" },
          textStyle: { color: p.subtext, fontSize: 10 },
        },
      ],
      series: [
        {
          name: t("净资产", "Net worth"),
          type: "line",
          smooth: true,
          symbol: "circle",
          symbolSize: 6,
          showSymbol: months.length <= 24,
          emphasis: { scale: 1.6 },
          lineStyle: {
            width: 3,
            color: "#3b82f6",
            shadowColor: "rgba(59,130,246,0.45)",
            shadowBlur: 14,
            shadowOffsetY: 6,
          },
          itemStyle: { color: "#3b82f6", borderColor: "#ffffff", borderWidth: 1.5 },
          areaStyle: {
            color: {
              type: "linear",
              x: 0,
              y: 0,
              x2: 0,
              y2: 1,
              colorStops: [
                { offset: 0, color: "rgba(59,130,246,0.42)" },
                { offset: 0.65, color: "rgba(59,130,246,0.12)" },
                { offset: 1, color: "rgba(59,130,246,0.0)" },
              ],
            },
          },
          data: history.map((point) => toNumber(point.net_worth)),
        },
        {
          name: t("总资产", "Total assets"),
          type: "line",
          smooth: true,
          symbol: "none",
          lineStyle: { width: 1.8, color: "#10b981", type: "dashed", opacity: 0.85 },
          itemStyle: { color: "#10b981" },
          data: history.map((point) => toNumber(point.assets)),
        },
        {
          name: t("总负债", "Total liabilities"),
          type: "line",
          smooth: true,
          symbol: "none",
          lineStyle: { width: 1.8, color: "#f59e0b", type: "dashed", opacity: 0.85 },
          itemStyle: { color: "#f59e0b" },
          data: history.map((point) => toNumber(point.liabilities)),
        },
      ],
    };

    const barOption: EChartsCoreOption = {
      animationDuration: 750,
      animationEasing: "cubicOut",
      tooltip: {
        trigger: "axis",
        ...tooltipBase(),
        axisPointer: { type: "shadow", shadowStyle: { color: "rgba(59,130,246,0.08)" } },
        valueFormatter: (value: unknown) => money(Number(value ?? 0)),
      },
      legend: {
        top: 4,
        right: 12,
        icon: "roundRect",
        itemWidth: 10,
        itemHeight: 10,
        textStyle: { color: p.subtext, fontSize: 11 },
      },
      grid: { left: 14, right: 20, top: 42, bottom: 70, containLabel: true },
      toolbox: {
        top: 0,
        left: 4,
        feature: {
          saveAsImage: {
            title: t("导出 PNG", "Export PNG"),
            name: t(`收支对比-${summary.month}`, `income-expense-${summary.month}`),
            pixelRatio: 2,
            iconStyle: { borderColor: p.subtext },
          },
        },
        iconStyle: { borderColor: p.subtext },
      },
      xAxis: {
        type: "category",
        data: months,
        axisLine: { lineStyle: { color: p.axis } },
        axisLabel: { color: p.subtext, fontSize: 11 },
        axisTick: { show: false },
      },
      yAxis: {
        type: "value",
        axisLabel: {
          color: p.subtext,
          fontSize: 11,
          formatter: (value: number) => compactMoney(value),
        },
        splitLine: { lineStyle: { color: p.split, type: "dashed" } },
      },
      dataZoom: [
        { type: "inside", start: months.length > 12 ? 40 : 0, end: 100 },
        {
          type: "slider",
          height: 16,
          bottom: 8,
          borderColor: "transparent",
          backgroundColor: dark ? "rgba(148,163,184,0.10)" : "rgba(148,163,184,0.16)",
          fillerColor: "rgba(16,185,129,0.22)",
          handleStyle: { color: "#10b981", borderColor: "#10b981" },
          textStyle: { color: p.subtext, fontSize: 10 },
        },
      ],
      series: [
        {
          name: t("收入", "Income"),
          type: "bar",
          barMaxWidth: 22,
          itemStyle: {
            borderRadius: [6, 6, 0, 0],
            color: {
              type: "linear",
              x: 0,
              y: 0,
              x2: 0,
              y2: 1,
              colorStops: [
                { offset: 0, color: "#34d399" },
                { offset: 1, color: "rgba(16,185,129,0.55)" },
              ],
            },
          },
          emphasis: { itemStyle: { shadowBlur: 12, shadowColor: "rgba(16,185,129,0.4)" } },
          data: history.map((point) => toNumber(point.income)),
        },
        {
          name: t("支出", "Expense"),
          type: "bar",
          barMaxWidth: 22,
          itemStyle: {
            borderRadius: [6, 6, 0, 0],
            color: {
              type: "linear",
              x: 0,
              y: 0,
              x2: 0,
              y2: 1,
              colorStops: [
                { offset: 0, color: "#fb7185" },
                { offset: 1, color: "rgba(244,63,94,0.55)" },
              ],
            },
          },
          emphasis: { itemStyle: { shadowBlur: 12, shadowColor: "rgba(244,63,94,0.4)" } },
          data: history.map((point) => toNumber(point.expense)),
        },
        {
          name: t("净结余", "Net savings"),
          type: "bar",
          barMaxWidth: 22,
          itemStyle: {
            borderRadius: [6, 6, 0, 0],
            color: {
              type: "linear",
              x: 0,
              y: 0,
              x2: 0,
              y2: 1,
              colorStops: [
                { offset: 0, color: "#60a5fa" },
                { offset: 1, color: "rgba(59,130,246,0.5)" },
              ],
            },
          },
          emphasis: { itemStyle: { shadowBlur: 12, shadowColor: "rgba(59,130,246,0.4)" } },
          data: history.map((point) => toNumber(point.savings)),
        },
      ],
    };

    networthChart.setOption(trendView === "area" ? lineOption : barOption, true);
  }

  function sankeyColors(category: string): string {
    switch (category) {
      case "income":
        return "#10b981";
      case "total":
        return "#3b82f6";
      case "savings":
        return "#8b5cf6";
      case "expense":
        return "#f59e0b";
      default:
        return "#06b6d4";
    }
  }

  function renderSankey(): void {
    if (!sankeyChart || !summary) return;
    const p = palette();
    const nodes = summary.sankey?.nodes ?? [];
    const links = summary.sankey?.links ?? [];
    const colorByName = new Map<string, string>();
    for (const node of nodes) colorByName.set(node.name, sankeyColors(node.category));
    const scopeLabel = summary?.period === "year" ? t("全年", "Full year") : t("本月", "This month");

    const option: EChartsCoreOption = {
      animationDuration: 900,
      animationEasing: "cubicOut",
      tooltip: {
        trigger: "item",
        ...tooltipBase(),
        formatter: (params: any) => {
          if (params.dataType === "edge") {
            const value = money(toNumber(params.data?.value));
            return `${params.data.source} → ${params.data.target}<br/><strong>${value}</strong>`;
          }
          const total = toNumber(params.value);
          return `<strong>${params.name}</strong><br/><span style="opacity:.75">${t(`${scopeLabel}累计：`, `${scopeLabel} total: `)}</span>${money(total)}`;
        },
      },
      graphic: nodes.length
        ? []
        : [
            {
              type: "text",
              left: "center",
              top: "middle",
              style: {
                text: t("当前周期没有可展示的现金流", "No cash flow to display for this period"),
                fill: p.subtext,
                fontSize: 13,
              },
            },
          ],
      series: [
        {
          type: "sankey",
          left: 12,
          right: 16,
          top: 16,
          bottom: 16,
          nodeWidth: 16,
          nodeGap: 12,
          draggable: true,
          emphasis: { focus: "adjacency", lineStyle: { opacity: 0.75 } },
          label: {
            color: p.text,
            fontSize: 11,
            fontWeight: 600,
          },
          lineStyle: {
            color: "gradient",
            curveness: 0.52,
            opacity: 0.42,
          },
          itemStyle: {
            borderWidth: 0,
            borderRadius: 4,
          },
          data: nodes.map((node) => ({
            name: node.name,
            value:
              node.category === "total"
                ? Math.max(
                    links
                      .filter((link) => link.target === node.name)
                      .reduce((acc, link) => acc + toNumber(link.value), 0),
                    1,
                  )
                : links
                    .filter((link) => link.source === node.name)
                    .reduce((acc, link) => acc + toNumber(link.value), 0) ||
                  links
                    .filter((link) => link.target === node.name)
                    .reduce((acc, link) => acc + toNumber(link.value), 0),
            itemStyle: {
              color: colorByName.get(node.name) ?? "#3b82f6",
              shadowColor: (colorByName.get(node.name) ?? "#3b82f6") + "66",
              shadowBlur: 12,
            },
          })),
          links: links.map((link) => ({
            source: link.source,
            target: link.target,
            value: toNumber(link.value),
          })),
        },
      ],
    };
    sankeyChart.setOption(option, true);
  }

  function renderGauge(): void {
    if (!gaugeChart || !summary) return;
    const p = palette();
    const rate = toNumber(summary.kpis.savings_rate_pct);
    const clamped = Math.max(-50, Math.min(100, rate));
    const positive = rate >= 0;
    const option: EChartsCoreOption = {
      animationDuration: 900,
      animationEasing: "cubicOut",
      tooltip: {
        trigger: "item",
        ...tooltipBase(),
        formatter: () =>
          isZh
            ? `储蓄率 <strong>${percent(rate)}</strong><br/>净结余：${money(toNumber(summary?.kpis.month_savings ?? 0))}`
            : `Savings rate <strong>${percent(rate)}</strong><br/>Net savings: ${money(toNumber(summary?.kpis.month_savings ?? 0))}`,
      },
      series: [
        {
          type: "gauge",
          min: -50,
          max: 100,
          startAngle: 210,
          endAngle: -30,
          radius: "96%",
          center: ["50%", "58%"],
          progress: {
            show: true,
            roundCap: true,
            width: 16,
            itemStyle: {
              color: {
                type: "linear",
                x: 0,
                y: 0,
                x2: 1,
                y2: 0,
                colorStops: [
                  { offset: 0, color: positive ? "#34d399" : "#fb7185" },
                  { offset: 1, color: positive ? "#3b82f6" : "#f97316" },
                ],
              },
              shadowBlur: 16,
              shadowColor: positive ? "rgba(52,211,153,0.5)" : "rgba(251,113,133,0.45)",
            },
          },
          axisLine: {
            roundCap: true,
            lineStyle: {
              width: 16,
              color: [[1, dark ? "rgba(148,163,184,0.18)" : "rgba(148,163,184,0.22)"]],
            },
          },
          pointer: {
            show: true,
            length: "58%",
            width: 5,
            itemStyle: {
              color: positive ? "#10b981" : "#ef4444",
              shadowBlur: 10,
              shadowColor: positive ? "rgba(16,185,129,0.55)" : "rgba(239,68,68,0.45)",
            },
          },
          anchor: {
            show: true,
            size: 12,
            showAbove: true,
            itemStyle: { color: positive ? "#10b981" : "#ef4444", borderColor: p.surface, borderWidth: 3 },
          },
          splitLine: { length: 10, distance: -20, lineStyle: { color: p.subtext, width: 1.5 } },
          axisTick: { distance: -16, length: 5, lineStyle: { color: p.subtext, width: 1 } },
          axisLabel: {
            distance: 22,
            color: p.subtext,
            fontSize: 10,
            formatter: (value: number) => `${Math.round(value)}%`,
          },
          title: {
            show: true,
            offsetCenter: [0, "34%"],
            color: p.subtext,
            fontSize: 12,
          },
          detail: {
            valueAnimation: true,
            offsetCenter: [0, "-4%"],
            color: positive ? "#10b981" : "#ef4444",
            fontSize: 26,
            fontWeight: 700,
            formatter: (value: number) => `${formatMoney(value, 1)}%`,
          },
          data: [{ value: clamped, name: t("本月储蓄率", "Monthly savings rate") }],
        },
      ],
    };
    gaugeChart.setOption(option, true);
  }

  function renderAll(): void {
    if (!mounted || !summary) return;
    ensureCharts();
    renderNetworth();
    renderSankey();
    renderGauge();
  }

  function resizeAll(): void {
    networthChart?.resize();
    sankeyChart?.resize();
    gaugeChart?.resize();
  }

  function handleThemeChange(): void {
    const next = detectDark();
    if (next === dark) return;
    dark = next;
    renderAll();
  }

  function setTrendView(view: TrendView): void {
    if (trendView === view) return;
    trendView = view;
    renderNetworth();
  }

  function setPeriod(next: SankeyPeriod): void {
    if (period === next) return;
    period = next;
    void load();
  }

  function handleMonthChange(): void {
    if (!/^\d{4}-\d{2}$/.test(month)) return;
    void load();
  }

  onMount(() => {
    mounted = true;
    dark = detectDark();
    mediaQuery = window.matchMedia("(prefers-color-scheme: dark)");
    const onMedia = () => handleThemeChange();
    mediaQuery.addEventListener("change", onMedia);

    themeObserver = new MutationObserver(() => handleThemeChange());
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "style"] });

    if (typeof ResizeObserver !== "undefined") {
      resizeObserver = new ResizeObserver(() => resizeAll());
      if (networthEl) resizeObserver.observe(networthEl);
      if (sankeyEl) resizeObserver.observe(sankeyEl);
      if (gaugeEl) resizeObserver.observe(gaugeEl);
    }

    const cleanupMedia = () => mediaQuery?.removeEventListener("change", onMedia);
    void load().then(() => {
      if (resizeObserver) {
        if (networthEl) resizeObserver.observe(networthEl);
        if (sankeyEl) resizeObserver.observe(sankeyEl);
        if (gaugeEl) resizeObserver.observe(gaugeEl);
      }
    });
    return () => {
      cleanupMedia();
    };
  });

  onDestroy(() => {
    themeObserver?.disconnect();
    resizeObserver?.disconnect();
    themeObserver = null;
    resizeObserver = null;
    disposeCharts();
  });

  $: if (mounted && summary) {
    locale;
    void tick().then(() => renderAll());
  }

  $: if (mounted && trendView) {
    void tick().then(() => renderNetworth());
  }
</script>

<svelte:head>
  <title>{t("家庭财务总览", "Family Finance Overview")}</title>
</svelte:head>

<div class="dash-shell" class:dark>
  <header class="dash-toolbar">
    <div class="toolbar-title">
      <span class="title-badge">{t("财务总览", "FINANCE OVERVIEW")}</span>
      <h1>{t("家庭财务总览", "Family Finance Overview")}</h1>
      {#if summary}
        <span class="period-chip" title={`${summary.month} · ${summary.period === "year" ? t("全年", "Full year") : t("本月", "This month")}${summary.currency ? ` · ${summary.currency}` : ""}`}>
          {summary.month} · {summary.period === "year" ? t("全年", "Full year") : t("本月", "This month")}{summary.currency ? ` · ${summary.currency}` : ""}
        </span>
      {/if}
    </div>
    <div class="toolbar-controls">
      <label class="control-field">
        <span>{t("月份", "Month")}</span>
        <input type="month" bind:value={month} on:change={handleMonthChange} />
      </label>
      <div class="control-field segmented" role="group" aria-label={t("桑基图周期", "Sankey period")}>
        <span>{t("周期", "Period")}</span>
        <div class="segmented-buttons">
          <button type="button" class:active={period === "month"} on:click={() => setPeriod("month")}>{t("本月", "Month")}</button>
          <button type="button" class:active={period === "year"} on:click={() => setPeriod("year")}>{t("全年", "Year")}</button>
        </div>
      </div>
      <label class="control-field">
        <span>{t("币种", "Currency")}</span>
        <input type="text" placeholder={t("默认币种", "Default currency")} bind:value={currency} on:change={() => load()} maxlength="8" />
      </label>
      <button type="button" class="refresh-button" on:click={() => load()} disabled={loading}>
        <span class:spinning={refreshing} aria-hidden="true">⟳</span>
        {loading ? t("加载中", "Loading") : t("刷新", "Refresh")}
      </button>
    </div>
  </header>

  {#if error}
    <div class="dash-error" role="alert">
      <span>{t("数据加载失败：", "Failed to load data: ")}{error}</span>
      <button type="button" on:click={() => load()}>{t("重试", "Retry")}</button>
    </div>
  {/if}

  <section class="kpi-grid" aria-label={t("关键指标", "Key metrics")}>
    <article class="kpi-card kpi-blue">
      <div class="kpi-label">{t("净资产", "Net worth")}</div>
      <div class="kpi-value" title={rawTitle(kpis.net_worth)}>{money(kpis.net_worth)}</div>
      <div class="kpi-sub">
        <span title={rawTitle(kpis.total_assets)}>{t("总资产", "Total assets")} {money(kpis.total_assets)}</span>
        <span title={rawTitle(kpis.total_liabilities)}>{t("总负债", "Total liabilities")} {money(kpis.total_liabilities)}</span>
      </div>
    </article>

    <article class="kpi-card kpi-emerald">
      <div class="kpi-label">{t("本月收入", "Monthly income")}</div>
      <div class="kpi-value" title={rawTitle(kpis.month_income)}>{money(kpis.month_income)}</div>
      <div class="kpi-sub"><span>{t("本月正向现金流", "Positive cash flow this month")}</span></div>
    </article>

    <article class="kpi-card kpi-rose">
      <div class="kpi-label">{t("本月支出", "Monthly expense")}</div>
      <div class="kpi-value" title={rawTitle(kpis.month_expense)}>{money(kpis.month_expense)}</div>
      <div class="kpi-sub">
        <span class="mom-badge" class:up={momPositive} class:down={!momPositive && !momZero} class:flat={momZero} title={rawTitle(kpis.expense_mom_pct)}>
          {#if momZero}{t("环比持平", "Flat MoM")}{:else}{momPositive ? "▲" : "▼"} {percent(Math.abs(toNumber(kpis.expense_mom_pct)))}{/if}
        </span>
        <span title={rawTitle(kpis.prev_month_expense)}>{t("上月", "Last month")} {money(kpis.prev_month_expense)}</span>
      </div>
    </article>

    <article class="kpi-card kpi-violet">
      <div class="kpi-label">{t("本月净结余", "Net savings this month")}</div>
      <div class="kpi-value" class:negative={toNumber(kpis.month_savings) < 0} title={rawTitle(kpis.month_savings)}>{money(kpis.month_savings)}</div>
      <div class="kpi-sub">
        <span title={rawTitle(kpis.savings_rate_pct)}>{t("储蓄率", "Savings rate")} {percent(kpis.savings_rate_pct)}</span>
        <div class="mini-bar"><i style={`width:${Math.max(0, Math.min(100, toNumber(kpis.savings_rate_pct)))}%`}></i></div>
      </div>
    </article>

    <article class="kpi-card kpi-cyan">
      <div class="kpi-label">{t("纯投资市值", "Investment market value")}</div>
      <div class="kpi-value" title={rawTitle(kpis.investment_market_value)}>{money(kpis.investment_market_value)}</div>
      <div class="kpi-sub">
        <span class:negative={toNumber(kpis.investment_total_gain) < 0} title={rawTitle(kpis.investment_total_gain)}>{t("总盈亏", "Total gain/loss")} {money(kpis.investment_total_gain)}</span>
        <span class:negative={toNumber(kpis.investment_return_pct) < 0} title={rawTitle(kpis.investment_return_pct)}>{percent(kpis.investment_return_pct)}</span>
      </div>
    </article>

    <article class="kpi-card kpi-amber">
      <div class="kpi-label">{t("信用卡待还总额", "Total credit card due")}</div>
      <div class="kpi-value" title={rawTitle(totalCardDebt)}>{money(totalCardDebt)}</div>
      <div class="kpi-sub">
        <span>{t(`${(summary?.credit_cards ?? []).length} 张卡片待还`, `${(summary?.credit_cards ?? []).length} ${(summary?.credit_cards ?? []).length === 1 ? "card" : "cards"} due`)}</span>
      </div>
    </article>
  </section>

  <section class="chart-grid">
    <article class="panel panel-wide">
      <div class="panel-head">
        <div>
          <h2>{t("净资产与收支月度走势", "Monthly net worth and cash flow trend")}</h2>
          <p>{t("切换面积走势或收入 / 支出 / 结余对比", "Toggle area trend or income / expense / balance comparison")}</p>
        </div>
        <div class="segmented-buttons">
          <button type="button" class:active={trendView === "area"} on:click={() => setTrendView("area")}>{t("净资产走势", "Net worth trend")}</button>
          <button type="button" class:active={trendView === "bars"} on:click={() => setTrendView("bars")}>{t("收支对比", "Income vs expense")}</button>
        </div>
      </div>
      <div class="chart-box" bind:this={networthEl}></div>
    </article>

    <article class="panel panel-sankey">
      <div class="panel-head">
        <div>
          <h2>{t("家庭现金流桑基图", "Household cash flow Sankey")}</h2>
          <p>{t("收入来源 → 总收入 → 支出大类与净储蓄", "Income sources → total income → expense categories and net savings")}</p>
        </div>
        <div class="segmented-buttons">
          <button type="button" class:active={period === "month"} on:click={() => setPeriod("month")}>{t("本月", "Month")}</button>
          <button type="button" class:active={period === "year"} on:click={() => setPeriod("year")}>{t("全年", "Year")}</button>
        </div>
      </div>
      <div class="chart-box sankey-box" bind:this={sankeyEl}></div>
    </article>

    <article class="panel panel-gauge">
      <div class="panel-head">
        <div>
          <h2>{t("储蓄率仪表盘", "Savings rate gauge")}</h2>
          <p>{t("本月净结余 / 本月收入", "Net savings this month / income this month")}</p>
        </div>
      </div>
      <div class="chart-box gauge-box" bind:this={gaugeEl}></div>
    </article>

    <article class="panel panel-rank">
      <div class="panel-head">
        <div>
          <h2>{t("本月前 8 大支出排行", "Top 8 expenses this month")}</h2>
          <p>{t("按支出大类占比排序", "Ranked by share of total expenses")}</p>
        </div>
      </div>
      {#if topExpenses.length === 0}
        <div class="empty-state">{t("本月暂无支出记录", "No expenses recorded this month")}</div>
      {:else}
        <div class="list-scroll">
          <ul class="rank-list">
            {#each topExpenses as item, index (item.category || item.name)}
              <li>
                <div class="rank-top">
                  <span class="rank-index">{index + 1}</span>
                  <span class="rank-name" title={item.name}>{item.name}</span>
                  <span class="rank-amount" title={rawTitle(item.amount)}>{money(item.amount)}</span>
                </div>
                <div class="rank-track">
                  <i style={`width:${Math.max(0, Math.min(100, toNumber(item.percentage || item.pct)))}%`}></i>
                </div>
                <div class="rank-pct" title={rawTitle(item.percentage || item.pct)}>{percent(toNumber(item.percentage || item.pct))}</div>
              </li>
            {/each}
          </ul>
        </div>
      {/if}
    </article>

    <article class="panel panel-cards">
      <div class="panel-head">
        <div>
          <h2>{t("信用卡待还明细", "Credit card balances")}</h2>
          <p title={rawTitle(totalCardDebt)}>{t(`共 ${money(totalCardDebt)} 待还`, `${money(totalCardDebt)} total due`)}</p>
        </div>
      </div>
      {#if (summary?.credit_cards ?? []).length === 0}
        <div class="empty-state">{t("当前没有待还信用卡", "No credit cards due")}</div>
      {:else}
        <div class="list-scroll">
          <ul class="card-list">
            {#each summary?.credit_cards ?? [] as card (card.account || card.name)}
              <li>
                <div class="card-info">
                  <span class="card-name" title={card.name || card.account}>{card.name || card.account}</span>
                  <span class="card-account" title={card.account}>{card.account}</span>
                </div>
                <div class="card-balance">
                  <strong title={rawTitle(card.balance)}>{money(card.balance)}</strong>
                  <span>{card.currency || summary?.currency}</span>
                </div>
              </li>
            {/each}
          </ul>
        </div>
      {/if}
    </article>
  </section>
</div>

<style>
  .dash-shell {
    --bg: #f4f7fb;
    --surface: rgba(255, 255, 255, 0.86);
    --surface-solid: #ffffff;
    --border: rgba(148, 163, 184, 0.28);
    --text: #0f172a;
    --muted: #64748b;
    --shadow: 0 18px 40px rgba(15, 23, 42, 0.08), 0 2px 8px rgba(15, 23, 42, 0.04);
    --glow: 0 0 0 1px rgba(255, 255, 255, 0.6) inset;
    display: flex;
    flex-direction: column;
    gap: 18px;
    min-height: 100%;
    min-width: 0;
    padding: 20px 22px 28px;
    color: var(--text);
    background:
      radial-gradient(1200px 520px at 8% -10%, rgba(59, 130, 246, 0.14), transparent 60%),
      radial-gradient(900px 460px at 92% 0%, rgba(139, 92, 246, 0.12), transparent 58%),
      var(--bg);
    border-radius: 16px;
    font-family: var(--font-family, "Fira Sans", system-ui, sans-serif);
  }

  .dash-shell.dark {
    --bg: #0b1120;
    --surface: rgba(17, 24, 39, 0.78);
    --surface-solid: #111827;
    --border: rgba(148, 163, 184, 0.18);
    --text: #e5e7eb;
    --muted: #94a3b8;
    --shadow: 0 20px 45px rgba(2, 6, 23, 0.55), 0 2px 8px rgba(2, 6, 23, 0.4);
    --glow: 0 0 0 1px rgba(148, 163, 184, 0.08) inset;
    background:
      radial-gradient(1200px 520px at 8% -10%, rgba(59, 130, 246, 0.22), transparent 62%),
      radial-gradient(900px 460px at 92% 0%, rgba(139, 92, 246, 0.18), transparent 62%),
      var(--bg);
  }

  .dash-toolbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 14px 20px;
    min-width: 0;
    padding: 16px 20px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 16px;
    box-shadow: var(--shadow), var(--glow);
    backdrop-filter: blur(14px);
  }

  .toolbar-title {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 10px;
    min-width: 0;
  }

  .toolbar-title h1 {
    margin: 0;
    font-size: 21px;
    font-weight: 700;
    letter-spacing: 0.01em;
    overflow-wrap: anywhere;
  }

  .title-badge {
    padding: 3px 8px;
    font-size: 10px;
    font-weight: 700;
    letter-spacing: 0.12em;
    color: #1d4ed8;
    background: rgba(59, 130, 246, 0.12);
    border-radius: 999px;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .dash-shell.dark .title-badge {
    color: #93c5fd;
    background: rgba(59, 130, 246, 0.18);
  }

  .period-chip {
    min-width: 0;
    max-width: 100%;
    padding: 2px 9px;
    font-size: 11px;
    color: var(--muted);
    border: 1px solid var(--border);
    border-radius: 999px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .toolbar-controls {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 12px;
    min-width: 0;
  }

  .control-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    font-size: 10px;
    font-weight: 600;
    letter-spacing: 0.06em;
    color: var(--muted);
    text-transform: uppercase;
  }

  .control-field input {
    height: 34px;
    min-width: 132px;
    max-width: 100%;
    padding: 0 10px;
    font-size: 13px;
    color: var(--text);
    background: var(--surface-solid);
    border: 1px solid var(--border);
    border-radius: 9px;
    outline: none;
    transition: border-color 0.18s ease, box-shadow 0.18s ease;
  }

  .control-field input:focus {
    border-color: #3b82f6;
    box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.18);
  }

  .segmented-buttons {
    display: inline-flex;
    padding: 3px;
    background: rgba(148, 163, 184, 0.16);
    border-radius: 10px;
    gap: 2px;
    max-width: 100%;
  }

  .segmented-buttons button {
    padding: 6px 12px;
    font-size: 12px;
    font-weight: 600;
    color: var(--muted);
    background: transparent;
    border: none;
    border-radius: 8px;
    cursor: pointer;
    transition: all 0.18s ease;
    white-space: nowrap;
  }

  .segmented-buttons button:hover {
    color: var(--text);
  }

  .segmented-buttons button.active {
    color: #ffffff;
    background: linear-gradient(135deg, #3b82f6, #6366f1);
    box-shadow: 0 4px 12px rgba(59, 130, 246, 0.35);
  }

  .refresh-button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 34px;
    padding: 0 14px;
    font-size: 13px;
    font-weight: 600;
    color: #ffffff;
    background: linear-gradient(135deg, #3b82f6, #6366f1);
    border: none;
    border-radius: 10px;
    cursor: pointer;
    box-shadow: 0 8px 18px rgba(59, 130, 246, 0.32);
    transition: transform 0.16s ease, box-shadow 0.16s ease, opacity 0.16s ease;
  }

  .refresh-button:hover:not(:disabled) {
    transform: translateY(-1px);
    box-shadow: 0 10px 22px rgba(59, 130, 246, 0.42);
  }

  .refresh-button:disabled {
    opacity: 0.65;
    cursor: default;
  }

  .spinning {
    display: inline-block;
    animation: spin 0.9s linear infinite;
  }

  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }

  .dash-error {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-width: 0;
    padding: 10px 14px;
    font-size: 13px;
    color: #b91c1c;
    background: rgba(254, 226, 226, 0.85);
    border: 1px solid rgba(248, 113, 113, 0.4);
    border-radius: 12px;
  }

  .dash-error span {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .dash-shell.dark .dash-error {
    color: #fecaca;
    background: rgba(127, 29, 29, 0.35);
  }

  .dash-error button {
    flex: 0 0 auto;
    padding: 4px 10px;
    font-size: 12px;
    color: inherit;
    background: transparent;
    border: 1px solid currentColor;
    border-radius: 8px;
    cursor: pointer;
  }

  .kpi-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
    gap: 14px;
    min-width: 0;
  }

  .kpi-card {
    position: relative;
    min-width: 0;
    overflow: hidden;
    padding: 16px 16px 14px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 16px;
    box-shadow: var(--shadow), var(--glow);
    backdrop-filter: blur(14px);
    transition: transform 0.2s ease, box-shadow 0.2s ease;
  }

  .kpi-card::before {
    content: "";
    position: absolute;
    inset: 0 0 auto 0;
    height: 3px;
    background: var(--accent, #3b82f6);
    opacity: 0.85;
  }

  .kpi-card::after {
    content: "";
    position: absolute;
    right: -34px;
    top: -34px;
    width: 96px;
    height: 96px;
    background: radial-gradient(circle, var(--accent, #3b82f6), transparent 68%);
    opacity: 0.16;
    pointer-events: none;
  }

  .kpi-card:hover {
    transform: translateY(-2px);
    box-shadow: 0 22px 46px rgba(15, 23, 42, 0.14), var(--glow);
  }

  .kpi-blue { --accent: #3b82f6; }
  .kpi-emerald { --accent: #10b981; }
  .kpi-rose { --accent: #f43f5e; }
  .kpi-violet { --accent: #8b5cf6; }
  .kpi-cyan { --accent: #06b6d4; }
  .kpi-amber { --accent: #f59e0b; }

  .kpi-label {
    min-width: 0;
    overflow: hidden;
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.05em;
    color: var(--muted);
    overflow-wrap: anywhere;
  }

  .kpi-value {
    min-width: 0;
    overflow: hidden;
    margin: 8px 0 8px;
    font-size: clamp(1.05rem, 1.6vw, 1.35rem);
    font-weight: 700;
    line-height: 1.2;
    letter-spacing: -0.01em;
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  .kpi-sub {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 10px;
    min-width: 0;
    overflow: hidden;
    font-size: 11px;
    color: var(--muted);
  }

  .kpi-sub > span {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .negative {
    color: #ef4444 !important;
  }

  .mom-badge {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    padding: 1px 7px;
    font-size: 10px;
    font-weight: 700;
    border-radius: 999px;
    white-space: nowrap;
  }

  .mom-badge.up {
    color: #b91c1c;
    background: rgba(244, 63, 94, 0.14);
  }

  .mom-badge.down {
    color: #047857;
    background: rgba(16, 185, 129, 0.16);
  }

  .mom-badge.flat {
    color: var(--muted);
    background: rgba(148, 163, 184, 0.18);
  }

  .dash-shell.dark .mom-badge.up {
    color: #fb7185;
    background: rgba(244, 63, 94, 0.18);
  }

  .dash-shell.dark .mom-badge.down {
    color: #10b981;
    background: rgba(16, 185, 129, 0.18);
  }

  .dash-shell.dark .mom-badge.flat {
    color: #cbd5e1;
    background: rgba(148, 163, 184, 0.18);
  }

  .mini-bar {
    flex: 1 1 100%;
    min-width: 0;
    height: 5px;
    overflow: hidden;
    background: rgba(148, 163, 184, 0.22);
    border-radius: 999px;
  }

  .mini-bar i {
    display: block;
    height: 100%;
    background: linear-gradient(90deg, #8b5cf6, #6366f1);
    border-radius: 999px;
    transition: width 0.4s ease;
  }

  .chart-grid {
    display: grid;
    grid-template-columns: repeat(12, minmax(0, 1fr));
    gap: 16px;
    min-width: 0;
  }

  .panel {
    display: flex;
    flex-direction: column;
    min-width: 0;
    padding: 16px 18px 18px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 18px;
    box-shadow: var(--shadow), var(--glow);
    backdrop-filter: blur(14px);
  }

  .panel-wide { grid-column: span 12; }
  .panel-sankey { grid-column: span 8; }
  .panel-gauge { grid-column: span 4; }
  .panel-rank { grid-column: span 6; }
  .panel-cards { grid-column: span 6; }

  .panel-head {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    min-width: 0;
    margin-bottom: 10px;
  }

  .panel-head > div {
    min-width: 0;
  }

  .panel-head h2 {
    margin: 0;
    font-size: 15px;
    font-weight: 700;
    overflow-wrap: anywhere;
  }

  .panel-head p {
    margin: 3px 0 0;
    font-size: 11px;
    color: var(--muted);
    overflow-wrap: anywhere;
  }

  .chart-box {
    width: 100%;
    min-width: 0;
    height: 340px;
  }

  .sankey-box { height: 380px; }
  .gauge-box { height: 300px; }

  .list-scroll {
    min-width: 0;
    overflow-x: auto;
  }

  .rank-list,
  .card-list {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .rank-list li {
    min-width: 0;
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 4px 10px;
  }

  .rank-top {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    overflow: hidden;
    grid-column: 1 / 2;
  }

  .rank-index {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 20px;
    height: 20px;
    flex: 0 0 auto;
    font-size: 11px;
    font-weight: 700;
    color: #ffffff;
    background: linear-gradient(135deg, #3b82f6, #6366f1);
    border-radius: 6px;
  }

  .rank-name {
    min-width: 0;
    overflow: hidden;
    font-size: 12px;
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .rank-amount {
    min-width: 0;
    margin-left: auto;
    overflow: hidden;
    font-size: 12px;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .rank-track {
    grid-column: 1 / 2;
    min-width: 0;
    height: 6px;
    overflow: hidden;
    background: rgba(148, 163, 184, 0.2);
    border-radius: 999px;
  }

  .rank-track i {
    display: block;
    height: 100%;
    background: linear-gradient(90deg, #f59e0b, #f43f5e);
    border-radius: 999px;
    transition: width 0.5s ease;
  }

  .rank-pct {
    grid-column: 2 / 3;
    grid-row: 1 / 3;
    align-self: center;
    min-width: 0;
    font-size: 11px;
    font-weight: 600;
    color: var(--muted);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }

  .card-list li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-width: 0;
    padding: 10px 12px;
    background: rgba(148, 163, 184, 0.1);
    border: 1px solid var(--border);
    border-radius: 12px;
    transition: background 0.18s ease, border-color 0.18s ease;
  }

  .card-list li:hover {
    background: rgba(59, 130, 246, 0.1);
    border-color: rgba(59, 130, 246, 0.35);
  }

  .card-info {
    display: flex;
    flex-direction: column;
    gap: 2px;
    flex: 1 1 auto;
    min-width: 0;
    overflow: hidden;
  }

  .card-name {
    min-width: 0;
    overflow: hidden;
    font-size: 12px;
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .card-account {
    min-width: 0;
    overflow: hidden;
    font-size: 10px;
    color: var(--muted);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .card-balance {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 2px;
    flex: 0 1 auto;
    min-width: 0;
    max-width: 50%;
    overflow: hidden;
  }

  .card-balance strong {
    max-width: 100%;
    overflow: hidden;
    font-size: clamp(0.85rem, 1.2vw, 1rem);
    font-variant-numeric: tabular-nums;
    color: #f59e0b;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .card-balance span {
    max-width: 100%;
    overflow: hidden;
    font-size: 10px;
    color: var(--muted);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .empty-state {
    display: flex;
    align-items: center;
    justify-content: center;
    min-width: 0;
    min-height: 120px;
    font-size: 12px;
    color: var(--muted);
    text-align: center;
    overflow-wrap: anywhere;
  }

  @media (max-width: 1280px) {
    .panel-sankey { grid-column: span 12; }
    .panel-gauge { grid-column: span 6; }
  }

  @media (max-width: 860px) {
    .dash-shell { padding: 14px; }
    .panel-gauge,
    .panel-rank,
    .panel-cards { grid-column: span 12; }
    .chart-box { height: 280px; }
  }

  @media print {
    .dash-shell { background: #fff; }
    .toolbar-controls,
    .refresh-button,
    .segmented-buttons { display: none !important; }
  }
</style>
