package com.botlink.android.core.designsystem.theme

import androidx.compose.ui.graphics.Color

/**
 * BOTLINK dark palette, converted from `src/frontend/src/styles/tokens.css`.
 *
 * GENERATED FILE — do not edit. Change `tokens.css`, then run:
 * `node android/tools/oklch-to-srgb.mjs`.
 *
 * OKLCH is converted to sRGB with a chroma-only gamut map, so lightness and
 * hue survive the conversion. Every text/background pair below meets WCAG AA;
 * the measured ratios live in `docs/ANDROID-DESIGN-TOKENS.md`.
 */
object BotlinkColors {
    val background = Color(0xFF0B0C11)
    val surface = Color(0xFF12131A)
    val elevated = Color(0xFF191B24)
    val foreground = Color(0xFFF4F5F8)
    val foregroundSecondary = Color(0xFFCACED6)
    val foregroundMuted = Color(0xFF9A9EA9)
    val primary = Color(0xFF9283FF)
    val primaryForeground = Color(0xFF0A0A13)
    val secondary = Color(0xFF1E2029)
    val secondaryForeground = Color(0xFFE6E8ED)
    val muted = Color(0xFF1C1E26)
    val mutedForeground = Color(0xFFA1A4B0)
    val accent = Color(0xFF272A3D)
    val accentForeground = Color(0xFFE9E9FF)
    val destructive = Color(0xFFF1424E)
    val destructiveForeground = Color(0xFFFCFCFC)
    val success = Color(0xFF41D686)
    val successForeground = Color(0xFF050E08)
    val warning = Color(0xFFFABB41)
    val warningForeground = Color(0xFF1D0E00)
    val info = Color(0xFF40B8EE)
    val infoForeground = Color(0xFF000D16)
    val border = Color(0xFF2B2D37)
    val borderSubtle = Color(0xFF22242B)
    val borderStrong = Color(0xFF3F424D)
    val input = Color(0xFF353743)
    val ring = Color(0xFF9E94FF)
    val bubbleBot = Color(0xFF1E2029)
    val bubbleBotForeground = Color(0xFFF0F2F5)
    val bubbleLeader = Color(0xFF6D5CCE)
    val bubbleLeaderForeground = Color(0xFFFCFCFC)
    val composerSend = Color(0xFF00A19B)
    val composerSendForeground = Color(0xFFFCFCFC)
    val bot1 = Color(0xFF528DFF)
    val bot2 = Color(0xFFAD74FF)
    val bot3 = Color(0xFFF462A4)
    val bot4 = Color(0xFF00C98D)
    val bot5 = Color(0xFFF2B036)
    val bot6 = Color(0xFF0EC7DE)
    val bot7 = Color(0xFFFF6E40)
    val bot8 = Color(0xFFA6CF51)
    val bot9 = Color(0xFF00BDB6)
    val bot10 = Color(0xFFE282DA)

    /** Per-bot accents (`--bot-1` … `--bot-10`), assigned by member index. */
    val botAccents: List<Color> = listOf(
        bot1,
        bot2,
        bot3,
        bot4,
        bot5,
        bot6,
        bot7,
        bot8,
        bot9,
        bot10
    )

    /** Accent for a member, wrapping every ten members. */
    fun botAccent(memberIndex: Int): Color {
        val size = botAccents.size
        return botAccents[((memberIndex % size) + size) % size]
    }
}
