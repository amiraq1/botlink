package com.botlink.android.core.designsystem.theme

import androidx.compose.material3.Typography
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp

/**
 * Type scale ported from `tokens.css`: 11 → 32sp, with the tight 1.25 heading
 * leading and the roomy 1.6 body leading.
 *
 * Arabic is the primary script. Android's default sans (Noto Sans Arabic on
 * most devices) shapes and joins it correctly, so no font asset is bundled in
 * Phase 1; adding IBM Plex Sans Arabic is a Phase 6 size/weight decision.
 *
 * `text2xs` (11sp) is kept for parity with the web scale, but no Arabic label
 * uses it: at 11sp the dots and diacritics of Noto Sans Arabic lose their
 * separation. `labelSmall` uses 12sp with 16sp leading instead.
 */
object BotlinkTypeScale {
    val text2xs = 11.sp
    val textXs = 12.sp
    val textSm = 13.sp
    val textBase = 15.sp
    val textMd = 16.sp
    val textLg = 18.sp
    val textXl = 20.sp
    val text2xl = 24.sp
    val text3xl = 28.sp
    val text4xl = 32.sp
}

internal val BotlinkTypography =
    Typography(
        displayLarge =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontWeight = FontWeight.Bold,
            fontSize = BotlinkTypeScale.text4xl,
            lineHeight = 40.sp
        ),
        headlineMedium =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontWeight = FontWeight.SemiBold,
            fontSize = BotlinkTypeScale.text3xl,
            lineHeight = 35.sp
        ),
        titleLarge =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontWeight = FontWeight.SemiBold,
            fontSize = BotlinkTypeScale.text2xl,
            lineHeight = 30.sp
        ),
        titleMedium =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontWeight = FontWeight.SemiBold,
            fontSize = BotlinkTypeScale.textXl,
            lineHeight = 26.sp
        ),
        bodyLarge =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontSize = BotlinkTypeScale.textMd,
            lineHeight = 26.sp
        ),
        bodyMedium =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontSize = BotlinkTypeScale.textBase,
            lineHeight = 24.sp
        ),
        bodySmall =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontSize = BotlinkTypeScale.textSm,
            lineHeight = 21.sp
        ),
        labelLarge =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontWeight = FontWeight.Medium,
            fontSize = BotlinkTypeScale.textSm,
            lineHeight = 16.sp
        ),
        labelMedium =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontWeight = FontWeight.Medium,
            fontSize = BotlinkTypeScale.textXs,
            lineHeight = 15.sp
        ),
        // 12sp / 16sp, not the web's 11sp / 14sp: Arabic secondary text needs
        // the extra size and leading to stay legible.
        labelSmall =
        TextStyle(
            fontFamily = FontFamily.Default,
            fontWeight = FontWeight.Medium,
            fontSize = BotlinkTypeScale.textXs,
            lineHeight = 16.sp
        )
    )
