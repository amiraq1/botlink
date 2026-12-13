package com.botlink.android.core.designsystem.theme

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.LayoutDirection

/**
 * The admin palette in Material 3 roles.
 *
 * `onError` is the dark canvas ink, not `destructiveForeground`: the web UI
 * also labels destructive buttons with `text-background`, because white on the
 * light red reaches only 2.3:1. See docs/ANDROID-DESIGN-TOKENS.md.
 */
private val BotlinkDarkColorScheme =
    darkColorScheme(
        primary = BotlinkColors.primary,
        onPrimary = BotlinkColors.primaryForeground,
        primaryContainer = BotlinkColors.accent,
        onPrimaryContainer = BotlinkColors.accentForeground,
        secondary = BotlinkColors.secondary,
        onSecondary = BotlinkColors.secondaryForeground,
        tertiary = BotlinkColors.composerSend,
        onTertiary = BotlinkColors.background,
        background = BotlinkColors.background,
        onBackground = BotlinkColors.foreground,
        surface = BotlinkColors.surface,
        onSurface = BotlinkColors.foreground,
        surfaceVariant = BotlinkColors.muted,
        onSurfaceVariant = BotlinkColors.mutedForeground,
        surfaceContainer = BotlinkColors.elevated,
        surfaceContainerHigh = BotlinkColors.elevated,
        error = BotlinkColors.destructive,
        onError = BotlinkColors.background,
        errorContainer = BotlinkColors.destructive,
        onErrorContainer = BotlinkColors.background,
        outline = BotlinkColors.border,
        outlineVariant = BotlinkColors.borderSubtle,
        scrim = BotlinkColors.background,
        inverseSurface = BotlinkColors.foreground,
        inverseOnSurface = BotlinkColors.background
    )

/**
 * Dark theme with RTL as the default direction.
 *
 * The admin UI is Arabic RTL, so RTL is the default rather than something each
 * screen opts into. A screen that must stay LTR (for example a URL or a token)
 * wraps its content in `CompositionLocalProvider(LocalLayoutDirection provides
 * LayoutDirection.Ltr)` locally.
 */
@Composable
fun BotlinkTheme(layoutDirection: LayoutDirection = LayoutDirection.Rtl, content: @Composable () -> Unit) {
    CompositionLocalProvider(LocalLayoutDirection provides layoutDirection) {
        MaterialTheme(
            colorScheme = BotlinkDarkColorScheme,
            typography = BotlinkTypography,
            shapes = BotlinkShapes,
            content = content
        )
    }
}
