package com.botlink.android.feature.auth

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import com.botlink.android.core.network.ApiError
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/** Every failure the login screen can show, mapped once from [ApiError]. */
sealed interface LoginError {
    data object InvalidPassword : LoginError

    data object Redirected : LoginError

    data class RateLimited(val retryAfterSeconds: Long?) : LoginError

    data class Server(val message: String?) : LoginError

    data object Network : LoginError

    data object Storage : LoginError
}

data class LoginUiState(val password: String = "", val submitting: Boolean = false, val error: LoginError? = null)

/**
 * Holds the password only in memory, only until the request ends.
 *
 * No `SavedStateHandle`: a saved-state bundle survives process death and is
 * written to disk by the system, which is exactly where a password must not go.
 */
class LoginViewModel(private val gateway: AuthGateway, private val onSignedIn: () -> Unit) : ViewModel() {
    private val _state = MutableStateFlow(LoginUiState())
    val state: StateFlow<LoginUiState> = _state.asStateFlow()

    fun onPasswordChange(value: String) {
        _state.update { it.copy(password = value, error = null) }
    }

    fun submit() {
        val current = _state.value
        if (current.submitting || current.password.isEmpty()) {
            return
        }
        _state.update { it.copy(submitting = true, error = null) }
        viewModelScope.launch {
            when (val result = gateway.login(current.password)) {
                is LoginResult.Success -> {
                    // The password is dropped before anything can render again.
                    _state.update { LoginUiState() }
                    onSignedIn()
                }
                is LoginResult.Failure ->
                    _state.update { it.copy(submitting = false, error = result.error.toLoginError()) }
                LoginResult.StorageFailure ->
                    _state.update { it.copy(submitting = false, error = LoginError.Storage) }
            }
        }
    }
}

private fun ApiError.toLoginError(): LoginError = when (this) {
    ApiError.BadCredentials, ApiError.Unauthorized -> LoginError.InvalidPassword
    is ApiError.Redirected -> LoginError.Redirected
    is ApiError.RateLimited -> LoginError.RateLimited(retryAfterSeconds)
    is ApiError.Http -> LoginError.Server(serverMessage)
    is ApiError.Malformed -> LoginError.Server(null)
    is ApiError.Network -> LoginError.Network
}
