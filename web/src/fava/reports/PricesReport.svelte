<!-- OrangeCount original component. Local price status and reviewed price workflow. -->
<script lang="ts">
  import { onMount } from "svelte";

  export let locale = "en";

  $: isZh = locale === "zh-CN";

  function L(zh: string, en: string): string {
    return locale === "zh-CN" ? zh : en;
  }

  interface CommodityStatus {
    commodity: string;
    quote_currency?: string;
    source?: string;
    last_price?: string;
    last_date?: string;
    age_days?: number;
    status: string;
  }

  interface PriceStatusResponse {
    snapshot_id?: string;
    date?: string;
    default_quote?: string;
    max_age_days?: number;
    has_config?: boolean;
    items?: CommodityStatus[];
  }

  interface Quote {
    source?: string;
    base?: string;
    quote?: string;
    date?: string;
    rate?: string;
  }

  interface FetchResponse {
    quote?: Quote;
  }

  interface PreviewResponse {
    valid?: boolean;
    preview_id?: string;
    token?: string;
    snapshot_id?: string;
    target?: string;
    quote?: Quote;
    directive?: string;
  }

  interface CommitResponse {
    published?: boolean;
    snapshot_id?: string;
    target?: string;
    directive?: string;
  }

  interface StagedPreview {
    preview_id: string;
    snapshot_id: string;
    directive: string;
  }

  interface BatchPreviewResponse {
    valid?: boolean;
    preview_id?: string;
    token?: string;
    snapshot_id?: string;
    target?: string;
    count?: number;
    directive?: string;
    skipped?: unknown;
    failed?: unknown;
  }

  interface BatchCommitResponse {
    published?: boolean;
    snapshot_id?: string;
    target?: string;
    backup_path?: string;
    backup?: string;
    directive?: string;
  }

  interface StagedBatchPreview {
    preview_id: string;
    snapshot_id: string;
    target: string;
    count: number;
    directive: string;
    skipped: string;
    failed: string;
  }

  let date = "";
  let status: PriceStatusResponse | null = null;
  let loading = false;
  let error = "";

  let source = "fixed";
  let base = "";
  let quote = "";
  let rate = "";
  let symbol = "";
  let product = "";
  let csv = "";
  let manualQuotes = "";
  let target = "";

  let actionError = "";
  let actionMessage = "";
  let busy = "";
  let stagedPreview: StagedPreview | null = null;

  let batchDate = "";
  let batchError = "";
  let batchMessage = "";
  let batchBusy = "";
  let batchPreview: StagedBatchPreview | null = null;
  let dark = false;

  function today(): string {
    return new Date().toISOString().slice(0, 10);
  }

  function detectDark(): boolean {
    const explicit = document.documentElement.dataset.theme;
    if (explicit === "dark") return true;
    if (explicit === "light") return false;
    return Boolean(window.matchMedia?.("(prefers-color-scheme: dark)").matches);
  }

  function statusClass(value: string): string {
    const key = value.trim().toLowerCase();
    if (key === "fresh" || key === "ok" || key === "current") return "status-pill status-fresh";
    if (key === "stale" || key === "old" || key === "aging") return "status-pill status-stale";
    if (key === "missing" || key === "absent" || key === "none") return "status-pill status-missing";
    return "status-pill status-unknown";
  }

  function statusLabel(value: string): string {
    const key = value.trim().toLowerCase();
    if (!isZh) return value;
    if (key === "fresh" || key === "ok" || key === "current") return "新鲜";
    if (key === "stale" || key === "old" || key === "aging") return "过期";
    if (key === "missing" || key === "absent" || key === "none") return "缺失";
    return value;
  }

  async function readPayload<T>(response: Response): Promise<T> {
    const raw = await response.text();
    let payload: unknown = {};
    if (raw.trim() !== "") {
      try {
        payload = JSON.parse(raw);
      } catch {
        if (!response.ok) throw new Error(L(`请求失败（${response.status}）`, `Request failed (${response.status})`));
        throw new Error(L("应为 JSON 响应", "Expected a JSON response"));
      }
    }
    if (!response.ok) {
      const message = payload && typeof payload === "object" && "error" in payload && typeof (payload as { error?: unknown }).error === "string"
        ? (payload as { error: string }).error
        : L(`请求失败（${response.status}${response.statusText ? " " + response.statusText : ""}）`, `Request failed (${response.status}${response.statusText ? " " + response.statusText : ""})`);
      throw new Error(message);
    }
    return payload as T;
  }

  async function loadStatus(): Promise<void> {
    loading = true;
    error = "";
    try {
      const trimmed = date.trim();
      const init: RequestInit = { headers: { Accept: "application/json" } };
      const response = trimmed
        ? await fetch(`/api/v1/prices/status?date=${encodeURIComponent(trimmed)}`, init)
        : await fetch("/api/v1/prices/status", init);
      const payload = await readPayload<PriceStatusResponse>(response);
      if (!Array.isArray(payload.items)) throw new Error(L("价格状态响应无效", "Invalid price status response"));
      status = payload;
    } catch (e) {
      error = e instanceof Error ? e.message : L("无法加载价格状态", "Price status could not load");
    } finally {
      loading = false;
    }
  }

  function buildSpec(): Record<string, unknown> {
    const spec: Record<string, unknown> = {
      source: source.trim(),
      base: base.trim(),
      quote: quote.trim(),
      date: date.trim() || today(),
    };
    if (source === "fixed") spec.rate = rate.trim();
    if (source === "csv") spec.csv = csv;
    if (source === "yahoo") spec.symbol = symbol.trim();
    if (source === "sge") spec.product = product.trim();
    if (source === "manual") {
      const raw = manualQuotes.trim();
      if (raw === "") {
        spec.quotes = [];
      } else {
        let parsed: unknown;
        try {
          parsed = JSON.parse(raw);
        } catch {
          throw new Error(L("手动报价必须是 JSON 数组", "Manual quotes must be a JSON array"));
        }
        if (!Array.isArray(parsed)) throw new Error(L("手动报价必须是 JSON 数组", "Manual quotes must be a JSON array"));
        spec.quotes = parsed;
      }
    }
    return spec;
  }

  async function fetchPrice(): Promise<void> {
    if (busy) return;
    busy = "fetch";
    actionError = "";
    actionMessage = "";
    try {
      const response = await fetch("/api/v1/prices/fetch", {
        method: "POST",
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify(buildSpec()),
      });
      const payload = await readPayload<FetchResponse>(response);
      const fetched = payload.quote;
      actionMessage = fetched && fetched.rate
        ? L(`已获取 1 ${fetched.base ?? base} = ${fetched.rate} ${fetched.quote ?? quote}`, `Fetched 1 ${fetched.base ?? base} = ${fetched.rate} ${fetched.quote ?? quote}`)
        : L("价格已获取", "Price fetched");
      await loadStatus();
    } catch (e) {
      actionError = e instanceof Error ? e.message : L("价格获取失败", "Price fetch failed");
    } finally {
      busy = "";
    }
  }

  async function previewPrice(): Promise<void> {
    if (busy) return;
    busy = "preview";
    actionError = "";
    actionMessage = "";
    try {
      const payload = buildSpec();
      if (target.trim() !== "") payload.target = target.trim();
      if (status?.snapshot_id) payload.expected_snapshot_id = status.snapshot_id;
      const response = await fetch("/api/v1/prices/preview", {
        method: "POST",
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const result = await readPayload<PreviewResponse>(response);
      const previewID = result.preview_id || result.token || "";
      const snapshotID = result.snapshot_id || status?.snapshot_id || "";
      if (!previewID || !snapshotID) throw new Error(L("预览响应缺少 preview_id 或 snapshot_id", "Preview response is missing preview_id or snapshot_id"));
      stagedPreview = {
        preview_id: previewID,
        snapshot_id: snapshotID,
        directive: result.directive || "",
      };
      actionMessage = L("预览已就绪，请在提交前检查指令。", "Preview ready. Review the directive before committing.");
      await loadStatus();
    } catch (e) {
      actionError = e instanceof Error ? e.message : L("价格预览失败", "Price preview failed");
    } finally {
      busy = "";
    }
  }

  async function commitPrice(): Promise<void> {
    if (busy) return;
    if (!stagedPreview) {
      actionError = L("请先预览价格再提交", "Preview a price before committing");
      return;
    }
    busy = "commit";
    actionError = "";
    actionMessage = "";
    try {
      const response = await fetch("/api/v1/prices/commit", {
        method: "POST",
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify({
          preview_id: stagedPreview.preview_id,
          snapshot_id: stagedPreview.snapshot_id,
        }),
      });
      const result = await readPayload<CommitResponse>(response);
      if (!result.published) throw new Error(L("无法提交价格", "Price could not be committed"));
      stagedPreview = null;
      actionMessage = L("价格已提交", "Price committed");
      await loadStatus();
    } catch (e) {
      actionError = e instanceof Error ? e.message : L("价格提交失败", "Price commit failed");
    } finally {
      busy = "";
    }
  }

  function summarizeEntries(value: unknown): string {
    if (value === null || value === undefined) return "";
    if (typeof value === "number") return String(value);
    if (typeof value === "string") return value;
    if (Array.isArray(value)) {
      return value
        .map((entry) => {
          if (typeof entry === "string") return entry;
          if (entry && typeof entry === "object") {
            const record = entry as Record<string, unknown>;
            const label = record.commodity ?? record.quote ?? record.base ?? record.key ?? record.id ?? "";
            const reason = record.reason ?? record.message ?? record.error ?? record.status ?? "";
            const text = [label, reason].filter((part) => String(part) !== "").join(": ");
            return text !== "" ? text : JSON.stringify(entry);
          }
          return String(entry);
        })
        .join("; ");
    }
    if (typeof value === "object") {
      return Object.entries(value as Record<string, unknown>)
        .map(([key, entry]) => {
          const text = summarizeEntries(entry);
          return text !== "" ? key + ": " + text : key;
        })
        .join("; ");
    }
    return String(value);
  }

  function batchCount(payload: BatchPreviewResponse): number {
    if (typeof payload.count === "number" && Number.isFinite(payload.count)) return payload.count;
    return 0;
  }

  async function previewBatchUpdate(): Promise<void> {
    if (batchBusy) return;
    batchBusy = "preview";
    batchError = "";
    batchMessage = "";
    try {
      const response = await fetch("/api/v1/prices/batch-preview", {
        method: "POST",
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify({ date: batchDate.trim() || date.trim() || today() }),
      });
      const result = await readPayload<BatchPreviewResponse>(response);
      const previewID = result.preview_id || result.token || "";
      const snapshotID = result.snapshot_id || status?.snapshot_id || "";
      if (!previewID || !snapshotID) throw new Error(L("批量预览响应缺少 preview_id 或 snapshot_id", "Batch preview response is missing preview_id or snapshot_id"));
      batchPreview = {
        preview_id: previewID,
        snapshot_id: snapshotID,
        target: result.target || "",
        count: batchCount(result),
        directive: result.directive || "",
        skipped: summarizeEntries(result.skipped),
        failed: summarizeEntries(result.failed),
      };
      batchMessage = L("批量预览已就绪，请在提交前检查指令。", "Batch preview ready. Review the directive before committing.");
    } catch (e) {
      batchError = e instanceof Error ? e.message : L("批量预览失败", "Batch preview failed");
    } finally {
      batchBusy = "";
    }
  }

  async function commitBatchUpdate(): Promise<void> {
    if (batchBusy) return;
    if (!batchPreview) {
      batchError = L("请先预览批量更新再提交", "Preview a batch update before committing");
      return;
    }
    batchBusy = "commit";
    batchError = "";
    batchMessage = "";
    try {
      const response = await fetch("/api/v1/prices/batch-commit", {
        method: "POST",
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify({
          preview_id: batchPreview.preview_id,
          snapshot_id: batchPreview.snapshot_id,
        }),
      });
      const result = await readPayload<BatchCommitResponse>(response);
      if (result.published === false) throw new Error(L("无法提交批量更新", "Batch update could not be committed"));
      const backupPath = result.backup_path || result.backup || "";
      batchPreview = null;
      batchMessage = backupPath
        ? L(`批量更新已提交。备份：${backupPath}`, `Batch update committed. Backup: ${backupPath}`)
        : L("批量更新已提交", "Batch update committed");
      await loadStatus();
    } catch (e) {
      batchError = e instanceof Error ? e.message : L("批量提交失败", "Batch commit failed");
    } finally {
      batchBusy = "";
    }
  }

  onMount(() => {
    dark = detectDark();
    const media = window.matchMedia?.("(prefers-color-scheme: dark)") ?? null;
    const onMedia = () => {
      dark = detectDark();
    };
    media?.addEventListener("change", onMedia);
    const observer = new MutationObserver(() => {
      dark = detectDark();
    });
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class", "data-theme", "style"],
    });
    void loadStatus();
    return () => {
      media?.removeEventListener("change", onMedia);
      observer.disconnect();
    };
  });
