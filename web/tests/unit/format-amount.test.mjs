import assert from "node:assert/strict";
import test from "node:test";

import {
  currenciesInTree,
  formatAmount,
  parseJournalReport,
  parseTableReport,
  parseTreeReport,
} from "../../src/fava/reports/types.ts";

const wire = (display) => ({ display, exact: display, approximate: false });

test("leaves amounts ungrouped unless the ledger asks for commas", () => {
  assert.equal(formatAmount(wire("1622607.76")), "1622607.76");
  assert.equal(formatAmount(wire("1622607.76"), false), "1622607.76");
  assert.equal(formatAmount(undefined), "");
});

test("groups thousands only in the integer part", () => {
  assert.equal(formatAmount(wire("1622607.76"), true), "1,622,607.76");
  assert.equal(formatAmount(wire("100"), true), "100");
  assert.equal(formatAmount(wire("1000"), true), "1,000");
  assert.equal(formatAmount(wire("260000"), true), "260,000");
  assert.equal(formatAmount(wire("0.123456"), true), "0.123456");
});

test("keeps the sign and never regroups the fraction", () => {
  assert.equal(formatAmount(wire("-410242.97"), true), "-410,242.97");
  assert.equal(formatAmount(wire("-0.41"), true), "-0.41");
  assert.equal(formatAmount(wire("1234512345.123"), true), "1,234,512,345.123");
});

test("leaves a non-terminating rational untouched", () => {
  // Decimal.String emits a slash only for a non-terminating rational; grouping
  // it would corrupt a value the user must be able to read exactly.
  assert.equal(formatAmount(wire("1000/3"), true), "1000/3");
});

function sampleChart(overrides = {}) {
  return {
    kind: "line",
    title: "Net Worth",
    unit: "USD",
    currency: "USD",
    valuation: "at_cost",
    period: "all",
    interval: "month",
    measure: "balance",
    series: [{ label: "USD", points: [{ date: "2026-01-31", value: wire("100.00") }] }],
    ...overrides,
  };
}

function sampleTreeNode(overrides = {}) {
  return {
    account: "Assets",
    balance: { USD: wire("100.00") },
    balance_children: { USD: wire("150.00") },
    cost: null,
    cost_children: null,
    children: [
      {
        account: "Assets:Cash",
        balance: { EUR: wire("50.00") },
        balance_children: { EUR: wire("50.00") },
        cost: { USD: wire("55.00") },
        cost_children: { USD: wire("55.00") },
        children: [],
        has_txns: true,
      },
    ],
    has_txns: false,
    ...overrides,
  };
}

test("parseTreeReport validates nested trees, charts, and date_range", () => {
  const parsed = parseTreeReport({
    date_range: { begin: "2026-01-01", end: "2026-12-31" },
    charts: [sampleChart()],
    trees: [sampleTreeNode()],
  });
  assert.equal(parsed.trees[0].children[0].account, "Assets:Cash");
  assert.equal(parsed.charts.length, 1);

  const nullRange = parseTreeReport({ date_range: null, charts: [], trees: [] });
  assert.equal(nullRange.date_range, null);

  assert.throws(
    () => parseTreeReport({ date_range: { begin: "2026-01-01" }, charts: [], trees: [] }),
    /invalid report date range/,
  );
  assert.throws(
    () => parseTreeReport({ date_range: null, charts: [], trees: [{ account: "Assets" }] }),
    /invalid tree-report payload/,
  );
  assert.throws(
    () => parseTreeReport({ date_range: null, charts: [sampleChart({ series: [{ label: "USD", points: [{ date: 123, value: wire("1") }] }] })], trees: [] }),
    /invalid tree-report payload/,
  );
});

test("parseTableReport validates columns, rows, and optional charts", () => {
  const parsed = parseTableReport({
    columns: ["account", "units"],
    rows: [{ account: "Assets:Cash", units: "100 USD" }],
    chart: sampleChart(),
    average_cost_chart: sampleChart({ measure: "average-cost" }),
  });
  assert.deepEqual(parsed.columns, ["account", "units"]);
  assert.equal(parsed.rows.length, 1);
  assert.equal(parsed.average_cost_chart?.measure, "average-cost");

  assert.throws(() => parseTableReport({ columns: [1], rows: [] }), /invalid table-report payload/);
  assert.throws(() => parseTableReport({ columns: ["a"], rows: ["bad"] }), /invalid table-report payload/);
  assert.throws(() => parseTableReport({ columns: ["a"], rows: [], chart: { kind: "line" } }), /invalid table-report chart/);
  assert.throws(() => parseTableReport({ columns: ["a"], rows: [], average_cost_chart: { kind: "line" } }), /invalid average-cost chart/);
});

test("parseJournalReport validates entries array", () => {
  const parsed = parseJournalReport({
    entries: [{ type: "transaction", date: "2026-01-05", narration: "Coffee" }],
  });
  assert.equal(parsed.entries.length, 1);
  assert.equal(parsed.entries[0].narration, "Coffee");

  assert.throws(() => parseJournalReport({ entries: "nope" }), /invalid journal payload/);
  assert.throws(() => parseJournalReport({ entries: [null] }), /invalid journal payload/);
});

test("currenciesInTree collects sorted unique currencies across descendants", () => {
  assert.deepEqual(currenciesInTree(sampleTreeNode()), ["EUR", "USD"]);
});
