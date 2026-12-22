<!-- OrangeCount original component. Local price status and reviewed price workflow. -->
<script lang="ts">
  import { onMount } from "svelte";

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

  function today(): string {
    return new Date().toISOString().slice(0, 10);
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
      const message = payload && typeof payload === "object" && "error" in payload && typeof (payload as { error?: unknown }).error === "string"
        ? (payload as { error: string }).error
        : `Request failed (${response.status}${response.statusText ? " " + response.statusText : ""})`;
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
      if (!Array.isArray(payload.items)) throw new Error("Invalid price status response");
      status = payload;
    } catch (e) {
      error = e instanceof Error ? e.message : "Price status could not load";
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
          throw new Error("Manual quotes must be a JSON array");
        }
        if (!Array.isArray(parsed)) throw new Error("Manual quotes must be a JSON array");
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
        ? `Fetched 1 ${fetched.base ?? base} = ${fetched.rate} ${fetched.quote ?? quote}`
        : "Price fetched";
      await loadStatus();
    } catch (e) {
      actionError = e instanceof Error ? e.message : "Price fetch failed";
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
      if (!previewID || !snapshotID) throw new Error("Preview response is missing preview_id or snapshot_id");
      stagedPreview = {
        preview_id: previewID,
        snapshot_id: snapshotID,
        directive: result.directive || "",
      };
      actionMessage = "Preview ready. Review the directive before committing.";
      await loadStatus();
    } catch (e) {
      actionError = e instanceof Error ? e.message : "Price preview failed";
    } finally {
      busy = "";
    }
  }

  async function commitPrice(): Promise<void> {
    if (busy) return;
    if (!stagedPreview) {
      actionError = "Preview a price before committing";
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
      if (!result.published) throw new Error("Price could not be committed");
      stagedPreview = null;
      actionMessage = "Price committed";
      await loadStatus();
    } catch (e) {
      actionError = e instanceof Error ? e.message : "Price commit failed";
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
      if (!previewID || !snapshotID) throw new Error("Batch preview response is missing preview_id or snapshot_id");
      batchPreview = {
        preview_id: previewID,
        snapshot_id: snapshotID,
        target: result.target || "",
        count: batchCount(result),
        directive: result.directive || "",
        skipped: summarizeEntries(result.skipped),
        failed: summarizeEntries(result.failed),
      };
      batchMessage = "Batch preview ready. Review the directive before committing.";
    } catch (e) {
      batchError = e instanceof Error ? e.message : "Batch preview failed";
    } finally {
      batchBusy = "";
    }
  }

  async function commitBatchUpdate(): Promise<void> {
    if (batchBusy) return;
    if (!batchPreview) {
      batchError = "Preview a batch update before committing";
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
      if (result.published === false) throw new Error("Batch update could not be committed");
      const backupPath = result.backup_path || result.backup || "";
      batchPreview = null;
      batchMessage = backupPath ? `Batch update committed. Backup: ${backupPath}` : "Batch update committed";
      await loadStatus();
    } catch (e) {
      batchError = e instanceof Error ? e.message : "Batch commit failed";
    } finally {
      batchBusy = "";
    }
  }

  onMount(() => {
    void loadStatus();
  });
</script>