</script>

<section class="prices-report" class:dark>
  <div class="headerline">
    <h2>{isZh ? "价格" : "Prices"}</h2>
    <label>
      {isZh ? "日期" : "Date"}
      <input type="date" bind:value={date} onchange={loadStatus} />
    </label>
    <button type="button" onclick={loadStatus} disabled={loading}>{isZh ? "刷新" : "Refresh"}</button>
  </div>

  {#if error}
    <section class="state-panel error-panel" role="alert">{error}</section>
  {:else if loading && !status}
    <section class="state-panel" role="status" aria-live="polite">{isZh ? "加载中…" : "Loading…"}</section>
  {:else}
    {#if status}
      <p class="muted">
        {isZh ? "截至" : "As of"} {status.date || date || today()}{#if status.default_quote} · {isZh ? "报价" : "Quote"} {status.default_quote}{/if}{#if status.snapshot_id} · {isZh ? "快照" : "Snapshot"} {status.snapshot_id}{/if}
      </p>
    {/if}
    <div class="table-scroll">
      <table class="report-table prices-status-table">
        <thead>
          <tr>
            <th scope="col">{isZh ? "商品" : "Commodity"}</th>
            <th scope="col">{isZh ? "报价" : "Quote"}</th>
            <th scope="col">{isZh ? "来源" : "Source"}</th>
            <th scope="col" class="num">{isZh ? "最新价格" : "Last Price"}</th>
            <th scope="col">{isZh ? "最新日期" : "Last Date"}</th>
            <th scope="col" class="num">{isZh ? "天数" : "Age"}</th>
            <th scope="col">{isZh ? "状态" : "Status"}</th>
          </tr>
        </thead>
        <tbody>
          {#each status?.items ?? [] as item (item.commodity + ":" + (item.quote_currency ?? ""))}
            <tr>
              <td>{item.commodity}</td>
              <td>{item.quote_currency ?? ""}</td>
              <td>{item.source ?? ""}</td>
              <td class="num">{item.last_price ?? ""}</td>
              <td>{item.last_date ?? ""}</td>
              <td class="num">{item.age_days ?? ""}</td>
              <td><span class={statusClass(item.status)}>{statusLabel(item.status)}</span></td>
            </tr>
          {:else}
            <tr><td colspan="7">{isZh ? "暂无价格状态记录。" : "No price status rows."}</td></tr>
          {/each}
        </tbody>
      </table>
    </div>

    <h3>{isZh ? "获取 / 预览 / 提交" : "Fetch / Preview / Commit"}</h3>
    <div class="state-panel price-form">
      <div class="form-row">
        <label>
          {isZh ? "来源" : "Source"}
          <select bind:value={source}>
            <option value="manual">manual</option>
            <option value="fixed">fixed</option>
            <option value="csv">csv</option>
            <option value="ecb">ecb</option>
            <option value="eastmoney">eastmoney</option>
            <option value="sge">sge</option>
            <option value="tencent">tencent</option>
            <option value="yahoo">yahoo</option>
          </select>
        </label>
        <label>{isZh ? "基础货币" : "Base"} <input type="text" bind:value={base} placeholder="EUR" /></label>
        <label>{isZh ? "报价货币" : "Quote"} <input type="text" bind:value={quote} placeholder="USD" /></label>
        <label>{isZh ? "目标文件" : "Target"} <input type="text" bind:value={target} placeholder="main.bean" /></label>
      </div>

      {#if source === "fixed"}
        <div class="form-row">
          <label>{isZh ? "汇率" : "Rate"} <input type="text" inputmode="decimal" bind:value={rate} placeholder="1.10" /></label>
        </div>
      {:else if source === "csv"}
        <div class="form-row">
          <label class="wide">
            {isZh ? "CSV 数据" : "CSV"}
            <textarea rows="3" bind:value={csv} placeholder="date,base,quote,rate"></textarea>
          </label>
        </div>
      {:else if source === "manual"}
        <div class="form-row">
          <label class="wide">
            {isZh ? "报价（JSON）" : "Quotes (JSON)"}
            <textarea rows="3" bind:value={manualQuotes} placeholder={isZh ? "报价 JSON 数组" : "JSON array of quotes"}></textarea>
          </label>
        </div>
      {:else if source === "yahoo"}
        <div class="form-row">
          <label>{isZh ? "代码" : "Symbol"} <input type="text" bind:value={symbol} /></label>
        </div>
      {:else if source === "sge"}
        <div class="form-row">
          <label>{isZh ? "产品" : "Product"} <input type="text" bind:value={product} /></label>
        </div>
      {/if}

      <div class="form-actions">
        <button type="button" onclick={fetchPrice} disabled={busy !== ""}>{isZh ? "获取" : "Fetch"}</button>
        <button type="button" onclick={previewPrice} disabled={busy !== ""}>{isZh ? "预览" : "Preview"}</button>
        <button type="button" onclick={commitPrice} disabled={busy !== "" || !stagedPreview}>{isZh ? "提交" : "Commit"}</button>
      </div>

      {#if actionError}<p class="error-panel" role="alert">{actionError}</p>{/if}
      {#if actionMessage}<p class="muted" role="status">{actionMessage}</p>{/if}
      {#if stagedPreview}
        <div class="preview-panel">
          <p><strong>{isZh ? "预览" : "Preview"}</strong> {stagedPreview.preview_id}</p>
          {#if stagedPreview.directive}<pre>{stagedPreview.directive}</pre>{/if}
        </div>
      {/if}
    </div>

    <h3>{isZh ? "批量更新（预览 -&gt; 提交）" : "Batch Update (Preview -&gt; Commit)"}</h3>
    <div class="state-panel price-form">
      <div class="form-row">
        <label>
          {isZh ? "批量日期" : "Batch date"}
          <input type="date" bind:value={batchDate} />
        </label>
      </div>

      <div class="form-actions">
        <button type="button" onclick={previewBatchUpdate} disabled={batchBusy !== ""}>{isZh ? "预览批量更新" : "Preview Batch Update"}</button>
        <button
          type="button"
          onclick={commitBatchUpdate}
          disabled={batchBusy !== "" || !batchPreview || batchPreview.count <= 0}
        >{isZh ? "提交批量更新" : "Commit Batch Update"}</button>
      </div>

      {#if batchError}<p class="error-panel" role="alert">{batchError}</p>{/if}
      {#if batchMessage}<p class="muted" role="status">{batchMessage}</p>{/if}
      {#if batchPreview}
        <div class="preview-panel">
          <p>
            <strong>{isZh ? "批量预览" : "Batch preview"}</strong> {batchPreview.preview_id}
            {#if batchPreview.target} · {isZh ? "目标" : "Target"} {batchPreview.target}{/if}
            · {isZh ? "数量" : "Count"} {batchPreview.count}
          </p>
          {#if batchPreview.directive}<pre>{batchPreview.directive}</pre>{/if}
          {#if batchPreview.skipped}
            <p class="muted">{isZh ? "已跳过" : "Skipped"}：{batchPreview.skipped}</p>
          {/if}
          {#if batchPreview.failed}
            <p class="muted">{isZh ? "失败" : "Failed"}：{batchPreview.failed}</p>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</section>

<style>
  .muted {
    color: var(--text-color-lightest);
  }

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

  .form-row {
    display: flex;
    flex-wrap: wrap;
    gap: 0.75rem;
    margin-bottom: 0.75rem;
  }

  .form-row label {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
  }

  .form-row label.wide {
    flex: 1 1 100%;
  }

  .form-row textarea {
    width: 100%;
    box-sizing: border-box;
  }

  .form-actions {
    display: flex;
    gap: 0.5rem;
    margin-top: 0.5rem;
  }

  .preview-panel {
    margin-top: 0.75rem;
  }

  .preview-panel pre {
    overflow-x: auto;
    padding: 0.5rem;
    border: 1px solid var(--border);
  }

  .status-pill {
    display: inline-block;
    padding: 0.1rem 0.5rem;
    border-radius: 999px;
    font-size: 0.85em;
    font-weight: 600;
    line-height: 1.4;
    white-space: nowrap;
  }

  .status-pill.status-fresh {
    background: rgba(16, 185, 129, 0.16);
    color: #047857;
  }

  .status-pill.status-stale {
    background: rgba(245, 158, 11, 0.18);
    color: #b45309;
  }

  .status-pill.status-missing {
    background: rgba(239, 68, 68, 0.16);
    color: #b91c1c;
  }

  .status-pill.status-unknown {
    background: rgba(100, 116, 139, 0.16);
    color: #475569;
  }

  .prices-report.dark .status-pill.status-fresh {
    background: rgba(16, 185, 129, 0.24);
    color: #6ee7b7;
  }

  .prices-report.dark .status-pill.status-stale {
    background: rgba(245, 158, 11, 0.26);
    color: #fcd34d;
  }

  .prices-report.dark .status-pill.status-missing {
    background: rgba(239, 68, 68, 0.26);
    color: #fca5a5;
  }

  .prices-report.dark .status-pill.status-unknown {
    background: rgba(148, 163, 184, 0.22);
    color: #e2e8f0;
  }

  .prices-report.dark .table-scroll {
    overflow-x: auto;
  }
</style>
