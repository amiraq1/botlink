package com.botlink.android.feature.auth

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.tooling.preview.Preview
import androidx.compose.ui.unit.dp
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.core.designsystem.theme.BotlinkSpacing
import com.botlink.android.core.designsystem.theme.BotlinkTheme

/**
 * The only way into the admin surface: a password field and an inline error.
 *
 * No popup for a wrong password. The error sits under the field, the button
 * stays disabled while a request is in flight, and the password is never
 * echoed back into a hint or a toast.
 */
@Composable
fun LoginScreen(
    state: LoginUiState,
    onPasswordChange: (String) -> Unit,
    onSubmit: () -> Unit,
    modifier: Modifier = Modifier,
    notice: LoginNotice? = null
) {
    Column(
        modifier =
        modifier
            .fillMaxSize()
            .background(BotlinkColors.background)
            .systemBarsPadding()
            .padding(BotlinkSpacing.space6),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally
    ) {
        Header()

        if (notice != null && state.error == null) {
            Spacer(Modifier.height(BotlinkSpacing.space3))
            Text(
                text = noticeMessage(notice),
                style = MaterialTheme.typography.bodySmall,
                color = BotlinkColors.foregroundSecondary,
                textAlign = TextAlign.Center
            )
        }

        Spacer(Modifier.height(BotlinkSpacing.space8))

        OutlinedTextField(
            value = state.password,
            onValueChange = onPasswordChange,
            label = { Text(stringResource(R.string.auth_password)) },
            singleLine = true,
            enabled = !state.submitting,
            visualTransformation = PasswordVisualTransformation(),
            keyboardOptions =
            KeyboardOptions(
                keyboardType = KeyboardType.Password,
                imeAction = ImeAction.Done
            ),
            keyboardActions = KeyboardActions(onDone = { onSubmit() }),
            modifier = Modifier.fillMaxWidth()
        )

        state.error?.let { error ->
            Spacer(Modifier.height(BotlinkSpacing.space3))
            Text(
                text = errorMessage(error),
                style = MaterialTheme.typography.bodySmall,
                color = BotlinkColors.destructive,
                textAlign = TextAlign.Start,
                modifier = Modifier.fillMaxWidth()
            )
        }

        Spacer(Modifier.height(BotlinkSpacing.space5))
        SubmitButton(state = state, onSubmit = onSubmit)
    }
}

@Composable
private fun Header() {
    Text(
        text = stringResource(R.string.auth_title),
        style = MaterialTheme.typography.headlineMedium,
        color = BotlinkColors.foreground
    )
    Spacer(Modifier.height(BotlinkSpacing.space2))
    Text(
        text = stringResource(R.string.auth_subtitle),
        style = MaterialTheme.typography.bodyMedium,
        color = BotlinkColors.foregroundMuted,
        textAlign = TextAlign.Center
    )
}

@Composable
private fun SubmitButton(state: LoginUiState, onSubmit: () -> Unit) {
    Button(
        onClick = onSubmit,
        enabled = !state.submitting && state.password.isNotEmpty(),
        colors =
        ButtonDefaults.buttonColors(
            containerColor = BotlinkColors.primary,
            contentColor = BotlinkColors.primaryForeground,
            disabledContainerColor = BotlinkColors.muted,
            disabledContentColor = BotlinkColors.mutedForeground
        ),
        modifier = Modifier.fillMaxWidth()
    ) {
        if (state.submitting) {
            CircularProgressIndicator(
                color = BotlinkColors.primaryForeground,
                strokeWidth = 2.dp,
                modifier = Modifier.size(18.dp)
            )
            Spacer(Modifier.width(BotlinkSpacing.space2))
            Text(stringResource(R.string.auth_submitting))
        } else {
            Text(stringResource(R.string.auth_submit))
        }
    }
}

@Composable
private fun noticeMessage(notice: LoginNotice): String = when (notice) {
    LoginNotice.Expired -> stringResource(R.string.auth_notice_expired)
    LoginNotice.Corrupt -> stringResource(R.string.auth_notice_corrupt)
    LoginNotice.LoggedOut -> stringResource(R.string.auth_notice_logged_out)
}

@Composable
private fun errorMessage(error: LoginError): String = when (error) {
    LoginError.InvalidPassword -> stringResource(R.string.auth_error_credentials)
    LoginError.Redirected -> stringResource(R.string.auth_error_redirect)
    is LoginError.RateLimited ->
        stringResource(R.string.auth_error_rate_limited, error.retryAfterSeconds ?: 0)
    is LoginError.Server -> stringResource(R.string.auth_error_server, error.message.orEmpty())
    LoginError.Network -> stringResource(R.string.auth_error_network)
    LoginError.Storage -> stringResource(R.string.auth_error_storage)
}

@Preview(
    name = "RTL login — wrong password",
    locale = "ar",
    showBackground = true,
    backgroundColor = 0xFF0B0C11,
    widthDp = 380,
    heightDp = 780
)
@Composable
fun LoginScreenPreview() {
    BotlinkTheme {
        LoginScreen(
            state = LoginUiState(password = "wrong", error = LoginError.InvalidPassword),
            onPasswordChange = {},
            onSubmit = {}
        )
    }
}

@Preview(
    name = "RTL login — redirect error",
    locale = "ar",
    showBackground = true,
    backgroundColor = 0xFF0B0C11,
    widthDp = 380,
    heightDp = 780
)
@Composable
fun LoginScreenRedirectPreview() {
    BotlinkTheme {
        LoginScreen(
            state = LoginUiState(password = "secret", error = LoginError.Redirected),
            onPasswordChange = {},
            onSubmit = {}
        )
    }
}
