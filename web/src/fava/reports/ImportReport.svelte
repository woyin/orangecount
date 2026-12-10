<!-- This file is derived from Fava 1.30.12 (commit #aa7538e8971252c9efc52c8a516a3a77d604553f),
which is Copyright (c) 2015-2016 Dominik Aumayr <dominik@aumayr.name> and
distributed under the MIT License. Adapted for OrangeCount; see NOTICE and
web/provenance-manifest.json. The MIT notice is reproduced here:

  Copyright (c) 2015-2016 Dominik Aumayr <dominik@aumayr.name>

  Permission is hereby granted, free of charge, to any person obtaining a copy
  of this software and associated documentation files (the "Software"), to deal
  in the Software without restriction, including without limitation the rights
  to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
  copies of the Software, and to permit persons to whom the Software is
  furnished to do so, subject to the following conditions:

  The above copyright notice and this permission notice shall be included in all
  copies or substantial portions of the Software.

  THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
  IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
  FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
  AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
  LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
  OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
  SOFTWARE. -->

<script lang="ts">
  import { onMount } from "svelte";
  import type { AdapterClient } from "../adapter-client";

  export let adapter: AdapterClient;

  let paths: string[] = [];
  let target = "";
  let importPath = "import.bean";
  let adapterID = "beancount";
  let content = "";
  let snapshotID = "";
  let previewID = "";
  let valid = false;
  interface ImportDiagnostic {
    code: string;
    path: string;
    line: number;
    message: string;
  }

  interface ImportPreviewResponse {
    preview_id?: string;
    valid?: boolean;
    diagnostics?: ImportDiagnostic[];
    rows?: {
      rows?: Record<string, unknown>[];
    };
  }

  interface ImportCommitResponse {
    snapshot_id?: string;
    backup?: string;
  }

  let diagnostics: ImportDiagnostic[] = [];
  let rows: Record<string, unknown>[] = [];
  let status = "";
  let fileInput: HTMLInputElement;

  async function loadTargets() {
    const value = await adapter.load("import") as { paths: string[]; entry: string; snapshot_id: string };
    paths = value.paths ?? [];
    target = value.entry || paths[0] || "";
    snapshotID = value.snapshot_id ?? "";
  }

  // Upstream uploads files into a server-side import directory for later
  // extraction by Python importers; the shell has no import directory, so the
  // selected file is read locally into the import buffer instead.
  function uploadFiles(event: Event) {
    event.preventDefault();
    const files = fileInput?.files;
    if (!files || !files.length) return;
    const file = files[0];
    const reader = new FileReader();
    reader.onload = () => {
      content = typeof reader.result === "string" ? reader.result : "";
      importPath = file.name;
      adapterID = file.name.toLowerCase().endsWith(".csv") ? "csv" : "beancount";
      previewID = "";
      valid = false;
      status = `Loaded ${file.name} (${adapterID})`;
    };
    reader.onerror = () => { status = `Could not read ${file.name}.`; };
    reader.readAsText(file);
    fileInput.value = "";
  }

  async function preview() {
    status = "Previewing…";
    previewID = "";
    try {
      const value = await adapter.postJson<ImportPreviewResponse>("/api/v1/import/preview", { path: importPath, content, adapter: adapterID, mapping: {} });
      previewID = value.preview_id ?? "";
      valid = Boolean(value.valid);
      diagnostics = value.diagnostics ?? [];
      rows = value.rows?.rows ?? [];
      status = valid ? `Preview ready: ${previewID}` : "Preview has diagnostics";
    } catch (value) {
      status = value instanceof Error ? value.message : "Preview failed.";
    }
  }

  async function commit() {
    if (!previewID) return;
    status = "Committing…";
    try {
      const value = await adapter.postJson<ImportCommitResponse>("/api/v1/import/commit", { preview_id: previewID, target, expected_snapshot_id: snapshotID });
      snapshotID = value.snapshot_id ?? snapshotID;
      status = `Committed; backup: ${value.backup ?? ""}`;
      previewID = "";
    } catch (value) {
      status = value instanceof Error ? value.message : "Commit failed.";
    }
  }

  onMount(() => { void loadTargets(); });
</script>

<div class="headerline"><h2>Import</h2><span class="muted">Preview before commit</span></div>
<form class="upload-form" on:submit={uploadFiles}>
  <h2>Upload files for import</h2>
  <input bind:this={fileInput} type="file" accept=".bean,.beancount,.csv" />
  <button type="submit">Upload</button>
</form>
<div class="toolbar">
  <label>Source path <input bind:value={importPath}></label>
  <label>Adapter <select bind:value={adapterID}><option value="beancount">Beancount</option><option value="csv">CSV</option></select></label>
  <label>Target <select bind:value={target}>{#each paths as path (path)}<option value={path}>{path}</option>{/each}</select></label>
</div>
<textarea class="import-buffer" bind:value={content} placeholder="Paste Beancount or CSV content, or upload a file above" spellcheck="false"></textarea>
<div class="toolbar">
  <button type="button" on:click={preview}>Preview</button>
  <button type="button" on:click={commit} disabled={!previewID || !valid}>Commit</button>
  <span class="muted" role="status">{status}</span>
</div>
{#if diagnostics.length}
  <ul class="diagnostics">{#each diagnostics as diagnostic (diagnostic.code + diagnostic.line + diagnostic.message)}<li>{diagnostic.path}:{diagnostic.line}: {diagnostic.message}</li>{/each}</ul>
{/if}
{#if rows.length}
  <table><thead><tr><th>Date</th><th>Account</th><th>Units</th><th>Currency</th></tr></thead><tbody>
    {#each rows as row, index (index)}<tr><td>{String(row.date ?? "")}</td><td>{String(row.account ?? "")}</td><td>{String(row.units ?? "")}</td><td>{String(row.currency ?? "")}</td></tr>{/each}
  </tbody></table>
{/if}

<style>
  .muted { color: var(--text-color-lightest); }
  .toolbar { display:flex; flex-wrap:wrap; gap:.5rem; align-items:center; margin-bottom:.75rem; }
  .upload-form { margin-bottom: 1rem; }
  .upload-form h2 { font-size: 1rem; }
  .import-buffer { width:100%; min-height:18rem; font-family:var(--font-family-editor); }
  .diagnostics { padding:.5rem 1.5rem; color:var(--error); border:1px solid var(--error); }
</style>
