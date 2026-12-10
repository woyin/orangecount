import assert from "node:assert/strict";
import test from "node:test";

import { fuzzyfilter, fuzzytest, fuzzywrap } from "../../src/fava/lib/fuzzy.ts";
import {
  DateColumn,
  NumberColumn,
  Sorter,
  StringColumn,
  UnsortedColumn,
  get_direction,
} from "../../src/fava/sort/index.ts";
import { all_matching, stratify } from "../../src/fava/lib/tree.ts";
import { basename, dirnameBasename, documentHasAccount, ext } from "../../src/fava/lib/paths.ts";
import { escape_for_regex } from "../../src/fava/lib/regex.ts";
import { assert_is_error, errorWithCauses } from "../../src/fava/lib/errors.ts";

test("fuzzytest scores exact substrings quadratically", () => {
  assert.equal(fuzzytest("cash", "Assets:Cash"), 16);
  assert.ok(fuzzytest("acs", "Assets:Cash:Reserve01") > 0);
  assert.equal(fuzzytest("zzz", "Assets:Cash"), 0);
});

test("fuzzytest treats lowercase patterns as case-insensitive", () => {
  assert.ok(fuzzytest("cash", "ASSETS:CASH") > 0);
});

test("fuzzyfilter sorts better matches first and drops misses", () => {
  const suggestions = ["Assets:Cash", "Expenses:Food", "Assets:Cash:Reserve01"];
  assert.deepEqual(fuzzyfilter("cash", suggestions), [
    "Assets:Cash",
    "Assets:Cash:Reserve01",
  ]);
  assert.deepEqual(fuzzyfilter("", suggestions), suggestions);
});

test("fuzzywrap marks exact substring matches", () => {
  assert.deepEqual(fuzzywrap("cash", "Assets:Cash"), [
    ["text", "Assets:"],
    ["match", "Cash"],
  ]);
  assert.deepEqual(fuzzywrap("", "Assets:Cash"), [["text", "Assets:Cash"]]);
});

test("fuzzywrap falls back to plain text when not all characters match", () => {
  assert.deepEqual(fuzzywrap("xyz", "Assets:Cash"), [["text", "Assets:Cash"]]);
});

test("sort columns and Sorter order rows without mutating input", () => {
  assert.equal(get_direction("asc"), 1);
  assert.equal(get_direction("desc"), -1);

  const rows = [
    { name: "Charlie", amount: 20, date: "2026-03-01" },
    { name: "Alice", amount: 100, date: "2026-01-15" },
    { name: "Bob", amount: -5, date: "2026-02-10" },
  ];
  const snapshot = rows.map((r) => r.name);

  const unsorted = new UnsortedColumn("raw");
  assert.deepEqual(unsorted.sort(rows), rows);

  const byAmount = new NumberColumn("amount", (r) => r.amount);
  const byName = new StringColumn("name", (r) => r.name);
  const byDate = new DateColumn("date");

  const s1 = new Sorter(byAmount, "asc");
  assert.deepEqual(s1.sort(rows).map((r) => r.name), ["Bob", "Charlie", "Alice"]);

  const s2 = s1.switchColumn(byAmount);
  assert.equal(s2.order, "desc");
  assert.deepEqual(s2.sort(rows).map((r) => r.name), ["Alice", "Charlie", "Bob"]);

  const s3 = s2.switchColumn(byName);
  assert.equal(s3.order, "asc");
  assert.deepEqual(s3.sort(rows).map((r) => r.name), ["Alice", "Bob", "Charlie"]);

  const s4 = new Sorter(byDate, "desc");
  assert.deepEqual(s4.sort(rows).map((r) => r.date), ["2026-03-01", "2026-02-10", "2026-01-15"]);
  assert.deepEqual(rows.map((r) => r.name), snapshot);
});

test("tree stratify inserts implicit parents and all_matching traverses DFS", () => {
  const items = [
    { account: "Assets:Bank:Checking", balance: 100 },
    { account: "Assets:Cash", balance: 25 },
    { account: "Assets:Bank", balance: 0 },
  ];
  const root = stratify(
    items,
    (d) => d.account,
    (name, d) => ({ name, balance: d?.balance ?? null }),
    (name) => {
      const idx = name.lastIndexOf(":");
      return idx < 0 ? "" : name.slice(0, idx);
    },
  );

  assert.equal(root.name, "");
  assert.equal(root.children.length, 1);
  assert.equal(root.children[0].name, "Assets");
  assert.equal(root.children[0].balance, null);
  const bank = root.children[0].children.find((n) => n.name === "Assets:Bank");
  assert.equal(bank?.balance, 0);
  assert.equal(bank?.children[0].name, "Assets:Bank:Checking");

  const nonZero = [...all_matching(root, (n) => (n.balance ?? 0) > 0)].map((n) => n.name);
  assert.deepEqual(nonZero, ["Assets:Bank:Checking", "Assets:Cash"]);
});

test("path helpers handle unix, windows, and mixed separators", () => {
  assert.equal(basename("/docs/Assets/Cash/2026-01-01 receipt.pdf"), "2026-01-01 receipt.pdf");
  assert.equal(basename("C:\\docs\\Assets\\file.txt"), "file.txt");
  assert.equal(ext("2026-01-01 receipt.pdf"), "pdf");
  assert.equal(ext("no-extension"), "");

  assert.equal(documentHasAccount("/docs/Assets/Cash/2026-01-01.pdf", "Assets:Cash"), true);
  assert.equal(documentHasAccount("C:\\docs\\Assets\\Cash\\2026-01-01.pdf", "Assets:Cash"), true);
  assert.equal(documentHasAccount("/docs/Expenses/Food/2026-01-01.pdf", "Assets:Cash"), false);

  assert.deepEqual(dirnameBasename("/"), ["", "/"]);
  assert.deepEqual(dirnameBasename("plain.bean"), ["", "plain.bean"]);
  assert.deepEqual(dirnameBasename("/a/b/c.bean"), ["/a/b/", "c.bean"]);
  assert.deepEqual(dirnameBasename("C:\\a\\b\\c.bean"), ["C:\\a\\b\\", "c.bean"]);
});

test("escape_for_regex escapes all regex metacharacters", () => {
  const literal = "a.b*c+d-e?f^g$h{i}(j)|[k]\\l";
  const escaped = escape_for_regex(literal);
  assert.match(literal, new RegExp(`^${escaped}$`));
  assert.doesNotMatch("axbxc", new RegExp(`^${escaped}$`));
});

test("error helpers format cause chains and assert Error instances", () => {
  const root = new Error("disk full");
  const mid = new Error("write failed", { cause: root });
  const top = new Error("commit aborted", { cause: mid });
  assert.equal(
    errorWithCauses(top),
    "commit aborted\n  Caused by: write failed\n  Caused by: disk full",
  );
  assert.equal(errorWithCauses(new Error("plain", { cause: "string-cause" })), "plain");

  assert.doesNotThrow(() => assert_is_error(root));
  const origError = console.error;
  console.error = () => {};
  try {
    assert.throws(() => assert_is_error("not an error"), /INTERNAL ERROR/);
  } finally {
    console.error = origError;
  }
});
