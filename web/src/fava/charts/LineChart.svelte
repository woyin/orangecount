<script lang="ts">
  // Mirrors Fava's commodities LineChart semantics (time-scaled single price
  // series, padded value extent, pointer tooltip) on top of an on-demand
  // Apache ECharts build with a ModernChart-style financial card.
  import * as echarts from "echarts/core";
  import { LineChart } from "echarts/charts";
  import {
    GridComponent,
    TooltipComponent,
    DataZoomComponent,
    MarkPointComponent,
    MarkLineComponent,
    ToolboxComponent,
  } from "echarts/components";
  import { CanvasRenderer } from "echarts/renderers";
  import { onMount, onDestroy } from "svelte";

  echarts.use([
    LineChart,
    GridComponent,
    TooltipComponent,
    DataZoomComponent,
    MarkPointComponent,
    MarkLineComponent,
    ToolboxComponent,
    CanvasRenderer,
  ]);

  export let points: { date: string; display: string; value: number }[] = [];
  export let formatTip: (point: { date: string; display: string; value: number }) => string = (point) => `${point.date}: ${point.display}`;
  /** "line" draws a stroked line; "area" fills beneath it to the zero baseline. */
  export let mode: "line" | "area" = "line";

  const ACCENT = "#3b82f6";
  const POSITIVE = "#10b981";
  const NEGATIVE = "#ef4444";

  $: data = points
    .filter((point) => Number.isFinite(point.value) && point.date)
    .map((point) => ({ ...point, timestamp: Date.parse(point.date) }))
    .filter((point) => Number.isFinite(point.timestamp))
    .sort((left, right) => left.timestamp - right.timestamp);

  $: compactFmt = new Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 2 });
  $: deltaFmt = new Intl.NumberFormat("en", { maximumFractionDigits: 6 });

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

  function renderChart() {
    if (!instance) return;
    if (!data.length) {
      instance.clear();
      return;
    }

    const tokens = readThemeTokens();
    const first = data[0];
    const last = data[data.length - 1];
    const spanDays = Math.max(0, (last.timestamp - first.timestamp) / 86400000);
    const pad2 = (value: number) => String(value).padStart(2, "0");
    const formatDateTick = (raw: number | string): string => {
      const timestamp = typeof raw === "number" ? raw : Date.parse(raw);
      if (!Number.isFinite(timestamp)) return String(raw);
      const date = new Date(timestamp);
      if (spanDays > 366) return String(date.getUTCFullYear());
      if (spanDays > 45) return `${date.getUTCFullYear()}-${pad2(date.getUTCMonth() + 1)}`;
      return `${pad2(date.getUTCMonth() + 1)}-${pad2(date.getUTCDate())}`;
    };

    const minPoint = data.reduce((best, point) => (point.value < best.value ? point : best), data[0]);
    const maxPoint = data.reduce((best, point) => (point.value > best.value ? point : best), data[0]);
    const average = data.reduce((sum, point) => sum + point.value, 0) / data.length;
    const hasExtrema = data.length >= 2 && minPoint.value !== maxPoint.value;
    const showZoom = data.length > 1;

    const markPointData: Record<string, unknown>[] = [];
    if (hasExtrema) {
      markPointData.push({
        name: "Hi",
        coord: [maxPoint.timestamp, maxPoint.value],
        value: maxPoint.value,
        itemStyle: { color: POSITIVE, borderColor: tokens.bg, borderWidth: 2, shadowBlur: 8, shadowColor: hexToRgba(POSITIVE, 0.55) },
        label: { position: "top", formatter: `Hi ${compactFmt.format(maxPoint.value)}` },
      });
      markPointData.push({
        name: "Lo",
        coord: [minPoint.timestamp, minPoint.value],
        value: minPoint.value,
        itemStyle: { color: NEGATIVE, borderColor: tokens.bg, borderWidth: 2, shadowBlur: 8, shadowColor: hexToRgba(NEGATIVE, 0.55) },
        label: { position: "bottom", formatter: `Lo ${compactFmt.format(minPoint.value)}` },
      });
    }

    const areaTop = mode === "area" ? (tokens.isDark ? 0.36 : 0.26) : (tokens.isDark ? 0.22 : 0.14);

    const option: echarts.EChartsCoreOption = {
      animationDuration: 420,
      animationEasing: "cubicOut",
      backgroundColor: "transparent",
      grid: {
        top: 34,
        right: 24,
        bottom: showZoom ? 58 : 30,
        left: 60,
        containLabel: false,
      },
      toolbox: {
        right: 10,
        top: 2,
        itemSize: 14,
        iconStyle: { borderColor: tokens.text },
        emphasis: { iconStyle: { borderColor: tokens.textStrong } },
        feature: {
          saveAsImage: {
            title: "PNG",
            pixelRatio: 2,
            backgroundColor: tokens.bg,
            name: "price-chart",
          },
          restore: { title: "Reset" },
        },
      },
      tooltip: {
        trigger: "axis",
        confine: true,
        triggerOn: "mousemove|click",
        backgroundColor: tokens.isDark ? "rgba(15, 23, 42, 0.92)" : "rgba(255, 255, 255, 0.96)",
        borderColor: tokens.isDark ? "rgba(148, 163, 184, 0.25)" : "rgba(148, 163, 184, 0.35)",
        borderWidth: 1,
        padding: [10, 12],
        textStyle: { color: tokens.textStrong, fontSize: 12 },
        extraCssText:
          "backdrop-filter: blur(10px); -webkit-backdrop-filter: blur(10px); border-radius: 10px; box-shadow: 0 8px 28px rgba(0, 0, 0, 0.22);",
        axisPointer: {
          type: "line",
          lineStyle: { color: hexToRgba(ACCENT, 0.55), type: "dashed", width: 1 },
        },
        formatter: (params: unknown) => {
          const items = Array.isArray(params) ? params : [params];
          const firstItem = items[0] as { dataIndex?: number } | undefined;
          const idx = firstItem && typeof firstItem.dataIndex === "number" ? firstItem.dataIndex : -1;
          if (idx < 0 || idx >= data.length) return "";
          const point = data[idx];
          if (!point) return "";
          const tipHtml = escapeHtml(formatTip(point)).replace(/\n/g, "<br/>");
          const prev = idx > 0 ? data[idx - 1] : undefined;
          let deltaHtml = "";
          if (prev && Number.isFinite(prev.value)) {
            const diff = point.value - prev.value;
            const sign = diff > 0 ? "+" : "";
            const diffColor = diff > 0 ? POSITIVE : diff < 0 ? NEGATIVE : tokens.text;
            const pct =
              Math.abs(prev.value) > 1e-12
                ? ` (${sign}${((diff / Math.abs(prev.value)) * 100).toFixed(2)}%)`
                : "";
            deltaHtml = `<span style="color:${diffColor};font-size:11px;font-weight:600;margin-left:8px;white-space:nowrap">${sign}${deltaFmt.format(diff)}${pct}</span>`;
          }
          return `<div style="min-width:170px;max-width:290px;font-variant-numeric:tabular-nums">
            <div style="display:flex;align-items:center;gap:6px;margin-bottom:5px">
              <span style="display:inline-block;width:8px;height:8px;border-radius:50%;background:${ACCENT};box-shadow:0 0 8px ${hexToRgba(ACCENT, 0.8)}"></span>
              <span style="font-weight:600;color:${tokens.textStrong}">${escapeHtml(point.date)}</span>
              ${deltaHtml}
            </div>
            <div style="line-height:1.45;color:${tokens.textStrong};word-break:break-word">${tipHtml}</div>
          </div>`;
        },
      },
      xAxis: {
        type: "time",
        boundaryGap: false,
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
        type: "value",
        scale: mode !== "area",
        min: mode === "area" ? (value: { min: number; max: number }) => Math.min(value.min, 0) : undefined,
        max: mode === "area" ? (value: { min: number; max: number }) => Math.max(value.max, 0) : undefined,
        axisLabel: {
          color: tokens.text,
          fontSize: 11,
          formatter: (val: number) => compactFmt.format(Math.abs(val) < 1e-9 ? 0 : val),
        },
        splitLine: {
          lineStyle: { color: hexToRgba("#94a3b8", tokens.isDark ? 0.14 : 0.2), type: "dashed" },
        },
      },
      dataZoom: showZoom
        ? [
            { type: "inside", start: 0, end: 100 },
            {
              type: "slider",
              height: 18,
              bottom: 8,
              start: 0,
              end: 100,
              borderColor: hexToRgba("#94a3b8", 0.25),
              fillerColor: hexToRgba(ACCENT, 0.18),
              handleStyle: { color: ACCENT, borderColor: tokens.bg },
              moveHandleSize: 4,
              textStyle: { color: tokens.text, fontSize: 10 },
              dataBackground: {
                lineStyle: { color: hexToRgba(ACCENT, 0.45) },
                areaStyle: { color: hexToRgba(ACCENT, 0.12) },
              },
              selectedDataBackground: {
                lineStyle: { color: ACCENT },
                areaStyle: { color: hexToRgba(ACCENT, 0.2) },
              },
            },
          ]
        : undefined,
      series: [
        {
          name: "Price",
          type: "line",
          smooth: 0.3,
          showSymbol: data.length <= 80,
          symbol: "circle",
          symbolSize: data.length <= 24 ? 7 : data.length <= 60 ? 5 : 4,
          sampling: data.length > 500 ? "lttb" : undefined,
          data: data.map((point) => [point.timestamp, point.value]),
          emphasis: { focus: "series", scale: 1.6 },
          lineStyle: {
            width: 2.6,
            color: ACCENT,
            shadowColor: hexToRgba(ACCENT, tokens.isDark ? 0.42 : 0.28),
            shadowBlur: 10,
            shadowOffsetY: 3,
          },
          itemStyle: {
            color: ACCENT,
            borderColor: tokens.bg,
            borderWidth: 1.8,
          },
          areaStyle: {
            color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
              { offset: 0, color: hexToRgba(ACCENT, areaTop) },
              { offset: 1, color: hexToRgba(ACCENT, 0.01) },
            ]),
          },
          markPoint: hasExtrema
            ? {
                symbol: "circle",
                symbolSize: 9,
                silent: true,
                label: {
                  show: true,
                  color: tokens.textStrong,
                  fontSize: 10,
                  fontWeight: 600,
                  distance: 6,
                  backgroundColor: tokens.isDark ? "rgba(15, 23, 42, 0.78)" : "rgba(255, 255, 255, 0.88)",
                  padding: [2, 5],
                  borderRadius: 4,
                },
                data: markPointData,
              }
            : undefined,
          markLine:
            data.length >= 2
              ? {
                  symbol: "none",
                  silent: true,
                  lineStyle: { type: "dashed", color: hexToRgba(ACCENT, 0.45), width: 1 },
                  label: {
                    position: "insideEndTop",
                    color: tokens.text,
                    fontSize: 10,
                    formatter: `Avg ${compactFmt.format(average)}`,
                  },
                  data: [{ yAxis: average, name: "Avg" }],
                }
              : undefined,
        },
      ],
    };

    instance.setOption(option, true);
  }

  onMount(() => {
    instance = echarts.init(chartEl, undefined, { renderer: "canvas" });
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
    void mode;
    void formatTip;
    void themeVersion;
    renderChart();
  }
</script>

<section class="line-card">
  <div
    class="echarts-host line-chart"
    class:empty={!data.length}
    bind:this={chartEl}
    role="img"
    aria-label="Price line chart"
  ></div>
  {#if !data.length}
    <p class="chart-empty">No prices.</p>
  {/if}
</section>

<style>
  .line-card {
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
