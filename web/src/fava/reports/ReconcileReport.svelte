<!-- OrangeCount original component. Drag-and-drop statement reconciliation workbench for /api/v1/reconcile. -->
<script lang="ts">
  import { onMount } from "svelte";

  interface ReconcileImporter {
    name: string;
    description: string;
  }

  interface ReconcileMeta {
    snapshot_id: string;
    importers: ReconcileImporter[];
    accounts: string[];
  }

  interface StatementItem {
    date: string;
    amount: string;
    currency: string;
    direction: string;
    payee: string;
    narration: string;
    payment_method?: string;
    source_file?: string;
    adapter_id?: string;
    merged_from?: string[];
  }

  interface MatchedItem {
    statement: StatementItem;
    ledger_date: string;
    ledger_payee: string;
    ledger_narration: string;
    ledger_accounts: string[];
    date_delta_days: number;
  }

  interface AmountDiffItem {
    statement: StatementItem;
    ledger_date: string;
    ledger_payee: string;
    ledger_narration: string;
    ledger_amount: string;
    currency: string;
    diff: string;
    ledger_accounts: string[];
    date_delta_days: number;
  }

  interface LedgerItem {
    date: string;
    payee: string;
    narration: string;
    amount: string;
    currency: string;
    accounts: string[];
  }

  interface OffsetPair {
    expense: StatementItem;
    refund: StatementItem;
  }

  interface ReconcileSummary {
    total_raw_items: number;
    cross_channel_deduped: number;
    unique_statement_items: number;
    matched_count: number;
    missing_count: number;
    extra_count: number;
    offset_refund_count: number;
    amount_diff_count: number;
    deferred_count: number;
    date_range_from: string;
    date_range_to: string;
  }

  interface ReconcileUploadResult {
    summary: ReconcileSummary;
    matched_count: number;
    missing_count: number;
    extra_count: number;
    offset_refund_count: number;
    amount_diff_count: number;
    offset_refunds: OffsetPair[];
    amount_diff_hints: AmountDiffItem[];
    missing: StatementItem[];
    extra: LedgerItem[];
    matched: MatchedItem[];
    deferred: StatementItem[];
  }

  interface ReconcileUploadResponse {
    snapshot_id: string;
    importer: string;
    filename: string;
    result: ReconcileUploadResult;
  }

  interface ReconcileCommitEntry {
    date: string;
    payee: string;
    narration: string;
    account: string;
    counter_account: string;
    amount: string;
    currency: string;
    tags: string[];
  }

  interface ReconcileCommitResponse {
    published?: boolean;
    snapshot_id?: string;
    target?: string;
    count?: number;
    written?: number;
    backup?: string;
  }

  type TabKey = "missing" | "amount" | "offset" | "extra";

  const DEFAULT_COUNTER_ACCOUNT = "Expenses:Living:杂费";
  const ACCEPTED_EXTENSIONS = [".csv", ".xlsx", ".pdf"];

  let meta: ReconcileMeta | null = null;
  let metaError = "";
  let loadingMeta = false;
  let snapshotID = "";

  let selectedFile: File | null = null;
  let dragging = false;
  let importer = "";
  let targetAccount = "";
  let fromDate = "";
  let toDate = "";
  let amountTolerance = "";

  let uploading = false;
  let uploadError = "";
  let response: ReconcileUploadResponse | null = null;
  let activeTab: TabKey = "missing";

  let selected: boolean[] = [];
  let counterAccounts: string[] = [];

  let committing = false;
  let commitError = "";
  let commitMessage = "";

  let fileInput: HTMLInputElement | undefined;

  $: accounts = meta?.accounts ?? [];
  $: assetAccounts = accounts.filter((account) => account.startsWith("Assets:") || account.startsWith("Liabilities:"));
  $: targetOptions = assetAccounts.length > 0 ? assetAccounts : accounts;
  $: counterOptions = accounts.includes(DEFAULT_COUNTER_ACCOUNT) ? accounts : [DEFAULT_COUNTER_ACCOUNT, ...accounts];
  $: result = response?.result ?? null;
  $: missing = result?.missing ?? [];
  $: allSelected = missing.length > 0 && selected.length === missing.length && selected.every(Boolean);
  $: selectedCount = selected.filter(Boolean).length;
  $: partiallySelected = selectedCount > 0 && !allSelected;

  onMount(() => {
    void loadMeta();
  });

  function errorMessage(value: unknown, fallback: string): string {
    return value instanceof Error && value.message ? value.message : fallback;
  }

  async function readJson<T>(httpResponse: Response): Promise<T> {
    const text = await httpResponse.text();
    let payload: unknown = {};
    if (text.trim() !== "") {
      try {
        payload = JSON.parse(text) as unknown;
      } catch {
        payload = { error: text };
      }
    }
    if (!httpResponse.ok) {
      const record = payload as { error?: unknown };
      const detail = typeof record.error === "string" && record.error.trim() !== "" ? record.error : httpResponse.statusText || "Request failed";
      throw new Error(detail + " (" + httpResponse.status + ")");
    }
    return payload as T;
  }

  async function loadMeta() {
    loadingMeta = true;
    metaError = "";
    try {
      const httpResponse = await fetch("/api/v1/reconcile/meta", { headers: { Accept: "application/json" } });
      const payload = await readJson<ReconcileMeta>(httpResponse);
      meta = {
        snapshot_id: payload.snapshot_id ?? "",
        importers: payload.importers ?? [],
        accounts: payload.accounts ?? [],
      };
      snapshotID = meta.snapshot_id;
      const preferred = meta.accounts.filter((account) => account.startsWith("Assets:") || account.startsWith("Liabilities:"));
      if (!targetAccount) targetAccount = preferred[0] ?? meta.accounts[0] ?? "";
    } catch (value) {
      metaError = errorMessage(value, "Failed to load reconciliation metadata.");
    } finally {
      loadingMeta = false;
    }
  }

  function pickFile(file: File | null | undefined) {
    if (!file) return;
    const lower = file.name.toLowerCase();
    if (!ACCEPTED_EXTENSIONS.some((extension) => lower.endsWith(extension))) {
      uploadError = "Unsupported file type: " + file.name + ". Use .csv, .xlsx or .pdf.";
      return;
    }
    selectedFile = file;
    uploadError = "";
    commitError = "";
    commitMessage = "";
  }

  function openFilePicker() {
    fileInput?.click();
  }

  function onFileChange(event: Event) {
    const input = event.currentTarget as HTMLInputElement;
    pickFile(input.files?.[0]);
    input.value = "";
  }

  function onDragOver(event: DragEvent) {
    event.preventDefault();
    dragging = true;
  }

  function onDragLeave() {
    dragging = false;
  }

  function onDrop(event: DragEvent) {
    event.preventDefault();
    dragging = false;
    pickFile(event.dataTransfer?.files?.[0]);
  }

  function applyResult(payload: ReconcileUploadResponse) {
    response = payload;
    if (payload.snapshot_id) {
      snapshotID = payload.snapshot_id;
      if (meta) meta = { ...meta, snapshot_id: payload.snapshot_id };
    }
    const items = payload.result?.missing ?? [];
    selected = items.map(() => false);
    counterAccounts = items.map(() => DEFAULT_COUNTER_ACCOUNT);
    activeTab = "missing";
    commitError = "";
    commitMessage = "";
  }

  async function runReconcile() {
    if (!selectedFile) {
      uploadError = "Choose a statement file first.";
      return;
    }
    uploading = true;
    uploadError = "";
    commitError = "";
    commitMessage = "";
    const form = new FormData();
    form.append("file", selectedFile, selectedFile.name);
    if (importer) form.append("importer", importer);
    if (targetAccount) form.append("account", targetAccount);
    if (fromDate) form.append("from", fromDate);
    if (toDate) form.append("to", toDate);
    if (amountTolerance.trim() !== "") form.append("amount_diff_tolerance", amountTolerance.trim());
    try {
      const httpResponse = await fetch("/api/v1/reconcile/upload", {
        method: "POST",
        headers: { Accept: "application/json" },
        body: form,
      });
      const payload = await readJson<ReconcileUploadResponse>(httpResponse);
      applyResult(payload);
    } catch (value) {
      response = null;
      uploadError = errorMessage(value, "Reconciliation failed.");
    } finally {
      uploading = false;
    }
  }

  function toggleRow(index: number) {
    selected = selected.map((value, current) => (current === index ? !value : value));
  }

  function toggleAll() {
    const next = !allSelected;
    selected = missing.map(() => next);
  }

  function setCounterAccount(index: number, value: string) {
    counterAccounts = counterAccounts.map((current, position) => (position === index ? value : current));
  }

  function signedAmount(item: StatementItem): string {
    const amount = item.amount.trim();
    if (item.direction === "expense" && !amount.startsWith("-")) return "-" + amount;
    return amount;
  }

  async function commitSelected() {
    if (!targetAccount) {
      commitError = "Select a target reconcile account first.";
      return;
    }
    const entries: ReconcileCommitEntry[] = [];
    missing.forEach((item, index) => {
      if (!selected[index]) return;
      entries.push({
        date: item.date,
        payee: item.payee,
        narration: item.narration,
        account: targetAccount,
        counter_account: (counterAccounts[index] ?? "").trim() || DEFAULT_COUNTER_ACCOUNT,
        amount: signedAmount(item),
        currency: item.currency,
        tags: [],
      });
    });
    if (entries.length === 0) {
      commitError = "Select at least one missing entry to commit.";
      return;
    }
    committing = true;
    commitError = "";
    commitMessage = "";
    try {
      const httpResponse = await fetch("/api/v1/reconcile/commit", {
        method: "POST",
        headers: { Accept: "application/json", "Content-Type": "application/json" },
        body: JSON.stringify({ snapshot_id: snapshotID, target: "", entries }),
      });
      const payload = await readJson<ReconcileCommitResponse>(httpResponse);
      const written = payload.written ?? payload.count ?? entries.length;
      commitMessage = "Committed " + written + " entries to the ledger.";
      if (payload.snapshot_id) {
        snapshotID = payload.snapshot_id;
        if (meta) meta = { ...meta, snapshot_id: payload.snapshot_id };
      }
      selected = selected.map(() => false);
    } catch (value) {
      commitError = errorMessage(value, "Commit failed.");
    } finally {
      committing = false;
    }
  }

  function indeterminate(node: HTMLInputElement, value: boolean) {
    node.indeterminate = value;
    return {
      update(next: boolean) {
        node.indeterminate = next;
      },
    };
  }
