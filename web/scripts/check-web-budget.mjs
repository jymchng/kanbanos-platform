#!/usr/bin/env node
// Web bundle budget. Reads the Vite manifest after `npm run build`, measures
// every entry and lazy route chunk (raw + gzip), plus all JS assets in total,
// and compares them with performance-budget.json.
//
// Intentional update: UPDATE_WEB_BUDGET=1 npm run budget:web
// The render budget lives in the same file and is updated by
// UPDATE_RENDER_BUDGET=1 npm run budget:render:update.

import { existsSync, readFileSync, readdirSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";
import { budgetKeyFor } from "./budget-keys.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const budgetPath = resolve(root, "performance-budget.json");
const manifestPath = resolve(root, "dist/.vite/manifest.json");
const assetsDir = resolve(root, "dist/assets");
const update = process.env.UPDATE_WEB_BUDGET === "1";
// Vite/Rollup output varies by a few hundred bytes between local and CI
// toolchains. Keep a small tolerance so the gate catches real regressions
// instead of that noise.
const TOLERANCE_BYTES = 1024;

if (!existsSync(manifestPath)) {
  console.error("web budget: dist/.vite/manifest.json is missing; run `npm run build` first.");
  process.exit(1);
}

const manifest = JSON.parse(readFileSync(manifestPath, "utf8"));
const budget = existsSync(budgetPath)
  ? JSON.parse(readFileSync(budgetPath, "utf8"))
  : { bundle: {}, render: {} };

const measure = (relative) => {
  const bytes = readFileSync(resolve(root, "dist", relative));
  return { raw: bytes.length, gzip: gzipSync(bytes).length };
};

const rows = [];
for (const [source, entry] of Object.entries(manifest)) {
  if ((!entry.isEntry && !entry.isDynamicEntry) || !entry.file?.endsWith(".js")) continue;
  rows.push({ key: budgetKeyFor(source), file: entry.file, ...measure(entry.file) });
}

// A build should not produce two chunks with the same base name, but merge
// defensively (sum) instead of silently dropping one.
const byKey = new Map();
for (const row of rows) {
  const existing = byKey.get(row.key);
  if (existing) {
    existing.raw += row.raw;
    existing.gzip += row.gzip;
  } else {
    byKey.set(row.key, { ...row });
  }
}
rows.length = 0;
rows.push(...byKey.values());

let totalRaw = 0;
let totalGzip = 0;
for (const file of readdirSync(assetsDir).filter((name) => name.endsWith(".js"))) {
  const size = measure(`assets/${file}`);
  totalRaw += size.raw;
  totalGzip += size.gzip;
}
rows.push({ key: "__total__", file: "dist/assets/*.js", raw: totalRaw, gzip: totalGzip });
rows.sort((a, b) => a.key.localeCompare(b.key));

const kib = (bytes) => `${(bytes / 1024).toFixed(1)} KiB`;
const printRows = () => {
  for (const row of rows) {
    console.log(`  ${row.key.padEnd(48)} ${kib(row.raw).padStart(10)} raw  ${kib(row.gzip).padStart(10)} gzip`);
  }
};

if (update) {
  const bundle = {};
  for (const row of rows) bundle[row.key] = { raw: row.raw, gzip: row.gzip };
  writeFileSync(budgetPath, `${JSON.stringify({ ...budget, bundle }, null, 2)}\n`);
  console.log(`Updated web bundle budget in ${budgetPath}:`);
  printRows();
  process.exit(0);
}

let failed = false;
const missing = [];
const stale = [];
console.log("Web bundle budget:");
for (const row of rows) {
  const limit = budget.bundle?.[row.key];
  if (!limit) {
    missing.push(row.key);
    failed = true;
    console.log(`  MISSING  ${row.key} (${kib(row.raw)} raw, ${kib(row.gzip)} gzip)`);
    continue;
  }
  const rawOver = row.raw > limit.raw + TOLERANCE_BYTES;
  const gzipOver = row.gzip > limit.gzip + TOLERANCE_BYTES;
  if (rawOver || gzipOver) failed = true;
  const status = rawOver || gzipOver ? "FAIL" : "ok";
  console.log(
    `  ${status.padEnd(6)} ${row.key.padEnd(48)} raw ${kib(row.raw)} / ${kib(limit.raw)}  gzip ${kib(row.gzip)} / ${kib(limit.gzip)}`,
  );
}
for (const key of Object.keys(budget.bundle ?? {})) {
  if (!rows.some((row) => row.key === key)) stale.push(key);
}
if (missing.length > 0) {
  console.error(`\nWeb budget: no recorded budget for ${missing.join(", ")}.`);
}
if (stale.length > 0) {
  console.error(`\nWeb budget: stale budget entries for ${stale.join(", ")}.`);
}
if (failed || stale.length > 0) {
  console.error(
    "\nWeb bundle budget exceeded. If the growth is intentional, run:\n  UPDATE_WEB_BUDGET=1 npm run budget:web\nand commit web/performance-budget.json.",
  );
  process.exit(1);
}
console.log("\nWeb bundle budget OK.");
