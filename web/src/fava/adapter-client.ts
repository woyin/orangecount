/**
 * Narrow client boundary for the private OrangeCount Fava-shaped adapter.
 *
 * The endpoint names are internal client contracts, not Fava's public API.
 * The loopback handlers may change transport details without making this
 * client a public compatibility promise.
 */

export interface BootstrapPayload {
  ledger_title: string;
  locale: string;
  locales: string[];
  theme: string;
  routes: string[];
  accounts: string[];
  currencies: string[];
  tags: string[];
  links: string[];
  payees: string[];
  years: string[];
  /** Declared operating currencies, in ledger order; these get their own
   * report columns while every other currency shares an "Other" column. */
  operating_currencies: string[];
  /** Ledger `render_commas` option: group thousands in displayed amounts. */
  render_commas: boolean;
  /** User-defined `query` directives, sorted by name; shown in the sidebar. */
  user_queries: { name: string; query_string: string }[];
  /** Configured attachment roots (serve --document-root); empty disables
   * document uploads. */
  document_roots: string[];
  errors: unknown[];
  /** Per-account display lifecycle data (balance, up-to-date status, last entry). */
  account_details: Record<string, { balance_string: string; close_date?: string; uptodate_status?: string; last_entry?: string }>;
  mtime?: string;
}

export interface RepairExample {
  before: string;
  after: string;
  note: string;
}

export interface RepairGuide {
  code: string;
  topic: string;
  phase: string;
  short_action: string;
  what: string;
  why: string;
  inspect: string[];
  safe_steps: string[];
  example: RepairExample;
  revalidate: string;
}

export interface DiagnosticContextLine {
  line: number;
  content: string;
}

export interface DiagnosticContext {
  available: boolean;
  path?: string;
  focus_line?: number;
  lines?: DiagnosticContextLine[];
  reason?: string;
}

export interface AdapterClient {
  bootstrap(): Promise<BootstrapPayload>;
  changed(): Promise<boolean>;
  load(route: string, query?: Record<string, string>): Promise<unknown>;
  postJson<T>(url: string, body: unknown): Promise<T>;
  postFormData<T>(url: string, body: FormData): Promise<T>;
  guide(code: string, locale?: string): Promise<RepairGuide>;
  diagnosticContext(path: string, line: number): Promise<DiagnosticContext>;
}

export const PRIVATE_ADAPTER_BASE = "/__orangecount/fava";

interface AdapterEnvelope<T> {
  data: T;
  mtime?: string;
}

