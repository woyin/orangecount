import assert from "node:assert/strict";
import test from "node:test";

import { createAdapterClient, postFormData } from "../../src/fava/adapter-client.ts";
import { translate } from "../../src/translations.ts";

function guidePayload(overrides = {}) {
  return {
    data: {
      code: "E-PARSE-DATE",
      topic: "diagnostics/E-PARSE-DATE",
      phase: "fix-first-syntax",
      short_action: "Correct the date",
      what: "A date is invalid.",
      why: "The ledger cannot be evaluated.",
      inspect: ["Inspect the date."],
      safe_steps: ["Correct the reviewed date."],
      example: { before: "2026-02-30", after: "2026-02-28", note: "Use the source record." },
      revalidate: "Run check again.",
      ...overrides,
    },
  };
}

test("adapter validates repair guidance and context payloads", async () => {
  const calls = [];
  const client = createAdapterClient(async (url) => {
    calls.push(String(url));
    if (String(url).includes("diagnostics/context")) {
      return { ok: true, json: async () => ({ available: true, path: "main.bean", focus_line: 2, lines: [{ line: 1, content: "before" }, { line: 2, content: "focus" }, { line: 3, content: "after" }] }) };
    }
    return { ok: true, json: async () => guidePayload() };
  });
  const guide = await client.guide("E-PARSE-DATE", "zh-CN");
  assert.equal(guide.topic, "diagnostics/E-PARSE-DATE");
  const context = await client.diagnosticContext("main.bean", 2);
  assert.equal(context.lines.length, 3);
  assert.match(calls[0], /locale=zh-CN/);
});

test("adapter rejects malformed repair guidance and context", async () => {
  const malformedGuide = createAdapterClient(async () => ({ ok: true, json: async () => guidePayload({ example: { before: "only" } }) }));
  await assert.rejects(() => malformedGuide.guide("E-PARSE-DATE"), /Invalid repair guidance/);

  const malformedContext = createAdapterClient(async () => ({ ok: true, json: async () => ({ available: true, lines: [{ line: 1 }] }) }));
  await assert.rejects(() => malformedContext.diagnosticContext("main.bean", 1), /Invalid diagnostic context/);
});

test("adapter handles non-JSON error responses with actionable HTTP status", async () => {
  const html502 = createAdapterClient(async () => ({
    ok: false,
    status: 502,
    statusText: "Bad Gateway",
    text: async () => "<html><body>502 Bad Gateway</body></html>",
  }));

  await assert.rejects(
    () => html502.load("journal"),
    (err) => {
      assert.ok(err instanceof Error);
      assert.ok(!(err instanceof SyntaxError));
      assert.match(err.message, /502 Bad Gateway/);
      assert.match(err.message, /expected JSON response/);
      return true;
    },
  );

  await assert.rejects(
    () => html502.diagnosticContext("main.bean", 5),
    (err) => {
      assert.ok(err instanceof Error);
      assert.ok(!(err instanceof SyntaxError));
      assert.match(err.message, /502 Bad Gateway/);
      return true;
    },
  );
});

test("adapter postJson sends JSON payload and handles success and errors", async () => {
  const calls = [];
  const client = createAdapterClient(async (url, init) => {
    calls.push({ url: String(url), init });
    if (String(url).endsWith("/ok")) {
      return {
        ok: true,
        status: 200,
        statusText: "OK",
        text: async () => JSON.stringify({ valid: true, diagnostics: [] }),
      };
    }
    if (String(url).endsWith("/json-err")) {
      return {
        ok: false,
        status: 409,
        statusText: "Conflict",
        text: async () => JSON.stringify({ error: "snapshot mismatch" }),
      };
    }
    return {
      ok: false,
      status: 502,
      statusText: "Bad Gateway",
      text: async () => "<html>Bad Gateway</html>",
    };
  });

  const ok = await client.postJson("/api/v1/editor/ok", { path: "main.bean" });
  assert.deepEqual(ok, { valid: true, diagnostics: [] });
  assert.equal(calls[0].init.method, "POST");
  assert.equal(calls[0].init.headers["Content-Type"], "application/json");
  assert.equal(calls[0].init.body, JSON.stringify({ path: "main.bean" }));

  await assert.rejects(() => client.postJson("/api/v1/editor/json-err", {}), /snapshot mismatch/);

  await assert.rejects(
    () => client.postJson("/api/v1/editor/html-err", {}),
    (err) => {
      assert.ok(err instanceof Error);
      assert.ok(!(err instanceof SyntaxError));
      assert.match(err.message, /502 Bad Gateway/);
      return true;
    },
  );
});

test("adapter postFormData sends FormData without Content-Type and handles responses", async () => {
  const calls = [];
  const fetcher = async (url, init) => {
    calls.push({ url: String(url), init });
    if (String(url).endsWith("/upload-ok")) {
      return {
        ok: true,
        status: 200,
        statusText: "OK",
        text: async () => JSON.stringify({ data: { message: "Uploaded." } }),
      };
    }
    if (String(url).endsWith("/upload-err")) {
      return {
        ok: false,
        status: 400,
        statusText: "Bad Request",
        text: async () => JSON.stringify({ error: "missing file" }),
      };
    }
    return {
      ok: false,
      status: 502,
      statusText: "Bad Gateway",
      text: async () => "<html>Bad Gateway</html>",
    };
  };

  const client = createAdapterClient(fetcher);
  const body = new FormData();
  body.append("account", "Assets:Cash");

  const ok = await client.postFormData("/__orangecount/fava/upload-ok", body);
  assert.deepEqual(ok, { data: { message: "Uploaded." } });
  assert.equal(calls[0].init.method, "POST");
  assert.equal(calls[0].init.headers.Accept, "application/json");
  assert.equal(calls[0].init.headers["Content-Type"], undefined);
  assert.equal(calls[0].init.body, body);

  await assert.rejects(() => postFormData("/__orangecount/fava/upload-err", body, fetcher), /missing file/);
  await assert.rejects(
    () => client.postFormData("/__orangecount/fava/upload-html", body),
    (err) => {
      assert.ok(err instanceof Error);
      assert.ok(!(err instanceof SyntaxError));
      assert.match(err.message, /502 Bad Gateway/);
      return true;
    },
  );
});

test("translate resolves locale catalogs and falls back cleanly", () => {
  assert.equal(translate("en", "journal"), "Journal");
  assert.equal(translate("zh-CN", "journal"), "日记账");
  assert.equal(translate("fr", "journal"), "Journal");
  assert.equal(translate("en", "nonexistentKey"), "nonexistentKey");
});
