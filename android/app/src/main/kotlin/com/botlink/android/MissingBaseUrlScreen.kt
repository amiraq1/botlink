package com.botlink.android

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.core.designsystem.theme.BotlinkSpacing

/** A build with a broken BASE_URL must say so, not crash on the first request. */
@Composable
fun MissingBaseUrlScreen() {
    Column(
        modifier =
        Modifier
            .fillMaxSize()
            .background(BotlinkColors.background)
            .systemBarsPadding()
            .padding(BotlinkSpacing.space6),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally
    ) {
        Text(
            text = stringResource(R.string.base_url_missing_title),
            style = MaterialTheme.typography.titleMedium,
            color = BotlinkColors.foreground,
            textAlign = TextAlign.Center
        )
        Text(
            text = stringResource(R.string.base_url_missing_message),
            style = MaterialTheme.typography.bodySmall,
            color = BotlinkColors.mutedForeground,
            textAlign = TextAlign.Center
        )
    }
}
