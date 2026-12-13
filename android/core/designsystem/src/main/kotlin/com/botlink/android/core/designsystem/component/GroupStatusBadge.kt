package com.botlink.android.core.designsystem.component

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.HelpOutline
import androidx.compose.material.icons.filled.HourglassEmpty
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.StopCircle
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import com.botlink.android.core.designsystem.R
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.core.designsystem.theme.BotlinkRadius
import com.botlink.android.core.designsystem.theme.BotlinkSpacing
import com.botlink.android.core.designsystem.theme.BotlinkTheme
import com.botlink.android.core.model.GroupStatus

private data class StatusAppearance(val icon: ImageVector, val label: String, val tone: Color)

@Composable
private fun statusAppearance(status: GroupStatus): StatusAppearance = when (status) {
    GroupStatus.WaitingForLeader ->
        StatusAppearance(
            Icons.Filled.HourglassEmpty,
            stringResource(R.string.status_waiting_for_leader),
            BotlinkColors.warning
        )
    GroupStatus.Running ->
        StatusAppearance(
            Icons.Filled.PlayArrow,
            stringResource(R.string.status_running),
            BotlinkColors.success
        )
    GroupStatus.Paused ->
        StatusAppearance(
            Icons.Filled.Pause,
            stringResource(R.string.status_paused),
            BotlinkColors.foregroundMuted
        )
    GroupStatus.Completed ->
        StatusAppearance(
            Icons.Filled.CheckCircle,
            stringResource(R.string.status_completed),
            BotlinkColors.info
        )
    GroupStatus.Stopped ->
        StatusAppearance(
            Icons.Filled.StopCircle,
            stringResource(R.string.status_stopped),
            BotlinkColors.bot3
        )
    GroupStatus.Unknown ->
        StatusAppearance(
            Icons.Filled.HelpOutline,
            stringResource(R.string.status_unknown),
            BotlinkColors.foregroundMuted
        )
}

/**
 * Status is never colour alone: each state carries an icon and a label, and the
 * tone only reinforces them. Colours come from the generated palette, so the
 * label keeps its measured contrast (see docs/ANDROID-DESIGN-TOKENS.md).
 */
@Composable
fun GroupStatusBadge(status: GroupStatus, modifier: Modifier = Modifier) {
    val appearance = statusAppearance(status)
    val shape = RoundedCornerShape(BotlinkRadius.pill)

    Row(
        modifier =
        modifier
            .clip(shape)
            .background(appearance.tone.copy(alpha = 0.16f))
            .border(1.dp, appearance.tone.copy(alpha = 0.45f), shape)
            .padding(horizontal = BotlinkSpacing.space2_5, vertical = BotlinkSpacing.space1),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Icon(
            imageVector = appearance.icon,
            contentDescription = null,
            tint = appearance.tone,
            modifier = Modifier.size(14.dp)
        )
        Spacer(Modifier.width(BotlinkSpacing.space1_5))
        Text(
            text = appearance.label,
            style = MaterialTheme.typography.labelMedium,
            color = appearance.tone
        )
    }
}

@Preview(
    name = "RTL status badges — Arabic + English",
    locale = "ar",
    showBackground = true,
    backgroundColor = 0xFF0B0C11,
    widthDp = 360
)
@Composable
fun GroupStatusBadgeRtlPreview() {
    BotlinkTheme {
        Column(
            modifier = Modifier.padding(BotlinkSpacing.space4),
            verticalArrangement = Arrangement.spacedBy(BotlinkSpacing.space2)
        ) {
            GroupStatus.entries.forEach { status ->
                GroupStatusBadge(status)
            }
            SystemEventPill(text = "تخطي الدور — nabd stayed silent (90s)")
        }
    }
}
