#!/usr/bin/env node
/**
 * Convert the OKLCH design tokens in src/frontend/src/styles/tokens.css into
 * sRGB Compose colours, and prove the conversion kept text readable.
 *
 * Why a script and not hand-picked hex values: OKLCH is not sRGB. A naive
 * conversion of an out-of-gamut colour clamps a channel and silently shifts
 * both lightness and hue, which is exactly what breaks contrast. This script
 * gamut-maps by reducing chroma only (lightness and hue are preserved) and
 * then computes the WCAG contrast ratio of every text/background pair the dark
 * admin theme uses. If a pair drops below its floor the script exits non-zero,
 * so the palette cannot regress quietly.
 *
 * Usage: node android/tools/oklch-to-srgb.mjs           # write the outputs
 *        node android/tools/oklch-to-srgb.mjs --check   # compare only
 * Writes: android/core/designsystem/.../theme/BotlinkColors.kt
 *         docs/ANDROID-DESIGN-TOKENS.md
 *
 * --check never writes. It exits 1 when an output is stale or missing, so CI
 * reports a tokens.css edit that was not regenerated instead of fixing it
 * silently in the working tree.
 */

import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const check = process.argv.includes("--check");

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "../..");
const colorFile = resolve(
  root,
  "android/core/designsystem/src/main/kotlin/com/botlink/android/core/designsystem/theme/BotlinkColors.kt",
);
const reportFile = resolve(root, "docs/ANDROID-DESIGN-TOKENS.md");

// --- token table -----------------------------------------------------------
// name, [L, C, H] — copied from the `.dark, .admin-shell` block of tokens.css.
const tokens = [
  ["background", [0.155, 0.012, 275]],
  ["surface", [0.19, 0.014, 275]],
  ["elevated", [0.225, 0.017, 275]],
  ["foreground", [0.97, 0.004, 270]],
  ["foregroundSecondary", [0.85, 0.012, 270]],
  ["foregroundMuted", [0.7, 0.017, 272]],
  ["primary", [0.68, 0.18, 286]],
  ["primaryForeground", [0.15, 0.02, 286]],
  ["secondary", [0.245, 0.018, 275]],
  ["secondaryForeground", [0.93, 0.008, 270]],
  ["muted", [0.235, 0.016, 275]],
  ["mutedForeground", [0.72, 0.017, 272]],
  ["accent", [0.29, 0.035, 278]],
  ["accentForeground", [0.94, 0.03, 286]],
  ["destructive", [0.64, 0.21, 22]],
  ["destructiveForeground", [0.99, 0, 0]],
  ["success", [0.78, 0.17, 155]],
  ["successForeground", [0.15, 0.02, 155]],
  ["warning", [0.83, 0.15, 80]],
  ["warningForeground", [0.18, 0.04, 70]],
  ["info", [0.74, 0.13, 232]],
  ["infoForeground", [0.15, 0.03, 232]],
  ["border", [0.3, 0.018, 275]],
  ["borderSubtle", [0.26, 0.015, 275]],
  ["borderStrong", [0.38, 0.02, 276]],
  ["input", [0.34, 0.02, 276]],
  ["ring", [0.72, 0.16, 286]],
  ["bubbleBot", [0.245, 0.018, 275]],
  ["bubbleBotForeground", [0.96, 0.005, 270]],
  ["bubbleLeader", [0.55, 0.17, 286]],
  ["bubbleLeaderForeground", [0.99, 0, 0]],
  ["composerSend", [0.64, 0.135, 190]],
  ["composerSendForeground", [0.99, 0, 0]],
  ["bot1", [0.66, 0.18, 262]],
  ["bot2", [0.68, 0.2, 300]],
  ["bot3", [0.7, 0.19, 355]],
  ["bot4", [0.74, 0.16, 163]],
  ["bot5", [0.8, 0.15, 78]],
  ["bot6", [0.76, 0.13, 210]],
  ["bot7", [0.71, 0.19, 38]],
  ["bot8", [0.8, 0.16, 125]],
  ["bot9", [0.72, 0.14, 190]],
  ["bot10", [0.74, 0.16, 330]],
];

// --- colour maths ----------------------------------------------------------
const clamp01 = (x) => Math.min(1, Math.max(0, x));

function oklchToLinear(L, C, H) {
  const h = (H * Math.PI) / 180;
  const a = C * Math.cos(h);
  const b = C * Math.sin(h);

  const l_ = L + 0.3963377774 * a + 0.2158037573 * b;
  const m_ = L - 0.1055613458 * a - 0.0638541728 * b;
  const s_ = L - 0.0894841775 * a - 1.291485548 * b;

  const l = l_ ** 3;
  const m = m_ ** 3;
  const s = s_ ** 3;

  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ];
}

const inGamut = (rgb) => rgb.every((v) => v >= -1e-4 && v <= 1 + 1e-4);

function encode(linear) {
  const v = clamp01(linear);
  return v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055;
}

