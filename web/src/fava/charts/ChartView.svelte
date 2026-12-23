<script lang="ts">
  import { onMount } from "svelte";
  import ReportChart from "./ReportChart.svelte";
  import ModernChart from "./ModernChart.svelte";
  import { translate } from "../../translations";
  import type { ReportChart as ReportChartData } from "../reports/types";

  // ChartView is the chart-rendering seam. The Apache ECharts modern layer is
  // the default for time-series and hierarchy charts; the parity ReportChart
  // remains available whenever the user explicitly opts into the classic layer
  // via ?chart_layer=classic or localStorage("orangecount-chart-layer") = "classic".

  export let chart: ReportChartData;
  export let locale = "en";
  export let hiddenCurrencies: string[] = [];

  const STORAGE_KEY = "orangecount-chart-layer";
  let search = typeof window !== "undefined" ? window.location.search : "";
  let storedPref: "modern" | "classic" | null = null;

  function readStoredPref(): "modern" | "classic" | null {
    try {
      const value = localStorage.getItem(STORAGE_KEY);
      if (value === "modern" || value === "classic") return value;
    } catch { /* storage optional */ }
    return null;
  }

  function setLayer(layer: "modern" | "classic") {
    storedPref = layer;
    try { localStorage.setItem(STORAGE_KEY, layer); } catch { /* storage optional */ }
    if (typeof window !== "undefined") {
      const url = new URL(window.location.href);
      if (layer === "modern") url.searchParams.set("chart_layer", "modern");
      else url.searchParams.delete("chart_layer");
      window.history.replaceState(window.history.state, "", url.toString());
      search = url.search;
    }
  }

  onMount(() => {
    storedPref = readStoredPref();
    const syncSearch = () => {
      search = window.location.search;
    };
    window.addEventListener("popstate", syncSearch);
    return () => {
      window.removeEventListener("popstate", syncSearch);
    };
  });

  $: if (chart && typeof window !== "undefined") {
    search = window.location.search;
  }

  $: isTimeSeries = chart.kind === "bar" || chart.kind === "stacked-bar" || chart.kind === "line";
  $: isHierarchy = chart.kind === "hierarchy";
  $: urlLayer = new URLSearchParams(search).get("chart_layer");
  $: modernLayer = !(urlLayer === "classic" || (urlLayer !== "modern" && storedPref === "classic"));
  $: usesModern = (isTimeSeries || isHierarchy) && modernLayer;
  $: displayedChart = chart.measure === "average-cost"
    ? { ...chart, title: translate(locale, "averageCostEvolution"), unit: translate(locale, "costPerUnit") }
    : chart;
</script>

{#if usesModern}
  <ModernChart chart={displayedChart} {locale} {hiddenCurrencies} onSwitchClassic={() => setLayer("classic")} />
{:else}
  <div class="chart-view-host">
    {#if isTimeSeries || isHierarchy}
      <div class="chart-layer-pill">
        <button type="button" class="layer-btn" on:click={() => setLayer("modern")} title="Switch to ECharts interactive view">
          ✨ ECharts
        </button>
      </div>
    {/if}
    <ReportChart chart={displayedChart} {locale} {hiddenCurrencies} />
  </div>
{/if}

<style>
  .chart-view-host { position: relative; }
  .chart-layer-pill { display: flex; justify-content: flex-end; margin-bottom: 0.25rem; }
  .layer-btn {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    padding: 0.2rem 0.55rem;
    font-size: 0.78rem;
    font-weight: 500;
    border-radius: 999px;
    border: 1px solid var(--border);
    background: var(--background-darker);
    color: var(--text-color);
    cursor: pointer;
    transition: border-color 140ms ease, background 140ms ease;
  }
  .layer-btn:hover { border-color: var(--link-color, #2563eb); }
</style>
