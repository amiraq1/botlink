package com.botlink.android.core.designsystem.component

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Info
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.core.designsystem.theme.BotlinkRadius
import com.botlink.android.core.designsystem.theme.BotlinkSpacing
import com.botlink.android.core.designsystem.theme.BotlinkTheme

/**
 * Pause, resume, skip and turn-timeout events render as this framed pill, not
 * as a chat bubble — the same treatment as the web UI's `.bubble-system`.
 * A date or round divider is a hairline instead, so it never reads as an event.
 */
@Composable
fun SystemEventPill(text: String, modifier: Modifier = Modifier) {
    val shape = RoundedCornerShape(BotlinkRadius.pill)

    Row(
        modifier =
        modifier
            .clip(shape)
            .background(BotlinkColors.surface)
            .border(1.dp, BotlinkColors.border, shape)
            .padding(horizontal = BotlinkSpacing.space3, vertical = BotlinkSpacing.space1_5),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Icon(
            imageVector = Icons.Filled.Info,
            contentDescription = null,
            tint = BotlinkColors.mutedForeground,
            modifier = Modifier.size(14.dp)
        )
        Spacer(Modifier.width(BotlinkSpacing.space1_5))
        Text(
            text = text,
            style = MaterialTheme.typography.labelMedium,
            color = BotlinkColors.mutedForeground
        )
    }
}

@Preview(
    name = "RTL system event — Arabic + English",
    locale = "ar",
    showBackground = true,
    backgroundColor = 0xFF0B0C11,
    widthDp = 360
)
@Composable
fun SystemEventPillRtlPreview() {
    BotlinkTheme {
        Row(modifier = Modifier.padding(BotlinkSpacing.space4)) {
            SystemEventPill(text = "تم إيقاف المجموعة مؤقتاً — leader timeout (90s)")
        }
    }
}