interface BootstrapWire {
  accounts: string[];
  currencies: string[];
  tags?: string[];
  links?: string[];
  payees?: string[];
  years?: string[];
  errors: unknown[];
  options?: Record<string, string>;
  fava_options?: Record<string, string>;
  user_queries?: { name: string; query_string: string }[];
  document_roots?: string[];
  account_details?: Record<string, { balance_string: string; close_date?: string; uptodate_status?: string; last_entry?: string }>;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

function formatHttpStatus(response: Response): string {
  if (!response.status) return "invalid response";
  return response.statusText ? `${response.status} ${response.statusText}` : String(response.status);
}

function extractErrorMessage(payload: unknown): string | undefined {
  if (isRecord(payload) && typeof payload.error === "string" && payload.error.trim() !== "") {
    return payload.error;
  }
  return undefined;
}

async function readJsonPayload(response: Response, fallbackContext: string): Promise<unknown> {
  if (typeof response.text === "function") {
    const raw = await response.text();
    if (raw.trim() === "") {
      if (!response.ok) {
        throw new Error(`${fallbackContext} (${formatHttpStatus(response)})`);
      }
      return {};
    }
    try {
      return JSON.parse(raw) as unknown;
    } catch {
      throw new Error(`${fallbackContext} (${formatHttpStatus(response)}): expected JSON response`);
    }
  }
  try {
    return await response.json();
  } catch {
    throw new Error(`${fallbackContext} (${formatHttpStatus(response)}): expected JSON response`);
  }
}

export async function postJson<T>(
  url: string,
  body: unknown,
  fetcher: typeof fetch = fetch,
): Promise<T> {
  const response = await fetcher(url, {
    method: "POST",
    headers: {
      Accept: "application/json",
      "Content-Type": "application/json",
    },
    body: JSON.stringify(body),
  });
  const payload = await readJsonPayload(response, "Request failed");
  if (!response.ok) {
    throw new Error(extractErrorMessage(payload) || `Request failed (${formatHttpStatus(response)})`);
  }
  return payload as T;
}

export async function postFormData<T>(
  url: string,
  body: FormData,
  fetcher: typeof fetch = fetch,
): Promise<T> {
  const response = await fetcher(url, {
    method: "POST",
    headers: {
      Accept: "application/json",
    },
    body,
  });
  const payload = await readJsonPayload(response, "Request failed");
  if (!response.ok) {
    throw new Error(extractErrorMessage(payload) || `Request failed (${formatHttpStatus(response)})`);
  }
  return payload as T;
}

function isDiagnosticContextLine(value: unknown): value is DiagnosticContextLine {
  return isRecord(value)
    && Number.isInteger(value.line)
    && Number(value.line) > 0
    && typeof value.content === "string";
}

function requiredString(value: unknown, field: string): string {
  if (typeof value !== "string" || value.trim() === "") throw new Error(`Invalid repair guidance: ${field} is required`);
  return value;
}

function stringList(value: unknown, field: string): string[] {
  if (!Array.isArray(value) || !value.every((item) => typeof item === "string" && item.trim() !== "")) {
    throw new Error(`Invalid repair guidance: ${field} must be a non-empty string list`);
  }
  return value as string[];
}

function parseRepairGuide(value: unknown): RepairGuide {
  if (!isRecord(value) || !isRecord(value.example)) throw new Error("Invalid repair guidance response");
  const example = value.example;
  return {
    code: requiredString(value.code, "code"),
    topic: requiredString(value.topic, "topic"),
    phase: requiredString(value.phase, "phase"),
    short_action: requiredString(value.short_action, "short_action"),
    what: requiredString(value.what, "what"),
    why: requiredString(value.why, "why"),
    inspect: stringList(value.inspect, "inspect"),
    safe_steps: stringList(value.safe_steps, "safe_steps"),
    example: {
      before: requiredString(example.before, "example.before"),
      after: requiredString(example.after, "example.after"),
      note: requiredString(example.note, "example.note"),
    },
    revalidate: requiredString(value.revalidate, "revalidate"),
  };
}

function parseDiagnosticContext(value: unknown): DiagnosticContext {
  if (!isRecord(value) || typeof value.available !== "boolean") throw new Error("Invalid diagnostic context response");
  if (value.path !== undefined && typeof value.path !== "string") throw new Error("Invalid diagnostic context: path must be a string");
  if (value.focus_line !== undefined && (!Number.isInteger(value.focus_line) || Number(value.focus_line) <= 0)) throw new Error("Invalid diagnostic context: focus_line must be positive");
  const path = typeof value.path === "string" ? value.path : undefined;
  const focusLine = value.focus_line === undefined ? undefined : Number(value.focus_line);
  if (!value.available) {
    if (value.reason !== undefined && typeof value.reason !== "string") throw new Error("Invalid diagnostic context: reason must be a string");
    return {
      ...value,
      available: value.available,
      path,
      focus_line: focusLine,
      reason: value.reason,
    };
  }
  const lines = value.lines;
  if (!Array.isArray(lines) || !lines.every(isDiagnosticContextLine)) {
    throw new Error("Invalid diagnostic context: lines are malformed");
  }
  return {
    ...value,
    available: value.available,
    path,
    focus_line: focusLine,
    lines,
  };
}

function bootstrapPayload(wire: BootstrapWire, mtime = ""): BootstrapPayload {
  const title = wire.options?.title?.trim() || "OrangeCount";
  const locale = wire.fava_options?.locale === "zh-CN" ? "zh-CN" : "en";
  return {
    ledger_title: title,
    locale,
    locales: ["en", "zh-CN"],
    theme: "system",
    routes: ["income_statement", "balance_sheet", "trial_balance", "journal", "query", "holdings", "commodities", "documents", "events", "statistics", "editor", "import", "options", "help", "diagnostics", "account"],
    accounts: wire.accounts || [],
    currencies: wire.currencies || [],
    tags: wire.tags || [],
    links: wire.links || [],
    payees: wire.payees || [],
    years: wire.years || [],
    // The evaluator joins repeated operating_currency declarations into one
    // space-separated value, preserving declaration order.
    operating_currencies: (wire.options?.operating_currency || "").split(/\s+/).filter(Boolean),
    render_commas: (wire.options?.render_commas || "").toUpperCase() === "TRUE",
    errors: wire.errors || [],
    user_queries: wire.user_queries || [],
    document_roots: wire.document_roots || [],
    account_details: wire.account_details || {},
    mtime,
  };
}

export function createAdapterClient(
  fetcher: typeof fetch = fetch,
  base = PRIVATE_ADAPTER_BASE,
): AdapterClient {
  let lastMtime = "";

  async function get<T>(resource: string, query: Record<string, string> = {}): Promise<T> {
    const params = new URLSearchParams(query);
    const response = await fetcher(`${base}/${resource}${params.size ? `?${params}` : ""}`, {
      headers: { Accept: "application/json" },
    });
    const payload = await readJsonPayload(response, "Adapter request failed") as AdapterEnvelope<T> & { error?: string };
    if (!response.ok) throw new Error(extractErrorMessage(payload) || `Adapter request failed (${formatHttpStatus(response)})`);
    if (payload.mtime) lastMtime = payload.mtime;
    return payload.data;
  }

  async function getContext(path: string, line: number): Promise<DiagnosticContext> {
    const params = new URLSearchParams({ path, line: String(line) });
    const response = await fetcher(`/api/v1/diagnostics/context?${params}`, { headers: { Accept: "application/json" } });
    const payload = await readJsonPayload(response, "Diagnostic context request failed") as DiagnosticContext & { error?: string };
    if (!response.ok) throw new Error(extractErrorMessage(payload) || `Diagnostic context request failed (${formatHttpStatus(response)})`);
    return parseDiagnosticContext(payload);
  }

  return {
    bootstrap: async () => {
      const wire = await get<BootstrapWire>("ledger_data");
      return bootstrapPayload(wire, lastMtime);
    },
    changed: async () => get<boolean>("changed", lastMtime ? { mtime: lastMtime } : {}),
    postJson: <T>(url: string, body: unknown) => postJson<T>(url, body, fetcher),
    postFormData: <T>(url: string, body: FormData) => postFormData<T>(url, body, fetcher),
    guide: async (code, locale = "en") => parseRepairGuide(await get<unknown>("help", { topic: `diagnostics/${code}`, locale })),
    diagnosticContext: getContext,
    load: (route, query = {}) => {
      const treeRoutes = new Set(["income_statement", "balance_sheet", "trial_balance"]);
      const directRoutes = new Set(["options", "help", "diagnostics", "source", "editor", "import", "journal", "entry-context", "planning", "planning-review"]);
      const resource = treeRoutes.has(route) || directRoutes.has(route)
        ? route
        : route.startsWith("holdings_by_")
          ? "reports/holdings"
          : `reports/${route}`;
      const params = route.startsWith("holdings_by_")
        ? { ...query, aggregation: route.slice("holdings_".length) }
        : query;
      return get(resource, params);
    },
  };
}

