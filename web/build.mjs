import { build } from "esbuild";
import svelte from "esbuild-svelte";
import { copyFile, mkdir, rm, writeFile } from "node:fs/promises";
import path from "node:path";

const webRoot = import.meta.dirname;
const staging = path.join(webRoot, "staging", "fava-shell");

// Asset hrefs must be root-absolute: the Go server serves this same shell for
// every client route, so a relative "./app.js" under /income_statement/ would
// resolve to /income_statement/app.js and load the shell HTML as the module.
const indexHTML = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <title>OrangeCount</title>
    <meta name="theme-color" content="#3b82f6">
    <link rel="manifest" href="/manifest.webmanifest">
    <link rel="stylesheet" href="/app.css">
    <style>#app { display: contents; }</style>
  </head>
  <body>
    <div id="app"></div>
    <script type="module" src="/app.js"></script>
  </body>
</html>
`;

await rm(staging, { recursive: true, force: true });
await mkdir(staging, { recursive: true });
await build({
  entryPoints: [path.join(webRoot, "src", "fava", "main.ts")],
  // Pin the working directory so module comments and relative resolution do
  // not depend on where the caller invoked the script from; otherwise
  // `node web/build.mjs` and `npm --prefix web run build` produce different
  // bytes and the embedded-asset sync would look like a spurious change.
  absWorkingDir: webRoot,
  bundle: true,
  format: "esm",
  target: "es2022",
  outfile: path.join(staging, "app.js"),
  metafile: false,
  sourcemap: false,
  minify: false,
  legalComments: "eof",
  loader: { ".woff": "dataurl", ".woff2": "dataurl", ".wasm": "dataurl" },
  // web-tree-sitter contains Node-only fallbacks guarded by environment
  // checks; they never run in the browser, so keep them unbundled.
  external: ["fs/promises", "module", "fs", "path", "url"],
  plugins: [svelte({ compilerOptions: { dev: false } })],
});
await writeFile(path.join(staging, "index.html"), indexHTML);
await writeFile(path.join(staging, "manifest.json"), `${JSON.stringify({
  name: "orangecount-fava-shell",
  artifact: "development-only",
  adapter: "private-orange-count-fava-shaped",
  entry: "index.html",
}, null, 2)}\n`);
if (process.env.ORANGECOUNT_SYNC_EMBEDDED === "1") {
  const embedded = path.join(webRoot, "..", "internal", "web", "assets", "transplanted");
  await rm(embedded, { recursive: true, force: true });
  await mkdir(embedded, { recursive: true });
  for (const name of ["app.css", "app.js", "index.html", "manifest.json"]) {
    await copyFile(path.join(staging, name), path.join(embedded, name));
  }
  console.log(`synced transplanted shell into internal/web/assets/transplanted`);
} else {
  console.log(`built sanitized Fava shell into web/staging/fava-shell`);
}
