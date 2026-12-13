package com.botlink.android

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import com.botlink.android.core.designsystem.component.BotAccentDot
import com.botlink.android.core.designsystem.component.BotAccentRail
import com.botlink.android.core.designsystem.component.EmptyState
import com.botlink.android.core.designsystem.component.ErrorState
import com.botlink.android.core.designsystem.component.GroupStatusBadge
import com.botlink.android.core.designsystem.component.LoadingState
import com.botlink.android.core.designsystem.component.OfflineState
import com.botlink.android.core.designsystem.component.SystemEventPill
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.core.designsystem.theme.BotlinkSpacing
import com.botlink.android.core.designsystem.theme.BotlinkTheme
import com.botlink.android.core.model.GroupStatus

/**
 * Phase 1 placeholder. It has no behaviour on purpose: its job is to prove the
 * theme, the RTL default and the shared components on a real device before the
 * network and session layers land in Phase 2.
 */
@Composable
fun PlaceholderScreen(modifier: Modifier = Modifier) {
    Column(
        modifier =
        modifier
            .fillMaxSize()
            .background(BotlinkColors.background)
            .systemBarsPadding()
            .verticalScroll(rememberScrollState())
            .padding(BotlinkSpacing.space4),
        verticalArrangement = Arrangement.spacedBy(BotlinkSpacing.space4)
    ) {
        Text(
            text = stringResource(R.string.foundation_title),
            style = MaterialTheme.typography.headlineMedium,
            color = BotlinkColors.foreground
        )
        Text(
            text = stringResource(R.string.foundation_subtitle),
            style = MaterialTheme.typography.bodyMedium,
            color = BotlinkColors.foregroundMuted
        )

        Row(horizontalArrangement = Arrangement.spacedBy(BotlinkSpacing.space2)) {
            GroupStatusBadge(GroupStatus.Running)
            GroupStatusBadge(GroupStatus.Paused)
        }

        Text(
            text = stringResource(R.string.foundation_members),
            style = MaterialTheme.typography.titleMedium,
            color = BotlinkColors.foreground
        )
        listOf("نبض" to 0, "Cika" to 1, "موسى" to 2).forEach { (name, index) ->
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(BotlinkSpacing.space2)
            ) {
                BotAccentRail(memberIndex = index, height = 28.dp)
                Text(
                    text = name,
                    style = MaterialTheme.typography.bodyMedium,
                    color = BotlinkColors.foreground
                )
                Spacer(Modifier.width(BotlinkSpacing.space1))
                BotAccentDot(memberIndex = index)
                Text(
                    text = "online",
                    style = MaterialTheme.typography.labelSmall,
                    color = BotlinkColors.mutedForeground
                )
            }
        }

        SystemEventPill(text = stringResource(R.string.foundation_event))
        OfflineState()

        Text(
            text = stringResource(R.string.foundation_states),
            style = MaterialTheme.typography.titleMedium,
            color = BotlinkColors.foreground
        )
        LoadingState()
        EmptyState(title = "—")
        ErrorState(message = "502 bad gateway", onRetry = {})
    }
}

@Preview(
    name = "RTL placeholder — Arabic + English",
    locale = "ar",
    showBackground = true,
    backgroundColor = 0xFF0B0C11,
    widthDp = 400,
    heightDp = 900
)
@Composable
fun PlaceholderScreenPreview() {
    BotlinkTheme {
        PlaceholderScreen()
    }
}
