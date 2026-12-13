package com.botlink.android

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import com.botlink.android.core.datastore.session.SessionLoad
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch

sealed interface AppState {
    data object Loading : AppState

    data object SignedIn : AppState

    data class SignedOut(val reason: SignedOutReason) : AppState
}

enum class SignedOutReason { FirstRun, Expired, Corrupt, LoggedOut }

/**
 * Owns one decision: is there a usable session?
 *
 * A 401, an SSE `unauthorized` frame, a corrupt record and a logout all end here
 * as [SignedOut], so the navigation graph has a single place to reset from.
 */
class AppViewModel(private val container: AppContainer) : ViewModel() {
    private val _state = MutableStateFlow<AppState>(AppState.Loading)
    val state: StateFlow<AppState> = _state.asStateFlow()

    init {
        viewModelScope.launch {
            _state.value =
                when (val load = container.sessions.load()) {
                    is SessionLoad.Active -> AppState.SignedIn
                    SessionLoad.Corrupt -> AppState.SignedOut(SignedOutReason.Corrupt)
                    SessionLoad.SignedOut -> AppState.SignedOut(SignedOutReason.FirstRun)
                }
        }
        viewModelScope.launch {
            container.sessionEndedEvents.collect {
                container.clearCache()
                _state.value = AppState.SignedOut(SignedOutReason.Expired)
            }
        }
    }

    fun onSignedIn() {
        _state.value = AppState.SignedIn
    }

    fun signOut() {
        viewModelScope.launch {
            container.authRepository?.logout()
            container.clearCache()
            _state.value = AppState.SignedOut(SignedOutReason.LoggedOut)
        }
    }
}
