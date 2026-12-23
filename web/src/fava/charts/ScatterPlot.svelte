<script lang="ts">
  // Mirrors Fava's events ScatterPlot semantics (time x event-type point
  // scale, one glowing bubble per event, hover glass card with description
  // and date, per-type colors, future dates desaturated) on top of an
  // on-demand Apache ECharts build with a ModernChart-style financial card.
  import * as echarts from "echarts/core";
  import { ScatterChart } from "echarts/charts";
  import {
    GridComponent,
    TooltipComponent,
    LegendComponent,
    DataZoomComponent,
    ToolboxComponent,
  } from "echarts/components";
  import { CanvasRenderer } from "echarts/renderers";
  import { onMount, onDestroy } from "svelte";

  echarts.use([
    ScatterChart,
    GridComponent,
    TooltipComponent,
    LegendComponent,
    DataZoomComponent,
    ToolboxComponent,
    CanvasRenderer,
  ]);

  export let events: { date: string; type: string; description: string }[] = [];

  interface Datum {
    timestamp: number;
    date: string;
    type: string;
    description: string;
  }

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

  $: data = events
    .map((event) => ({ timestamp: Date.parse(event.date), date: event.date, type: event.type, description: event.description }))
    .filter((datum) => Number.isFinite(datum.timestamp)) as Datum[];
  $: types = [...new Set(data.map((datum) => datum.type))];
  $: today = new Date().toISOString().slice(0, 10);

  let hiddenTypes: string[] = [];

  function colorForType(type: string): string {
    const index = Math.max(0, types.indexOf(type));
    return PALETTE[index % PALETTE.length];
  }

  function escapeHtml(value: string): string {
    return value
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function hexToRgba(hex: string, alpha: number): string {
    const clean = hex.replace("#", "");
    const num = parseInt(clean, 16);
    const r = (num >> 16) & 255;
    const g = (num >> 8) & 255;
    const b = num & 255;
    return `rgba(${r}, ${g}, ${b}, ${alpha})`;
  }

  function typeLabel(type: string): string {
    return type.length > 12 ? `${type.slice(0, 11)}…` : type;
  }

  let chartEl: HTMLDivElement;
  let instance: echarts.ECharts | null = null;
  let resizeObserver: ResizeObserver | null = null;
  let themeObserver: MutationObserver | null = null;
  let mediaQuery: MediaQueryList | null = null;
  let themeVersion = 0;

  function onMediaChange() {
    themeVersion += 1;
  }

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
      (window.matchMedia?.("(prefers-color-scheme: dark)").matches && document.documentElement.dataset.theme !== "light");
    return { text, textStrong, border, bg, isDark };
  }

  function handleLegendSelect(params: unknown) {
    const selected = (params as { selected?: Record<string, boolean> }).selected ?? {};
    hiddenTypes = types.filter((type) => selected[type] === false);
  }

  function renderChart() {
    if (!instance) return;
    if (!data.length) {
      instance.clear();
      return;
    }

    const tokens = readThemeTokens();
    const minTimestamp = Math.min(...data.map((datum) => datum.timestamp));
    const maxTimestamp = Math.max(...data.map((datum) => datum.timestamp));
    const span = maxTimestamp - minTimestamp || 86400000;
    const spanDays = span / 86400000;
    const pad2 = (value: number) => String(value).padStart(2, "0");
    const formatDateTick = (raw: number | string): string => {
      const timestamp = typeof raw === "number" ? raw : Date.parse(raw);
      if (!Number.isFinite(timestamp)) return String(raw);
      const date = new Date(timestamp);
      if (spanDays > 366) return String(date.getUTCFullYear());
      if (spanDays > 45) return `${date.getUTCFullYear()}-${pad2(date.getUTCMonth() + 1)}`;
      return `${pad2(date.getUTCMonth() + 1)}-${pad2(date.getUTCDate())}`;
    };

    const grouped = new Map<string, Datum[]>();
    for (const type of types) {
      grouped.set(
        type,
        data.filter((datum) => datum.type === type),
      );
    }

    const symbolSize = data.length > 500 ? 6 : data.length > 200 ? 8 : data.length > 80 ? 10 : 13;
    const showZoom = data.length > 1;

    const series = types.map((type) => {
      const color = colorForType(type);
      const group = grouped.get(type) ?? [];
      return {
        name: type,
        type: "scatter",
        symbolSize,
        data: group.map((datum) => {
          const future = datum.date > today;
          return {
            value: [datum.timestamp, datum.type],
            itemStyle: future
              ? { color: hexToRgba(color, 0.45), opacity: 0.75, shadowBlur: 0 }
              : undefined,
          };
        }),
        itemStyle: {
          color,
          opacity: 0.92,
          borderColor: tokens.isDark ? "rgba(15, 23, 42, 0.85)" : "rgba(255, 255, 255, 0.92)",
          borderWidth: 1.2,
          shadowBlur: 12,
          shadowColor: hexToRgba(color, tokens.isDark ? 0.6 : 0.42),
        },
        emphasis: {
          scale: 1.8,
          itemStyle: {
            borderWidth: 2,
            shadowBlur: 18,
            shadowColor: hexToRgba(color, 0.8),
          },
        },
      };
    });

    const option: echarts.EChartsCoreOption = {
      animationDuration: 420,
      animationEasing: "cubicOut",
      backgroundColor: "transparent",
      legend: {
        type: "scroll",
        top: 2,
        left: 8,
        right: 54,
        itemWidth: 10,
        itemHeight: 10,
        itemGap: 14,
        icon: "circle",
        textStyle: { color: tokens.text, fontSize: 11 },
        inactiveColor: hexToRgba("#94a3b8", 0.4),
        pageIconColor: tokens.textStrong,
        pageIconInactiveColor: hexToRgba("#94a3b8", 0.3),
        pageTextStyle: { color: tokens.text },
        selected: Object.fromEntries(types.map((type) => [type, !hiddenTypes.includes(type)])),
      },
      toolbox: {
        right: 8,
        top: 2,
        itemSize: 14,
        iconStyle: { borderColor: tokens.text },
        emphasis: { iconStyle: { borderColor: tokens.textStrong } },
        feature: {
          saveAsImage: {
            title: "PNG",
            pixelRatio: 2,
            backgroundColor: tokens.bg,
            name: "events-scatter",
          },
          restore: { title: "Reset" },
        },
      },
      tooltip: {
        trigger: "item",
        confine: true,
        triggerOn: "mousemove|click",
        backgroundColor: tokens.isDark ? "rgba(15, 23, 42, 0.92)" : "rgba(255, 255, 255, 0.96)",
        borderColor: tokens.isDark ? "rgba(148, 163, 184, 0.25)" : "rgba(148, 163, 184, 0.35)",
        borderWidth: 1,
        padding: [10, 12],
        textStyle: { color: tokens.textStrong, fontSize: 12 },
        extraCssText:
          "backdrop-filter: blur(10px); -webkit-backdrop-filter: blur(10px); border-radius: 10px; box-shadow: 0 8px 28px rgba(0, 0, 0, 0.22);",
        formatter: (params: unknown) => {
          const item = (Array.isArray(params) ? params[0] : params) as
            | { seriesName?: string; dataIndex?: number }
            | undefined;
          if (!item || typeof item.dataIndex !== "number") return "";
          const seriesName = item.seriesName ?? "";
          const datum = grouped.get(seriesName)?.[item.dataIndex];
          if (!datum) return "";
          const color = colorForType(datum.type);
          const description = datum.description || "—";
          return `<div style="min-width:170px;max-width:300px;font-variant-numeric:tabular-nums">
            <div style="display:flex;align-items:center;gap:8px;margin-bottom:6px">
              <span style="display:inline-block;width:9px;height:9px;border-radius:50%;background:${color};box-shadow:0 0 8px ${hexToRgba(color, 0.8)}"></span>
              <span style="font-weight:600;color:${tokens.textStrong}">${escapeHtml(datum.type)}</span>
              <span style="margin-left:auto;font-size:11px;color:${tokens.text}">${escapeHtml(datum.date)}</span>
            </div>
            <div style="line-height:1.45;color:${tokens.textStrong};word-break:break-word;white-space:pre-wrap">${escapeHtml(description)}</div>
          </div>`;
        },
      },
      grid: {
        top: 40,
        right: 22,
        bottom: showZoom ? 58 : 26,
        left: 10,
        containLabel: true,
      },
      xAxis: {
        type: "time",
        min: minTimestamp - span * 0.04,
        max: maxTimestamp + span * 0.04,
        axisLine: { lineStyle: { color: hexToRgba("#94a3b8", 0.35) } },
        axisTick: { lineStyle: { color: hexToRgba("#94a3b8", 0.4) } },
        axisLabel: {
          color: tokens.text,
          fontSize: 11,
          margin: 10,
          hideOverlap: true,
          formatter: formatDateTick,
        },
        splitLine: { show: false },
      },
      yAxis: {
        type: "category",
        data: types,
        axisLine: { lineStyle: { color: hexToRgba("#94a3b8", 0.35) } },
        axisTick: { show: false },
        axisLabel: {
          color: tokens.text,
          fontSize: 11,
          margin: 10,
          formatter: (value: string) => typeLabel(value),
        },
        splitLine: {
          lineStyle: { color: hexToRgba("#94a3b8", tokens.isDark ? 0.12 : 0.18), type: "dashed" },
        },
      },
      dataZoom: showZoom
        ? [
            { type: "inside", xAxisIndex: 0, start: 0, end: 100 },
            {
              type: "slider",
              xAxisIndex: 0,
              height: 18,
              bottom: 8,
              start: 0,
              end: 100,
              borderColor: hexToRgba("#94a3b8", 0.25),
              fillerColor: hexToRgba("#3b82f6", 0.18),
              handleStyle: { color: "#3b82f6", borderColor: tokens.bg },
              moveHandleSize: 4,
              textStyle: { color: tokens.text, fontSize: 10 },
              dataBackground: {
                lineStyle: { color: hexToRgba("#3b82f6", 0.45) },
                areaStyle: { color: hexToRgba("#3b82f6", 0.12) },
              },
              selectedDataBackground: {
                lineStyle: { color: "#3b82f6" },
                areaStyle: { color: hexToRgba("#3b82f6", 0.2) },
              },
            },
          ]
        : undefined,
      series,
    };

    instance.setOption(option, true);
  }

  onMount(() => {
    instance = echarts.init(chartEl, undefined, { renderer: "canvas" });
    instance.on("legendselectchanged", handleLegendSelect);
    renderChart();
    resizeObserver = new ResizeObserver(() => {
      instance?.resize();
    });
    resizeObserver.observe(chartEl);

    themeObserver = new MutationObserver(() => {
      themeVersion += 1;
    });
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-theme", "style"] });

    mediaQuery = window.matchMedia?.("(prefers-color-scheme: dark)") ?? null;
    mediaQuery?.addEventListener?.("change", onMediaChange);
  });

  onDestroy(() => {
    resizeObserver?.disconnect();
    themeObserver?.disconnect();
    mediaQuery?.removeEventListener?.("change", onMediaChange);
    instance?.dispose();
    instance = null;
  });

  $: if (instance) {
    void data;
    void today;
    void themeVersion;
    renderChart();
  }
</script>

<section class="scatter-card">
  <div
    class="echarts-host scatter-chart"
    class:empty={!data.length}
    bind:this={chartEl}
    role="img"
    aria-label="Events scatterplot"
  ></div>
  {#if !data.length}
    <p class="chart-empty">No events.</p>
  {/if}
</section>

<style>
  .scatter-card {
    position: relative;
    margin-bottom: 1rem;
    padding: 0.85rem 1rem 0.65rem;
    background: var(--background-darker);
    border: 1px solid var(--border);
    border-radius: 10px;
    box-shadow: 0 2px 10px rgb(0 0 0 / 0.06);
  }
  .echarts-host {
    width: 100%;
    height: 300px;
  }
  .echarts-host.empty {
    display: none;
  }
  .chart-empty {
    margin: 0;
    padding: 0.35rem 0;
    color: var(--text-color-lightest);
  }
</style>
