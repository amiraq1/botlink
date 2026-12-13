package com.botlink.android

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import com.botlink.android.core.designsystem.theme.BotlinkColors
import com.botlink.android.feature.auth.LoginNotice
import com.botlink.android.feature.auth.LoginRoute
import com.botlink.android.feature.groups.GroupsRoute

private object Routes {
    const val LOADING = "loading"
    const val LOGIN = "login"
    const val GROUPS = "groups"
}

/**
 * Root navigation.
 *
 * Every session change navigates with `popUpTo(0) { inclusive = true }`, which
 * empties the back stack: after a session ends, Back cannot return to a screen
 * that was showing the previous session's data, and after signing in, Back
 * cannot return to the login form.
 */
@Composable
fun BotlinkApp(container: AppContainer) {
    val navController = rememberNavController()
    val appViewModel: AppViewModel =
        viewModel(
            factory =
            viewModelFactory {
                initializer { AppViewModel(container) }
            }
        )
    val state by appViewModel.state.collectAsStateWithLifecycle()

    LaunchedEffect(state) {
        when (state) {
            is AppState.Loading -> Unit
            is AppState.SignedIn ->
                navController.navigate(Routes.GROUPS) {
                    popUpTo(0) { inclusive = true }
                    launchSingleTop = true
                }
            is AppState.SignedOut ->
                navController.navigate(Routes.LOGIN) {
                    popUpTo(0) { inclusive = true }
                    launchSingleTop = true
                }
        }
    }

    NavHost(navController = navController, startDestination = Routes.LOADING) {
        composable(Routes.LOADING) {
            SplashScreen()
        }
        composable(Routes.LOGIN) {
            val gateway = container.authRepository
            if (gateway == null) {
                MissingBaseUrlScreen()
            } else {
                val signedOut = state as? AppState.SignedOut
                LoginRoute(
                    gateway = gateway,
                    notice = signedOut?.reason?.toLoginNotice(),
                    onSignedIn = appViewModel::onSignedIn
                )
            }
        }
        composable(Routes.GROUPS) {
            val repository = container.groupsRepository
            if (repository == null) {
                MissingBaseUrlScreen()
            } else {
                GroupsRoute(
                    repository = repository,
                    onSignOut = appViewModel::signOut,
                    showSignOut = container.authRepository != null
                )
            }
        }
    }
}

private fun SignedOutReason.toLoginNotice(): LoginNotice? = when (this) {
    SignedOutReason.Expired -> LoginNotice.Expired
    SignedOutReason.Corrupt -> LoginNotice.Corrupt
    SignedOutReason.LoggedOut -> LoginNotice.LoggedOut
    SignedOutReason.FirstRun -> null
}

@Composable
private fun SplashScreen() {
    Box(
        modifier = Modifier.fillMaxSize().background(BotlinkColors.background),
        contentAlignment = Alignment.Center
    ) {
        CircularProgressIndicator(color = BotlinkColors.primary, strokeWidth = 2.dp)
    }
}
