package com.botlink.android.core.designsystem.component

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.core.designsystem.theme.BotlinkSpacing
import com.botlink.android.core.designsystem.theme.BotlinkTheme

/**
 * A member's accent as a thin rail on the start edge of a message row.
 *
 * Only the rail is coloured — never the message text. Every accent keeps at
 * least 3:1 against the card surface as a non-text indicator, which is why the
 * rail is 3dp wide rather than a hairline.
 */
@Composable
fun BotAccentRail(memberIndex: Int, modifier: Modifier = Modifier, height: Dp = 40.dp) {
    Box(
        modifier =
        modifier
            .width(3.dp)
            .height(height)
            .clip(RectangleShape)
            .background(BotlinkColors.botAccent(memberIndex))
    )
}

/** The same accent as a dot, for compact rows such as the member list. */
@Composable
fun BotAccentDot(memberIndex: Int, modifier: Modifier = Modifier, size: Dp = BotlinkSpacing.space2) {
    Box(
        modifier =
        modifier
            .size(size)
            .clip(CircleShape)
            .background(BotlinkColors.botAccent(memberIndex))
    )
}

@Preview(
    name = "RTL member rows — mixed Arabic and English",
    locale = "ar",
    showBackground = true,
    backgroundColor = 0xFF0B0C11,
    widthDp = 360
)
@Composable
fun BotAccentRailRtlPreview() {
    BotlinkTheme {
        Column(
            modifier = Modifier.padding(BotlinkSpacing.space4),
            verticalArrangement = Arrangement.spacedBy(BotlinkSpacing.space3)
        ) {
            listOf("نبض" to 0, "Cika" to 1, "موسى" to 2, "Alpha-2" to 3).forEach { (name, index) ->
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(BotlinkSpacing.space2)
                ) {
                    BotAccentRail(memberIndex = index, height = 32.dp)
                    Text(
                        text = name,
                        style = MaterialTheme.typography.bodyMedium,
                        color = BotlinkColors.foreground
                    )
                    Spacer(Modifier.width(BotlinkSpacing.space1))
                    BotAccentDot(memberIndex = index)
                    Text(
                        text = "متصل · online",
                        style = MaterialTheme.typography.labelSmall,
                        color = BotlinkColors.mutedForeground
                    )
                }
            }
        }
    }
}