<section class="prices-report">
  <div class="headerline">
    <h2>Prices</h2>
    <label>
      Date
      <input type="date" bind:value={date} onchange={loadStatus} />
    </label>
    <button type="button" onclick={loadStatus} disabled={loading}>Refresh</button>
  </div>

  {#if error}
    <section class="state-panel error-panel" role="alert">{error}</section>
  {:else if loading && !status}
    <section class="state-panel" role="status" aria-live="polite">Loading…</section>
  {:else}
    {#if status}
      <p class="muted">
        As of {status.date || date || today()}{#if status.default_quote} · Quote {status.default_quote}{/if}{#if status.snapshot_id} · Snapshot {status.snapshot_id}{/if}
      </p>
    {/if}
    <div class="table-scroll">
      <table class="report-table prices-status-table">
        <thead>
          <tr>
            <th scope="col">Commodity</th>
            <th scope="col">Quote</th>
            <th scope="col">Source</th>
            <th scope="col" class="num">Last Price</th>
            <th scope="col">Last Date</th>
            <th scope="col" class="num">Age</th>
            <th scope="col">Status</th>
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
              <td>{item.status}</td>
            </tr>
          {:else}
            <tr><td colspan="7">No price status rows.</td></tr>
          {/each}
        </tbody>
      </table>
    </div>

    <h3>Fetch / Preview / Commit</h3>
    <div class="state-panel price-form">
      <div class="form-row">
        <label>
          Source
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
        <label>Base <input type="text" bind:value={base} placeholder="EUR" /></label>
        <label>Quote <input type="text" bind:value={quote} placeholder="USD" /></label>
        <label>Target <input type="text" bind:value={target} placeholder="main.bean" /></label>
      </div>

      {#if source === "fixed"}
        <div class="form-row">
          <label>Rate <input type="text" inputmode="decimal" bind:value={rate} placeholder="1.10" /></label>
        </div>
      {:else if source === "csv"}
        <div class="form-row">
          <label class="wide">
            CSV
            <textarea rows="3" bind:value={csv} placeholder="date,base,quote,rate"></textarea>
          </label>
        </div>
      {:else if source === "manual"}
        <div class="form-row">
          <label class="wide">
            Quotes (JSON)
            <textarea rows="3" bind:value={manualQuotes} placeholder="JSON array of quotes"></textarea>
          </label>
        </div>
      {:else if source === "yahoo"}
        <div class="form-row">
          <label>Symbol <input type="text" bind:value={symbol} /></label>
        </div>
      {:else if source === "sge"}
        <div class="form-row">
          <label>Product <input type="text" bind:value={product} /></label>
        </div>
      {/if}

      <div class="form-actions">
        <button type="button" onclick={fetchPrice} disabled={busy !== ""}>Fetch</button>
        <button type="button" onclick={previewPrice} disabled={busy !== ""}>Preview</button>
        <button type="button" onclick={commitPrice} disabled={busy !== "" || !stagedPreview}>Commit</button>
      </div>

      {#if actionError}<p class="error-panel" role="alert">{actionError}</p>{/if}
      {#if actionMessage}<p class="muted" role="status">{actionMessage}</p>{/if}
      {#if stagedPreview}
        <div class="preview-panel">
          <p><strong>Preview</strong> {stagedPreview.preview_id}</p>
          {#if stagedPreview.directive}<pre>{stagedPreview.directive}</pre>{/if}
        </div>
      {/if}
    </div>

    <h3>Batch Update (Preview -&gt; Commit)</h3>
    <div class="state-panel price-form">
      <div class="form-row">
        <label>
          Batch date
          <input type="date" bind:value={batchDate} />
        </label>
      </div>

      <div class="form-actions">
        <button type="button" onclick={previewBatchUpdate} disabled={batchBusy !== ""}>Preview Batch Update</button>
        <button
          type="button"
          onclick={commitBatchUpdate}
          disabled={batchBusy !== "" || !batchPreview || batchPreview.count <= 0}
        >Commit Batch Update</button>
      </div>

      {#if batchError}<p class="error-panel" role="alert">{batchError}</p>{/if}
      {#if batchMessage}<p class="muted" role="status">{batchMessage}</p>{/if}
      {#if batchPreview}
        <div class="preview-panel">
          <p>
            <strong>Batch preview</strong> {batchPreview.preview_id}
            {#if batchPreview.target} · Target {batchPreview.target}{/if}
            · Count {batchPreview.count}
          </p>
          {#if batchPreview.directive}<pre>{batchPreview.directive}</pre>{/if}
          {#if batchPreview.skipped}
            <p class="muted">Skipped: {batchPreview.skipped}</p>
          {/if}
          {#if batchPreview.failed}
            <p class="muted">Failed: {batchPreview.failed}</p>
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
</style>
