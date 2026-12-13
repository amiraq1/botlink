# ANDROID-DESIGN-TOKENS — OKLCH to sRGB

The Android theme is a port of the admin palette in
[`src/frontend/src/styles/tokens.css`](../src/frontend/src/styles/tokens.css).
CSS stores OKLCH components; Compose stores sRGB. This file records the exact
conversion and the contrast it produces, so the port can be reviewed and
regenerated instead of trusted.

## How the conversion works

`android/tools/oklch-to-srgb.mjs` reads the `.dark, .admin-shell` token values,
converts OKLCH → OKLab → linear sRGB → sRGB, and writes
`android/core/designsystem/.../theme/BotlinkColors.kt`.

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
| `foreground` on `background` | body text on the chat canvas | 17.93:1 | 4.5:1 | pass |
| `foreground` on `surface` | body text on cards and the top bar | 16.94:1 | 4.5:1 | pass |
| `foregroundSecondary` on `surface` | secondary text on cards | 11.68:1 | 4.5:1 | pass |
| `foregroundMuted` on `surface` | timestamps and meta on cards | 6.91:1 | 4.5:1 | pass |
| `mutedForeground` on `background` | meta on the canvas | 7.87:1 | 4.5:1 | pass |
| `primaryForeground` on `primary` | primary button label | 6.48:1 | 4.5:1 | pass |
| `secondaryForeground` on `secondary` | secondary button label | 13.22:1 | 4.5:1 | pass |
| `bubbleBotForeground` on `bubbleBot` | bot bubble text | 14.47:1 | 4.5:1 | pass |
| `bubbleLeaderForeground` on `bubbleLeader` | leader bubble text | 5.02:1 | 4.5:1 | pass |
| `background` on `destructive` | destructive button label | 5.25:1 | 4.5:1 | pass |
| `successForeground` on `success` | success badge label | 10.48:1 | 4.5:1 | pass |
| `warningForeground` on `warning` | warning badge label | 11.02:1 | 4.5:1 | pass |
| `infoForeground` on `info` | info badge label | 8.73:1 | 4.5:1 | pass |
| `foreground` on `accent` | accent chip label | 13.01:1 | 4.5:1 | pass |
| `background` on `composerSend` | send button icon | 6.13:1 | 4.5:1 | pass |
| `foreground` on `elevated` | text on elevated surfaces | 15.70:1 | 4.5:1 | pass |
| `bot1` on `surface` | bot accent rail (non-text) | 5.82:1 | 3:1 | pass |
| `bot2` on `surface` | bot accent rail (non-text) | 5.92:1 | 3:1 | pass |
| `bot3` on `surface` | bot accent rail (non-text) | 6.30:1 | 3:1 | pass |
| `bot4` on `surface` | bot accent rail (non-text) | 8.59:1 | 3:1 | pass |
| `bot5` on `surface` | bot accent rail (non-text) | 9.72:1 | 3:1 | pass |
| `bot6` on `surface` | bot accent rail (non-text) | 9.00:1 | 3:1 | pass |
| `bot7` on `surface` | bot accent rail (non-text) | 6.67:1 | 3:1 | pass |
| `bot8` on `surface` | bot accent rail (non-text) | 10.27:1 | 3:1 | pass |
| `bot9` on `surface` | bot accent rail (non-text) | 7.87:1 | 3:1 | pass |
| `bot10` on `surface` | bot accent rail (non-text) | 7.45:1 | 3:1 | pass |

## Where the app differs from the web

Three labels use a different token than the web UI, because the pairing that
looks right on a desktop dark canvas does not reach AA on a phone:

| Surface | Web pairing | Android pairing | Why |
| :--- | :--- | :--- | :--- |
| Destructive button | `destructiveForeground` (white) | `background` (dark ink) | The red is light (L 0.64); white on it is 2.27:1. The web UI already labels these buttons `text-background`. |
| Send button icon | `composerSendForeground` (white) | `background` (dark ink) | White on the teal is 1.90:1; dark ink is 6.13:1. |
| Accent chip label | `accentForeground` | `foreground` | `accentForeground` on `accent` measures 4.46:1, just below AA. |

The unused tokens stay in the generated palette so the file remains a faithful
copy of `tokens.css`; they are simply not used as text on those surfaces.

## Token map

