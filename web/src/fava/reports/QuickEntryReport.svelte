<!-- OrangeCount original component. Mobile-first quick-entry workbench backed by /api/v1/quick-entry/{meta,preview,commit}. -->
<script lang="ts">
  import { onMount } from "svelte";

  export let locale = "en";

  const messages: Record<string, [string, string]> = {
    pageTitle: ["Quick Entry · OrangeCount", "记一笔 · OrangeCount"],
    heading: ["Quick Entry", "记一笔"],
    defaultFile: ["Default file: ", "默认文件："],
    kindAria: ["Transaction type", "交易方向"],
    kindExpense: ["Expense", "支出"],
    kindIncome: ["Income", "收入"],
    kindTransfer: ["Transfer", "转账"],
    loading: ["Loading ledger info…", "正在加载账本信息…"],
    retry: ["Retry", "重试"],
    metaLoadError: ["Unable to load quick-entry metadata", "无法加载快速记账元数据"],
    requestFailed: ["Request failed", "请求失败"],
    emptyResponse: ["Server returned an empty response", "服务器返回空响应"],
    amountRequired: ["Enter an amount", "请输入金额"],
    previewInvalid: ["Entry validation failed", "分录校验未通过"],
    previewFailed: ["Preview failed", "预览失败"],
    commitFailed: ["Failed to save entry", "入账失败"],
    savedPrefix: ["Saved: ", "已入账："],
    amountLabel: ["Amount", "金额"],
    currencyAria: ["Currency", "币种"],
    date: ["Date", "日期"],
    quickAccounts: ["Quick accounts", "快捷账户"],
    fillSideAria: ["Account side to fill", "填入账户方向"],
    sideFrom: ["From", "付款"],
    sideTo: ["To", "收款"],
    accounts: ["Accounts", "账户"],
    paymentAccountFrom: ["Payment account (From)", "付款账户"],
    expenseAccount: ["Category account (Expense)", "分类账户"],
    incomeAccount: ["Income account (Income)", "收入账户"],
    receivingAccountTo: ["Receiving account (To)", "收款账户"],
    details: ["Details", "详情"],
    payee: ["Payee", "交易对象"],
    payeePlaceholder: ["e.g. Starbucks", "例如：星巴克"],
    recentPayees: ["Recent payees", "常用交易对象"],
    narration: ["Narration", "备注"],
    narrationPlaceholder: ["Optional", "可选"],
    tags: ["Tags", "标签"],
    tagsPlaceholder: ["e.g. food, coffee", "例如：餐饮, 咖啡"],
    previewing: ["Previewing…", "预览中…"],
    preview: ["Preview", "预览"],
    committing: ["Saving…", "入账中…"],
    commit: ["Save Entry", "入账"],
    clear: ["Clear", "清空"],
    nextEntry: ["Enter another", "继续记下一笔"],
    normalizedEntry: ["Normalized entry", "规范化分录"],
    staleBadge: ["Input changed; preview again", "输入已变更，请重新预览"],
    targetFile: ["Target file", "目标文件"],
  };

  $: t = (key: string): string => {
    const pair = messages[key];
    if (!pair) return key;
    return locale === "zh-CN" ? pair[1] : pair[0];
  };

  interface QuickAccount {
    alias: string;
    account: string;
  }

  interface QuickEntryMeta {
    snapshot_id: string;
    currency: string;
    quick_accounts: QuickAccount[];
    payment_accounts: string[];
    expense_accounts: string[];
    income_accounts: string[];
    recent_payees: string[];
    default_target: string;
  }

  interface QuickEntryPreview {
    valid: boolean;
    snapshot_id: string;
    kind: string;
    date: string;
    amount: string;
    currency: string;
    target: string;
    path: string;
    text: string;
    preview: string;
    entry?: unknown;
  }

  interface QuickEntryCommit {
    published: boolean;
    snapshot_id?: string;
    target?: string;
    path?: string;
    text?: string;
    preview?: string;
    backup?: string;
    diagnostics?: unknown[];
    error?: string;
  }

  type Kind = "expense" | "income" | "transfer";

  const kinds: { value: Kind; labelKey: string }[] = [
    { value: "expense", labelKey: "kindExpense" },
    { value: "income", labelKey: "kindIncome" },
    { value: "transfer", labelKey: "kindTransfer" },
  ];

  const COMMON_CURRENCIES = ["CNY", "USD", "EUR", "JPY", "GBP", "HKD", "AUD", "CAD", "CHF", "SGD"];

  let dark = false;
  let meta: QuickEntryMeta | null = null;
  let loadingMeta = true;
  let metaError = "";

  let kind: Kind = "expense";
  let amount = "";
  let currency = "";
  let date = todayISO();
  let payee = "";
  let narration = "";
  let tagsInput = "";
  let fromAccount = "";
  let toAccount = "";
  let activeSide: "from" | "to" = "from";

  let preview: QuickEntryPreview | null = null;
  let previewSignature = "";
  let previewing = false;
  let committing = false;
  let actionError = "";
  let success = "";

  $: currentSignature = JSON.stringify([
    date,
    kind,
    amount.trim(),
    currency.trim().toUpperCase(),
    fromAccount.trim(),
    toAccount.trim(),
    payee.trim(),
    narration.trim(),
    tagsInput,
  ]);
  $: stale = preview !== null && previewSignature !== currentSignature;
  $: currencyOptions = Array.from(
    new Set([meta?.currency ?? "", ...COMMON_CURRENCIES].filter((item) => item !== "")),
  );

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
    void loadMeta();
    return () => {
      media?.removeEventListener("change", onMedia);
      observer.disconnect();
    };
  });

  function detectDark(): boolean {
    const explicit = document.documentElement.dataset.theme;
    if (explicit === "dark") return true;
    if (explicit === "light") return false;
    return Boolean(window.matchMedia?.("(prefers-color-scheme: dark)").matches);
  }

  function fractionToNumber(raw: string): number | null {
    const trimmed = raw.trim();
    if (!trimmed.includes("/")) return null;
    const parts = trimmed.split("/");
    if (parts.length !== 2) return null;
    try {
      const num = BigInt(parts[0].trim());
      const den = BigInt(parts[1].trim());
      if (den === 0n) return null;
      const negative = (num < 0n) !== (den < 0n);
      const absNum = num < 0n ? -num : num;
      const absDen = den < 0n ? -den : den;
      const integer = absNum / absDen;
      const remainder = absNum % absDen;
      const scale = 100000000n;
      const fraction = (remainder * scale) / absDen;
      const value = Number(integer) + Number(fraction) / 100000000;
      return negative ? -value : value;
    } catch {
      return null;
    }
  }

  function formatMoney(val: unknown, digits = 2): string {
    const raw = typeof val === "string" ? val : String(val ?? "");
    const trimmed = raw.trim();
    if (!trimmed) return "";
    let numeric: number;
    if (trimmed.includes("/")) {
      const parsed = fractionToNumber(trimmed);
      if (parsed === null) return raw;
      numeric = parsed;
    } else {
      const parsed = Number(trimmed.replace(/,/g, ""));
      if (!Number.isFinite(parsed)) return raw;
      numeric = parsed;
    }
    return new Intl.NumberFormat(locale === "zh-CN" ? "zh-CN" : "en-US", {
      minimumFractionDigits: digits,
      maximumFractionDigits: digits,
    }).format(numeric);
  }

  function todayISO(): string {
    const now = new Date();
    const pad = (value: number) => String(value).padStart(2, "0");
    return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
  }

  function normalizeMeta(payload: QuickEntryMeta): QuickEntryMeta {
    return {
      snapshot_id: payload.snapshot_id ?? "",
      currency: payload.currency ?? "",
      quick_accounts: Array.isArray(payload.quick_accounts) ? payload.quick_accounts : [],
      payment_accounts: Array.isArray(payload.payment_accounts) ? payload.payment_accounts : [],
      expense_accounts: Array.isArray(payload.expense_accounts) ? payload.expense_accounts : [],
      income_accounts: Array.isArray(payload.income_accounts) ? payload.income_accounts : [],
      recent_payees: Array.isArray(payload.recent_payees) ? payload.recent_payees : [],
      default_target: payload.default_target ?? "",
    };
  }

  async function loadMeta(silent = false) {
    if (!silent) loadingMeta = true;
    metaError = "";
    try {
      const response = await fetch("/api/v1/quick-entry/meta");
      if (!response.ok) throw new Error(await errorText(response));
      meta = normalizeMeta((await response.json()) as QuickEntryMeta);
      if (!currency.trim()) currency = meta.currency || "CNY";
    } catch (err) {
      metaError = err instanceof Error ? err.message : t("metaLoadError");
    } finally {
      loadingMeta = false;
    }
  }

  async function errorText(response: Response): Promise<string> {
    const raw = await response.text().catch(() => "");
    if (raw.trim()) {
      try {
        const parsed = JSON.parse(raw) as unknown;
        if (parsed && typeof parsed === "object" && "error" in parsed) {
          const message = (parsed as { error?: unknown }).error;
          if (typeof message === "string" && message.trim()) return message.trim();
        }
      } catch {
        // fall through to raw body
      }
      return raw.trim();
    }
    return `${response.status} ${response.statusText}`.trim() || t("requestFailed");
  }

  async function postJson<T>(path: string, body: unknown): Promise<T> {
    const response = await fetch(path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    const raw = await response.text();
    let payload: unknown = null;
    if (raw.trim()) {
      try {
        payload = JSON.parse(raw);
      } catch {
        payload = null;
      }
    }
    if (!response.ok) {
      const message =
        payload && typeof payload === "object" && payload !== null && typeof (payload as { error?: unknown }).error === "string"
          ? (payload as { error: string }).error
          : raw.trim() || `${response.status} ${response.statusText}`;
      throw new Error(message || t("requestFailed"));
    }
    if (payload === null) throw new Error(t("emptyResponse"));
    return payload as T;
  }

  function resolveAlias(value: string): string {
    const trimmed = value.trim();
    if (!meta || !trimmed) return trimmed;
    const hit = meta.quick_accounts.find((item) => item.alias === trimmed || item.account === trimmed);
    return hit ? hit.account : trimmed;
  }

  function normalizeAccountsForKind() {
    if (!meta) return;
    const payment = new Set(meta.payment_accounts);
    if (kind === "expense") {
      if (fromAccount && !payment.has(resolveAlias(fromAccount))) fromAccount = "";
      if (toAccount && !meta.expense_accounts.includes(resolveAlias(toAccount))) toAccount = "";
    } else if (kind === "income") {
      if (fromAccount && !meta.income_accounts.includes(resolveAlias(fromAccount))) fromAccount = "";
      if (toAccount && !payment.has(resolveAlias(toAccount))) toAccount = "";
    } else {
      if (fromAccount && !payment.has(resolveAlias(fromAccount))) fromAccount = "";
      if (toAccount && !payment.has(resolveAlias(toAccount))) toAccount = "";
    }
  }

  function setKind(next: Kind) {
    if (kind === next) return;
    kind = next;
    activeSide = "from";
    preview = null;
    previewSignature = "";
    actionError = "";
    success = "";
    normalizeAccountsForKind();
  }

  function paymentFieldValue(): string {
    if (kind === "income") return toAccount;
    if (kind === "transfer" && activeSide === "to") return toAccount;
    return fromAccount;
  }

  function applyQuickAccount(item: QuickAccount) {
    if (kind === "income") {
      toAccount = item.account;
    } else if (kind === "transfer" && activeSide === "to") {
      toAccount = item.account;
    } else {
      fromAccount = item.account;
    }
    actionError = "";
  }

  function isQuickSelected(item: QuickAccount): boolean {
    const value = paymentFieldValue().trim();
    return value !== "" && (value === item.alias || value === item.account);
  }

  function buildPayload(): Record<string, unknown> {
    const tags = tagsInput
      .split(/[\s,]+/)
      .map((tag) => tag.trim())
      .filter((tag) => tag !== "");
    return {
      date: date.trim(),
      kind,
      amount: amount.trim(),
      currency: currency.trim().toUpperCase(),
      from_account: fromAccount.trim(),
      to_account: toAccount.trim(),
      payee: payee.trim(),
      narration: narration.trim(),
      tags,
      snapshot_id: meta?.snapshot_id ?? "",
      target: "",
    };
  }

  async function doPreview() {
    if (previewing || committing) return;
    actionError = "";
    success = "";
    if (!amount.trim()) {
      actionError = t("amountRequired");
      return;
    }
    previewing = true;
    try {
      const result = await postJson<QuickEntryPreview>("/api/v1/quick-entry/preview", buildPayload());
      preview = result;
      previewSignature = currentSignature;
      if (!result.valid) actionError = t("previewInvalid");
    } catch (err) {
      preview = null;
      previewSignature = "";
      actionError = err instanceof Error ? err.message : t("previewFailed");
    } finally {
      previewing = false;
    }
  }

  async function doCommit() {
    if (!preview || stale || committing || previewing) return;
    committing = true;
    actionError = "";
    success = "";
    const payload = {
      ...buildPayload(),
      snapshot_id: preview.snapshot_id || meta?.snapshot_id || "",
    };
    try {
      const result = await postJson<QuickEntryCommit>("/api/v1/quick-entry/commit", payload);
      if (!result.published) throw new Error(result.error || t("commitFailed"));
      const savedPath = result.path || result.target || preview.path || preview.target;
      success = `${t("savedPrefix")}${savedPath}`;
      if (meta && result.snapshot_id) meta = { ...meta, snapshot_id: result.snapshot_id };
      preview = null;
      previewSignature = "";
      amount = "";
      payee = "";
      narration = "";
      tagsInput = "";
      void loadMeta(true);
    } catch (err) {
      actionError = err instanceof Error ? err.message : t("commitFailed");
    } finally {
      committing = false;
    }
  }

  function clearForm() {
    amount = "";
    payee = "";
    narration = "";
    tagsInput = "";
    preview = null;
    previewSignature = "";
    actionError = "";
    success = "";
  }
</script>

<svelte:head>
  <title>{t("pageTitle")}</title>
</svelte:head>

<main class="quick-entry-workbench" class:dark={dark}>
  <header class="qe-header">
    <h1>{t("heading")}</h1>
    {#if meta?.default_target}
      <span class="qe-sub">{t("defaultFile")}{meta.default_target}</span>
    {/if}
  </header>

  <div class="kind-tabs" role="tablist" aria-label={t("kindAria")}>
    {#each kinds as item}
      <button
        type="button"
        role="tab"
        aria-selected={kind === item.value}
        class="kind-tab"
        class:active={kind === item.value}
        on:click={() => setKind(item.value)}
      >
        {t(item.labelKey)}
      </button>
    {/each}
  </div>

  {#if loadingMeta}
    <p class="qe-state" role="status">{t("loading")}</p>
  {:else if metaError}
    <div class="qe-error" role="alert">
      {metaError}
      <button type="button" class="link-btn" on:click={() => loadMeta()}>{t("retry")}</button>
    </div>
  {:else if meta}
    <section class="qe-card amount-card">
      <label class="amount-label" for="qe-amount">{t("amountLabel")}</label>
      <div class="amount-row">
        <input
          id="qe-amount"
          class="amount-input"
          type="text"
          inputmode="decimal"
          autocomplete="off"
          placeholder="0.00"
          bind:value={amount}
        />
        <input
          class="currency-input"
          type="text"
          list="qe-currencies"
          aria-label={t("currencyAria")}
          autocomplete="off"
          bind:value={currency}
        />
      </div>
      <datalist id="qe-currencies">
        {#each currencyOptions as option}
          <option value={option}></option>
        {/each}
      </datalist>
      <label class="field date-field">
        <span>{t("date")}</span>
        <input type="date" bind:value={date} />
      </label>
    </section>

    {#if meta.quick_accounts.length > 0}
      <section class="qe-card">
        <div class="section-head">
          <h2>{t("quickAccounts")}</h2>
          {#if kind === "transfer"}
            <div class="side-toggle" role="group" aria-label={t("fillSideAria")}>
              <button
                type="button"
                class="side-btn"
                class:active={activeSide === "from"}
                on:click={() => (activeSide = "from")}
              >
                {t("sideFrom")}
              </button>
              <button
                type="button"
                class="side-btn"
                class:active={activeSide === "to"}
                on:click={() => (activeSide = "to")}
              >
                {t("sideTo")}
              </button>
            </div>
          {/if}
        </div>
        <div class="chip-row">
          {#each meta.quick_accounts as account}
            <button
              type="button"
              class="account-chip"
              class:selected={isQuickSelected(account)}
              title={account.account}
              on:click={() => applyQuickAccount(account)}
            >
              <span class="chip-alias">{account.alias}</span>
              <span class="chip-account">{account.account}</span>
            </button>
          {/each}
        </div>
      </section>
    {/if}

    <section class="qe-card">
      <h2>{t("accounts")}</h2>
      {#if kind === "expense"}
        <label class="field">
          <span>{t("paymentAccountFrom")}</span>
          <input
            type="text"
            list="qe-payment-accounts"
            autocomplete="off"
            placeholder="Assets:Bank:CMB"
            bind:value={fromAccount}
            on:focus={() => (activeSide = "from")}
          />
        </label>
        <label class="field">
          <span>{t("expenseAccount")}</span>
          <input
            type="text"
            list="qe-expense-accounts"
            autocomplete="off"
            placeholder="Expenses:Food"
            bind:value={toAccount}
          />
        </label>
      {:else if kind === "income"}
        <label class="field">
          <span>{t("incomeAccount")}</span>
          <input
            type="text"
            list="qe-income-accounts"
            autocomplete="off"
            placeholder="Income:Salary"
            bind:value={fromAccount}
          />
        </label>
        <label class="field">
          <span>{t("receivingAccountTo")}</span>
          <input
            type="text"
            list="qe-payment-accounts"
            autocomplete="off"
            placeholder="Assets:Bank:CMB"
            bind:value={toAccount}
            on:focus={() => (activeSide = "to")}
          />
        </label>
      {:else}
        <label class="field">
          <span>{t("paymentAccountFrom")}</span>
          <input
            type="text"
            list="qe-payment-accounts"
            autocomplete="off"
            placeholder="Assets:Bank:CMB"
            bind:value={fromAccount}
            on:focus={() => (activeSide = "from")}
          />
        </label>
        <label class="field">
          <span>{t("receivingAccountTo")}</span>
          <input
            type="text"
            list="qe-payment-accounts"
            autocomplete="off"
            placeholder="Assets:Wallet"
            bind:value={toAccount}
            on:focus={() => (activeSide = "to")}
          />
        </label>
      {/if}
      <datalist id="qe-payment-accounts">
        {#each meta.payment_accounts as account}
          <option value={account}></option>
        {/each}
      </datalist>
      <datalist id="qe-expense-accounts">
        {#each meta.expense_accounts as account}
          <option value={account}></option>
        {/each}
      </datalist>
      <datalist id="qe-income-accounts">
        {#each meta.income_accounts as account}
          <option value={account}></option>
        {/each}
      </datalist>
    </section>

    <section class="qe-card">
      <h2>{t("details")}</h2>
      <label class="field">
        <span>{t("payee")}</span>
        <input type="text" autocomplete="off" placeholder={t("payeePlaceholder")} bind:value={payee} />
      </label>
      {#if meta.recent_payees.length > 0}
        <h3 class="subhead">{t("recentPayees")}</h3>
        <div class="chip-row payee-row">
          {#each meta.recent_payees as recent}
            <button
              type="button"
              class="payee-chip"
              class:selected={payee === recent}
              on:click={() => (payee = recent)}
            >
              {recent}
            </button>
          {/each}
        </div>
      {/if}
      <label class="field">
        <span>{t("narration")}</span>
        <input type="text" autocomplete="off" placeholder={t("narrationPlaceholder")} bind:value={narration} />
      </label>
      <label class="field">
        <span>{t("tags")}</span>
        <input type="text" autocomplete="off" placeholder={t("tagsPlaceholder")} bind:value={tagsInput} />
      </label>
    </section>

    <div class="actions">
      <button
        type="button"
        class="btn secondary"
        on:click={doPreview}
        disabled={previewing || committing || !amount.trim()}
      >
        {previewing ? t("previewing") : t("preview")}
      </button>
      <button
        type="button"
        class="btn primary"
        on:click={doCommit}
        disabled={!preview || stale || committing || previewing}
      >
        {committing ? t("committing") : t("commit")}
      </button>
      <button type="button" class="btn ghost" on:click={clearForm} disabled={previewing || committing}>
        {t("clear")}
      </button>
    </div>

    {#if actionError}
      <div class="qe-error" role="alert">{actionError}</div>
    {/if}
    {#if success}
      <div class="qe-success" role="status" aria-live="polite">
        <span>{success}</span>
        <button type="button" class="link-btn" on:click={clearForm}>{t("nextEntry")}</button>
      </div>
    {/if}

    {#if preview}
      <section class="qe-card preview-card">
        <div class="section-head">
          <h2>{t("normalizedEntry")}</h2>
          {#if stale}
            <span class="stale-badge">{t("staleBadge")}</span>
          {/if}
        </div>
        <dl class="preview-meta">
          <dt>{t("targetFile")}</dt>
          <dd><code>{preview.path || preview.target}</code></dd>
          <dt>{t("date")}</dt>
          <dd>{preview.date}</dd>
          <dt>{t("amountLabel")}</dt>
          <dd class="preview-amount" title={preview.amount}>{formatMoney(preview.amount)} {preview.currency}</dd>
        </dl>
        <pre class="preview-code"><code>{preview.text || preview.preview}</code></pre>
      </section>
    {/if}
  {/if}
</main>

<style>
  .quick-entry-workbench {
    --qe-gap: 0.75rem;
    --qe-radius: 0.75rem;
    width: 100%;
    max-width: 660px;
    margin: 0 auto;
    padding: 0.75rem 0.75rem 2rem;
    box-sizing: border-box;
    color: var(--text-color, #333);
    font-family: var(--font-family, "Fira Sans", system-ui, sans-serif);
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .qe-header {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    margin-bottom: var(--qe-gap);
    min-width: 0;
    overflow: hidden;
  }

  .qe-header h1 {
    margin: 0;
    font-size: 1.35rem;
    font-weight: 700;
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
  }

  .qe-sub {
    font-size: 0.78rem;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
    overflow-wrap: anywhere;
  }

  .kind-tabs {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(4.5rem, 1fr));
    gap: 0.35rem;
    min-width: 0;
    overflow: hidden;
    margin-bottom: var(--qe-gap);
    padding: 0.25rem;
    border-radius: var(--qe-radius);
    background: var(--background-darker, hsl(0deg 0% 95%));
    border: 1px solid var(--border-lighter, hsl(0deg 0% 90%));
  }

  .kind-tab {
    min-width: 0;
    min-height: 44px;
    padding: 0.4rem 0.35rem;
    overflow: hidden;
    overflow-wrap: anywhere;
    white-space: normal;
    border: 0;
    border-radius: calc(var(--qe-radius) - 0.25rem);
    background: transparent;
    color: var(--text-color-lighter, hsl(0deg 0% 30%));
    font-size: 0.92rem;
    font-weight: 600;
    line-height: 1.2;
    cursor: pointer;
    touch-action: manipulation;
  }

  .kind-tab.active {
    background: var(--button-background, hsl(203deg 100% 32%));
    color: var(--button-color, hsl(0deg 0% 100%));
    box-shadow: var(--box-shadow-button, 0 0 5px hsl(0deg 0% 50% / 50%));
  }

  .qe-card {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    min-width: 0;
    overflow: hidden;
    margin-bottom: var(--qe-gap);
    padding: 0.85rem;
    border-radius: var(--qe-radius);
    background: var(--background, hsl(0deg 0% 100%));
    border: 1px solid var(--border, hsl(0deg 0% 85%));
  }

  .qe-card h2 {
    margin: 0;
    font-size: 0.95rem;
    font-weight: 600;
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
  }

  .subhead {
    margin: 0;
    font-size: 0.8rem;
    font-weight: 600;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
  }

  .section-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    min-width: 0;
    overflow: hidden;
  }

  .amount-card {
    gap: 0.5rem;
    min-width: 0;
    overflow: hidden;
  }

  .amount-label {
    font-size: 0.82rem;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
  }

  .amount-row {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    align-items: stretch;
    min-width: 0;
    overflow: hidden;
  }

  .amount-input {
    flex: 1 1 6rem;
    min-width: 0;
    min-height: 52px;
    padding: 0.3rem 0.6rem;
    font-size: clamp(1.4rem, 4vw, 1.8rem);
    font-weight: 700;
    font-variant-numeric: tabular-nums;
    overflow: hidden;
  }

  .currency-input {
    flex: 0 0 5.5rem;
    width: 5.5rem;
    min-width: 0;
    max-width: 100%;
    min-height: 52px;
    overflow: hidden;
    padding: 0.3rem 0.5rem;
    font-size: 1rem;
    font-weight: 600;
    text-transform: uppercase;
  }

  .field {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    min-width: 0;
    font-size: 0.85rem;
    color: var(--text-color-lighter, hsl(0deg 0% 30%));
  }

  .field span {
    font-size: 0.8rem;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
    min-width: 0;
    overflow-wrap: anywhere;
  }

  input {
    box-sizing: border-box;
    width: 100%;
    min-height: 44px;
    padding: 0.45rem 0.6rem;
    font-size: 16px;
    font-family: inherit;
    color: var(--text-color, #333);
    background: var(--background, hsl(0deg 0% 100%));
    border: 1px solid var(--border-darker, hsl(0deg 0% 80%));
    border-radius: 0.5rem;
    outline: none;
    min-width: 0;
    max-width: 100%;
  }

  input:focus {
    border-color: var(--link-color, hsl(203deg 100% 32%));
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--link-color, hsl(203deg 100% 32%)) 25%, transparent);
  }

  .chip-row {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
    min-width: 0;
  }

  .account-chip {
    display: inline-flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.1rem;
    min-height: 44px;
    min-width: 0;
    max-width: 100%;
    padding: 0.4rem 0.65rem;
    overflow: hidden;
    overflow-wrap: anywhere;
    white-space: normal;
    border-radius: 0.55rem;
    border: 1px solid var(--border, hsl(0deg 0% 85%));
    background: var(--background-darker, hsl(0deg 0% 95%));
    color: var(--text-color, #333);
    cursor: pointer;
    text-align: left;
    touch-action: manipulation;
  }

  .account-chip.selected {
    border-color: var(--link-color, hsl(203deg 100% 32%));
    background: color-mix(in srgb, var(--link-color, hsl(203deg 100% 32%)) 14%, var(--background, hsl(0deg 0% 100%)));
  }

  .chip-alias {
    font-size: 0.92rem;
    font-weight: 600;
    max-width: 100%;
    overflow: hidden;
    overflow-wrap: anywhere;
  }

  .chip-account {
    font-size: 0.72rem;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
    max-width: 100%;
    overflow: hidden;
    overflow-wrap: anywhere;
  }

  .payee-chip {
    min-width: 0;
    max-width: 100%;
    min-height: 40px;
    padding: 0.35rem 0.7rem;
    overflow: hidden;
    overflow-wrap: anywhere;
    white-space: normal;
    border-radius: 999px;
    border: 1px solid var(--border, hsl(0deg 0% 85%));
    background: var(--background-darker, hsl(0deg 0% 95%));
    color: var(--text-color, #333);
    font-size: 0.86rem;
    cursor: pointer;
    touch-action: manipulation;
  }

  .payee-chip.selected {
    border-color: var(--link-color, hsl(203deg 100% 32%));
    color: var(--link-color, hsl(203deg 100% 32%));
  }

  .side-toggle {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 0.25rem;
    min-width: 0;
  }

  .side-btn {
    min-width: 0;
    min-height: 40px;
    overflow-wrap: anywhere;
    white-space: normal;
    padding: 0.3rem 0.7rem;
    border-radius: 0.45rem;
    border: 1px solid var(--border, hsl(0deg 0% 85%));
    background: transparent;
    color: var(--text-color-lighter, hsl(0deg 0% 30%));
    font-size: 0.82rem;
    cursor: pointer;
    touch-action: manipulation;
  }

  .side-btn.active {
    background: var(--button-background, hsl(203deg 100% 32%));
    border-color: var(--button-background, hsl(203deg 100% 32%));
    color: var(--button-color, hsl(0deg 0% 100%));
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    min-width: 0;
    margin-bottom: var(--qe-gap);
  }

  .btn {
    flex: 1 1 8rem;
    min-width: 0;
    min-height: 48px;
    overflow: hidden;
    overflow-wrap: anywhere;
    white-space: normal;
    padding: 0.55rem 0.9rem;
    border-radius: 0.6rem;
    border: 1px solid transparent;
    font-size: 0.98rem;
    font-weight: 600;
    cursor: pointer;
    touch-action: manipulation;
  }

  .btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .btn.primary {
    background: var(--button-background, hsl(203deg 100% 32%));
    color: var(--button-color, hsl(0deg 0% 100%));
  }

  .btn.secondary {
    background: var(--background-button, hsl(0deg 0% 80%));
    color: var(--button-muted-color, var(--text-color, #333));
  }

  .btn.ghost {
    flex: 0 0 auto;
    min-width: 5rem;
    background: transparent;
    border-color: var(--border, hsl(0deg 0% 85%));
    color: var(--text-color-lighter, hsl(0deg 0% 30%));
  }

  .qe-state {
    padding: 1rem;
    text-align: center;
    min-width: 0;
    overflow-wrap: anywhere;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
  }

  .qe-error,
  .qe-success {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    margin-bottom: var(--qe-gap);
    padding: 0.65rem 0.8rem;
    border-radius: 0.55rem;
    font-size: 0.9rem;
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  .qe-error {
    color: var(--error, hsl(0deg 100% 30%));
    background: color-mix(in srgb, var(--error, hsl(0deg 0% 40%)) 12%, var(--background, hsl(0deg 0% 100%)));
    border: 1px solid color-mix(in srgb, var(--error, hsl(0deg 0% 40%)) 35%, transparent);
  }

  .qe-success {
    color: var(--green, hsl(151deg 100% 25%));
    background: color-mix(in srgb, var(--green, hsl(151deg 100% 25%)) 12%, var(--background, hsl(0deg 0% 100%)));
    border: 1px solid color-mix(in srgb, var(--green, hsl(151deg 100% 25%)) 35%, transparent);
  }

  .link-btn {
    min-height: 40px;
    padding: 0.25rem 0.5rem;
    border: 1px solid currentColor;
    border-radius: 0.45rem;
    background: transparent;
    color: inherit;
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
    touch-action: manipulation;
  }

  .preview-card {
    margin-bottom: 0;
  }

  .stale-badge {
    display: inline-block;
    max-width: 100%;
    padding: 0.15rem 0.5rem;
    border-radius: 999px;
    font-size: 0.76rem;
    font-weight: 600;
    color: #92400e;
    background: rgba(245, 158, 11, 0.16);
    border: 1px solid rgba(245, 158, 11, 0.35);
    overflow-wrap: anywhere;
  }

  .preview-meta {
    display: grid;
    grid-template-columns: minmax(0, auto) minmax(0, 1fr);
    gap: 0.25rem 0.6rem;
    margin: 0;
    min-width: 0;
    overflow: hidden;
    font-size: 0.85rem;
  }

  .preview-meta dt {
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
  }

  .preview-meta dd {
    margin: 0;
    min-width: 0;
    overflow: hidden;
    overflow-wrap: anywhere;
    word-break: break-word;
  }

  .preview-meta dd.preview-amount {
    font-size: clamp(1.05rem, 1.6vw, 1.35rem);
    font-weight: 700;
    font-variant-numeric: tabular-nums;
    overflow-wrap: anywhere;
  }

  .preview-meta code,
  .preview-code {
    font-family: var(--font-family-monospaced, "Fira Mono", ui-monospace, monospace);
  }

  .preview-code {
    margin: 0;
    padding: 0.75rem;
    min-width: 0;
    max-width: 100%;
    overflow-x: auto;
    overflow-y: hidden;
    border-radius: 0.5rem;
    background: var(--code-background, var(--background-darker, hsl(0deg 0% 95%)));
    border: 1px solid var(--border-lighter, hsl(0deg 0% 90%));
    font-size: 0.82rem;
    line-height: 1.45;
    white-space: pre;
  }

  .quick-entry-workbench.dark {
    color: #e5e7eb;
  }

  .quick-entry-workbench.dark .qe-sub,
  .quick-entry-workbench.dark .amount-label,
  .quick-entry-workbench.dark .field span,
  .quick-entry-workbench.dark .chip-account,
  .quick-entry-workbench.dark .preview-meta dt,
  .quick-entry-workbench.dark .qe-state {
    color: #94a3b8;
  }

  .quick-entry-workbench.dark .kind-tabs {
    background: rgba(15, 23, 42, 0.55);
    border-color: rgba(148, 163, 184, 0.24);
  }

  .quick-entry-workbench.dark .kind-tab {
    color: #cbd5e1;
  }

  .quick-entry-workbench.dark .kind-tab.active {
    background: rgba(59, 130, 246, 0.28);
    color: #dbeafe;
    box-shadow: none;
  }

  .quick-entry-workbench.dark .account-chip,
  .quick-entry-workbench.dark .payee-chip,
  .quick-entry-workbench.dark .side-btn {
    background: rgba(148, 163, 184, 0.16);
    border-color: rgba(148, 163, 184, 0.32);
    color: #e2e8f0;
  }

  .quick-entry-workbench.dark .account-chip.selected,
  .quick-entry-workbench.dark .payee-chip.selected {
    background: rgba(56, 189, 248, 0.2);
    border-color: #38bdf8;
    color: #bae6fd;
  }

  .quick-entry-workbench.dark .side-btn.active {
    background: rgba(59, 130, 246, 0.28);
    border-color: rgba(96, 165, 250, 0.6);
    color: #dbeafe;
  }

  .quick-entry-workbench.dark .btn.secondary {
    background: rgba(148, 163, 184, 0.18);
    border-color: rgba(148, 163, 184, 0.32);
    color: #e2e8f0;
  }

  .quick-entry-workbench.dark .btn.ghost {
    background: rgba(148, 163, 184, 0.1);
    border-color: rgba(148, 163, 184, 0.32);
    color: #cbd5e1;
  }

  .quick-entry-workbench.dark .btn.primary {
    background: rgba(59, 130, 246, 0.3);
    border-color: rgba(96, 165, 250, 0.6);
    color: #eff6ff;
  }

  .quick-entry-workbench.dark .qe-success {
    color: #6ee7b7;
    background: rgba(16, 185, 129, 0.18);
    border-color: rgba(16, 185, 129, 0.45);
  }

  .quick-entry-workbench.dark .qe-error {
    color: #fca5a5;
    background: rgba(239, 68, 68, 0.18);
    border-color: rgba(239, 68, 68, 0.45);
  }

  .quick-entry-workbench.dark .stale-badge {
    color: #fbbf24;
    background: rgba(245, 158, 11, 0.18);
    border-color: rgba(245, 158, 11, 0.45);
  }

  .quick-entry-workbench.dark .preview-code {
    background: rgba(15, 23, 42, 0.65);
    border-color: rgba(148, 163, 184, 0.24);
    color: #e2e8f0;
  }

  @media (min-width: 720px) {
    .quick-entry-workbench {
      padding: 1.5rem 1rem 3rem;
    }

    .qe-card {
      padding: 1rem 1.15rem;
    }

    .kind-tab {
      font-size: 1rem;
    }
  }
</style>
