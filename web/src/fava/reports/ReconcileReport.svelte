<!-- OrangeCount original component. Drag-and-drop statement reconciliation workbench for /api/v1/reconcile. -->
<script lang="ts">
  import { onMount } from "svelte";

  export let locale = "en";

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

  const TEXT = {
    en: {
      title: "Reconcile",
      subtitle: "Drag a statement (.csv / .xlsx / .pdf), match it against the ledger, then commit missing entries.",
      metaFailed: "Failed to load reconciliation metadata.",
      requestFailed: "Request failed",
      unsupported: (name: string) => "Unsupported file type: " + name + ". Use .csv, .xlsx or .pdf.",
      chooseFirst: "Choose a statement file first.",
      reconcileFailed: "Reconciliation failed.",
      selectTargetFirst: "Select a target reconcile account first.",
      selectAtLeastOne: "Select at least one missing entry to commit.",
      commitFailed: "Commit failed.",
      committed: (count: number) => "Committed " + count + " entries to the ledger.",
      kbHint: "KB · click to replace or drop another file",
      dropTitle: "Drop statement here or click to upload",
      dropFormats: "Accepted formats: .csv, .xlsx, .pdf",
      importer: "Importer",
      targetAccount: "Target account",
      from: "From",
      to: "To",
      amountTolerance: "Amount tolerance",
      autoDetect: "Auto-detect",
      noAccounts: "No accounts available",
      reconciling: "Reconciling…",
      reconcile: "Reconcile",
      importerTag: "importer",
      auto: "auto",
      range: "range",
      matched: "Matched",
      missing: "Missing",
      amountDiff: "Amount Diff Hints",
      offsetRefunds: "Offset Refunds",
      extra: "Extra",
      selectAll: "Select all",
      clearAll: "Clear all",
      selectedOf: (sel: number, total: number) => sel + " of " + total + " selected",
      committing: "Committing…",
      commitSelected: "Commit Selected",
      emptyMissing: "No missing statement entries.",
      emptyAmount: "No amount difference hints.",
      emptyOffset: "No automatically offset refunds.",
      emptyExtra: "No extra ledger entries in this range.",
      date: "Date",
      payeeNarration: "Payee / Narration",
      amount: "Amount",
      counterAccount: "Counter Account",
      statement: "Statement",
      statementAmount: "Statement Amount",
      ledger: "Ledger",
      ledgerAmount: "Ledger Amount",
      diff: "Diff",
      ledgerAccounts: "Ledger Accounts",
      expenseDate: "Expense Date",
      expensePayee: "Expense Payee / Narration",
      expenseAmount: "Expense Amount",
      refundDate: "Refund Date",
      refundPayee: "Refund Payee / Narration",
      refundAmount: "Refund Amount",
      accounts: "Accounts",
      selectEntry: (date: string, payee: string) => "Select entry " + date + " " + payee,
      counterFor: (date: string, payee: string) => "Counter account for " + date + " " + payee,
      directionExpense: "expense",
      directionIncome: "income",
    },
    zh: {
      title: "对账",
      subtitle: "拖入对账单（.csv / .xlsx / .pdf），与账本自动比对，然后补录漏记条目。",
      metaFailed: "加载对账元数据失败。",
      requestFailed: "请求失败",
      unsupported: (name: string) => "不支持的文件类型：" + name + "。请使用 .csv、.xlsx 或 .pdf。",
      chooseFirst: "请先选择对账单文件。",
      reconcileFailed: "对账失败。",
      selectTargetFirst: "请先选择对账目标账户。",
      selectAtLeastOne: "请至少勾选一条漏记条目再提交。",
      commitFailed: "提交失败。",
      committed: (count: number) => "已向账本提交 " + count + " 条记录。",
      kbHint: "KB · 点击更换或拖入其他文件",
      dropTitle: "将对账单拖到此处或点击上传",
      dropFormats: "支持格式：.csv、.xlsx、.pdf",
      importer: "导入器",
      targetAccount: "目标账户",
      from: "起始日期",
      to: "结束日期",
      amountTolerance: "金额容差",
      autoDetect: "自动识别",
      noAccounts: "暂无可用账户",
      reconciling: "对账中…",
      reconcile: "开始对账",
      importerTag: "导入器",
      auto: "自动",
      range: "区间",
      matched: "已匹配",
      missing: "漏记",
      amountDiff: "金额差",
      offsetRefunds: "已抵消退款",
      extra: "账本多出",
      selectAll: "全选",
      clearAll: "取消全选",
      selectedOf: (sel: number, total: number) => "已选 " + sel + " / " + total + " 条",
      committing: "提交中…",
      commitSelected: "提交补录",
      emptyMissing: "没有漏记的对账单条目。",
      emptyAmount: "没有金额差异提示。",
      emptyOffset: "没有可自动抵消的退款。",
      emptyExtra: "该区间内没有账本多出的条目。",
      date: "日期",
      payeeNarration: "商户 / 备注",
      amount: "金额",
      counterAccount: "对方科目",
      statement: "对账单",
      statementAmount: "对账单金额",
      ledger: "账本",
      ledgerAmount: "账本金额",
      diff: "差额",
      ledgerAccounts: "账本科目",
      expenseDate: "支出日期",
      expensePayee: "支出商户 / 备注",
      expenseAmount: "支出金额",
      refundDate: "退款日期",
      refundPayee: "退款商户 / 备注",
      refundAmount: "退款金额",
      accounts: "科目",
      selectEntry: (date: string, payee: string) => "选择条目 " + date + " " + payee,
      counterFor: (date: string, payee: string) => "对方科目 " + date + " " + payee,
      directionExpense: "支出",
      directionIncome: "收入",
    },
  };

  $: T = locale === "zh-CN" ? TEXT.zh : TEXT.en;

  function fractionToNumber(raw: string, digits: number): number | null {
    const slash = raw.indexOf("/");
    if (slash < 0) return null;
    const numeratorText = raw.slice(0, slash).trim();
    const denominatorText = raw.slice(slash + 1).trim();
    if (numeratorText === "" || denominatorText === "") return null;
    try {
      const numerator = BigInt(numeratorText);
      const denominator = BigInt(denominatorText);
      if (denominator === 0n) return null;
      const negative = (numerator < 0n) !== (denominator < 0n);
      const absNum = numerator < 0n ? -numerator : numerator;
      const absDen = denominator < 0n ? -denominator : denominator;
      const scale = 10n ** BigInt(Math.max(0, digits));
      const scaledNum = absNum * scale;
      let quotient = scaledNum / absDen;
      const remainder = scaledNum % absDen;
      if (remainder * 2n >= absDen) quotient += 1n;
      const value = Number(quotient) / 10 ** Math.max(0, digits);
      if (!Number.isFinite(value)) return null;
      return negative ? -value : value;
    } catch {
      return null;
    }
  }

  $: formatMoney = ((activeLocale: string) => {
    const intlLocale = activeLocale === "zh-CN" ? "zh-CN" : "en-US";
    const formatterCache = new Map<number, Intl.NumberFormat>();
    const getFormatter = (digits: number): Intl.NumberFormat => {
      let cached = formatterCache.get(digits);
      if (!cached) {
        cached = new Intl.NumberFormat(intlLocale, { minimumFractionDigits: digits, maximumFractionDigits: digits });
        formatterCache.set(digits, cached);
      }
      return cached;
    };
    return function formatMoneyFactory(val: unknown, digits = 2): string {
      const raw = val === null || val === undefined ? "" : String(val).trim();
      if (raw === "") return "—";
      let numeric: number;
      if (raw.includes("/")) {
        const parsed = fractionToNumber(raw, digits);
        if (parsed === null) return raw;
        numeric = parsed;
      } else {
        numeric = Number(raw);
      }
      if (!Number.isFinite(numeric)) return raw;
      return getFormatter(digits).format(numeric);
    };
  })(locale);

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

  function directionLabel(direction: string): string {
    if (direction === "expense") return T.directionExpense;
    if (direction === "income") return T.directionIncome;
    return direction;
  }

  async function readJson<R>(httpResponse: Response): Promise<R> {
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
      const detail = typeof record.error === "string" && record.error.trim() !== "" ? record.error : httpResponse.statusText || T.requestFailed;
      throw new Error(detail + " (" + httpResponse.status + ")");
    }
    return payload as R;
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
      metaError = errorMessage(value, T.metaFailed);
    } finally {
      loadingMeta = false;
    }
  }

  function pickFile(file: File | null | undefined) {
    if (!file) return;
    const lower = file.name.toLowerCase();
    if (!ACCEPTED_EXTENSIONS.some((extension) => lower.endsWith(extension))) {
      uploadError = T.unsupported(file.name);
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
      uploadError = T.chooseFirst;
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
      uploadError = errorMessage(value, T.reconcileFailed);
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
      commitError = T.selectTargetFirst;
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
      commitError = T.selectAtLeastOne;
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
      commitMessage = T.committed(written);
      if (payload.snapshot_id) {
        snapshotID = payload.snapshot_id;
        if (meta) meta = { ...meta, snapshot_id: payload.snapshot_id };
      }
      selected = selected.map(() => false);
    } catch (value) {
      commitError = errorMessage(value, T.commitFailed);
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
    <h2>{T.title}</h2>
    <span class="muted subtitle">{T.subtitle}</span>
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
        <strong class="drop-title" title={selectedFile.name}>{selectedFile.name}</strong>
        <span class="muted drop-hint">{(selectedFile.size / 1024).toFixed(1)} {T.kbHint}</span>
      {:else}
        <strong class="drop-title">{T.dropTitle}</strong>
        <span class="muted drop-hint">{T.dropFormats}</span>
      {/if}
    </div>

    <div class="options">
      <label>
        <span>{T.importer}</span>
        <select bind:value={importer} disabled={loadingMeta}>
          <option value="">{T.autoDetect}</option>
          {#each meta?.importers ?? [] as item (item.name)}
            <option value={item.name}>{item.description || item.name}</option>
          {/each}
        </select>
      </label>
      <label>
        <span>{T.targetAccount}</span>
        <select bind:value={targetAccount}>
          {#if targetOptions.length === 0}
            <option value="">{T.noAccounts}</option>
          {/if}
          {#each targetOptions as account (account)}
            <option value={account}>{account}</option>
          {/each}
        </select>
      </label>
      <label>
        <span>{T.from}</span>
        <input type="date" bind:value={fromDate} />
      </label>
      <label>
        <span>{T.to}</span>
        <input type="date" bind:value={toDate} />
      </label>
      <label>
        <span>{T.amountTolerance}</span>
        <input type="text" inputmode="decimal" placeholder="1.00" bind:value={amountTolerance} />
      </label>
      <button type="button" class="primary" on:click={runReconcile} disabled={uploading || !selectedFile}>
        {uploading ? T.reconciling : T.reconcile}
      </button>
    </div>

    {#if uploadError}
      <p class="notice error" role="alert">{uploadError}</p>
    {/if}
  </div>

  {#if result}
    <div class="source-line muted">
      <span class="source-part">{response?.filename ?? ""}</span>
      <span class="source-part">· {T.importerTag} {response?.importer || T.auto}</span>
      {#if result.summary.date_range_from || result.summary.date_range_to}
        <span class="source-part">· {T.range} {result.summary.date_range_from || "…"} → {result.summary.date_range_to || "…"}</span>
      {/if}
    </div>

    <div class="kpis">
      <div class="kpi kpi-matched">
        <span class="kpi-label" title={T.matched}>{T.matched}</span>
        <span class="kpi-value" title={String(result.matched_count)}>{formatMoney(result.matched_count, 0)}</span>
      </div>
      <div class="kpi kpi-missing" class:highlight={result.missing_count > 0}>
        <span class="kpi-label" title={T.missing}>{T.missing}</span>
        <span class="kpi-value" title={String(result.missing_count)}>{formatMoney(result.missing_count, 0)}</span>
      </div>
      <div class="kpi kpi-amount" class:highlight={result.amount_diff_count > 0}>
        <span class="kpi-label" title={T.amountDiff}>{T.amountDiff}</span>
        <span class="kpi-value" title={String(result.amount_diff_count)}>{formatMoney(result.amount_diff_count, 0)}</span>
      </div>
      <div class="kpi kpi-offset">
        <span class="kpi-label" title={T.offsetRefunds}>{T.offsetRefunds}</span>
        <span class="kpi-value" title={String(result.offset_refund_count)}>{formatMoney(result.offset_refund_count, 0)}</span>
      </div>
      <div class="kpi kpi-extra">
        <span class="kpi-label" title={T.extra}>{T.extra}</span>
        <span class="kpi-value" title={String(result.extra_count)}>{formatMoney(result.extra_count, 0)}</span>
      </div>
    </div>

    <div class="tabs" role="tablist">
      <button type="button" role="tab" aria-selected={activeTab === "missing"} class:active={activeTab === "missing"} on:click={() => (activeTab = "missing")}>
        {T.missing} <span class="tab-count">{formatMoney(result.missing_count, 0)}</span>
      </button>
      <button type="button" role="tab" aria-selected={activeTab === "amount"} class:active={activeTab === "amount"} on:click={() => (activeTab = "amount")}>
        {T.amountDiff} <span class="tab-count">{formatMoney(result.amount_diff_count, 0)}</span>
      </button>
      <button type="button" role="tab" aria-selected={activeTab === "offset"} class:active={activeTab === "offset"} on:click={() => (activeTab = "offset")}>
        {T.offsetRefunds} <span class="tab-count">{formatMoney(result.offset_refund_count, 0)}</span>
      </button>
      <button type="button" role="tab" aria-selected={activeTab === "extra"} class:active={activeTab === "extra"} on:click={() => (activeTab = "extra")}>
        {T.extra} <span class="tab-count">{formatMoney(result.extra_count, 0)}</span>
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
            <span>{allSelected ? T.clearAll : T.selectAll}</span>
          </label>
          <span class="muted toolbar-count">{T.selectedOf(selectedCount, missing.length)}</span>
          <button type="button" class="primary" on:click={commitSelected} disabled={committing || selectedCount === 0 || !targetAccount}>
            {committing ? T.committing : T.commitSelected}
          </button>
        </div>
        {#if commitError}
          <p class="notice error" role="alert">{commitError}</p>
        {/if}
        {#if commitMessage}
          <p class="notice success" role="status">{commitMessage}</p>
        {/if}
        {#if missing.length === 0}
          <p class="empty muted">{T.emptyMissing}</p>
        {:else}
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th class="col-check"></th>
                  <th>{T.date}</th>
                  <th>{T.payeeNarration}</th>
                  <th class="col-amount">{T.amount}</th>
                  <th>{T.counterAccount}</th>
                </tr>
              </thead>
              <tbody>
                {#each missing as item, index (index)}
                  <tr class:selected={selected[index]}>
                    <td class="col-check">
                      <input
                        type="checkbox"
                        checked={selected[index] ?? false}
                        aria-label={T.selectEntry(item.date, item.payee)}
                        on:change={() => toggleRow(index)}
                      />
                    </td>
                    <td class="nowrap">{item.date}</td>
                    <td>
                      <div class="payee" title={item.payee}>{item.payee || "—"}</div>
                      {#if item.narration}
                        <div class="muted narration" title={item.narration}>{item.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount">
                      <span class="money" title={item.amount}>{formatMoney(item.amount)}</span>
                      <span class="currency">{item.currency}</span>
                      {#if item.direction}
                        <span class="direction" title={item.direction}>{directionLabel(item.direction)}</span>
                      {/if}
                    </td>
                    <td>
                      <input
                        list="reconcile-counter-accounts"
                        class="counter-input"
                        value={counterAccounts[index] ?? DEFAULT_COUNTER_ACCOUNT}
                        aria-label={T.counterFor(item.date, item.payee)}
                        title={counterAccounts[index] ?? DEFAULT_COUNTER_ACCOUNT}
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
          <p class="empty muted">{T.emptyAmount}</p>
        {:else}
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{T.statement}</th>
                  <th>{T.payeeNarration}</th>
                  <th class="col-amount">{T.statementAmount}</th>
                  <th>{T.ledger}</th>
                  <th class="col-amount">{T.ledgerAmount}</th>
                  <th class="col-amount">{T.diff}</th>
                  <th>{T.ledgerAccounts}</th>
                </tr>
              </thead>
              <tbody>
                {#each result.amount_diff_hints as item, index (index)}
                  <tr>
                    <td class="nowrap">{item.statement.date}</td>
                    <td>
                      <div class="payee" title={item.statement.payee}>{item.statement.payee || "—"}</div>
                      {#if item.statement.narration}
                        <div class="muted narration" title={item.statement.narration}>{item.statement.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount nowrap">
                      <span class="money" title={item.statement.amount}>{formatMoney(item.statement.amount)}</span>
                      <span class="currency">{item.statement.currency}</span>
                    </td>
                    <td>
                      <div class="nowrap">{item.ledger_date}</div>
                      <div class="muted narration" title={item.ledger_payee || item.ledger_narration || "—"}>{item.ledger_payee || item.ledger_narration || "—"}</div>
                    </td>
                    <td class="col-amount nowrap">
                      <span class="money" title={item.ledger_amount}>{formatMoney(item.ledger_amount)}</span>
                      <span class="currency">{item.currency}</span>
                    </td>
                    <td class="col-amount nowrap diff" title={item.diff}>{formatMoney(item.diff)}</td>
                    <td class="accounts" title={item.ledger_accounts.join(", ")}>{item.ledger_accounts.join(", ")}</td>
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
          <p class="empty muted">{T.emptyOffset}</p>
        {:else}
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{T.expenseDate}</th>
                  <th>{T.expensePayee}</th>
                  <th class="col-amount">{T.expenseAmount}</th>
                  <th>{T.refundDate}</th>
                  <th>{T.refundPayee}</th>
                  <th class="col-amount">{T.refundAmount}</th>
                </tr>
              </thead>
              <tbody>
                {#each result.offset_refunds as pair, index (index)}
                  <tr>
                    <td class="nowrap">{pair.expense.date}</td>
                    <td>
                      <div class="payee" title={pair.expense.payee}>{pair.expense.payee || "—"}</div>
                      {#if pair.expense.narration}
                        <div class="muted narration" title={pair.expense.narration}>{pair.expense.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount nowrap">
                      <span class="money" title={pair.expense.amount}>{formatMoney(pair.expense.amount)}</span>
                      <span class="currency">{pair.expense.currency}</span>
                    </td>
                    <td class="nowrap">{pair.refund.date}</td>
                    <td>
                      <div class="payee" title={pair.refund.payee}>{pair.refund.payee || "—"}</div>
                      {#if pair.refund.narration}
                        <div class="muted narration" title={pair.refund.narration}>{pair.refund.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount nowrap">
                      <span class="money" title={pair.refund.amount}>{formatMoney(pair.refund.amount)}</span>
                      <span class="currency">{pair.refund.currency}</span>
                    </td>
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
          <p class="empty muted">{T.emptyExtra}</p>
        {:else}
          <div class="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{T.date}</th>
                  <th>{T.payeeNarration}</th>
                  <th class="col-amount">{T.amount}</th>
                  <th>{T.accounts}</th>
                </tr>
              </thead>
              <tbody>
                {#each result.extra as item, index (index)}
                  <tr>
                    <td class="nowrap">{item.date}</td>
                    <td>
                      <div class="payee" title={item.payee}>{item.payee || "—"}</div>
                      {#if item.narration}
                        <div class="muted narration" title={item.narration}>{item.narration}</div>
                      {/if}
                    </td>
                    <td class="col-amount nowrap">
                      <span class="money" title={item.amount}>{formatMoney(item.amount)}</span>
                      <span class="currency">{item.currency}</span>
                    </td>
                    <td class="accounts" title={item.accounts.join(", ")}>{item.accounts.join(", ")}</td>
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
    min-width: 0;
    max-width: 100%;
  }

  .headerline {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.75rem;
    min-width: 0;
  }

  .headerline h2 {
    margin: 0;
  }

  .subtitle {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .muted {
    color: var(--text-color-lightest);
  }

  .upload-panel {
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
    min-width: 0;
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
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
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

  .drop-title,
  .drop-hint {
    max-width: 100%;
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
    text-overflow: ellipsis;
  }

  .file-input {
    display: none;
  }

  .options {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 0.75rem;
    min-width: 0;
  }

  .options label {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    min-width: 0;
    font-size: 0.85rem;
  }

  .options label > span {
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
  }

  .options select,
  .options input {
    min-width: 0;
    width: 9.5rem;
    max-width: 100%;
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
    min-width: 0;
    overflow-wrap: anywhere;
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
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
    min-width: 0;
    font-size: 0.85rem;
  }

  .source-part {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .kpis {
    display: flex;
    flex-wrap: wrap;
    gap: 0.6rem;
    min-width: 0;
    max-width: 100%;
  }

  .kpi {
    display: flex;
    flex-direction: column;
    gap: 0.15rem;
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    padding: 0.55rem 0.8rem;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--summary-background, var(--background-darker));
  }

  .kpi-label {
    min-width: 0;
    overflow: hidden;
    font-size: 0.75rem;
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: var(--text-color-lighter);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .kpi-value {
    min-width: 0;
    overflow: hidden;
    font-size: clamp(1.05rem, 1.6vw, 1.35rem);
    font-weight: 600;
    line-height: 1.25;
    color: var(--text-color);
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }

  .kpi-matched .kpi-value {
    color: #047857;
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

  :global(html.dark) .kpi-matched,
  :global(html[data-theme="dark"]) .kpi-matched {
    background: rgba(16, 185, 129, 0.14);
    border-color: rgba(16, 185, 129, 0.4);
  }

  :global(html.dark) .kpi-matched .kpi-value,
  :global(html[data-theme="dark"]) .kpi-matched .kpi-value {
    color: #10b981;
  }

  :global(html.dark) .kpi-missing.highlight,
  :global(html[data-theme="dark"]) .kpi-missing.highlight {
    background: rgba(239, 68, 68, 0.16);
    border-color: rgba(239, 68, 68, 0.45);
  }

  :global(html.dark) .kpi-missing.highlight .kpi-value,
  :global(html[data-theme="dark"]) .kpi-missing.highlight .kpi-value {
    color: #f87171;
  }

  :global(html.dark) .kpi-amount.highlight,
  :global(html[data-theme="dark"]) .kpi-amount.highlight {
    background: rgba(245, 158, 11, 0.16);
    border-color: rgba(245, 158, 11, 0.45);
  }

  :global(html.dark) .kpi-amount.highlight .kpi-value,
  :global(html[data-theme="dark"]) .kpi-amount.highlight .kpi-value {
    color: #fbbf24;
  }

  :global(html.dark) .kpi-offset .kpi-value,
  :global(html[data-theme="dark"]) .kpi-offset .kpi-value {
    color: #38bdf8;
  }

  .tabs {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
    min-width: 0;
    border-bottom: 1px solid var(--border);
  }

  .tabs button {
    min-width: 0;
    overflow: hidden;
    padding: 0.45rem 0.8rem;
    border: 1px solid transparent;
    border-bottom: none;
    border-radius: 6px 6px 0 0;
    background: transparent;
    color: var(--text-color-lighter);
    cursor: pointer;
    font: inherit;
    overflow-wrap: anywhere;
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
    background: rgba(100, 116, 139, 0.16);
    color: #334155;
    font-size: 0.75rem;
    font-variant-numeric: tabular-nums;
  }

  :global(html.dark) .tab-count,
  :global(html[data-theme="dark"]) .tab-count {
    background: rgba(148, 163, 184, 0.22);
    color: #e2e8f0;
  }

  .tab-panel {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    min-width: 0;
    max-width: 100%;
  }

  .panel-toolbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.75rem;
    min-width: 0;
  }

  .toolbar-count {
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
    font-variant-numeric: tabular-nums;
  }

  .select-all {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    min-width: 0;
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
    max-width: 100%;
    min-width: 0;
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
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }

  .nowrap {
    white-space: nowrap;
  }

  .money {
    font-variant-numeric: tabular-nums;
  }

  .currency {
    margin-left: 0.25rem;
    font-size: 0.8rem;
    color: var(--text-color-lighter);
  }

  .payee {
    min-width: 0;
    font-weight: 500;
    color: var(--text-color);
    overflow-wrap: anywhere;
  }

  .narration {
    min-width: 0;
    overflow: hidden;
    font-size: 0.82rem;
    overflow-wrap: anywhere;
  }

  .direction {
    display: inline-block;
    margin-left: 0.35rem;
    padding: 0 0.35rem;
    border: 1px solid transparent;
    border-radius: 999px;
    background: rgba(100, 116, 139, 0.14);
    color: #334155;
    font-size: 0.7rem;
  }

  :global(html.dark) .direction,
  :global(html[data-theme="dark"]) .direction {
    background: rgba(148, 163, 184, 0.22);
    color: #e2e8f0;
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

  :global(html.dark) .diff,
  :global(html[data-theme="dark"]) .diff {
    color: #fbbf24;
  }

  .accounts {
    min-width: 0;
    font-size: 0.82rem;
    color: var(--text-color-lighter);
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  .empty {
    margin: 0;
    padding: 0.75rem;
    border: 1px dashed var(--border);
    border-radius: 6px;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
