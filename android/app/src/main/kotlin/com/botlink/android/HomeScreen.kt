package com.botlink.android

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.core.designsystem.theme.BotlinkSpacing

/**
 * Phase 2 signed-in screen. The group list lands in Phase 3; until then this is
 * the Phase 1 foundation screen plus the one action Phase 2 needs: sign out.
 */
@Composable
fun HomeScreen(onSignOut: () -> Unit, showSignOut: Boolean) {
    Box(modifier = Modifier.fillMaxSize()) {
        PlaceholderScreen()
        if (showSignOut) {
            TextButton(
                onClick = onSignOut,
                modifier =
                Modifier
                    .align(Alignment.TopEnd)
                    .systemBarsPadding()
                    .padding(BotlinkSpacing.space2)
            ) {
                Text(
                    text = stringResource(R.string.home_sign_out),
                    style = MaterialTheme.typography.labelLarge,
                    color = BotlinkColors.primary
                )
            }
        }
    }
}