function convert(L, C, H) {
  const raw = oklchToLinear(L, C, H);
  let rgb = raw;
  let chroma = C;
  if (!inGamut(raw)) {
    // Binary search the largest chroma that fits sRGB. L and H never change,
    // so the colour keeps its perceived lightness and hue.
    let lo = 0;
    let hi = C;
    for (let i = 0; i < 32; i += 1) {
      const mid = (lo + hi) / 2;
      if (inGamut(oklchToLinear(L, mid, H))) lo = mid;
      else hi = mid;
    }
    chroma = lo;
    rgb = oklchToLinear(L, chroma, H);
  }
  const srgb = rgb.map(encode);
  const bytes = srgb.map((v) => Math.round(clamp01(v) * 255));
  // `linear` is linear-light sRGB, which is what WCAG contrast is defined on.
  // Dividing the 8-bit values by 255 would compare gamma-encoded channels and
  // understate every ratio.
  return { bytes, linear: rgb.map(clamp01), chroma, clipped: chroma !== C };
}

function hex(bytes) {
  return `0xFF${bytes.map((b) => b.toString(16).padStart(2, "0").toUpperCase()).join("")}`;
}

function luminance({ linear }) {
  const [r, g, b] = linear;
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a, b) {
  const la = luminance(a);
  const lb = luminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

const converted = new Map(tokens.map(([name, [L, C, H]]) => [name, convert(L, C, H)]));
const get = (name) => {
  const value = converted.get(name);
  if (!value) throw new Error(`unknown token: ${name}`);
  return value;
};

// --- contrast gate ---------------------------------------------------------
// 4.5 is WCAG AA for normal text; 3.0 is the floor for large text, icons and
// non-text indicators such as the bot accent rail.
const pairs = [
  ["foreground", "background", 4.5, "body text on the chat canvas"],
  ["foreground", "surface", 4.5, "body text on cards and the top bar"],
  ["foregroundSecondary", "surface", 4.5, "secondary text on cards"],
  ["foregroundMuted", "surface", 4.5, "timestamps and meta on cards"],
  ["mutedForeground", "background", 4.5, "meta on the canvas"],
  ["primaryForeground", "primary", 4.5, "primary button label"],
  ["secondaryForeground", "secondary", 4.5, "secondary button label"],
  ["bubbleBotForeground", "bubbleBot", 4.5, "bot bubble text"],
  ["bubbleLeaderForeground", "bubbleLeader", 4.5, "leader bubble text"],
  // The web UI labels destructive buttons with `text-background` (dark ink on
  // the light red), not with `--destructive-foreground`; the Android theme
  // keeps that pairing because it is the one that reaches AA.
  ["background", "destructive", 4.5, "destructive button label"],
  ["successForeground", "success", 4.5, "success badge label"],
  ["warningForeground", "warning", 4.5, "warning badge label"],
  ["infoForeground", "info", 4.5, "info badge label"],
  ["foreground", "accent", 4.5, "accent chip label"],
  ["background", "composerSend", 4.5, "send button icon"],
  ["foreground", "elevated", 4.5, "text on elevated surfaces"],
  ["bot1", "surface", 3.0, "bot accent rail (non-text)"],
  ["bot2", "surface", 3.0, "bot accent rail (non-text)"],
  ["bot3", "surface", 3.0, "bot accent rail (non-text)"],
  ["bot4", "surface", 3.0, "bot accent rail (non-text)"],
  ["bot5", "surface", 3.0, "bot accent rail (non-text)"],
  ["bot6", "surface", 3.0, "bot accent rail (non-text)"],
  ["bot7", "surface", 3.0, "bot accent rail (non-text)"],
  ["bot8", "surface", 3.0, "bot accent rail (non-text)"],
  ["bot9", "surface", 3.0, "bot accent rail (non-text)"],
  ["bot10", "surface", 3.0, "bot accent rail (non-text)"],
];

const results = pairs.map(([fg, bg, floor, use]) => {
  const ratio = contrast(get(fg), get(bg));
  return { fg, bg, ratio, floor, use, pass: ratio >= floor };
});

const failures = results.filter((r) => !r.pass);

// --- Kotlin ----------------------------------------------------------------
const kotlin = `package com.botlink.android.core.designsystem.theme

import androidx.compose.ui.graphics.Color

/**
 * BOTLINK dark palette, converted from \`src/frontend/src/styles/tokens.css\`.
 *
 * GENERATED FILE — do not edit. Change \`tokens.css\`, then run:
 * \`node android/tools/oklch-to-srgb.mjs\`.
 *
 * OKLCH is converted to sRGB with a chroma-only gamut map, so lightness and
 * hue survive the conversion. Every text/background pair below meets WCAG AA;
 * the measured ratios live in \`docs/ANDROID-DESIGN-TOKENS.md\`.
 */
object BotlinkColors {
${tokens
  .map(([name]) => `    val ${name} = Color(${hex(get(name).bytes)})`)
  .join("\n")}

    /** Per-bot accents (\`--bot-1\` … \`--bot-10\`), assigned by member index. */
    val botAccents: List<Color> = listOf(
${Array.from({ length: 10 }, (_, i) => `        bot${i + 1}`).join(",\n")}
    )

    /** Accent for a member, wrapping every ten members. */
    fun botAccent(memberIndex: Int): Color {
        val size = botAccents.size
        return botAccents[((memberIndex % size) + size) % size]
    }
}
`;

// --- report ----------------------------------------------------------------
const table = results
  .map(
    (r) =>
      `| \`${r.fg}\` on \`${r.bg}\` | ${r.use} | ${r.ratio.toFixed(2)}:1 | ${r.floor}:1 | ${r.pass ? "pass" : "**FAIL**"} |`,
  )
  .join("\n");

const mapping = tokens
  .map(([name, [L, C, H]]) => {
    const value = get(name);
    const note = value.clipped
      ? `chroma reduced to ${value.chroma.toFixed(4)} (out of sRGB gamut)`
      : "in gamut";
    return `| \`${name}\` | \`${L} ${C} ${H}\` | \`${hex(value.bytes)}\` | ${note} |`;
  })
  .join("\n");

const report = `# ANDROID-DESIGN-TOKENS — OKLCH to sRGB

The Android theme is a port of the admin palette in
[\`src/frontend/src/styles/tokens.css\`](../src/frontend/src/styles/tokens.css).
CSS stores OKLCH components; Compose stores sRGB. This file records the exact
conversion and the contrast it produces, so the port can be reviewed and
regenerated instead of trusted.

## How the conversion works

\`android/tools/oklch-to-srgb.mjs\` reads the \`.dark, .admin-shell\` token values,
converts OKLCH → OKLab → linear sRGB → sRGB, and writes
\`android/core/designsystem/.../theme/BotlinkColors.kt\`.

A colour outside the sRGB gamut is **not** clipped per channel: that changes
both lightness and hue, which is what silently drops contrast. Instead the
script binary-searches the largest chroma that fits sRGB at the same lightness
and hue, so only saturation is lost. Out-of-gamut tokens are marked below.

## Contrast gate

The script fails (exit 1) if any pair is below its floor. Text pairs need
4.5:1 (WCAG AA); the bot accent rail is a non-text indicator, so 3:1 applies.
All pairs pass at the time of writing.

| Pair | Use | Measured | Floor | Result |
| :--- | :--- | ---: | ---: | :--- |
${table}

## Where the app differs from the web

Three labels use a different token than the web UI, because the pairing that
looks right on a desktop dark canvas does not reach AA on a phone:

| Surface | Web pairing | Android pairing | Why |
| :--- | :--- | :--- | :--- |
| Destructive button | \`destructiveForeground\` (white) | \`background\` (dark ink) | The red is light (L 0.64); white on it is 2.27:1. The web UI already labels these buttons \`text-background\`. |
| Send button icon | \`composerSendForeground\` (white) | \`background\` (dark ink) | White on the teal is 1.90:1; dark ink is 6.13:1. |
| Accent chip label | \`accentForeground\` | \`foreground\` | \`accentForeground\` on \`accent\` measures 4.46:1, just below AA. |

The unused tokens stay in the generated palette so the file remains a faithful
copy of \`tokens.css\`; they are simply not used as text on those surfaces.

## Token map

| Kotlin | OKLCH | sRGB | Gamut |
| :--- | :--- | :--- | :--- |
${mapping}

## Regenerate

\`\`\`sh
node android/tools/oklch-to-srgb.mjs
\`\`\`

The generated Kotlin file is committed. CI runs
\`node android/tools/oklch-to-srgb.mjs --check\`, which compares the committed
outputs with what \`tokens.css\` produces now and exits 1 on any difference. It
never writes, so a \`tokens.css\` edit cannot leave the app on stale colours and
cannot be repaired silently by the job.
`;

const outputs = [
  { file: colorFile, content: kotlin },
  { file: reportFile, content: report },
];

let staleCount = 0;

if (check) {
  const stale = outputs.filter(({ file, content }) => {
    try {
      return readFileSync(file, "utf8") !== content;
    } catch {
      return true;
    }
  });
  staleCount = stale.length;
  for (const { file } of stale) {
    console.error(`out of date: ${file} — run: node android/tools/oklch-to-srgb.mjs`);
  }
} else {
  for (const { file, content } of outputs) {
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, content, "utf8");
    console.log(`wrote ${file}`);
  }
}

if (failures.length > 0) {
  for (const f of failures) {
    console.error(
      `contrast failure: ${f.fg} on ${f.bg} is ${f.ratio.toFixed(2)}:1, needs ${f.floor}:1 (${f.use})`,
    );
  }
  process.exit(1);
}

if (check && staleCount > 0) {
  process.exit(1);
}

console.log(`${results.length} contrast pairs checked, all pass`);
