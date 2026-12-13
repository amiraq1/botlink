package com.botlink.android.core.designsystem.theme

import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Shapes
import androidx.compose.ui.unit.dp

/** Spacing scale from `tokens.css`, on the same 4dp rhythm. */
object BotlinkSpacing {
    val hairline = 1.dp
    val space0_5 = 2.dp
    val space1 = 4.dp
    val space1_5 = 6.dp
    val space2 = 8.dp
    val space2_5 = 10.dp
    val space3 = 12.dp
    val space4 = 16.dp
    val space5 = 20.dp
    val space6 = 24.dp
    val space8 = 32.dp
}

/** Corner radii from `tokens.css`: 8 / 12 / 16 / 22 / full / bubble 18. */
object BotlinkRadius {
    val sm = 8.dp
    val md = 12.dp
    val lg = 16.dp
    val xl = 22.dp
    val bubble = 18.dp
    val pill = 50.dp
}

internal val BotlinkShapes =
    Shapes(
        extraSmall = RoundedCornerShape(BotlinkRadius.sm),
        small = RoundedCornerShape(BotlinkRadius.md),
        medium = RoundedCornerShape(BotlinkRadius.lg),
        large = RoundedCornerShape(BotlinkRadius.xl),
        extraLarge = RoundedCornerShape(BotlinkRadius.xl)
    )