</script>

<section class="reconcile">
  <div class="headerline">
    <h2>Reconcile</h2>
    <span class="muted">Drag a statement (.csv / .xlsx / .pdf), match it against the ledger, then commit missing entries.</span>
  </div>

  {#if metaError}
    <p class="notice error" role="alert">{metaError}</p>
  {/if}

  <div class="upload-panel">
    <div
      class="dropzone"
      class:dragging
      role="button"
      tabindex="0"
      on:click={openFilePicker}
      on:keydown={(event) => { if (event.key === "Enter" || event.key === " ") { event.preventDefault(); openFilePicker(); } }}
      on:dragover={onDragOver}
      on:dragleave={onDragLeave}
      on:drop={onDrop}
    >
      <input
        bind:this={fileInput}
        class="file-input"
        type="file"
        accept=".csv,.xlsx,.pdf"
        on:change={onFileChange}
      />
      {#if selectedFile}
        <strong>{selectedFile.name}</strong>
        <span class="muted">{(selectedFile.size / 1024).toFixed(1)} KB · click to replace or drop another file</span>
      {:else}
        <strong>Drop statement here or click to upload</strong>
        <span class="muted">Accepted formats: .csv, .xlsx, .pdf</span>
      {/if}
    </div>

    <div class="options">
      <label>
        <span>Importer</span>
        <select bind:value={importer} disabled={loadingMeta}>
          <option value="">Auto-detect</option>
          {#each meta?.importers ?? [] as item (item.name)}
            <option value={item.name}>{item.description || item.name}</option>
          {/each}
        </select>
      </label>
      <label>
        <span>Target account</span>
        <select bind:value={targetAccount}>
          {#if targetOptions.length === 0}
            <option value="">No accounts available</option>
          {/if}
          {#each targetOptions as account (account)}
            <option value={account}>{account}</option>
          {/each}
        </select>
      </label>
      <label>
        <span>From</span>
        <input type="date" bind:value={fromDate} />
      </label>
      <label>
        <span>To</span>
        <input type="date" bind:value={toDate} />
      </label>
      <label>
        <span>Amount tolerance</span>
        <input type="text" inputmode="decimal" placeholder="1.00" bind:value={amountTolerance} />
      </label>
      <button type="button" class="primary" on:click={runReconcile} disabled={uploading || !selectedFile}>
        {uploading ? "Reconciling…" : "Reconcile"}
      </button>
    </div>

    {#if uploadError}
      <p class="notice error" role="alert">{uploadError}</p>
    {/if}
  </div>

  {#if result}
    <div class="source-line muted">
      {response?.filename ?? ""} · importer {response?.importer || "auto"}
      {#if result.summary.date_range_from || result.summary.date_range_to}
        · range {result.summary.date_range_from || "…"} → {result.summary.date_range_to || "…"}
      {/if}
    </div>

    <div class="kpis">
      <div class="kpi kpi-matched">
        <span class="kpi-label">Matched</span>
        <span class="kpi-value">{result.matched_count}</span>
      </div>
      <div class="kpi kpi-missing" class:highlight={result.missing_count > 0}>
        <span class="kpi-label">Missing</span>
        <span class="kpi-value">{result.missing_count}</span>
      </div>
      <div class="kpi kpi-amount" class:highlight={result.amount_diff_count > 0}>
        <span class="kpi-label">Amount Diff Hints</span>
        <span class="kpi-value">{result.amount_diff_count}</span>
      </div>
      <div class="kpi kpi-offset">
        <span class="kpi-label">Offset Refunds</span>
        <span class="kpi-value">{result.offset_refund_count}</span>
      </div>
      <div class="kpi kpi-extra">
        <span class="kpi-label">Extra</span>
        <span class="kpi-value">{result.extra_count}</span>
      </div>
    </div>

    <div class="tabs" role="tablist">
      <button type="button" role="tab" aria-selected={activeTab === "missing"} class:active={activeTab === "missing"} on:click={() => (activeTab = "missing")}>
        Missing <span class="tab-count">{result.missing_count}</span>
      </button>
      <button type="button" role="tab" aria-selected={activeTab === "amount"} class:active={activeTab === "amount"} on:click={() => (activeTab = "amount")}>
        Amount Diff Hints <span class="tab-count">{result.amount_diff_count}</span>
      </button>
      <button type="button" role="tab" aria-selected={activeTab === "offset"} class:active={activeTab === "offset"} on:click={() => (activeTab = "offset")}>
        Offset Refunds <span class="tab-count">{result.offset_refund_count}</span>
      </button>
      <button type="button" role="tab" aria-selected={activeTab === "extra"} class:active={activeTab === "extra"} on:click={() => (activeTab = "extra")}>
        Extra <span class="tab-count">{result.extra_count}</span>
      </button>
    </div>

    {#if activeTab === "missing"}
      <div class="tab-panel">
        <div class="panel-toolbar">
          <label class="select-all">
            <input
              type="checkbox"
              checked={allSelected}
              disabled={missing.length === 0}
              use:indeterminate={partiallySelected}
              on:change={toggleAll}
            />
            <span>{allSelected ? "Clear all" : "Select all"}</span>
          </label>
          <span class="muted">{selectedCount} of {missing.length} selected</span>
          <button type="button" class="primary" on:click={commitSelected} disabled={committing || selectedCount === 0 || !targetAccount}>
            {committing ? "Committing…" : "Commit Selected"}
          </button>
        </div>
        {#if commitError}
          <p class="notice error" role="alert">{commitError}</p>
        {/if}
        {#if commitMessage}
          <p class="notice success" role="status">{commitMessage}</p>
        {/if}
        {#if missing.length === 0}
          <p class="empty muted">No missing statement entries.</p>
        {:else}
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th class="col-check"></th>
                  <th>Date</th>
                  <th>Payee / Narration</th>
                  <th class="col-amount">Amount</th>
                  <th>Counter Account</th>
                </tr>
              </thead>
              <tbody>
                {#each missing as item, index (index)}
                  <tr class:selected={selected[index]}>
                    <td class="col-check">
                      <input
                        type="checkbox"
                        checked={selected[index] ?? false}
                        aria-label={"Select entry " + item.date + " " + item.payee}
                        on:change={() => toggleRow(index)}
                      />
                    </td>
                    <td class="nowrap">{item.date}</td>
                    <td>
                      <div class="payee">{item.payee || "—"}</div>
                      {#if item.narration}
                        <div class="muted narration">{item.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount nowrap">
                      {item.amount} {item.currency}
                      {#if item.direction}
                        <span class="direction">{item.direction}</span>
                      {/if}
                    </td>
                    <td>
                      <input
                        list="reconcile-counter-accounts"
                        class="counter-input"
                        value={counterAccounts[index] ?? DEFAULT_COUNTER_ACCOUNT}
                        aria-label={"Counter account for " + item.date + " " + item.payee}
                        on:input={(event) => setCounterAccount(index, (event.currentTarget as HTMLInputElement).value)}
                      />
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>
    {:else if activeTab === "amount"}
      <div class="tab-panel">
        {#if result.amount_diff_hints.length === 0}
          <p class="empty muted">No amount difference hints.</p>
        {:else}
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Statement</th>
                  <th>Payee / Narration</th>
                  <th class="col-amount">Statement Amount</th>
                  <th>Ledger</th>
                  <th class="col-amount">Ledger Amount</th>
                  <th class="col-amount">Diff</th>
                  <th>Ledger Accounts</th>
                </tr>
              </thead>
              <tbody>
                {#each result.amount_diff_hints as item, index (index)}
                  <tr>
                    <td class="nowrap">{item.statement.date}</td>
                    <td>
                      <div class="payee">{item.statement.payee || "—"}</div>
                      {#if item.statement.narration}
                        <div class="muted narration">{item.statement.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount nowrap">{item.statement.amount} {item.statement.currency}</td>
                    <td>
                      <div class="nowrap">{item.ledger_date}</div>
                      <div class="muted narration">{item.ledger_payee || item.ledger_narration || "—"}</div>
                    </td>
                    <td class="col-amount nowrap">{item.ledger_amount} {item.currency}</td>
                    <td class="col-amount nowrap diff">{item.diff}</td>
                    <td class="accounts">{item.ledger_accounts.join(", ")}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>
    {:else if activeTab === "offset"}
      <div class="tab-panel">
        {#if result.offset_refunds.length === 0}
          <p class="empty muted">No automatically offset refunds.</p>
        {:else}
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Expense Date</th>
                  <th>Expense Payee / Narration</th>
                  <th class="col-amount">Expense Amount</th>
                  <th>Refund Date</th>
                  <th>Refund Payee / Narration</th>
                  <th class="col-amount">Refund Amount</th>
                </tr>
              </thead>
              <tbody>
                {#each result.offset_refunds as pair, index (index)}
                  <tr>
                    <td class="nowrap">{pair.expense.date}</td>
                    <td>
                      <div class="payee">{pair.expense.payee || "—"}</div>
                      {#if pair.expense.narration}
                        <div class="muted narration">{pair.expense.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount nowrap">{pair.expense.amount} {pair.expense.currency}</td>
                    <td class="nowrap">{pair.refund.date}</td>
                    <td>
                      <div class="payee">{pair.refund.payee || "—"}</div>
                      {#if pair.refund.narration}
                        <div class="muted narration">{pair.refund.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount nowrap">{pair.refund.amount} {pair.refund.currency}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>
    {:else}
      <div class="tab-panel">
        {#if result.extra.length === 0}
          <p class="empty muted">No extra ledger entries in this range.</p>
        {:else}
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Date</th>
                  <th>Payee / Narration</th>
                  <th class="col-amount">Amount</th>
                  <th>Accounts</th>
                </tr>
              </thead>
              <tbody>
                {#each result.extra as item, index (index)}
                  <tr>
                    <td class="nowrap">{item.date}</td>
                    <td>
                      <div class="payee">{item.payee || "—"}</div>
                      {#if item.narration}
                        <div class="muted narration">{item.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount nowrap">{item.amount} {item.currency}</td>
                    <td class="accounts">{item.accounts.join(", ")}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>
    {/if}

    <datalist id="reconcile-counter-accounts">
      {#each counterOptions as account (account)}
        <option value={account}></option>
      {/each}
    </datalist>
  {/if}
</section>

<style>
  .reconcile {
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
  }

  .headerline {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.75rem;
  }

  .headerline h2 {
    margin: 0;
  }

  .muted {
    color: var(--text-color-lightest);
  }

  .upload-panel {
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
    padding: 0.9rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--background-darker);
  }

  .dropzone {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.25rem;
    min-height: 6.5rem;
    padding: 1rem;
    border: 2px dashed var(--border-darker);
    border-radius: 8px;
    background: var(--background);
    cursor: pointer;
    text-align: center;
    transition: background 0.15s ease, border-color 0.15s ease;
  }

  .dropzone:hover,
  .dropzone:focus-visible,
  .dropzone.dragging {
    border-color: var(--link-color);
    background: var(--dragover-background, var(--background-darkest));
    outline: none;
  }

  .file-input {
    display: none;
  }

  .options {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 0.75rem;
  }

  .options label {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.85rem;
  }

  .options select,
  .options input {
    min-width: 9.5rem;
    padding: 0.35rem 0.5rem;
    border: 1px solid var(--border);
    border-radius: 4px;
    background: var(--background);
    color: var(--text-color);
    font: inherit;
  }

  .options button.primary {
    padding: 0.45rem 1rem;
    border: 1px solid var(--button-background);
    border-radius: 4px;
    background: var(--button-background);
    color: var(--button-color);
    cursor: pointer;
    font: inherit;
  }

  .options button.primary:disabled,
  .panel-toolbar button.primary:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .notice {
    margin: 0;
    padding: 0.5rem 0.75rem;
    border-radius: 4px;
    border: 1px solid var(--border);
  }

  .notice.error {
    border-color: var(--error);
    color: var(--error);
  }

  .notice.success {
    border-color: var(--green);
    color: var(--green);
  }

  .source-line {
    font-size: 0.85rem;
  }

  .kpis {
    display: flex;
    flex-wrap: wrap;
    gap: 0.6rem;
  }

  .kpi {
    display: flex;
    flex-direction: column;
    min-width: 7.5rem;
    padding: 0.55rem 0.8rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--summary-background, var(--background-darker));
  }

  .kpi-label {
    font-size: 0.75rem;
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: var(--text-color-lighter);
  }

  .kpi-value {
    font-size: 1.4rem;
    font-weight: 600;
    color: var(--text-color);
  }

  .kpi-missing.highlight {
    border-color: var(--error);
    background: var(--background-darkest);
  }

  .kpi-missing.highlight .kpi-value {
    color: var(--error);
  }

  .kpi-amount.highlight {
    border-color: var(--warning);
    background: var(--background-darkest);
  }

  .kpi-amount.highlight .kpi-value {
    color: var(--warning);
  }

  .tabs {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
    border-bottom: 1px solid var(--border);
  }

  .tabs button {
    padding: 0.45rem 0.8rem;
    border: 1px solid transparent;
    border-bottom: none;
    border-radius: 6px 6px 0 0;
    background: transparent;
    color: var(--text-color-lighter);
    cursor: pointer;
    font: inherit;
  }

  .tabs button:hover {
    color: var(--text-color);
    background: var(--background-darker);
  }

  .tabs button.active {
    border-color: var(--border);
    background: var(--background);
    color: var(--text-color);
    font-weight: 600;
  }

  .tab-count {
    display: inline-block;
    margin-left: 0.35rem;
    padding: 0 0.4rem;
    border-radius: 999px;
    background: var(--button-muted-background, var(--background-darkest));
    color: var(--button-muted-color, var(--text-color-lighter));
    font-size: 0.75rem;
  }

  .tab-panel {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }

  .panel-toolbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.75rem;
  }

  .select-all {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    cursor: pointer;
  }

  .panel-toolbar button.primary {
    margin-left: auto;
    padding: 0.4rem 0.9rem;
    border: 1px solid var(--button-background);
    border-radius: 4px;
    background: var(--button-background);
    color: var(--button-color);
    cursor: pointer;
    font: inherit;
  }

  .table-wrap {
    overflow-x: auto;
    border: 1px solid var(--border);
    border-radius: 6px;
  }

  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.9rem;
  }

  th,
  td {
    padding: 0.45rem 0.6rem;
    border-bottom: 1px solid var(--table-border, var(--border));
    text-align: left;
    vertical-align: top;
  }

  th {
    background: var(--table-header-background);
    color: var(--table-header-text, var(--text-color));
    font-weight: 600;
    white-space: nowrap;
  }

  tbody tr:last-child td {
    border-bottom: none;
  }

  tbody tr.selected {
    background: var(--summary-background-darker, var(--background-darker));
  }

  .col-check {
    width: 2rem;
    text-align: center;
  }

  .col-amount {
    text-align: right;
  }

  .nowrap {
    white-space: nowrap;
  }

  .payee {
    font-weight: 500;
    color: var(--text-color);
  }

  .narration {
    font-size: 0.82rem;
  }

  .direction {
    display: inline-block;
    margin-left: 0.35rem;
    padding: 0 0.35rem;
    border: 1px solid var(--border);
    border-radius: 999px;
    font-size: 0.7rem;
    color: var(--text-color-lighter);
  }

  .counter-input {
    width: 100%;
    min-width: 13rem;
    padding: 0.3rem 0.45rem;
    border: 1px solid var(--border);
    border-radius: 4px;
    background: var(--background);
    color: var(--text-color);
    font: inherit;
  }

  .diff {
    color: var(--warning);
    font-weight: 600;
  }

  .accounts {
    font-size: 0.82rem;
    color: var(--text-color-lighter);
    word-break: break-word;
  }

  .empty {
    margin: 0;
    padding: 0.75rem;
    border: 1px dashed var(--border);
    border-radius: 6px;
  }
</style>
