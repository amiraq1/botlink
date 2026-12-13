package com.botlink.android.feature.auth

import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory

/**
 * Owns the login ViewModel for exactly as long as this screen is in the graph.
 * The ViewModel is keyed by the nav entry, so leaving the screen drops the
 * password with it.
 */
@Composable
fun LoginRoute(gateway: AuthGateway, notice: LoginNotice?, onSignedIn: () -> Unit) {
    val viewModel: LoginViewModel =
        viewModel(
            factory =
            viewModelFactory {
                initializer { LoginViewModel(gateway, onSignedIn) }
            }
        )
    val state by viewModel.state.collectAsStateWithLifecycle()
    LoginScreen(
        state = state,
        onPasswordChange = viewModel::onPasswordChange,
        onSubmit = viewModel::submit,
        notice = notice
    )
}
