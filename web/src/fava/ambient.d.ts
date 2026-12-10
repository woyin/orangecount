declare module "*.wasm" {
  const url: string;
  export default url;
}

declare module "*/router.mjs" {
  export const ROUTES: readonly string[];
  export interface ParsedRoute {
    route: string;
    account: string;
    query: Record<string, string>;
    pathname: string;
    helpPage: string;
  }
  export function parseRoute(input: string | URL, basePath?: string): ParsedRoute;
  export function routeHref(
    route: string,
    options?: { account?: string; query?: Record<string, string> },
  ): string;
  export function updateQuery(current: string | URL, changes: Record<string, string>): string;
  export function pageLabel(route: string): string;
}

declare module "*/state.mjs" {
  import type { Readable } from "svelte/store";
  export const DEFAULT_LOCALE: "en";
  export const DEFAULT_THEME: "system";
  export interface ShellState {
    route: string;
    helpPage: string;
    account?: string;
    locale: "en" | "zh-CN";
    theme: "system" | "dark" | "light";
    loading: boolean;
    error: string | null;
    sidebarOpen: boolean;
    ledgerTitle: string;
    accounts: string[];
    tags: string[];
    links: string[];
    payees: string[];
    years: string[];
    userQueries: { name: string; query_string: string }[];
    documentRoots: string[];
    operatingCurrencies: string[];
    renderCommas: boolean;
    accountDetails: Record<string, { balance_string: string; close_date?: string; uptodate_status?: string; last_entry?: string }>;
    query: Record<string, string>;
    revision: number;
    errors: unknown[];
  }
  export interface ShellAction {
    type: string;
    [key: string]: unknown;
  }
  export function initialShellState(route: string): ShellState;
  export function reduceShellState(state: ShellState, action: ShellAction): ShellState;
  export function createShellStore(initial: ShellState): Readable<ShellState> & {
    dispatch(action: ShellAction): void;
  };
}
