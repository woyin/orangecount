<script lang="ts">
  import * as echarts from "echarts/core";
  import { LineChart, BarChart, TreemapChart, SunburstChart } from "echarts/charts";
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
  import { onMount, onDestroy } from "svelte";
  import { translate } from "../../translations";
  import type { HierarchyNode, ReportChart } from "../reports/types";

  echarts.use([
    LineChart,
    BarChart,
    TreemapChart,
    SunburstChart,
    GridComponent,
    TooltipComponent,
    LegendComponent,
    DataZoomComponent,
    MarkPointComponent,
    MarkLineComponent,
    ToolboxComponent,
    CanvasRenderer,
  ]);

  export let chart: ReportChart;
  export let locale = "en";
  export let hiddenCurrencies: string[] = [];
  export let onSwitchClassic: (() => void) | undefined = undefined;

  const PALETTE = [
    "#3b82f6", // royal blue
    "#10b981", // emerald
    "#f59e0b", // amber
    "#8b5cf6", // violet
    "#ef4444", // rose
    "#06b6d4", // cyan
    "#ec4899", // pink
    "#84cc16", // lime
  ];

  type RangePreset = "6M" | "1Y" | "3Y" | "ALL";
  let rangePreset: RangePreset = "ALL";
  let barMode: "stacked" | "single" = "stacked";
  let showArea = true;
  let showExtrema = true;
  let hidden: string[] = [];

  try {
    const storedBar = localStorage.getItem("bar-chart-mode");
    if (storedBar === "stacked" || storedBar === "single") barMode = storedBar;
  } catch { /* storage optional */ }

  function setBarMode(mode: "stacked" | "single") {
    barMode = mode;
    try { localStorage.setItem("bar-chart-mode", mode); } catch { /* storage optional */ }
  }

  $: label = (key: string) => translate(locale, key);
  $: isBar = chart.kind === "bar" || chart.kind === "stacked-bar";
  $: isHierarchy = chart.kind === "hierarchy";
  $: isHidden = (seriesLabel: string) => hidden.includes(seriesLabel) || hiddenCurrencies.includes(seriesLabel);
  $: visibleSeries = chart.series.filter((series) => !isHidden(series.label));
  $: hasMultipleSeries = visibleSeries.length > 1;

  function numberValue(value: { display: string } | undefined): number {
    if (!value) return 0;
    if (value.display.includes("/")) {
      const [numerator, denominator] = value.display.split("/").map(Number);
      return denominator ? numerator / denominator : 0;
    }
    const parsed = Number(value.display);
    return Number.isFinite(parsed) ? parsed : 0;
  }

  function colorFor(seriesLabel: string): string {
    const idx = Math.max(0, chart.series.findIndex((s) => s.label === seriesLabel));
    return PALETTE[idx % PALETTE.length];
  }

  function hexToRgba(hex: string, alpha: number): string {
    const clean = hex.replace("#", "");
    const num = parseInt(clean, 16);
    const r = (num >> 16) & 255;
    const g = (num >> 8) & 255;
    const b = num & 255;
    return `rgba(${r}, ${g}, ${b}, ${alpha})`;
  }

  function toggleSeries(seriesLabel: string) {
    hidden = hidden.includes(seriesLabel) ? hidden.filter((v) => v !== seriesLabel) : [...hidden, seriesLabel];
  }

  function formatTickDate(date: string): string {
    if (chart.interval === "year") return date.slice(0, 4);
    if (chart.interval === "day") return date;
    return date.slice(0, 7);
  }

  $: numFmt = new Intl.NumberFormat(locale === "zh-CN" ? "zh-CN" : "en-US", {
    maximumFractionDigits: 2,
  });
  $: compactFmt = new Intl.NumberFormat(locale === "zh-CN" ? "zh-CN" : "en-US", {
    notation: "compact",
    maximumFractionDigits: 1,
  });

  $: periods = [...new Set(chart.series.flatMap((series) => series.points.map((point) => point.date)))].sort();

  function computeZoomStart(preset: RangePreset, total: number): number {
    if (total <= 1 || preset === "ALL") return 0;
    const keep = preset === "6M" ? 6 : preset === "1Y" ? 12 : 36;
    if (total <= keep) return 0;
    return Math.max(0, Math.round(((total - keep) / total) * 100));
  }

  type ThemeTokens = ReturnType<typeof readThemeTokens>;
  type HierarchyView = "treemap" | "sunburst";

  interface HierarchyDatum {
    name: string;
    fullName: string;
    display: string;
    rawValue: number;
    baseColor: string;
    root: string;
    depth: number;
    value?: number;
    children?: HierarchyDatum[];
    [key: string]: unknown;
  }

  let hierarchyView: HierarchyView = "treemap";

  function shortAccountName(name: string): string {
    const parts = name.split(":");
    return parts[parts.length - 1] || name;
  }

  function shadeColor(hex: string, amount: number): string {
    if (!hex.startsWith("#") || amount <= 0) return hex;
    const num = parseInt(hex.slice(1), 16);
    const ratio = Math.min(0.72, amount);
    const mix = (channel: number) => Math.round(channel + (255 - channel) * ratio);
    return `rgb(${mix((num >> 16) & 255)}, ${mix((num >> 8) & 255)}, ${mix(num & 255)})`;
  }

  function treeDepth(datum: HierarchyDatum): number {
    if (!datum.children?.length) return 0;
    return 1 + datum.children.reduce((max, child) => Math.max(max, treeDepth(child)), 0);
  }

  function buildHierarchyData(nodes: HierarchyNode[], tokens: ThemeTokens): { data: HierarchyDatum[]; total: number } {
    const roots = [...new Set(nodes.map((node) => node.name.split(":")[0]))].sort();
    const total = nodes.reduce((sum, node) => sum + Math.abs(numberValue(node.value)), 0) || 1;
    function convert(node: HierarchyNode, depth: number, root: string): HierarchyDatum | null {
      const rawValue = Math.abs(numberValue(node.value));
      const baseColor = PALETTE[Math.max(0, roots.indexOf(root)) % PALETTE.length];
      const children = (node.children ?? [])
        .map((child) => convert(child, depth + 1, root))
        .filter((child): child is HierarchyDatum => child !== null);
      if (rawValue <= 0 && !children.length) return null;
      const itemStyle =
        hierarchyView === "sunburst"
          ? {
              color: new echarts.graphic.LinearGradient(0, 0, 1, 1, [
                { offset: 0, color: shadeColor(baseColor, depth * 0.16 + 0.2) },
                { offset: 1, color: baseColor },
              ]),
              borderColor: tokens.isDark ? "rgba(15, 23, 42, 0.9)" : "#ffffff",
              borderWidth: 1.4,
            }
          : {
              color: shadeColor(baseColor, depth * 0.12),
              borderColor: tokens.isDark ? "rgba(15, 23, 42, 0.85)" : "rgba(255, 255, 255, 0.9)",
              borderWidth: 1.2,
            };
      return {
        name: node.name,
        fullName: node.name,
        display: node.value.display,
        rawValue,
        baseColor,
        root,
        depth,
        value: children.length ? undefined : rawValue,
        itemStyle,
        children: children.length ? children : undefined,
      };
    }
    const data = nodes
      .map((node) => convert(node, 0, node.name.split(":")[0]))
      .filter((node): node is HierarchyDatum => node !== null);
    return { data, total };
  }

  function handleChartClick(params: unknown) {
    const data = (params as { data?: { fullName?: string } }).data;
    const accountName = data?.fullName;
    if (!accountName) return;
    window.location.href = "/account/" + encodeURIComponent(accountName);
  }

  function renderHierarchy(tokens: ThemeTokens) {
    if (!instance || !chartEl) return;
    const { data, total } = buildHierarchyData(chart.nodes ?? [], tokens);
    const unit = chart.currency ? ` ${chart.currency}` : "";
    const tooltip = {
      trigger: "item",
      confine: true,
      backgroundColor: tokens.isDark ? "rgba(15, 23, 42, 0.72)" : "rgba(255, 255, 255, 0.82)",
      borderColor: tokens.isDark ? "rgba(148, 163, 184, 0.32)" : "rgba(148, 163, 184, 0.42)",
      borderWidth: 1,
      padding: [10, 12],
      textStyle: { color: tokens.textStrong, fontSize: 12 },
      extraCssText:
        "backdrop-filter: blur(12px) saturate(140%); -webkit-backdrop-filter: blur(12px) saturate(140%); border-radius: 10px; box-shadow: 0 10px 28px rgba(15, 23, 42, 0.22);",
      formatter: (params: unknown) => {
        const item = params as { name?: string; value?: number; data?: HierarchyDatum };
        const datum = item.data;
        const fullName = datum?.fullName ?? item.name ?? "";
        const amount = datum && Number.isFinite(datum.rawValue) ? datum.rawValue : typeof item.value === "number" ? item.value : 0;
        const display = datum?.display ?? numFmt.format(amount);
        const pct = total > 0 ? (amount / total) * 100 : 0;
        const dot = datum?.baseColor ?? PALETTE[0];
        return `<div style="min-width:180px;max-width:290px">
          <div style="display:flex;align-items:center;gap:6px;font-weight:600;margin-bottom:6px">
            <span style="width:8px;height:8px;border-radius:50%;background:${dot};flex:0 0 auto"></span>
            <span style="white-space:normal;word-break:break-word">${fullName}</span>
          </div>
          <div style="display:flex;justify-content:space-between;gap:14px;font-variant-numeric:tabular-nums">
            <span>${display}${unit}</span>
            <span style="font-weight:600;color:${tokens.text}">${pct.toFixed(1)}%</span>
          </div>
        </div>`;
      },
    };

    const option: echarts.EChartsCoreOption = {
      animationDuration: 480,
      animationEasing: "cubicOut",
      backgroundColor: "transparent",
      tooltip,
      toolbox: {
        right: 12,
        top: 0,
        itemSize: 13,
        iconStyle: { borderColor: tokens.text },
        emphasis: { iconStyle: { borderColor: tokens.textStrong } },
        feature: {
          restore: { title: "Reset" },
          saveAsImage: { title: "PNG", pixelRatio: 2, backgroundColor: tokens.isDark ? "#0f172a" : "#ffffff" },
        },
      },
    };

    if (hierarchyView === "sunburst") {
      const maxDepth = data.reduce((max, datum) => Math.max(max, treeDepth(datum)), 0) || 1;
      const levels: Record<string, unknown>[] = [{}];
      for (let index = 0; index < maxDepth; index += 1) {
        const inner = 12 + (index / (maxDepth + 1)) * 74;
        const outer = 12 + ((index + 1) / (maxDepth + 1)) * 74;
        levels.push({
          r0: `${inner.toFixed(2)}%`,
          r: `${outer.toFixed(2)}%`,
          itemStyle: { borderWidth: index === 0 ? 2 : 1.2 },
        });
      }
      option.series = [
        {
          type: "sunburst",
          name: chart.title,
          data,
          radius: ["12%", "86%"],
          center: ["50%", "52%"],
          nodeClick: false,
          emphasis: { focus: "ancestor" },
          itemStyle: {
            borderColor: tokens.isDark ? "rgba(15, 23, 42, 0.85)" : "#ffffff",
            borderWidth: 1.4,
          },
          label: {
            rotate: "radial",
            minAngle: 10,
            color: "#ffffff",
            fontSize: 10,
            textBorderColor: "rgba(15, 23, 42, 0.45)",
            textBorderWidth: 2,
            formatter: (p: { name?: string }) => shortAccountName(p.name ?? ""),
          },
          levels,
        },
      ];
    } else {
      option.series = [
        {
          type: "treemap",
          name: chart.title,
          data,
          left: 0,
          right: 0,
          top: 30,
          bottom: 0,
          roam: false,
          nodeClick: false,
          breadcrumb: {
            show: true,
            top: 0,
            left: 0,
            height: 24,
            padding: 0,
            emptyItemWidth: 20,
            itemStyle: {
              color: tokens.isDark ? "rgba(30, 41, 59, 0.9)" : "rgba(241, 245, 249, 0.95)",
              borderColor: tokens.border,
              borderWidth: 1,
              shadowBlur: 0,
              textStyle: { color: tokens.textStrong, fontSize: 11 },
            },
            emphasis: {
              itemStyle: { color: "#3b82f6" },
              textStyle: { color: "#ffffff" },
            },
          },
          upperLabel: {
            show: true,
            height: 20,
            color: "#ffffff",
            fontSize: 11,
            formatter: (p: { name?: string }) => shortAccountName(p.name ?? ""),
          },
          label: {
            show: true,
            fontSize: 11,
            color: "#ffffff",
            textShadowColor: "rgba(15, 23, 42, 0.55)",
            textShadowBlur: 4,
            formatter: (p: { name?: string; value?: number }) => {
              const name = shortAccountName(p.name ?? "");
              const value = typeof p.value === "number" ? compactFmt.format(p.value) : "";
              return `${name}\n${value}`;
            },
          },
          itemStyle: {
            borderColor: tokens.isDark ? "rgba(15, 23, 42, 0.85)" : "#ffffff",
            borderWidth: 1.2,
            gapWidth: 2,
            borderRadius: 8,
          },
          levels: [
            {
              itemStyle: {
                borderColor: tokens.isDark ? "rgba(15, 23, 42, 0.9)" : "#ffffff",
                borderWidth: 2,
                gapWidth: 3,
                borderRadius: 10,
                shadowColor: tokens.isDark ? "rgba(0, 0, 0, 0.45)" : "rgba(15, 23, 42, 0.18)",
                shadowBlur: 10,
                shadowOffsetY: 3,
              },
              upperLabel: { show: true },
            },
            {
              itemStyle: {
                borderColor: tokens.isDark ? "rgba(15, 23, 42, 0.6)" : "rgba(255, 255, 255, 0.9)",
                borderWidth: 1.5,
                gapWidth: 2,
                borderRadius: 7,
              },
            },
            {
              itemStyle: {
                borderColor: tokens.isDark ? "rgba(15, 23, 42, 0.45)" : "rgba(255, 255, 255, 0.8)",
                borderWidth: 1,
                gapWidth: 1,
                borderRadius: 5,
              },
            },
          ],
          emphasis: {
            itemStyle: { shadowBlur: 18, shadowColor: "rgba(15, 23, 42, 0.35)" },
            label: { fontWeight: "bold" },
          },
        },
      ];
    }

    instance.setOption(option, true);
  }

  let chartEl: HTMLDivElement;
  let instance: echarts.ECharts | null = null;
  let resizeObserver: ResizeObserver | null = null;
  let themeObserver: MutationObserver | null = null;
  let themeVersion = 0;

  function readThemeTokens() {
    if (typeof window === "undefined") {
      return { text: "#94a3b8", textStrong: "#e2e8f0", border: "#334155", bg: "#0f172a", isDark: true };
    }
    const rootStyle = getComputedStyle(document.documentElement);
    const bodyStyle = getComputedStyle(document.body);
    const text = (rootStyle.getPropertyValue("--text-color-lighter") || bodyStyle.color || "#64748b").trim();
    const textStrong = (rootStyle.getPropertyValue("--text-color") || bodyStyle.color || "#1e293b").trim();
    const border = (rootStyle.getPropertyValue("--border") || "#cbd5e1").trim();
    const bg = (rootStyle.getPropertyValue("--background-darker") || bodyStyle.backgroundColor || "#ffffff").trim();
    const isDark =
      document.documentElement.dataset.theme === "dark" ||
      document.documentElement.classList.contains("dark") ||
      window.matchMedia?.("(prefers-color-scheme: dark)").matches && document.documentElement.dataset.theme !== "light";
    return { text, textStrong, border, bg, isDark };
  }

  function renderChart() {
    if (!instance || !chartEl) return;
    const tokens = readThemeTokens();
    if (isHierarchy) {
      renderHierarchy(tokens);
      return;
    }
    const xLabels = periods.map(formatTickDate);
    const zoomStart = computeZoomStart(rangePreset, periods.length);
    const useStacked = isBar && barMode === "stacked" && hasMultipleSeries;

    const seriesValuesByLabel = new Map<string, (number | null)[]>();
    for (const s of visibleSeries) {
      const byDate = new Map(s.points.map((p) => [p.date, numberValue(p.value)]));
      seriesValuesByLabel.set(
        s.label,
        periods.map((d) => (byDate.has(d) ? (byDate.get(d) ?? null) : null)),
      );
    }

    const echartsSeries = visibleSeries.map((s) => {
      const color = colorFor(s.label);
      const values = seriesValuesByLabel.get(s.label) ?? [];
      if (isBar) {
        return {
          name: s.label,
          type: "bar",
          stack: useStacked ? "total" : undefined,
          barMaxWidth: 28,
          data: values,
          emphasis: { focus: "series" },
          itemStyle: {
            color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color },
              { offset: 1, color: hexToRgba(color, 0.55) },
            ]),
            borderRadius: useStacked ? [2, 2, 0, 0] : [5, 5, 0, 0],
          },
        };
      }
      return {
        name: s.label,
        type: "line",
        smooth: 0.25,
        showSymbol: true,
        symbol: "circle",
        symbolSize: periods.length <= 18 ? 7 : periods.length <= 36 ? 5 : 4,
        data: values,
        emphasis: {
          focus: "series",
          scale: 1.5,
        },
        lineStyle: {
          width: 2.6,
          color,
          shadowColor: hexToRgba(color, 0.28),
          shadowBlur: 8,
          shadowOffsetY: 3,
        },
        itemStyle: {
          color,
          borderColor: tokens.isDark ? "#0f172a" : "#ffffff",
          borderWidth: 1.8,
        },
        areaStyle: showArea
          ? {
              color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
                { offset: 0, color: hexToRgba(color, tokens.isDark ? 0.34 : 0.24) },
                { offset: 1, color: hexToRgba(color, 0.01) },
              ]),
            }
          : undefined,
        markPoint:
          showExtrema && visibleSeries.length <= 2 && periods.length >= 3
            ? {
                symbolSize: 42,
                label: {
                  color: "#ffffff",
                  fontSize: 10,
                  formatter: (p: { value?: number }) => (typeof p.value === "number" ? compactFmt.format(p.value) : ""),
                },
                data: [
                  { type: "max", name: "Max", itemStyle: { color } },
                  { type: "min", name: "Min", itemStyle: { color: "#64748b" } },
                ],
              }
            : undefined,
        markLine:
          showExtrema && visibleSeries.length === 1 && periods.length >= 4
            ? {
                silent: true,
                symbol: "none",
                lineStyle: { type: "dashed", color: hexToRgba(color, 0.45), width: 1 },
                label: {
                  position: "insideEndTop",
                  color: tokens.text,
                  fontSize: 10,
                  formatter: (p: { value?: number }) => (typeof p.value === "number" ? `Avg ${compactFmt.format(p.value)}` : ""),
                },
                data: [{ type: "average", name: "Avg" }],
              }
            : undefined,
      };
    });

    const option: echarts.EChartsCoreOption = {
      animationDuration: 420,
      animationEasing: "cubicOut",
      backgroundColor: "transparent",
      grid: {
        top: showExtrema && !isBar ? 38 : 24,
        right: 26,
        bottom: periods.length > 6 ? 56 : 30,
        left: 64,
        containLabel: false,
      },
      toolbox: {
        right: 12,
        top: 0,
        itemSize: 13,
        iconStyle: { borderColor: tokens.text },
        emphasis: { iconStyle: { borderColor: tokens.textStrong } },
        feature: {
          magicType: { type: ["line", "bar"], title: { line: "Line", bar: "Bar" } },
          restore: { title: "Reset" },
          saveAsImage: { title: "PNG", pixelRatio: 2, backgroundColor: tokens.isDark ? "#0f172a" : "#ffffff" },
        },
      },
      tooltip: {
        trigger: "axis",
        backgroundColor: tokens.isDark ? "rgba(15, 23, 42, 0.92)" : "rgba(255, 255, 255, 0.96)",
        borderColor: tokens.isDark ? "rgba(148, 163, 184, 0.25)" : "rgba(148, 163, 184, 0.35)",
        borderWidth: 1,
        padding: [10, 12],
        textStyle: { color: tokens.textStrong, fontSize: 12 },
        axisPointer: {
          type: isBar ? "shadow" : "line",
          lineStyle: { color: tokens.text, type: "dashed", width: 1 },
        },
        formatter: (params: unknown) => {
          const items = Array.isArray(params) ? params : [params];
          if (!items.length) return "";
          const first = items[0] as { dataIndex?: number; axisValueLabel?: string };
          const idx = typeof first.dataIndex === "number" ? first.dataIndex : -1;
          const header = `<div style="font-weight:600;margin-bottom:6px;font-variant-numeric:tabular-nums">${first.axisValueLabel ?? ""}</div>`;
          const rows = items
            .map((raw) => {
              const item = raw as { seriesName?: string; value?: number | null; color?: string };
              if (item.value === null || item.value === undefined || !Number.isFinite(item.value)) return "";
              const name = item.seriesName ?? "";
              const seriesVals = seriesValuesByLabel.get(name) ?? [];
              let deltaHtml = "";
              if (idx > 0) {
                const prev = seriesVals[idx - 1];
                if (typeof prev === "number" && Number.isFinite(prev)) {
                  const diff = item.value - prev;
                  const sign = diff > 0 ? "+" : "";
                  const pct = Math.abs(prev) > 1e-9 ? ` (${sign}${((diff / Math.abs(prev)) * 100).toFixed(1)}%)` : "";
                  const diffColor = diff > 0 ? "#10b981" : diff < 0 ? "#ef4444" : tokens.text;
                  deltaHtml = ` <span style="color:${diffColor};font-size:11px;margin-left:6px">${sign}${numFmt.format(diff)}${pct}</span>`;
                }
              }
              const dotColor = typeof item.color === "string" ? item.color : colorFor(name);
              const unit = chart.currency ? ` ${chart.currency}` : "";
              return `<div style="display:flex;align-items:center;justify-content:space-between;gap:14px;line-height:1.6;font-variant-numeric:tabular-nums">
                <span><span style="display:inline-block;width:8px;height:8px;border-radius:50%;background:${dotColor};margin-right:6px"></span>${name}</span>
                <span style="font-weight:600">${numFmt.format(item.value)}${unit}${deltaHtml}</span>
              </div>`;
            })
            .filter(Boolean)
            .join("");
          return header + rows;
        },
      },
      xAxis: {
        type: "category",
        data: xLabels,
        boundaryGap: isBar,
        axisLine: { lineStyle: { color: hexToRgba("#94a3b8", 0.35) } },
        axisTick: { alignWithLabel: true, lineStyle: { color: hexToRgba("#94a3b8", 0.4) } },
        axisLabel: {
          color: tokens.text,
          fontSize: 11,
          margin: 10,
          hideOverlap: true,
        },
      },
      yAxis: {
        type: "value",
        scale: !isBar,
        axisLabel: {
          color: tokens.text,
          fontSize: 11,
          formatter: (val: number) => compactFmt.format(Math.abs(val) < 1e-9 ? 0 : val),
        },
        splitLine: {
          lineStyle: { color: hexToRgba("#94a3b8", tokens.isDark ? 0.14 : 0.2), type: "dashed" },
        },
      },
      dataZoom:
        periods.length > 6
          ? [
              { type: "inside", start: zoomStart, end: 100 },
              {
                type: "slider",
                height: 18,
                bottom: 6,
                start: zoomStart,
                end: 100,
                borderColor: hexToRgba("#94a3b8", 0.25),
                fillerColor: hexToRgba("#3b82f6", 0.18),
                handleStyle: { color: "#3b82f6", borderColor: "#ffffff" },
                textStyle: { color: tokens.text, fontSize: 10 },
              },
            ]
          : undefined,
      series: echartsSeries,
    };

    instance.setOption(option, true);
  }

  onMount(() => {
    instance = echarts.init(chartEl, undefined, { renderer: "canvas" });
    instance.on("click", handleChartClick);
    renderChart();
    resizeObserver = new ResizeObserver(() => {
      instance?.resize();
    });
    resizeObserver.observe(chartEl);

    themeObserver = new MutationObserver(() => {
      themeVersion += 1;
    });
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-theme", "style"] });
  });

  onDestroy(() => {
    resizeObserver?.disconnect();
    themeObserver?.disconnect();
    instance?.dispose();
    instance = null;
  });

  $: if (instance) {
    void chart;
    void visibleSeries;
    void barMode;
    void hierarchyView;
    void isHierarchy;
    void rangePreset;
    void showArea;
    void showExtrema;
    void locale;
    void themeVersion;
    renderChart();
  }
