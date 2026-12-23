<!-- OrangeCount original component. Mobile-first quick-entry workbench backed by /api/v1/quick-entry/{meta,preview,commit}. -->
<script lang="ts">
  import { onMount } from "svelte";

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

  const kinds: { value: Kind; label: string }[] = [
    { value: "expense", label: "支出 Expense" },
    { value: "income", label: "收入 Income" },
    { value: "transfer", label: "转账 Transfer" },
  ];

  const COMMON_CURRENCIES = ["CNY", "USD", "EUR", "JPY", "GBP", "HKD", "AUD", "CAD", "CHF", "SGD"];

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
    void loadMeta();
  });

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
      metaError = err instanceof Error ? err.message : "无法加载快速记账元数据";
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
    return `${response.status} ${response.statusText}`.trim() || "请求失败";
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
      throw new Error(message || "请求失败");
    }
    if (payload === null) throw new Error("服务器返回空响应");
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
      actionError = "请输入金额";
      return;
    }
    previewing = true;
    try {
      const result = await postJson<QuickEntryPreview>("/api/v1/quick-entry/preview", buildPayload());
      preview = result;
      previewSignature = currentSignature;
      if (!result.valid) actionError = "分录校验未通过";
    } catch (err) {
      preview = null;
      previewSignature = "";
      actionError = err instanceof Error ? err.message : "Preview 失败";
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
      if (!result.published) throw new Error(result.error || "入账失败");
      const savedPath = result.path || result.target || preview.path || preview.target;
      success = `已入账：${savedPath}`;
      if (meta && result.snapshot_id) meta = { ...meta, snapshot_id: result.snapshot_id };
      preview = null;
      previewSignature = "";
      amount = "";
      payee = "";
      narration = "";
      tagsInput = "";
      void loadMeta(true);
    } catch (err) {
      actionError = err instanceof Error ? err.message : "入账失败";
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
  <title>记一笔 · OrangeCount</title>
</svelte:head>

<main class="quick-entry-workbench">
  <header class="qe-header">
    <h1>记一笔</h1>
    {#if meta?.default_target}
      <span class="qe-sub">默认文件：{meta.default_target}</span>
    {/if}
  </header>

  <div class="kind-tabs" role="tablist" aria-label="交易方向">
    {#each kinds as item}
      <button
        type="button"
        role="tab"
        aria-selected={kind === item.value}
        class="kind-tab"
        class:active={kind === item.value}
        on:click={() => setKind(item.value)}
      >
        {item.label}
      </button>
    {/each}
  </div>

  {#if loadingMeta}
    <p class="qe-state" role="status">正在加载账本信息…</p>
  {:else if metaError}
    <div class="qe-error" role="alert">
      {metaError}
      <button type="button" class="link-btn" on:click={() => loadMeta()}>重试</button>
    </div>
  {:else if meta}
    <section class="qe-card amount-card">
      <label class="amount-label" for="qe-amount">金额</label>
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
          aria-label="币种"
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
        <span>日期</span>
        <input type="date" bind:value={date} />
      </label>
    </section>

    {#if meta.quick_accounts.length > 0}
      <section class="qe-card">
        <div class="section-head">
          <h2>快捷账户</h2>
          {#if kind === "transfer"}
            <div class="side-toggle" role="group" aria-label="填入账户方向">
              <button
                type="button"
                class="side-btn"
                class:active={activeSide === "from"}
                on:click={() => (activeSide = "from")}
              >
                付款
              </button>
              <button
                type="button"
                class="side-btn"
                class:active={activeSide === "to"}
                on:click={() => (activeSide = "to")}
              >
                收款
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
      <h2>账户</h2>
      {#if kind === "expense"}
        <label class="field">
          <span>付款账户 (From)</span>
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
          <span>分类账户 (Expense)</span>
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
          <span>收入账户 (Income)</span>
          <input
            type="text"
            list="qe-income-accounts"
            autocomplete="off"
            placeholder="Income:Salary"
            bind:value={fromAccount}
          />
        </label>
        <label class="field">
          <span>收款账户 (To)</span>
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
          <span>付款账户 (From)</span>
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
          <span>收款账户 (To)</span>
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
      <h2>详情</h2>
      <label class="field">
        <span>交易对象 (Payee)</span>
        <input type="text" autocomplete="off" placeholder="例如：星巴克" bind:value={payee} />
      </label>
      {#if meta.recent_payees.length > 0}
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
        <span>备注 (Narration)</span>
        <input type="text" autocomplete="off" placeholder="可选" bind:value={narration} />
      </label>
      <label class="field">
        <span>标签 (Tags)</span>
        <input type="text" autocomplete="off" placeholder="例如：food, coffee" bind:value={tagsInput} />
      </label>
    </section>

    <div class="actions">
      <button
        type="button"
        class="btn secondary"
        on:click={doPreview}
        disabled={previewing || committing || !amount.trim()}
      >
        {previewing ? "Previewing…" : "Preview"}
      </button>
      <button
        type="button"
        class="btn primary"
        on:click={doCommit}
        disabled={!preview || stale || committing || previewing}
      >
        {committing ? "Saving…" : "Save Entry"}
      </button>
      <button type="button" class="btn ghost" on:click={clearForm} disabled={previewing || committing}>
        清空
      </button>
    </div>

    {#if actionError}
      <div class="qe-error" role="alert">{actionError}</div>
    {/if}
    {#if success}
      <div class="qe-success" role="status" aria-live="polite">
        <span>{success}</span>
        <button type="button" class="link-btn" on:click={clearForm}>继续记下一笔</button>
      </div>
    {/if}

    {#if preview}
      <section class="qe-card preview-card">
        <div class="section-head">
          <h2>规范化分录</h2>
          {#if stale}
            <span class="stale-badge">输入已变更，请重新 Preview</span>
          {/if}
        </div>
        <dl class="preview-meta">
          <dt>目标文件</dt>
          <dd><code>{preview.path || preview.target}</code></dd>
          <dt>日期</dt>
          <dd>{preview.date}</dd>
          <dt>金额</dt>
          <dd>{preview.amount} {preview.currency}</dd>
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
  }

  .qe-header {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    margin-bottom: var(--qe-gap);
  }

  .qe-header h1 {
    margin: 0;
    font-size: 1.35rem;
    font-weight: 700;
  }

  .qe-sub {
    font-size: 0.78rem;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
    overflow-wrap: anywhere;
  }

  .kind-tabs {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 0.35rem;
    margin-bottom: var(--qe-gap);
    padding: 0.25rem;
    border-radius: var(--qe-radius);
    background: var(--background-darker, hsl(0deg 0% 95%));
    border: 1px solid var(--border-lighter, hsl(0deg 0% 90%));
  }

  .kind-tab {
    min-height: 44px;
    padding: 0.4rem 0.35rem;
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
  }

  .section-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
  }

  .amount-card {
    gap: 0.5rem;
  }

  .amount-label {
    font-size: 0.82rem;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
  }

  .amount-row {
    display: flex;
    gap: 0.5rem;
    align-items: stretch;
  }

  .amount-input {
    flex: 1 1 auto;
    min-width: 0;
    min-height: 52px;
    padding: 0.3rem 0.6rem;
    font-size: 1.8rem;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }

  .currency-input {
    flex: 0 0 5.5rem;
    width: 5.5rem;
    min-height: 52px;
    padding: 0.3rem 0.5rem;
    font-size: 1rem;
    font-weight: 600;
    text-transform: uppercase;
  }

  .field {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    font-size: 0.85rem;
    color: var(--text-color-lighter, hsl(0deg 0% 30%));
  }

  .field span {
    font-size: 0.8rem;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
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
  }

  input:focus {
    border-color: var(--link-color, hsl(203deg 100% 32%));
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--link-color, hsl(203deg 100% 32%)) 25%, transparent);
  }

  .chip-row {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
  }

  .account-chip {
    display: inline-flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.1rem;
    min-height: 44px;
    max-width: 100%;
    padding: 0.4rem 0.65rem;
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
  }

  .chip-account {
    font-size: 0.72rem;
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
    overflow-wrap: anywhere;
  }

  .payee-chip {
    min-height: 40px;
    padding: 0.35rem 0.7rem;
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
    gap: 0.25rem;
  }

  .side-btn {
    min-height: 40px;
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
    margin-bottom: var(--qe-gap);
  }

  .btn {
    flex: 1 1 8rem;
    min-height: 48px;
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
    font-size: 0.76rem;
    color: var(--warning, hsl(52deg 84% 56%));
    font-weight: 600;
  }

  .preview-meta {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 0.25rem 0.6rem;
    margin: 0;
    font-size: 0.85rem;
  }

  .preview-meta dt {
    color: var(--text-color-lightest, hsl(0deg 0% 40%));
  }

  .preview-meta dd {
    margin: 0;
    overflow-wrap: anywhere;
  }

  .preview-meta code,
  .preview-code {
    font-family: var(--font-family-monospaced, "Fira Mono", ui-monospace, monospace);
  }

  .preview-code {
    margin: 0;
    padding: 0.75rem;
    overflow-x: auto;
    border-radius: 0.5rem;
    background: var(--code-background, var(--background-darker, hsl(0deg 0% 95%)));
    border: 1px solid var(--border-lighter, hsl(0deg 0% 90%));
    font-size: 0.82rem;
    line-height: 1.45;
    white-space: pre;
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
