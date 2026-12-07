#!/usr/bin/env node
// Pre-compresses the built frontend.
//
// The Go server used to gzip every response on the fly at BestSpeed, so each
// JS/CSS request paid compression CPU and got a weaker ratio than the same
// bytes compressed once at level 9. This script writes `<asset>.gz` next to
// each compressible asset; internal/server serves the sibling when the client
// sends `Accept-Encoding: gzip` and falls back to the plain file otherwise.
//
// It is deterministic: the same dist bytes always produce the same .gz bytes.
import { readFile, readdir, rm, stat, writeFile } from "node:fs/promises";
import path from "node:path";
import { gzipSync } from "node:zlib";

const DIST =
  process.argv[2] ??
  path.join(import.meta.dirname, "..", "src", "frontend", "dist");

// Already-compressed formats (woff2, webp, png, ico) are skipped on purpose.
const COMPRESSIBLE = new Set([
  ".js",
  ".mjs",
  ".css",
  ".html",
  ".svg",
  ".json",
  ".txt",
]);

// Below ~1 KiB the gzip header costs more than it saves.
const MIN_BYTES = 1024;

async function walk(dir) {
  const out = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...(await walk(full)));
    else if (entry.isFile()) out.push(full);
  }
  return out;
}

let files = 0;
let rawTotal = 0;
let gzTotal = 0;

for (const file of await walk(DIST)) {
  if (file.endsWith(".gz")) continue;
  const ext = path.extname(file).toLowerCase();
  if (!COMPRESSIBLE.has(ext)) continue;
  const info = await stat(file);
  const gzPath = `${file}.gz`;
  if (info.size < MIN_BYTES) {
    await rm(gzPath, { force: true });
    continue;
  }
  const raw = await readFile(file);
  const gz = gzipSync(raw, { level: 9 });
  if (gz.length >= raw.length - 64) {
    await rm(gzPath, { force: true });
    continue;
  }
  await writeFile(gzPath, gz);
  files += 1;
  rawTotal += raw.length;
  gzTotal += gz.length;
}

const pct = rawTotal === 0 ? 0 : (1 - gzTotal / rawTotal) * 100;
console.log(
  `precompress: ${files} asset(s), ${rawTotal} B -> ${gzTotal} B gzip (−${pct.toFixed(1)} %)`,
);
