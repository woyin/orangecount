<!-- OrangeCount original component. Budget and recurring transaction workbench backed by /api/v1/budget. -->
<script lang="ts">
  import { onMount } from "svelte";
  import type { AdapterClient } from "../adapter-client";

  export let adapter: AdapterClient;
  export let locale = "en";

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
  type RawNumber = number | string | null | undefined;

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

  $: zh = locale === "zh-CN";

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

  function intlLocale(): string {
    return locale === "zh-CN" ? "zh-CN" : "en-US";
  }

  function groupDigits(intPart: string): string {
    return intPart.replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  }

  /** Format a possibly huge exact fraction string without precision loss. */
  function formatFraction(raw: string, digits: number): string | null {
    const match = raw.trim().match(/^([+-]?)(\d+)\s*\/\s*([+-]?)(\d+)$/);
    if (!match) return null;
    const signA = match[1] === "-" ? -1 : 1;
    const signB = match[3] === "-" ? -1 : 1;
    let numerator = BigInt(match[2]);
    let denominator = BigInt(match[4]);
    if (denominator === 0n) return null;
    const negative = signA * signB < 0;
    if (numerator < 0n) numerator = -numerator;
    if (denominator < 0n) denominator = -denominator;
    const safeDigits = Math.max(0, Math.min(6, digits));
    const scale = 10n ** BigInt(safeDigits);
    const scaled = (numerator * scale + denominator / 2n) / denominator;
    const negativeFinal = negative && scaled !== 0n;
    const text = scaled.toString().padStart(safeDigits + 1, "0");
    const intPart = safeDigits > 0 ? text.slice(0, text.length - safeDigits) : text;
    const fracPart = safeDigits > 0 ? text.slice(text.length - safeDigits) : "";
    const prefix = negativeFinal ? "-" : "";
    return prefix + groupDigits(intPart) + (safeDigits > 0 ? "." + fracPart : "");
  }

  function formatMoney(val: RawNumber, digits = 2): string {
    const rawText = val === null || val === undefined ? "" : String(val);
    if (typeof val === "string" && val.includes("/")) {
      const exact = formatFraction(val, digits);
      if (exact !== null) return exact;
    }
    let numeric = typeof val === "number" ? val : Number(rawText);
    if (!Number.isFinite(numeric)) numeric = 0;
    try {
      return new Intl.NumberFormat(intlLocale(), {
        minimumFractionDigits: digits,
        maximumFractionDigits: digits,
      }).format(numeric);
    } catch {
      return numeric.toFixed(digits);
    }
  }

  function formatPct(value: RawNumber): string {
    const rawText = value === null || value === undefined ? "0" : String(value);
    if (typeof value === "string" && value.includes("/")) {
      const exact = formatFraction(value, 1);
      if (exact !== null) return exact + "%";
    }
    const numeric = typeof value === "number" ? value : Number(rawText);
    if (!Number.isFinite(numeric)) return "0.0%";
    try {
      return new Intl.NumberFormat(intlLocale(), {
        minimumFractionDigits: 1,
        maximumFractionDigits: 1,
      }).format(numeric) + "%";
    } catch {
      return numeric.toFixed(1) + "%";
    }
  }

  function rawText(value: RawNumber): string {
    return value === null || value === undefined ? "" : String(value);
  }

  async function parseJson<T>(response: Response, context: string): Promise<T> {
    const raw = await response.text();
    let parsed: unknown = {};
    if (raw.trim() !== "") {
      try {
        parsed = JSON.parse(raw) as unknown;
      } catch {
        throw new Error(context + (zh ? "：响应不是有效的 JSON" : ": expected JSON response"));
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
      const data = await parseJson<unknown>(response, zh ? "预算请求失败" : "Budget request failed");
      if (!isBudgetResponse(data)) throw new Error(zh ? "预算响应格式无效" : "Invalid budget response");
      payload = data;
      if (data.report.month !== "") month = data.report.month;
      selectedIDs = [];
      const fallbackCurrency = inferCurrency();
      if (budgetCurrency.trim() === "") budgetCurrency = fallbackCurrency;
      if (recurringCurrency.trim() === "") recurringCurrency = fallbackCurrency;
    } catch (failure) {
      error = failure instanceof Error ? failure.message : (zh ? "预算报表加载失败。" : "Budget report could not be loaded.");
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

  function statusClass(status: string): StatusKey {
    if (status === "warning" || status === "exceeded") return status;
    return "ok";
  }

  function statusLabel(status: string): string {
    const normalized = statusClass(status);
    if (normalized === "warning") return zh ? "预警" : "Warning";
    if (normalized === "exceeded") return zh ? "超支" : "Exceeded";
    return zh ? "正常" : "OK";
  }

  function periodLabel(period: string): string {
    if (period.toLowerCase() === "yearly") return zh ? "每年" : "Yearly";
    return zh ? "每月" : "Monthly";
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
      actionStatus = zh ? message + "已保存至 " + file + "。" : message + " Saved to " + file + ".";
      return true;
    } catch (failure) {
      actionError = failure instanceof Error ? failure.message : (zh ? "预算配置保存失败。" : "Budget configuration could not be saved.");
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
      actionError = zh ? "请填写账户。" : "Account is required.";
      return;
    }
    if (/[\r\n]/.test(budgetAccount)) {
      actionError = zh ? "账户不能包含换行符。" : "Account must not contain newlines.";
      return;
    }
    if (!Number.isFinite(limit) || limit <= 0) {
      actionError = zh ? "限额必须是正数。" : "Limit must be a positive number.";
      return;
    }
    if (currency === "" || /\s/.test(currency)) {
      actionError = zh ? "请填写币种，且不能包含空白字符。" : "Currency is required and must not contain whitespace.";
      return;
    }
    const config = baseConfig();
    if (config.budgets.some((rule) => rule.account === account && rule.period.toLowerCase() === period)) {
      actionError = zh
        ? account + "（" + periodLabel(period) + "）已有预算规则。"
        : "A budget for " + account + " (" + period + ") already exists.";
      return;
    }
    config.budgets = [...config.budgets, { account, period, limit, currency }];
    const saved = await persistConfig(config, zh ? "已为 " + account + " 新增预算。" : "Added budget for " + account + ".");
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
    await persistConfig(config, zh ? "已移除 " + item.account + " 的预算。" : "Removed budget for " + item.account + ".");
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
      actionError = zh ? "请填写模板 ID。" : "Template ID is required.";
      return;
    }
    if (/[\r\n]/.test(recurringID)) {
      actionError = zh ? "模板 ID 不能包含换行符。" : "Template ID must not contain newlines.";
      return;
    }
    if (!Number.isInteger(day) || day < 1 || day > 31) {
      actionError = zh ? "日期必须是 1 到 31 之间的整数。" : "Day must be an integer between 1 and 31.";
      return;
    }
    if (!Number.isFinite(amount) || amount <= 0) {
      actionError = zh ? "金额必须是正数。" : "Amount must be a positive number.";
      return;
    }
    if (currency === "" || /\s/.test(currency)) {
      actionError = zh ? "请填写币种，且不能包含空白字符。" : "Currency is required and must not contain whitespace.";
      return;
    }
    if (from === "" || to === "") {
      actionError = zh ? "请填写转出账户和转入账户。" : "From and to accounts are required.";
      return;
    }
    if (from === to) {
      actionError = zh ? "转出账户与转入账户不能相同。" : "From and to accounts must differ.";
      return;
    }
    if (/[\r\n]/.test(recurringName) || /[\r\n]/.test(recurringPayee) || /[\r\n]/.test(recurringNarration)) {
      actionError = zh
        ? "名称、交易对方和备注不能包含换行符。"
        : "Name, payee and narration must not contain newlines.";
      return;
    }
    const config = baseConfig();
    if (config.recurring.some((template) => template.id === id)) {
      actionError = zh
        ? "已存在 ID 为“" + id + "”的周期交易模板。"
        : "A recurring template with id \"" + id + "\" already exists.";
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
    const label = name || id;
    const saved = await persistConfig(
      config,
      zh ? "已新增周期交易模板“" + label + "”。" : "Added recurring template \"" + label + "\".",
    );
    if (saved) {
      activeForm = null;
      resetRecurringForm();
    }
  }

  async function deleteRecurring(item: RecurringItem): Promise<void> {
    if (!payload || saving) return;
    const config = baseConfig();
    config.recurring = config.recurring.filter((template) => template.id !== item.id);
    const label = item.name || item.id;
    const saved = await persistConfig(
      config,
      zh ? "已移除周期交易模板“" + label + "”。" : "Removed recurring template \"" + label + "\".",
    );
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
      actionError = zh ? "请至少选择一项待入账的周期交易模板。" : "Select at least one pending recurring template to post.";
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
      if (written > 0) {
        parts.push(zh ? "已入账 " + String(written) + " 笔周期交易" : "Posted " + String(written) + " recurring transaction" + (written === 1 ? "" : "s"));
      }
      if (skipped.length > 0) {
        parts.push(zh ? String(skipped.length) + " 笔因已入账而跳过" : String(skipped.length) + " skipped as already posted");
      }
      actionStatus = parts.length > 0
        ? parts.join(" · ") + (zh ? "。" : ".")
        : (zh ? "没有需要入账的交易。" : "No transactions needed to be posted.");
    } catch (failure) {
      actionError = failure instanceof Error ? failure.message : (zh ? "周期交易入账失败。" : "Recurring transactions could not be posted.");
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
      <h2>{zh ? "预算" : "Budget"}</h2>
      <p class="bw-subtitle">{zh ? "月度限额与周期交易模板" : "Monthly limits and recurring transaction templates"}</p>
    </div>
    <div class="bw-controls">
      <label class="bw-month">
        <span>{zh ? "月份" : "Month"}</span>
        <input type="month" bind:value={month} aria-label={zh ? "预算月份" : "Budget month"} onchange={() => void load()} />
      </label>
      <button type="button" class="bw-btn" onclick={() => void load(true)} disabled={loading || saving || committing}>{zh ? "刷新" : "Refresh"}</button>
      <button type="button" class="bw-btn" class:active={activeForm === "budget"} onclick={() => toggleForm("budget")} disabled={saving || committing}>{zh ? "+ 新增预算" : "+ Add Budget"}</button>
      <button type="button" class="bw-btn" class:active={activeForm === "recurring"} onclick={() => toggleForm("recurring")} disabled={saving || committing}>{zh ? "+ 新增周期交易" : "+ Add Recurring"}</button>
    </div>
  </header>

  {#if activeForm === "budget"}
    <form class="bw-form" onsubmit={(event) => { event.preventDefault(); void submitBudget(); }}>
      <div class="bw-form-head">
        <h3>{zh ? "新增预算规则" : "Add budget rule"}</h3>
        <button type="button" class="bw-link-btn" onclick={() => { activeForm = null; actionError = ""; }}>{zh ? "关闭" : "Close"}</button>
      </div>
      <div class="bw-form-grid">
        <label class="bw-field">
          <span>{zh ? "账户" : "Account"}</span>
          <input bind:value={budgetAccount} placeholder={zh ? "Expenses:Food" : "Expenses:Food"} autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "周期" : "Period"}</span>
          <select bind:value={budgetPeriod}>
            <option value="monthly">{zh ? "每月" : "Monthly"}</option>
            <option value="yearly">{zh ? "每年" : "Yearly"}</option>
          </select>
        </label>
        <label class="bw-field">
          <span>{zh ? "限额" : "Limit"}</span>
          <input bind:value={budgetLimit} inputmode="decimal" placeholder="500" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "币种" : "Currency"}</span>
          <input bind:value={budgetCurrency} placeholder="USD" autocomplete="off" />
        </label>
      </div>
      <div class="bw-form-actions">
        <button type="submit" class="bw-btn primary" disabled={saving || committing}>{saving ? (zh ? "保存中…" : "Saving…") : (zh ? "保存预算" : "Save budget")}</button>
        <span class="bw-hint">{zh ? "保存至 orangecount.budget.json" : "Saves to orangecount.budget.json"}</span>
      </div>
    </form>
  {/if}

  {#if activeForm === "recurring"}
    <form class="bw-form" onsubmit={(event) => { event.preventDefault(); void submitRecurring(); }}>
      <div class="bw-form-head">
        <h3>{zh ? "新增周期交易模板" : "Add recurring template"}</h3>
        <button type="button" class="bw-link-btn" onclick={() => { activeForm = null; actionError = ""; }}>{zh ? "关闭" : "Close"}</button>
      </div>
      <div class="bw-form-grid">
        <label class="bw-field">
          <span>{zh ? "模板 ID" : "Template ID"}</span>
          <input bind:value={recurringID} placeholder="rent" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "名称" : "Name"}</span>
          <input bind:value={recurringName} placeholder={zh ? "每月房租" : "Monthly rent"} autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "每月日期" : "Day of month"}</span>
          <input bind:value={recurringDay} inputmode="numeric" placeholder="1" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "金额" : "Amount"}</span>
          <input bind:value={recurringAmount} inputmode="decimal" placeholder="1200" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "币种" : "Currency"}</span>
          <input bind:value={recurringCurrency} placeholder="USD" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "交易对方" : "Payee"}</span>
          <input bind:value={recurringPayee} placeholder={zh ? "房东" : "Landlord"} autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "备注" : "Narration"}</span>
          <input bind:value={recurringNarration} placeholder={zh ? "每月房租" : "Monthly rent"} autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "转出账户" : "From account"}</span>
          <input bind:value={recurringFrom} placeholder={zh ? "Assets:Bank" : "Assets:Bank"} autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "转入账户" : "To account"}</span>
          <input bind:value={recurringTo} placeholder="Expenses:Housing:Rent" autocomplete="off" />
        </label>
        <label class="bw-field">
          <span>{zh ? "标签（逗号分隔）" : "Tags (comma separated)"}</span>
          <input bind:value={recurringTags} placeholder={zh ? "housing, fixed" : "housing, fixed"} autocomplete="off" />
        </label>
      </div>
      <div class="bw-form-actions">
        <button type="submit" class="bw-btn primary" disabled={saving || committing}>{saving ? (zh ? "保存中…" : "Saving…") : (zh ? "保存模板" : "Save template")}</button>
        <span class="bw-hint">{zh ? "保存至 orangecount.budget.json" : "Saves to orangecount.budget.json"}</span>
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
    <section class="bw-state" role="status">{zh ? "正在加载预算报表…" : "Loading budget report…"}</section>
  {:else if !payload}
    <section class="bw-state bw-state-error" role="alert">
      <p>{error || (zh ? "预算报表加载失败。" : "Budget report could not be loaded.")}</p>
      <button type="button" class="bw-btn" onclick={() => void load(true)}>{zh ? "重试" : "Retry"}</button>
    </section>
  {:else if payload}
    {#if error}
      <p class="bw-alert bw-alert-error" role="alert">{error}</p>
    {/if}

    <section class="bw-kpi-grid" aria-label={zh ? "预算概览" : "Budget overview"}>
      <article class="bw-kpi">
        <span class="bw-kpi-label">{zh ? "月度预算总额" : "Total monthly budget"}</span>
        <strong class="bw-kpi-value" title={rawText(payload.report.total_monthly_budget)}>{formatMoney(payload.report.total_monthly_budget, 2)}{primaryCurrency ? " " + primaryCurrency : ""}</strong>
      </article>
      <article class="bw-kpi">
        <span class="bw-kpi-label">{zh ? "本月已用" : "Spent this month"}</span>
        <strong class="bw-kpi-value" title={rawText(payload.report.total_used)}>{formatMoney(payload.report.total_used, 2)}{primaryCurrency ? " " + primaryCurrency : ""}</strong>
      </article>
      <article class="bw-kpi">
        <span class="bw-kpi-label">{zh ? "剩余" : "Remaining"}</span>
        <strong class="bw-kpi-value" title={rawText(payload.report.total_remaining)}>{formatMoney(payload.report.total_remaining, 2)}{primaryCurrency ? " " + primaryCurrency : ""}</strong>
      </article>
      <article class="bw-kpi bw-kpi-usage">
        <div class="bw-kpi-usage-top">
          <span class="bw-kpi-label">{zh ? "总体使用率" : "Overall usage"}</span>
          <strong class="bw-kpi-value" title={rawText(payload.report.total_monthly_usage_pct)}>{formatPct(payload.report.total_monthly_usage_pct)}</strong>
        </div>
        <div
          class="bw-progress"
          role="progressbar"
          aria-label={zh ? "总体预算使用率" : "Overall budget usage"}
          aria-valuemin="0"
          aria-valuemax="100"
          aria-valuenow={clampPct(payload.report.total_monthly_usage_pct)}
        >
          <div class={`bw-progress-fill ${overallStatus}`} style={`width: ${clampPct(payload.report.total_monthly_usage_pct)}%`}></div>
        </div>
      </article>
    </section>

    <section class="bw-panel" aria-label={zh ? "分类预算" : "Category budgets"}>
      <div class="bw-section-head">
        <div class="bw-section-title">
          <h3>{zh ? "分类预算" : "Category budgets"}</h3>
          <span class="bw-count">{payload.report.items.length}</span>
        </div>
        <span class="bw-file-state">{payload.has_config ? "orangecount.budget.json" : (zh ? "尚未创建配置文件" : "Config not created yet")}</span>
      </div>
      {#if payload.report.items.length === 0}
        <p class="bw-empty">{zh ? "暂无预算规则。点击“+ 新增预算”创建。" : "No budget rules yet. Use “+ Add Budget” to create one."}</p>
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
                    title={zh ? "删除预算规则" : "Delete budget rule"}
                    aria-label={zh ? `删除 ${item.account} 的预算` : `Delete budget for ${item.account}`}
                    onclick={() => void deleteBudget(item)}
                    disabled={saving || committing}
                  >×</button>
                </div>
              </div>
              <div class="bw-amounts">
                <span class="bw-amount-pair" title={rawText(item.actual) + " / " + rawText(item.limit)}>
                  <strong>{formatMoney(item.actual, 2)}</strong> / {formatMoney(item.limit, 2)} {item.currency}
                </span>
                <span class="bw-pct" title={rawText(item.usage_pct)}>{formatPct(item.usage_pct)}</span>
              </div>
              <div
                class="bw-progress"
                role="progressbar"
                aria-label={zh ? `${item.account} 预算使用率` : `${item.account} budget usage`}
                aria-valuemin="0"
                aria-valuemax="100"
                aria-valuenow={clampPct(item.usage_pct)}
              >
                <div class={`bw-progress-fill ${statusClass(item.status)}`} style={`width: ${clampPct(item.usage_pct)}%`}></div>
              </div>
              <div class="bw-card-foot" title={rawText(item.remaining)}>
                {zh ? "剩余" : "Remaining"} {formatMoney(item.remaining, 2)} {item.currency}
              </div>
            </article>
          {/each}
        </div>
      {/if}
    </section>

    <section class="bw-panel" aria-label={zh ? "周期交易模板" : "Recurring transaction templates"}>
      <div class="bw-section-head">
        <div class="bw-section-title">
          <h3>{zh ? "周期交易" : "Recurring transactions"}</h3>
          <span class="bw-count">{payload.report.recurring.length}</span>
        </div>
        <div class="bw-section-actions">
          {#if pendingSelected.length > 0}
            <span class="bw-selected">{zh ? `已选 ${pendingSelected.length} 项` : `${pendingSelected.length} selected`}</span>
          {/if}
          <button
            type="button"
            class="bw-btn primary"
            onclick={() => void commitSelected()}
            disabled={committing || saving || pendingSelected.length === 0}
          >{committing ? (zh ? "入账中…" : "Posting…") : (zh ? "一键入账" : "Post Selected")}</button>
        </div>
      </div>
      {#if payload.report.recurring.length === 0}
        <p class="bw-empty">{zh ? "暂无周期交易模板。点击“+ 新增周期交易”创建。" : "No recurring templates yet. Use “+ Add Recurring” to create one."}</p>
      {:else}
        <div class="bw-scroll">
          <div class="bw-recurring-list">
            {#each payload.report.recurring as item (item.id)}
              <article class:posted={item.already_posted} class="bw-recurring-row">
                <div class="bw-recurring-main">
                  <label class="bw-check">
                    <input
                      type="checkbox"
                      checked={selectedIDs.includes(item.id)}
                      disabled={item.already_posted || committing || saving}
                      aria-label={zh ? `选择周期交易模板 ${item.name || item.id}` : `Select recurring template ${item.name || item.id}`}
                      onchange={(event) => onToggleSelected(event, item.id)}
                    />
                  </label>
                  <div class="bw-recurring-info">
                    <div class="bw-recurring-name">
                      <strong>{item.name || item.id}</strong>
                      <span class={`bw-status-badge ${item.already_posted ? "bw-badge-posted" : "bw-badge-pending"}`}>
                        {item.already_posted ? (zh ? "已入账" : "Posted") : (zh ? "待入账" : "Pending")}
                      </span>
                    </div>
                    <div class="bw-recurring-meta">
                      <span>{zh ? `${item.day} 日` : `Day ${item.day}`}</span>
                      <span title={rawText(item.amount)}>{formatMoney(item.amount, 2)} {item.currency}</span>
                      <span class="bw-flow">{item.from_account} → {item.to_account}</span>
                      {#if item.payee !== ""}<span>{item.payee}</span>{/if}
                      {#if item.suggested_date !== "" && !item.already_posted}<span>{zh ? "建议日期" : "Suggested"} {item.suggested_date}</span>{/if}
                    </div>
                  </div>
                  <div class="bw-recurring-actions">
                    <button
                      type="button"
                      class="bw-icon-btn danger"
                      title={zh ? "删除周期交易模板" : "Delete recurring template"}
                      aria-label={zh ? `删除周期交易模板 ${item.name || item.id}` : `Delete recurring template ${item.name || item.id}`}
                      onclick={() => void deleteRecurring(item)}
                      disabled={saving || committing}
                    >×</button>
                  </div>
                </div>
                {#if !item.already_posted && selectedIDs.includes(item.id)}
                  <div class="bw-preview">
                    <div class="bw-preview-title">{zh ? "账本预览" : "Ledger preview"} · {item.suggested_date}</div>
                    <pre class="bw-preview-code">{item.preview_directive}</pre>
                  </div>
                {/if}
              </article>
            {/each}
          </div>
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
    min-width: 0;
    color: var(--text-color);
    background: var(--background);
    overflow-x: hidden;
  }

  .budget-workbench *,
  .budget-workbench *::before,
  .budget-workbench *::after {
    box-sizing: border-box;
  }

  .bw-toolbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.85rem;
    min-width: 0;
  }

  .bw-title {
    min-width: 0;
    overflow: hidden;
  }

  .bw-title h2 {
    margin: 0;
    font-size: 1.35rem;
    color: var(--heading-color, var(--text-color));
    overflow-wrap: anywhere;
  }

  .bw-subtitle {
    margin: 0.2rem 0 0;
    font-size: 0.85rem;
    color: var(--text-color-lighter);
    overflow-wrap: anywhere;
  }

  .bw-controls {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 0.5rem;
    min-width: 0;
    max-width: 100%;
  }

  .bw-month {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    min-width: 0;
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
    min-width: 0;
    max-width: 100%;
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
    max-width: 100%;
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
    min-width: 0;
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
    min-width: 0;
  }

  .bw-form-head h3,
  .bw-section-title h3 {
    margin: 0;
    font-size: 1rem;
    color: var(--heading-color, var(--text-color));
    overflow-wrap: anywhere;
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
    grid-template-columns: repeat(auto-fit, minmax(min(190px, 100%), 1fr));
    gap: 0.75rem;
    min-width: 0;
  }

  .bw-field {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
    min-width: 0;
    overflow: hidden;
  }

  .bw-field > span {
    font-size: 0.72rem;
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--text-color-lighter);
    overflow-wrap: anywhere;
  }

  .bw-field input,
  .bw-field select {
    width: 100%;
    min-width: 0;
  }

  .bw-form-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.75rem;
    min-width: 0;
  }

  .bw-hint,
  .bw-file-state,
  .bw-selected {
    font-size: 0.78rem;
    color: var(--text-color-lighter);
    overflow-wrap: anywhere;
    min-width: 0;
  }

  .bw-alert {
    margin: 0;
    padding: 0.65rem 0.85rem;
    font-size: 0.85rem;
    background: var(--background-darker);
    border: 1px solid var(--border);
    border-left-width: 4px;
    border-radius: 8px;
    overflow-wrap: anywhere;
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
    overflow-wrap: anywhere;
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
    grid-template-columns: repeat(auto-fit, minmax(min(180px, 100%), 1fr));
    gap: 0.85rem;
    min-width: 0;
  }

  .bw-kpi {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
    padding: 1rem;
    min-width: 0;
    overflow: hidden;
    background: var(--background-darker);
    border: 1px solid var(--border);
    border-radius: var(--bw-radius);
  }

  .bw-kpi-label {
    min-width: 0;
    overflow: hidden;
    font-size: 0.72rem;
    font-weight: 600;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--text-color-lighter);
    overflow-wrap: anywhere;
  }

  .bw-kpi-value {
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    font-size: clamp(1.05rem, 1.6vw, 1.35rem);
    font-weight: 650;
    line-height: 1.25;
    font-variant-numeric: tabular-nums;
    color: var(--heading-color, var(--text-color));
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  .bw-kpi-usage-top {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    min-width: 0;
  }

  .bw-kpi-usage .bw-kpi-value {
    font-size: clamp(1.05rem, 1.6vw, 1.35rem);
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
    min-width: 0;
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
    min-width: 0;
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
    overflow-wrap: anywhere;
  }

  .bw-budget-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(260px, 100%), 1fr));
    gap: 0.85rem;
    min-width: 0;
  }

  .bw-budget-card {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    padding: 0.9rem;
    min-width: 0;
    overflow: hidden;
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
    min-width: 0;
  }

  .bw-card-title {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.4rem;
    min-width: 0;
    overflow: hidden;
  }

  .bw-card-title h4 {
    margin: 0;
    min-width: 0;
    font-size: 0.92rem;
    font-weight: 650;
    color: var(--heading-color, var(--text-color));
    overflow-wrap: anywhere;
    word-break: break-word;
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
    white-space: nowrap;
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
    border: 1px solid currentColor;
    border-radius: 999px;
    white-space: nowrap;
  }

  .bw-badge-ok,
  .bw-badge-posted {
    color: light-dark(hsl(145deg 65% 30%), #34d399);
    background: light-dark(rgba(16, 185, 129, 0.14), rgba(16, 185, 129, 0.18));
    border-color: light-dark(rgba(16, 185, 129, 0.4), rgba(16, 185, 129, 0.5));
  }

  .bw-badge-warning,
  .bw-badge-pending {
    color: light-dark(hsl(32deg 92% 32%), #fbbf24);
    background: light-dark(rgba(245, 158, 11, 0.14), rgba(245, 158, 11, 0.18));
    border-color: light-dark(rgba(245, 158, 11, 0.42), rgba(245, 158, 11, 0.5));
  }

  .bw-badge-exceeded {
    color: light-dark(hsl(348deg 78% 38%), #fb7185);
    background: light-dark(rgba(244, 63, 94, 0.14), rgba(244, 63, 94, 0.2));
    border-color: light-dark(rgba(244, 63, 94, 0.42), rgba(244, 63, 94, 0.55));
  }

  .bw-amounts {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    min-width: 0;
    font-size: 0.82rem;
    font-variant-numeric: tabular-nums;
    color: var(--text-color-lighter);
  }

  .bw-amount-pair {
    min-width: 0;
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  .bw-amounts strong {
    color: var(--text-color);
  }

  .bw-pct {
    font-weight: 700;
    color: var(--text-color);
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }

  .bw-card-foot {
    min-width: 0;
    font-size: 0.78rem;
    color: var(--text-color-lighter);
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
    word-break: break-word;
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

  .bw-scroll {
    max-width: 100%;
    overflow-x: auto;
  }

  .bw-recurring-list {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    min-width: 0;
  }

  .bw-recurring-row {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    padding: 0.8rem 0.9rem;
    min-width: 0;
    overflow: hidden;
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
    min-width: 0;
  }

  .bw-check {
    display: flex;
    align-items: center;
    padding-top: 0.15rem;
    flex-shrink: 0;
  }

  .bw-recurring-info {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 0.35rem;
    min-width: 0;
    overflow: hidden;
  }

  .bw-recurring-name {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
    min-width: 0;
  }

  .bw-recurring-name strong {
    min-width: 0;
    font-size: 0.92rem;
    color: var(--heading-color, var(--text-color));
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  .bw-recurring-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem 0.9rem;
    min-width: 0;
    font-size: 0.78rem;
    color: var(--text-color-lighter);
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }

  .bw-recurring-meta > span {
    min-width: 0;
    max-width: 100%;
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  .bw-flow {
    font-family: var(--font-family-monospaced, monospace);
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  .bw-recurring-actions {
    display: flex;
    align-items: center;
    flex-shrink: 0;
  }

  .bw-preview {
    margin-left: 1.65rem;
    padding: 0.7rem 0.8rem;
    min-width: 0;
    overflow: hidden;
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
    overflow-wrap: anywhere;
  }

  .bw-preview-code {
    margin: 0;
    max-width: 100%;
    font-family: var(--font-family-monospaced, monospace);
    font-size: 0.78rem;
    line-height: 1.45;
    color: var(--text-color);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  @media (max-width: 640px) {
    .budget-workbench {
      padding: 0.85rem;
    }

    .bw-kpi-value,
    .bw-kpi-usage .bw-kpi-value {
      font-size: clamp(1.05rem, 4vw, 1.35rem);
    }

    .bw-preview {
      margin-left: 0;
    }
  }
</style>
