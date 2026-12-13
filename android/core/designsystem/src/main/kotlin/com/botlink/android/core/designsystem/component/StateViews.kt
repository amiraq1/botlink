package com.botlink.android.core.designsystem.component

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import com.botlink.android.core.designsystem.R
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.core.designsystem.theme.BotlinkRadius
import com.botlink.android.core.designsystem.theme.BotlinkSpacing
import com.botlink.android.core.designsystem.theme.BotlinkTheme

/** Neutral progress state, used while a first load has no cache to show. */
@Composable
fun LoadingState(modifier: Modifier = Modifier, message: String = stringResource(R.string.state_loading)) {
    Column(
        modifier = modifier.fillMaxWidth().padding(BotlinkSpacing.space6),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(BotlinkSpacing.space3)
    ) {
        CircularProgressIndicator(
            color = BotlinkColors.primary,
            strokeWidth = 2.dp,
            modifier = Modifier.size(28.dp)
        )
        Text(
            text = message,
            style = MaterialTheme.typography.bodySmall,
            color = BotlinkColors.mutedForeground
        )
    }
}

/** A successful response with nothing in it. */
@Composable
fun EmptyState(title: String, modifier: Modifier = Modifier, message: String? = null) {
    Column(
        modifier = modifier.fillMaxWidth().padding(BotlinkSpacing.space6),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(BotlinkSpacing.space2)
    ) {
        Text(
            text = title,
            style = MaterialTheme.typography.titleMedium,
            color = BotlinkColors.foreground,
            textAlign = TextAlign.Center
        )
        if (message != null) {
            Text(
                text = message,
                style = MaterialTheme.typography.bodySmall,
                color = BotlinkColors.mutedForeground,
                textAlign = TextAlign.Center
            )
        }
    }
}

/**
 * A failure. [message] is the server's `{"error": …}` text verbatim — the
 * client never replaces it with a guess.
 */
@Composable
fun ErrorState(message: String, modifier: Modifier = Modifier, onRetry: (() -> Unit)? = null) {
    Column(
        modifier = modifier.fillMaxWidth().padding(BotlinkSpacing.space6),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(BotlinkSpacing.space2)
    ) {
        Icon(
            imageVector = Icons.Filled.Warning,
            contentDescription = null,
            tint = BotlinkColors.destructive,
            modifier = Modifier.size(24.dp)
        )
        Text(
            text = message,
            style = MaterialTheme.typography.bodyMedium,
            color = BotlinkColors.foreground,
            textAlign = TextAlign.Center
        )
        if (onRetry != null) {
            TextButton(onClick = onRetry) {
                Text(
                    text = stringResource(R.string.state_retry),
                    style = MaterialTheme.typography.labelLarge,
                    color = BotlinkColors.primary
                )
            }
        }
    }
}

/**
 * Content from the cache while a refresh cannot reach the server. The wording
 * says the data may be old; it must never look like a fresh response.
 */
@Composable
fun OfflineState(modifier: Modifier = Modifier, message: String = stringResource(R.string.state_offline)) {
    val shape = RoundedCornerShape(BotlinkRadius.md)

    Row(
        modifier =
        modifier
            .fillMaxWidth()
            .clip(shape)
            .background(BotlinkColors.elevated)
            .border(1.dp, BotlinkColors.border, shape)
            .padding(horizontal = BotlinkSpacing.space3, vertical = BotlinkSpacing.space2),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Icon(
            imageVector = Icons.Filled.Info,
            contentDescription = null,
            tint = BotlinkColors.warning,
            modifier = Modifier.size(16.dp)
        )
        Spacer(Modifier.width(BotlinkSpacing.space2))
        Text(
            text = message,
            style = MaterialTheme.typography.labelMedium,
            color = BotlinkColors.foregroundSecondary
        )
    }
}

@Preview(
    name = "RTL shared states — Arabic + English",
    locale = "ar",
    showBackground = true,
    backgroundColor = 0xFF0B0C11,
    widthDp = 360
)
@Composable
fun StateViewsRtlPreview() {
    BotlinkTheme {
        Column(
            modifier = Modifier.padding(BotlinkSpacing.space4),
            verticalArrangement = Arrangement.spacedBy(BotlinkSpacing.space4)
        ) {
            OfflineState(message = "غير متصل — last update 12:04")
            LoadingState()
            EmptyState(title = "لا توجد مجموعات بعد", message = "Create one from the web admin")
            ErrorState(message = "502 bad gateway", onRetry = {})
        }
    }
}