</script>

<section class="modern-chart-card" aria-label={chart.title}>
  <header class="modern-chart-header">
    <div class="modern-title-group">
      <h3>{chart.title}</h3>
      <span class="modern-badge">{chart.interval} · {chart.valuation}{chart.currency ? ` · ${chart.currency}` : ""}</span>
    </div>
    <div class="modern-controls">
      {#if isHierarchy}
        <div class="range-pills" role="group" aria-label="Hierarchy view">
          <button
            type="button"
            class="pill"
            class:active={hierarchyView === "treemap"}
            on:click={() => (hierarchyView = "treemap")}
          >{label("treemap")}</button>
          <button
            type="button"
            class="pill"
            class:active={hierarchyView === "sunburst"}
            on:click={() => (hierarchyView = "sunburst")}
          >{label("sunburst")}</button>
        </div>
      {:else}
        {#if periods.length > 6}
          <div class="range-pills" role="group" aria-label="Time range">
            {#each ["6M", "1Y", "3Y", "ALL"] as preset (preset)}
              <button
                type="button"
                class="pill"
                class:active={rangePreset === preset}
                on:click={() => (rangePreset = preset as RangePreset)}
              >{preset}</button>
            {/each}
          </div>
        {/if}
        {#if !isBar}
          <button type="button" class="pill" class:active={showArea} on:click={() => (showArea = !showArea)}>Area</button>
          <button type="button" class="pill" class:active={showExtrema} on:click={() => (showExtrema = !showExtrema)}>Hi/Lo</button>
        {:else if hasMultipleSeries}
          <div class="range-pills">
            <button type="button" class="pill" class:active={barMode === "stacked"} on:click={() => setBarMode("stacked")}>{label("stackedBars")}</button>
            <button type="button" class="pill" class:active={barMode === "single"} on:click={() => setBarMode("single")}>{label("singleBars")}</button>
          </div>
        {/if}
      {/if}
      {#if onSwitchClassic}
        <button type="button" class="pill classic-pill" on:click={onSwitchClassic} title="Switch back to Fava classic chart">Classic</button>
      {/if}
    </div>
  </header>

  <div class="echarts-host" class:hierarchy={isHierarchy} bind:this={chartEl}></div>

  {#if !isHierarchy}
    <div class="modern-legend-row">
      {#each chart.series as series (series.label)}
        <button type="button" class="legend" class:inactive={isHidden(series.label)} aria-pressed={!isHidden(series.label)} on:click={() => toggleSeries(series.label)}>
          <i style={`background:${colorFor(series.label)}`}></i><span>{series.label}</span>
        </button>
      {/each}
    </div>
  {/if}
</section>

<style>
  .modern-chart-card {
    position: relative;
    margin-bottom: 1rem;
    padding: 0.85rem 1rem 0.65rem;
    background: var(--background-darker);
    border: 1px solid var(--border);
    border-radius: 10px;
    box-shadow: 0 2px 10px rgb(0 0 0 / 0.06);
  }
  .modern-chart-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    flex-wrap: wrap;
    margin-bottom: 0.5rem;
  }
  .modern-title-group { display: flex; align-items: baseline; gap: 0.5rem; flex-wrap: wrap; }
  .modern-chart-header h3 { margin: 0; font-size: 0.98rem; font-weight: 600; }
  .modern-badge { font-size: 0.76rem; color: var(--text-color-lightest); }
  .modern-controls { display: flex; align-items: center; gap: 0.4rem; flex-wrap: wrap; }
  .range-pills { display: inline-flex; border: 1px solid var(--border); border-radius: 7px; overflow: hidden; }
  .range-pills .pill { border: none; border-radius: 0; }
  .range-pills .pill + .pill { border-left: 1px solid var(--border); }
  .pill {
    padding: 0.18rem 0.52rem;
    font-size: 0.76rem;
    font-weight: 500;
    background: transparent;
    color: var(--text-color-lighter);
    border: 1px solid var(--border);
    border-radius: 7px;
    cursor: pointer;
    transition: background 120ms ease, color 120ms ease, border-color 120ms ease;
  }
  .pill:hover { color: var(--text-color); border-color: #3b82f6; }
  .pill.active { background: #3b82f6; color: #ffffff; border-color: #3b82f6; }
  .classic-pill { opacity: 0.8; }
  .echarts-host { width: 100%; height: 340px; }
  .echarts-host.hierarchy { height: 420px; }
  .modern-legend-row { display: flex; flex-wrap: wrap; gap: 0.25rem 0.75rem; margin-top: 0.35rem; }
  .legend { display: inline-flex; gap: 0.35rem; align-items: center; background: none; border: none; padding: 0; font: inherit; font-size: 0.84rem; color: inherit; cursor: pointer; font-variant-numeric: tabular-nums; }
  .legend i { display: inline-block; width: 0.65rem; height: 0.65rem; border-radius: 50%; }
  .legend.inactive span { text-decoration: line-through; opacity: 0.55; }
  .legend.inactive i { filter: grayscale(); opacity: 0.5; }
</style>
