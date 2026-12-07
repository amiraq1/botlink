#!/usr/bin/env node
// Route-level bundle budget.
//
// Walks the built import graph from the entry chunk so the numbers describe
// what a real visit downloads (gzip level 9, the same bytes the server sends),
// then fails when a route grows past its budget or a lazy route starts pulling
// an admin chunk. Run after `pnpm build`.
import { readFile, readdir } from "node:fs/promises";
import path from "node:path";
import { gzipSync } from "node:zlib";

const DIST =
  process.argv[2] ??
  path.join(import.meta.dirname, "..", "src", "frontend", "dist");
const ASSETS = path.join(DIST, "assets");

// Budgets are gzip bytes for the full graph a cold visit downloads, set a few
// percent above the measured values so noise never fails the build but a real
// regression does. Raise them deliberately, with a before/after in the PR.
const BUDGETS = {
  shared: 120_000, // entry + runtime + react + tanstack preload graph + CSS
  room: 132_000, // /a/$token JS + CSS
  chat: 156_000, // /admin/g/$id JS + CSS
};

// Static imports only: dynamic ones are emitted as import(`./x.js`) and are
// exactly the lazy route boundaries we want to exclude.
const STATIC_IMPORT = /from\s*"\.\/([A-Za-z0-9_.-]+\.js)"/g;

const gzipSizes = new Map();

async function gzipSize(name) {
  if (gzipSizes.has(name)) return gzipSizes.get(name);
  const buf = await readFile(path.join(ASSETS, name));
  const size = gzipSync(buf, { level: 9 }).length;
  gzipSizes.set(name, size);
  return size;
}

const graphs = new Map();
async function staticGraph(entry) {
  if (graphs.has(entry)) return graphs.get(entry);
  const seen = new Set();
  const queue = [entry];
  while (queue.length > 0) {
    const name = queue.pop();
    if (seen.has(name)) continue;
    seen.add(name);
    const source = await readFile(path.join(ASSETS, name), "utf8");
    for (const match of source.matchAll(STATIC_IMPORT)) queue.push(match[1]);
  }
  graphs.set(entry, seen);
  return seen;
}

async function sizeOf(names) {
  let total = 0;
  for (const name of names) total += await gzipSize(name);
  return total;
}

function fmt(bytes) {
  return `${(bytes / 1024).toFixed(1)} KiB`;
}

// The entry chunk is the module script the server's index.html references.
const html = await readFile(path.join(DIST, "index.html"), "utf8");
const entryMatch = html.match(/src="\/assets\/([A-Za-z0-9_.-]+\.js)"/);
if (!entryMatch) {
  console.error("bundle budget: no module script found in dist/index.html");
  process.exit(1);
}
const cssFiles = (await readdir(ASSETS)).filter((f) => f.endsWith(".css"));

const shared = await staticGraph(entryMatch[1]);
const sharedCss = new Set(cssFiles.filter((f) => html.includes(`/${f}`)));

async function routeGraph(chunkPrefixes) {
  const chunk = (await readdir(ASSETS)).find((f) =>
    chunkPrefixes.some((p) => f.startsWith(`${p}-`) && f.endsWith(".js")),
  );
  if (!chunk) {
    console.error(`bundle budget: no chunk for ${chunkPrefixes.join(", ")}`);
    process.exit(1);
  }
  const all = new Set(shared);
  for (const name of await staticGraph(chunk)) all.add(name);
  return all;
}

const room = await routeGraph(["AgentRoomPage"]);
const chat = await routeGraph(["AdminGate", "GroupChatPage"]);

const forbiddenInRoom = ["AdminGate", "GroupChatPage", "AdminDashboardPage"];
for (const name of room) {
  const hit = forbiddenInRoom.find((prefix) => name.startsWith(`${prefix}-`));
  if (hit) {
    console.error(`bundle budget: public room graph pulled admin chunk ${name}`);
    process.exit(1);
  }
}

// Every route gets the shared entry graph plus the stylesheets from index.html
// (the admin-only font stylesheet loads with the admin chunk instead).
const sharedBytes = (await sizeOf(shared)) + (await sizeOf(sharedCss));
const roomBytes = (await sizeOf(room)) + (await sizeOf(sharedCss));
const chatBytes =
  (await sizeOf(chat)) + (await sizeOf(sharedCss)) + (await sizeOf(cssFiles));

const rows = [
  ["shared", sharedBytes, BUDGETS.shared],
  ["/a/$token", roomBytes, BUDGETS.room],
  ["/admin/g/$id", chatBytes, BUDGETS.chat],
];

let failed = false;
for (const [label, bytes, budget] of rows) {
  const ok = bytes <= budget;
  if (!ok) failed = true;
  console.log(
    `${ok ? "ok  " : "FAIL"} ${label.padEnd(12)} ${fmt(bytes).padStart(10)} / ${fmt(budget)}`,
  );
}
if (failed) {
  console.error("bundle budget exceeded");
  process.exit(1);
}