| Kotlin | OKLCH | sRGB | Gamut |
| :--- | :--- | :--- | :--- |
| `background` | `0.155 0.012 275` | `0xFF0B0C11` | in gamut |
| `surface` | `0.19 0.014 275` | `0xFF12131A` | in gamut |
| `elevated` | `0.225 0.017 275` | `0xFF191B24` | in gamut |
| `foreground` | `0.97 0.004 270` | `0xFFF4F5F8` | in gamut |
| `foregroundSecondary` | `0.85 0.012 270` | `0xFFCACED6` | in gamut |
| `foregroundMuted` | `0.7 0.017 272` | `0xFF9A9EA9` | in gamut |
| `primary` | `0.68 0.18 286` | `0xFF9283FF` | chroma reduced to 0.1775 (out of sRGB gamut) |
| `primaryForeground` | `0.15 0.02 286` | `0xFF0A0A13` | in gamut |
| `secondary` | `0.245 0.018 275` | `0xFF1E2029` | in gamut |
| `secondaryForeground` | `0.93 0.008 270` | `0xFFE6E8ED` | in gamut |
| `muted` | `0.235 0.016 275` | `0xFF1C1E26` | in gamut |
| `mutedForeground` | `0.72 0.017 272` | `0xFFA1A4B0` | in gamut |
| `accent` | `0.29 0.035 278` | `0xFF272A3D` | in gamut |
| `accentForeground` | `0.94 0.03 286` | `0xFFE9E9FF` | chroma reduced to 0.0299 (out of sRGB gamut) |
| `destructive` | `0.64 0.21 22` | `0xFFF1424E` | in gamut |
| `destructiveForeground` | `0.99 0 0` | `0xFFFCFCFC` | in gamut |
| `success` | `0.78 0.17 155` | `0xFF41D686` | in gamut |
| `successForeground` | `0.15 0.02 155` | `0xFF050E08` | in gamut |
| `warning` | `0.83 0.15 80` | `0xFFFABB41` | in gamut |
| `warningForeground` | `0.18 0.04 70` | `0xFF1D0E00` | chroma reduced to 0.0400 (out of sRGB gamut) |
| `info` | `0.74 0.13 232` | `0xFF40B8EE` | in gamut |
| `infoForeground` | `0.15 0.03 232` | `0xFF000D16` | in gamut |
| `border` | `0.3 0.018 275` | `0xFF2B2D37` | in gamut |
| `borderSubtle` | `0.26 0.015 275` | `0xFF22242B` | in gamut |
| `borderStrong` | `0.38 0.02 276` | `0xFF3F424D` | in gamut |
| `input` | `0.34 0.02 276` | `0xFF353743` | in gamut |
| `ring` | `0.72 0.16 286` | `0xFF9E94FF` | chroma reduced to 0.1528 (out of sRGB gamut) |
| `bubbleBot` | `0.245 0.018 275` | `0xFF1E2029` | in gamut |
| `bubbleBotForeground` | `0.96 0.005 270` | `0xFFF0F2F5` | in gamut |
| `bubbleLeader` | `0.55 0.17 286` | `0xFF6D5CCE` | in gamut |
| `bubbleLeaderForeground` | `0.99 0 0` | `0xFFFCFCFC` | in gamut |
| `composerSend` | `0.64 0.135 190` | `0xFF00A19B` | chroma reduced to 0.1106 (out of sRGB gamut) |
| `composerSendForeground` | `0.99 0 0` | `0xFFFCFCFC` | in gamut |
| `bot1` | `0.66 0.18 262` | `0xFF528DFF` | in gamut |
| `bot2` | `0.68 0.2 300` | `0xFFAD74FF` | chroma reduced to 0.2000 (out of sRGB gamut) |
| `bot3` | `0.7 0.19 355` | `0xFFF462A4` | in gamut |
| `bot4` | `0.74 0.16 163` | `0xFF00C98D` | chroma reduced to 0.1600 (out of sRGB gamut) |
| `bot5` | `0.8 0.15 78` | `0xFFF2B036` | in gamut |
| `bot6` | `0.76 0.13 210` | `0xFF0EC7DE` | in gamut |
| `bot7` | `0.71 0.19 38` | `0xFFFF6E40` | chroma reduced to 0.1870 (out of sRGB gamut) |
| `bot8` | `0.8 0.16 125` | `0xFFA6CF51` | in gamut |
| `bot9` | `0.72 0.14 190` | `0xFF00BDB6` | chroma reduced to 0.1244 (out of sRGB gamut) |
| `bot10` | `0.74 0.16 330` | `0xFFE282DA` | in gamut |

## Regenerate

```sh
node android/tools/oklch-to-srgb.mjs
```

The generated Kotlin file is committed. CI runs
`node android/tools/oklch-to-srgb.mjs --check`, which compares the committed
outputs with what `tokens.css` produces now and exits 1 on any difference. It
never writes, so a `tokens.css` edit cannot leave the app on stale colours and
cannot be repaired silently by the job.
