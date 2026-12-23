<!-- OrangeCount original component. Budget and recurring transaction workbench backed by /api/v1/budget. -->
<script lang="ts">
  import { onMount } from "svelte";
  import type { AdapterClient } from "../adapter-client";

  export let adapter: AdapterClient;

  interface BudgetRule {
    account: string;
    period: string;
    limit: number;
    currency: string;
  }

  interface RecurringTemplate {
    id: string;
    name: string;
    day: number;
    payee: string;
    narration: string;
    from_account: string;
    to_account: string;
    amount: number;
    currency: string;
    tags?: string[];
  }

  interface BudgetConfig {
    budgets: BudgetRule[];
    recurring: RecurringTemplate[];
  }

  interface BudgetItem {
    account: string;
    period: string;
    limit: number;
    actual: number;
    remaining: number;
    usage_pct: number;
    currency: string;
    status: string;
  }

  interface RecurringItem {
    id: string;
    name: string;
    day: number;
    payee: string;
    narration: string;
    from_account: string;
    to_account: string;
    amount: number;
    currency: string;
    tags?: string[];
    already_posted: boolean;
    suggested_date: string;
    preview_directive: string;
  }

  interface BudgetReportData {
    month: string;
    items: BudgetItem[];
    recurring: RecurringItem[];
    total_monthly_budget: number;
    total_used: number;
    total_remaining: number;
    total_monthly_usage_pct: number;
  }

  interface BudgetResponse {
    snapshot_id: string;
    has_config: boolean;
    report: BudgetReportData;
  }

  interface ConfigSaveResponse {
    saved: boolean;
    has_config: boolean;
    file: string;
    config: BudgetConfig;
  }

  interface CommitResponse {
    snapshot_id: string;
    written: number;
    count: number;
    month: string;
    target?: string;
    template_ids?: string[];
    skipped?: string[];
  }

  type StatusKey = "ok" | "warning" | "exceeded";
  type FormKind = "budget" | "recurring";

  let payload: BudgetResponse | null = null;
  let month = "";
  let loading = true;
  let saving = false;
  let committing = false;
  let error = "";
  let actionError = "";
  let actionStatus = "";
  let activeForm: FormKind | null = null;
  let selectedIDs: string[] = [];

  let budgetAccount = "";
  let budgetPeriod = "monthly";
  let budgetLimit = "";
  let budgetCurrency = "";

  let recurringID = "";
  let recurringName = "";
  let recurringDay = "1";
  let recurringPayee = "";
  let recurringNarration = "";
  let recurringFrom = "";
  let recurringTo = "";
  let recurringAmount = "";
  let recurringCurrency = "";
  let recurringTags = "";

  function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
  }

  function isBudgetResponse(value: unknown): value is BudgetResponse {
    if (!isRecord(value)) return false;
    if (typeof value.snapshot_id !== "string" || typeof value.has_config !== "boolean") return false;
    const report = value.report;
    if (!isRecord(report)) return false;
    return typeof report.month === "string"
      && Array.isArray(report.items)
      && Array.isArray(report.recurring)
      && typeof report.total_monthly_budget === "number"
      && typeof report.total_used === "number"
      && typeof report.total_remaining === "number"
      && typeof report.total_monthly_usage_pct === "number";
  }

  async function parseJson<T>(response: Response, context: string): Promise<T> {
    const raw = await response.text();
    let parsed: unknown = {};
    if (raw.trim() !== "") {
      try {
        parsed = JSON.parse(raw) as unknown;
      } catch {
        throw new Error(context + ": expected JSON response");
      }
    }
    if (!response.ok) {
      const message = isRecord(parsed) && typeof parsed.error === "string" && parsed.error.trim() !== ""
        ? parsed.error
        : context + " (" + String(response.status) + (response.statusText ? " " + response.statusText : "") + ")";
      throw new Error(message);
    }
    return parsed as T;
  }

  async function load(showLoading = true): Promise<void> {
    if (showLoading) {
      loading = true;
      actionStatus = "";
      actionError = "";
    }
    error = "";
    try {
      const trimmed = month.trim();
      const url = trimmed === "" ? "/api/v1/budget" : "/api/v1/budget?month=" + encodeURIComponent(trimmed);
      const response = await fetch(url, { headers: { Accept: "application/json" } });
      const data = await parseJson<unknown>(response, "Budget request failed");
      if (!isBudgetResponse(data)) throw new Error("Invalid budget response");
      payload = data;
      if (data.report.month !== "") month = data.report.month;
      selectedIDs = [];
      const fallbackCurrency = inferCurrency();
      if (budgetCurrency.trim() === "") budgetCurrency = fallbackCurrency;
      if (recurringCurrency.trim() === "") recurringCurrency = fallbackCurrency;
    } catch (failure) {
      error = failure instanceof Error ? failure.message : "Budget report could not be loaded.";
    } finally {
      loading = false;
    }
  }

  function inferCurrency(): string {
    const report = payload?.report;
    if (!report) return "USD";
    for (const item of report.items) {
      if (item.currency.trim() !== "") return item.currency.trim();
    }
    for (const item of report.recurring) {
      if (item.currency.trim() !== "") return item.currency.trim();
    }
    return "USD";
  }

  $: report = payload?.report ?? null;
  $: currencies = (() => {
    const found = new Set<string>();
    if (report) {
      for (const item of report.items) if (item.currency.trim() !== "") found.add(item.currency.trim());
      for (const item of report.recurring) if (item.currency.trim() !== "") found.add(item.currency.trim());
    }
    return [...found];
  })();
  $: primaryCurrency = currencies.length === 1 ? currencies[0] : "";
  $: overallStatus = (() => {
    if (!report) return "ok" as StatusKey;
    if (report.total_monthly_budget > 0) {
      if (report.total_monthly_usage_pct < 80) return "ok" as StatusKey;
      if (report.total_monthly_usage_pct <= 100) return "warning" as StatusKey;
      return "exceeded" as StatusKey;
    }
    return report.total_used > 0 ? "exceeded" as StatusKey : "ok" as StatusKey;
  })();
  $: pendingSelected = report
    ? report.recurring.filter((item) => !item.already_posted && selectedIDs.includes(item.id)).map((item) => item.id)
    : [];

  function clampPct(value: number): number {
    if (!Number.isFinite(value)) return 0;
    return Math.min(100, Math.max(0, value));
  }

  function formatPct(value: number): string {
    if (!Number.isFinite(value)) return "0.0%";
    return value.toFixed(1) + "%";
  }

  function formatAmount(value: number, currency: string): string {
    const numeric = Number.isFinite(value) ? value : 0;
    const formatted = numeric.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
    const code = currency.trim();
    return code === "" ? formatted : formatted + " " + code;
  }

  function statusClass(status: string): StatusKey {
    if (status === "warning" || status === "exceeded") return status;
    return "ok";
  }

  function statusLabel(status: string): string {
    const normalized = statusClass(status);
    if (normalized === "warning") return "Warning";
    if (normalized === "exceeded") return "Exceeded";
    return "OK";
  }

  function periodLabel(period: string): string {
    return period.toLowerCase() === "yearly" ? "Yearly" : "Monthly";
  }

  function toggleForm(kind: FormKind): void {
    actionError = "";
    if (activeForm === kind) {
      activeForm = null;
      return;
    }
    activeForm = kind;
    const fallback = inferCurrency();
    if (kind === "budget" && budgetCurrency.trim() === "") budgetCurrency = fallback;
    if (kind === "recurring" && recurringCurrency.trim() === "") recurringCurrency = fallback;
  }

  function resetBudgetForm(): void {
    budgetAccount = "";
    budgetPeriod = "monthly";
    budgetLimit = "";
    budgetCurrency = inferCurrency();
  }

  function resetRecurringForm(): void {
    recurringID = "";
    recurringName = "";
    recurringDay = "1";
    recurringPayee = "";
    recurringNarration = "";
    recurringFrom = "";
    recurringTo = "";
    recurringAmount = "";
    recurringCurrency = inferCurrency();
    recurringTags = "";
  }

  function templateFromItem(item: RecurringItem): RecurringTemplate {
    const template: RecurringTemplate = {
      id: item.id,
      name: item.name,
      day: item.day,
      payee: item.payee,
      narration: item.narration,
      from_account: item.from_account,
      to_account: item.to_account,
      amount: item.amount,
      currency: item.currency,
    };
    if (Array.isArray(item.tags) && item.tags.length > 0) template.tags = [...item.tags];
    return template;
  }

  function baseConfig(): BudgetConfig {
    const current = payload?.report;
    return {
      budgets: current
        ? current.items.map((item) => ({ account: item.account, period: item.period, limit: item.limit, currency: item.currency }))
        : [],
      recurring: current ? current.recurring.map(templateFromItem) : [],
    };
  }

  async function persistConfig(config: BudgetConfig, message: string): Promise<boolean> {
    if (saving) return false;
    saving = true;
    actionError = "";
    actionStatus = "";
    try {
      const response = await adapter.postJson<ConfigSaveResponse>("/api/v1/budget/config", config);
      await load(false);
      const file = response.file || "orangecount.budget.json";
      actionStatus = message + " Saved to " + file + ".";
      return true;
    } catch (failure) {
      actionError = failure instanceof Error ? failure.message : "Budget configuration could not be saved.";
      return false;
    } finally {
      saving = false;
    }
  }

  function parseTags(raw: string): string[] {
    return raw
      .split(/[\s,]+/)
      .map((tag) => tag.trim().replace(/^#+/, ""))
      .filter((tag) => tag !== "");
  }

  async function submitBudget(): Promise<void> {
    if (!payload || saving) return;
    const account = budgetAccount.trim();
    const limit = Number(budgetLimit.trim());
    const currency = budgetCurrency.trim();
    const period = budgetPeriod === "yearly" ? "yearly" : "monthly";
    actionError = "";
    if (account === "") {
      actionError = "Account is required.";
      return;
    }
    if (/[\r\n]/.test(budgetAccount)) {
      actionError = "Account must not contain newlines.";
      return;
    }
    if (!Number.isFinite(limit) || limit <= 0) {
      actionError = "Limit must be a positive number.";
      return;
    }
    if (currency === "" || /\s/.test(currency)) {
      actionError = "Currency is required and must not contain whitespace.";
      return;
    }
    const config = baseConfig();
    if (config.budgets.some((rule) => rule.account === account && rule.period.toLowerCase() === period)) {
      actionError = "A budget for " + account + " (" + period + ") already exists.";
      return;
    }
    config.budgets = [...config.budgets, { account, period, limit, currency }];
    const saved = await persistConfig(config, "Added budget for " + account + ".");
    if (saved) {
      activeForm = null;
      resetBudgetForm();
    }
  }

  async function deleteBudget(item: BudgetItem): Promise<void> {
    if (!payload || saving) return;
    const config = baseConfig();
    const period = item.period.toLowerCase();
    config.budgets = config.budgets.filter((rule) => !(rule.account === item.account && rule.period.toLowerCase() === period));
    await persistConfig(config, "Removed budget for " + item.account + ".");
  }

  async function submitRecurring(): Promise<void> {
    if (!payload || saving) return;
    const id = recurringID.trim();
    const day = Number(recurringDay.trim());
    const amount = Number(recurringAmount.trim());
    const currency = recurringCurrency.trim();
    const from = recurringFrom.trim();
    const to = recurringTo.trim();
    const name = recurringName.trim();
    const payee = recurringPayee.trim();
    const narration = recurringNarration.trim();
    actionError = "";
    if (id === "") {
      actionError = "Template ID is required.";
      return;
    }
    if (/[\r\n]/.test(recurringID)) {
      actionError = "Template ID must not contain newlines.";
      return;
    }
    if (!Number.isInteger(day) || day < 1 || day > 31) {
      actionError = "Day must be an integer between 1 and 31.";
      return;
    }
    if (!Number.isFinite(amount) || amount <= 0) {
      actionError = "Amount must be a positive number.";
      return;
    }
    if (currency === "" || /\s/.test(currency)) {
      actionError = "Currency is required and must not contain whitespace.";
      return;
    }
    if (from === "" || to === "") {
      actionError = "From and to accounts are required.";
      return;
    }
    if (from === to) {
      actionError = "From and to accounts must differ.";
      return;
    }
    if (/[\r\n]/.test(recurringName) || /[\r\n]/.test(recurringPayee) || /[\r\n]/.test(recurringNarration)) {
      actionError = "Name, payee and narration must not contain newlines.";
      return;
    }
    const config = baseConfig();
    if (config.recurring.some((template) => template.id === id)) {
      actionError = "A recurring template with id \"" + id + "\" already exists.";
      return;
    }
    const template: RecurringTemplate = {
      id,
      name,
      day,
      payee,
      narration,
      from_account: from,
      to_account: to,
      amount,
      currency,
    };
    const tags = parseTags(recurringTags);
    if (tags.length > 0) template.tags = tags;
    config.recurring = [...config.recurring, template];
    const saved = await persistConfig(config, "Added recurring template \"" + (name || id) + "\".");
    if (saved) {
      activeForm = null;
      resetRecurringForm();
    }
  }

  async function deleteRecurring(item: RecurringItem): Promise<void> {
    if (!payload || saving) return;
    const config = baseConfig();
    config.recurring = config.recurring.filter((template) => template.id !== item.id);
    const saved = await persistConfig(config, "Removed recurring template \"" + (item.name || item.id) + "\".");
    if (saved) selectedIDs = selectedIDs.filter((value) => value !== item.id);
  }

  function onToggleSelected(event: Event, id: string): void {
    const input = event.currentTarget as HTMLInputElement | null;
    const checked = input ? input.checked : false;
    selectedIDs = checked
      ? selectedIDs.includes(id) ? selectedIDs : [...selectedIDs, id]
      : selectedIDs.filter((value) => value !== id);
  }

  async function commitSelected(): Promise<void> {
    if (!payload || committing) return;
    const current = payload;
    const ids = current.report.recurring
      .filter((item) => !item.already_posted && selectedIDs.includes(item.id))
      .map((item) => item.id);
    actionError = "";
    actionStatus = "";
    if (ids.length === 0) {
      actionError = "Select at least one pending recurring template to post.";
      return;
    }
    committing = true;
    try {
      const response = await adapter.postJson<CommitResponse>("/api/v1/budget/recurring/commit", {
        snapshot_id: current.snapshot_id,
        template_ids: ids,
        month: month.trim() || current.report.month,
      });
      selectedIDs = [];
      await load(false);
      const skipped = response.skipped ?? [];
      const written = Number.isFinite(response.written) ? response.written : 0;
      const parts: string[] = [];
      if (written > 0) parts.push("Posted " + String(written) + " recurring transaction" + (written === 1 ? "" : "s"));
      if (skipped.length > 0) parts.push(String(skipped.length) + " skipped as already posted");
      actionStatus = parts.length > 0 ? parts.join(" · ") + "." : "No transactions needed to be posted.";
    } catch (failure) {
      actionError = failure instanceof Error ? failure.message : "Recurring transactions could not be posted.";
    } finally {
      committing = false;
    }
  }

  onMount(() => {
    void load(true);
  });
</script>

<section class="budget-workbench">
  <header class="bw-toolbar">
    <div class="bw-title">
      <h2>Budget</h2>
      <p class="bw-subtitle">Monthly limits and recurring transaction templates</p>
    </div>
    <div class="bw-controls">
      <label class="bw-month">
        <span>Month</span>
        <input type="month" bind:value={month} aria-label="Budget month" onchange={() => void load()} />
      </label>
      <button type="button" class="bw-btn" onclick={() => void load(true)} disabled={loading || saving || committing}>Refresh</button>
      <button type="button" class="bw-btn" class:active={activeForm === "budget"} onclick={() => toggleForm("budget")} disabled={saving || committing}>+ Add Budget</button>
      <button type="button" class="bw-btn" class:active={activeForm === "recurring"} onclick={() => toggleForm("recurring")} disabled={saving || committing}>+ Add Recurring</button>
    </div>
  </header>

  {#if activeForm === "budget"}
    <form class="bw-form" onsubmit={(event) => { event.preventDefault(); void submitBudget(); }}>
      <div class="bw-form-head">
        <h3>Add budget rule</h3>
        <button type="button" class="bw-link-btn" onclick={() => { activeForm = null; actionError = ""; }}>Close</button>
      </div>
      <div class="bw-form-grid">
        <label class="bw-field">
          <span>Account</span>
          <input bind:value={budgetAccount} placeholder="Expenses:Food" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>Period</span>
          <select bind:value={budgetPeriod}>
            <option value="monthly">Monthly</option>
            <option value="yearly">Yearly</option>
          </select>
        </label>
        <label class="bw-field">
          <span>Limit</span>
          <input bind:value={budgetLimit} inputmode="decimal" placeholder="500" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>Currency</span>
          <input bind:value={budgetCurrency} placeholder="USD" autocomplete="off" />
        </label>
      </div>
      <div class="bw-form-actions">
        <button type="submit" class="bw-btn primary" disabled={saving || committing}>{saving ? "Saving…" : "Save budget"}</button>
        <span class="bw-hint">Saves to orangecount.budget.json</span>
      </div>
    </form>
  {/if}

  {#if activeForm === "recurring"}
    <form class="bw-form" onsubmit={(event) => { event.preventDefault(); void submitRecurring(); }}>
      <div class="bw-form-head">
        <h3>Add recurring template</h3>
        <button type="button" class="bw-link-btn" onclick={() => { activeForm = null; actionError = ""; }}>Close</button>
      </div>
      <div class="bw-form-grid">
        <label class="bw-field">
          <span>Template ID</span>
          <input bind:value={recurringID} placeholder="rent" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>Name</span>
          <input bind:value={recurringName} placeholder="Monthly rent" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>Day of month</span>
          <input bind:value={recurringDay} inputmode="numeric" placeholder="1" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>Amount</span>
          <input bind:value={recurringAmount} inputmode="decimal" placeholder="1200" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>Currency</span>
          <input bind:value={recurringCurrency} placeholder="USD" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>Payee</span>
          <input bind:value={recurringPayee} placeholder="Landlord" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>Narration</span>
          <input bind:value={recurringNarration} placeholder="Monthly rent" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>From account</span>
          <input bind:value={recurringFrom} placeholder="Assets:Bank" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>To account</span>
          <input bind:value={recurringTo} placeholder="Expenses:Housing:Rent" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>Tags (comma separated)</span>
          <input bind:value={recurringTags} placeholder="housing, fixed" autocomplete="off" />
        </label>
      </div>
      <div class="bw-form-actions">
        <button type="submit" class="bw-btn primary" disabled={saving || committing}>{saving ? "Saving…" : "Save template"}</button>
        <span class="bw-hint">Saves to orangecount.budget.json</span>
      </div>
    </form>
  {/if}

  {#if actionError}
    <p class="bw-alert bw-alert-error" role="alert">{actionError}</p>
  {/if}
  {#if actionStatus}
    <p class="bw-alert bw-alert-success" role="status">{actionStatus}</p>
  {/if}

  {#if loading && !payload}
    <section class="bw-state" role="status">Loading budget report…</section>
  {:else if !payload}
    <section class="bw-state bw-state-error" role="alert">
      <p>{error || "Budget report could not be loaded."}</p>
      <button type="button" class="bw-btn" onclick={() => void load(true)}>Retry</button>
    </section>
  {:else if payload}
    {#if error}
      <p class="bw-alert bw-alert-error" role="alert">{error}</p>
    {/if}

    <section class="bw-kpi-grid" aria-label="Budget overview">
      <article class="bw-kpi">
        <span class="bw-kpi-label">Total monthly budget</span>
        <strong class="bw-kpi-value">{formatAmount(payload.report.total_monthly_budget, primaryCurrency)}</strong>
      </article>
      <article class="bw-kpi">
        <span class="bw-kpi-label">Spent this month</span>
        <strong class="bw-kpi-value">{formatAmount(payload.report.total_used, primaryCurrency)}</strong>
      </article>
      <article class="bw-kpi">
        <span class="bw-kpi-label">Remaining</span>
        <strong class="bw-kpi-value">{formatAmount(payload.report.total_remaining, primaryCurrency)}</strong>
      </article>
      <article class="bw-kpi bw-kpi-usage">
        <div class="bw-kpi-usage-top">
          <span class="bw-kpi-label">Overall usage</span>
          <strong class="bw-kpi-value">{formatPct(payload.report.total_monthly_usage_pct)}</strong>
        </div>
        <div
          class="bw-progress"
          role="progressbar"
          aria-label="Overall budget usage"
          aria-valuemin="0"
          aria-valuemax="100"
          aria-valuenow={clampPct(payload.report.total_monthly_usage_pct)}
        >
          <div class={`bw-progress-fill ${overallStatus}`} style={`width: ${clampPct(payload.report.total_monthly_usage_pct)}%`}></div>
        </div>
      </article>
    </section>

    <section class="bw-panel" aria-label="Category budgets">
      <div class="bw-section-head">
        <div class="bw-section-title">
          <h3>Category budgets</h3>
          <span class="bw-count">{payload.report.items.length}</span>
        </div>
        <span class="bw-file-state">{payload.has_config ? "orangecount.budget.json" : "Config not created yet"}</span>
      </div>
      {#if payload.report.items.length === 0}
        <p class="bw-empty">No budget rules yet. Use “+ Add Budget” to create one.</p>
      {:else}
        <div class="bw-budget-grid">
          {#each payload.report.items as item (item.account + "|" + item.period)}
            <article class={`bw-budget-card ${statusClass(item.status)}`}>
              <div class="bw-card-head">
                <div class="bw-card-title">
                  <h4>{item.account}</h4>
                  <span class="bw-period-pill">{periodLabel(item.period)}</span>
                </div>
                <div class="bw-card-actions">
                  <span class={`bw-status-badge bw-badge-${statusClass(item.status)}`}>{statusLabel(item.status)}</span>
                  <button
                    type="button"
                    class="bw-icon-btn danger"
                    title="Delete budget rule"
                    aria-label={`Delete budget for ${item.account}`}
                    onclick={() => void deleteBudget(item)}
                    disabled={saving || committing}
                  >×</button>
                </div>
              </div>
              <div class="bw-amounts">
                <span><strong>{formatAmount(item.actual, item.currency)}</strong> / {formatAmount(item.limit, item.currency)}</span>
                <span class="bw-pct">{formatPct(item.usage_pct)}</span>
              </div>
              <div
                class="bw-progress"
                role="progressbar"
                aria-label={`${item.account} budget usage`}
                aria-valuemin="0"
                aria-valuemax="100"
                aria-valuenow={clampPct(item.usage_pct)}
              >
                <div class={`bw-progress-fill ${statusClass(item.status)}`} style={`width: ${clampPct(item.usage_pct)}%`}></div>
              </div>
              <div class="bw-card-foot">
                Remaining {formatAmount(item.remaining, item.currency)}
              </div>
            </article>
          {/each}
        </div>
      {/if}
    </section>

    <section class="bw-panel" aria-label="Recurring transaction templates">
      <div class="bw-section-head">
        <div class="bw-section-title">
          <h3>Recurring transactions</h3>
          <span class="bw-count">{payload.report.recurring.length}</span>
        </div>
        <div class="bw-section-actions">
          {#if pendingSelected.length > 0}
            <span class="bw-selected">{pendingSelected.length} selected</span>
          {/if}
          <button
            type="button"
            class="bw-btn primary"
            onclick={() => void commitSelected()}
            disabled={committing || saving || pendingSelected.length === 0}
          >{committing ? "Posting…" : "Post Selected"}</button>
        </div>
      </div>
      {#if payload.report.recurring.length === 0}
        <p class="bw-empty">No recurring templates yet. Use “+ Add Recurring” to create one.</p>
      {:else}
        <div class="bw-recurring-list">
          {#each payload.report.recurring as item (item.id)}
            <article class:posted={item.already_posted} class="bw-recurring-row">
              <div class="bw-recurring-main">
                <label class="bw-check">
                  <input
                    type="checkbox"
                    checked={selectedIDs.includes(item.id)}
                    disabled={item.already_posted || committing || saving}
                    aria-label={`Select recurring template ${item.name || item.id}`}
                    onchange={(event) => onToggleSelected(event, item.id)}
                  />
                </label>
                <div class="bw-recurring-info">
                  <div class="bw-recurring-name">
                    <strong>{item.name || item.id}</strong>
                    <span class={`bw-status-badge ${item.already_posted ? "bw-badge-posted" : "bw-badge-pending"}`}>
                      {item.already_posted ? "Posted" : "Pending"}
                    </span>
                  </div>
                  <div class="bw-recurring-meta">
                    <span>Day {item.day}</span>
                    <span>{formatAmount(item.amount, item.currency)}</span>
                    <span class="bw-flow">{item.from_account} → {item.to_account}</span>
                    {#if item.payee !== ""}<span>{item.payee}</span>{/if}
                    {#if item.suggested_date !== "" && !item.already_posted}<span>Suggested {item.suggested_date}</span>{/if}
                  </div>
                </div>
                <div class="bw-recurring-actions">
                  <button
                    type="button"
                    class="bw-icon-btn danger"
                    title="Delete recurring template"
                    aria-label={`Delete recurring template ${item.name || item.id}`}
                    onclick={() => void deleteRecurring(item)}
                    disabled={saving || committing}
                  >×</button>
                </div>
              </div>
              {#if !item.already_posted && selectedIDs.includes(item.id)}
                <div class="bw-preview">
                  <div class="bw-preview-title">Ledger preview · {item.suggested_date}</div>
                  <pre class="bw-preview-code">{item.preview_directive}</pre>
                </div>
              {/if}
            </article>
          {/each}
        </div>
      {/if}
    </section>
  {/if}
</section>

<style>
  .budget-workbench {
    --bw-ok: var(--green, light-dark(hsl(145deg 60% 36%), hsl(145deg 55% 55%)));
    --bw-warn: light-dark(hsl(36deg 92% 42%), hsl(38deg 95% 62%));
    --bw-danger: light-dark(hsl(344deg 72% 45%), hsl(346deg 82% 66%));
    --bw-radius: 12px;
    display: flex;
    flex-direction: column;
    gap: 1.25rem;
    padding: 1.25rem;
    color: var(--text-color);
    background: var(--background);
  }

  .bw-toolbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.85rem;
  }

  .bw-title h2 {
    margin: 0;
    font-size: 1.35rem;
    color: var(--heading-color, var(--text-color));
  }

  .bw-subtitle {
    margin: 0.2rem 0 0;
    font-size: 0.85rem;
    color: var(--text-color-lighter);
  }

  .bw-controls {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 0.5rem;
  }

  .bw-month {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.72rem;
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--text-color-lighter);
  }

  .budget-workbench input,
  .budget-workbench select {
    font: inherit;
    font-size: 0.875rem;
    color: var(--text-color);
    background: var(--background);
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 0.45rem 0.6rem;
    min-height: 2.1rem;
    box-sizing: border-box;
  }

  .budget-workbench input:focus,
  .budget-workbench select:focus {
    outline: 2px solid var(--link-color);
    outline-offset: 1px;
    border-color: var(--link-color);
  }

  .budget-workbench input[type="checkbox"] {
    min-height: auto;
    padding: 0;
    accent-color: var(--link-color);
  }

  .bw-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0.35rem;
    padding: 0.45rem 0.85rem;
    min-height: 2.1rem;
    font: inherit;
    font-size: 0.85rem;
    font-weight: 600;
    line-height: 1.2;
    color: var(--button-color);
    background: var(--button-background);
    border: 1px solid var(--border-darker);
    border-radius: 8px;
    cursor: pointer;
    transition: border-color 140ms ease, background 140ms ease, opacity 140ms ease;
  }

  .bw-btn:hover:not(:disabled) {
    border-color: var(--link-color);
  }

  .bw-btn.active {
    box-shadow: inset 0 0 0 2px var(--link-color);
    background: var(--background-darkest);
  }

  .bw-btn.primary {
    color: var(--header-color, #fff);
    background: var(--header-background);
    border-color: var(--header-background);
  }

  .bw-btn.primary:hover:not(:disabled) {
    filter: brightness(1.06);
    border-color: var(--header-background);
  }

  .bw-btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .bw-form {
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
    padding: 1rem;
    background: var(--background-darker);
    border: 1px solid var(--border);
    border-radius: var(--bw-radius);
  }

  .bw-form-head,
  .bw-section-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
  }

  .bw-form-head h3,
  .bw-section-title h3 {
    margin: 0;
    font-size: 1rem;
    color: var(--heading-color, var(--text-color));
  }

  .bw-link-btn {
    padding: 0.2rem 0.4rem;
    font: inherit;
    font-size: 0.8rem;
    color: var(--link-color);
    background: transparent;
    border: none;
    cursor: pointer;
  }

  .bw-link-btn:hover {
    color: var(--link-hover-color, var(--link-color));
    text-decoration: underline;
  }

  .bw-form-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
    gap: 0.75rem;
  }

  .bw-field {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
  }

  .bw-field > span {
    font-size: 0.72rem;
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--text-color-lighter);
  }

  .bw-field input,
  .bw-field select {
    width: 100%;
  }

  .bw-form-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.75rem;
  }

  .bw-hint,
  .bw-file-state,
  .bw-selected {
    font-size: 0.78rem;
    color: var(--text-color-lighter);
  }

  .bw-alert {
    margin: 0;
    padding: 0.65rem 0.85rem;
    font-size: 0.85rem;
    background: var(--background-darker);
    border: 1px solid var(--border);
    border-left-width: 4px;
    border-radius: 8px;
  }

  .bw-alert-error {
    color: var(--error, var(--bw-danger));
    border-left-color: var(--bw-danger);
  }

  .bw-alert-success {
    color: var(--bw-ok);
    border-left-color: var(--bw-ok);
  }

  .bw-state {
    padding: 1.5rem;
    text-align: center;
    background: var(--background-darker);
    border: 1px solid var(--border);
    border-radius: var(--bw-radius);
    color: var(--text-color-lighter);
  }

  .bw-state-error {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.75rem;
    color: var(--error, var(--bw-danger));
  }

  .bw-state-error p {
    margin: 0;
  }

  .bw-kpi-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
    gap: 0.85rem;
  }

  .bw-kpi {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
    padding: 1rem;
    background: var(--background-darker);
    border: 1px solid var(--border);
    border-radius: var(--bw-radius);
  }

  .bw-kpi-label {
    font-size: 0.72rem;
    font-weight: 600;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--text-color-lighter);
  }

  .bw-kpi-value {
    font-size: 1.4rem;
    font-weight: 650;
    font-variant-numeric: tabular-nums;
    color: var(--heading-color, var(--text-color));
  }

  .bw-kpi-usage-top {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
  }

  .bw-kpi-usage .bw-kpi-value {
    font-size: 1.1rem;
  }

  .bw-progress {
    position: relative;
    height: 9px;
    overflow: hidden;
    background: var(--background-darkest);
    border-radius: 999px;
  }

  .bw-progress-fill {
    height: 100%;
    border-radius: inherit;
    background: var(--bw-ok);
    transition: width 180ms ease;
  }

  .bw-progress-fill.ok {
    background: var(--bw-ok);
  }

  .bw-progress-fill.warning {
    background: var(--bw-warn);
  }

  .bw-progress-fill.exceeded {
    background: var(--bw-danger);
  }

  .bw-panel {
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
    padding: 1rem;
    background: var(--background-darker);
    border: 1px solid var(--border);
    border-radius: var(--bw-radius);
  }

  .bw-section-title,
  .bw-section-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
  }

  .bw-count {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 1.4rem;
    padding: 0.05rem 0.45rem;
    font-size: 0.72rem;
    font-weight: 700;
    color: var(--text-color-lighter);
    background: var(--background-darkest);
    border-radius: 999px;
  }

  .bw-empty {
    margin: 0;
    padding: 1rem;
    font-size: 0.85rem;
    text-align: center;
    color: var(--text-color-lighter);
    border: 1px dashed var(--border-darker);
    border-radius: 8px;
  }

  .bw-budget-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
    gap: 0.85rem;
  }

  .bw-budget-card {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    padding: 0.9rem;
    background: var(--background);
    border: 1px solid var(--border);
    border-left: 4px solid var(--bw-ok);
    border-radius: 10px;
  }

  .bw-budget-card.warning {
    border-left-color: var(--bw-warn);
  }

  .bw-budget-card.exceeded {
    border-left-color: var(--bw-danger);
  }

  .bw-card-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 0.5rem;
  }

  .bw-card-title {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.4rem;
    min-width: 0;
  }

  .bw-card-title h4 {
    margin: 0;
    font-size: 0.92rem;
    font-weight: 650;
    color: var(--heading-color, var(--text-color));
    overflow-wrap: anywhere;
  }

  .bw-period-pill {
    padding: 0.1rem 0.45rem;
    font-size: 0.68rem;
    font-weight: 600;
    letter-spacing: 0.03em;
    text-transform: uppercase;
    color: var(--text-color-lighter);
    background: var(--background-darkest);
    border-radius: 999px;
  }

  .bw-card-actions {
    display: flex;
    align-items: center;
    gap: 0.35rem;
    flex-shrink: 0;
  }

  .bw-status-badge {
    display: inline-flex;
    align-items: center;
    padding: 0.12rem 0.5rem;
    font-size: 0.68rem;
    font-weight: 700;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    background: var(--background-darkest);
    border: 1px solid currentColor;
    border-radius: 999px;
    white-space: nowrap;
  }

  .bw-badge-ok,
  .bw-badge-posted {
    color: var(--bw-ok);
  }

  .bw-badge-warning {
    color: var(--bw-warn);
  }

  .bw-badge-exceeded {
    color: var(--bw-danger);
  }

  .bw-badge-pending {
    color: var(--bw-warn);
  }

  .bw-amounts {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    font-size: 0.82rem;
    font-variant-numeric: tabular-nums;
    color: var(--text-color-lighter);
  }

  .bw-amounts strong {
    color: var(--text-color);
  }

  .bw-pct {
    font-weight: 700;
    color: var(--text-color);
  }

  .bw-card-foot {
    font-size: 0.78rem;
    color: var(--text-color-lighter);
    font-variant-numeric: tabular-nums;
  }

  .bw-icon-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 1.7rem;
    height: 1.7rem;
    padding: 0;
    font: inherit;
    font-size: 1rem;
    line-height: 1;
    color: var(--text-color-lighter);
    background: transparent;
    border: 1px solid transparent;
    border-radius: 6px;
    cursor: pointer;
  }

  .bw-icon-btn:hover:not(:disabled) {
    color: var(--text-color);
    background: var(--background-darkest);
    border-color: var(--border);
  }

  .bw-icon-btn.danger:hover:not(:disabled) {
    color: var(--bw-danger);
    border-color: var(--bw-danger);
  }

  .bw-icon-btn:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }

  .bw-recurring-list {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }

  .bw-recurring-row {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    padding: 0.8rem 0.9rem;
    background: var(--background);
    border: 1px solid var(--border);
    border-radius: 10px;
  }

  .bw-recurring-row.posted {
    opacity: 0.82;
  }

  .bw-recurring-main {
    display: flex;
    align-items: flex-start;
    gap: 0.65rem;
  }

  .bw-check {
    display: flex;
    align-items: center;
    padding-top: 0.15rem;
  }

  .bw-recurring-info {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 0.35rem;
    min-width: 0;
  }

  .bw-recurring-name {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
  }

  .bw-recurring-name strong {
    font-size: 0.92rem;
    color: var(--heading-color, var(--text-color));
    overflow-wrap: anywhere;
  }

  .bw-recurring-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem 0.9rem;
    font-size: 0.78rem;
    color: var(--text-color-lighter);
    font-variant-numeric: tabular-nums;
  }

  .bw-flow {
    font-family: var(--font-family-monospaced, monospace);
    overflow-wrap: anywhere;
  }

  .bw-recurring-actions {
    display: flex;
    align-items: center;
    flex-shrink: 0;
  }

  .bw-preview {
    margin-left: 1.65rem;
    padding: 0.7rem 0.8rem;
    background: var(--code-background, var(--background-darker));
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .bw-preview-title {
    margin-bottom: 0.4rem;
    font-size: 0.72rem;
    font-weight: 700;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--text-color-lighter);
  }

  .bw-preview-code {
    margin: 0;
    font-family: var(--font-family-monospaced, monospace);
    font-size: 0.78rem;
    line-height: 1.45;
    color: var(--text-color);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }

  @media (max-width: 640px) {
    .budget-workbench {
      padding: 0.85rem;
    }

    .bw-kpi-value {
      font-size: 1.2rem;
    }

    .bw-preview {
      margin-left: 0;
    }
  }
</style>
