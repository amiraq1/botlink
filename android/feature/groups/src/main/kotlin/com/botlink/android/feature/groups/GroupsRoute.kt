package com.botlink.android.feature.groups

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory

@Composable
fun GroupsRoute(repository: GroupsRepository, onSignOut: () -> Unit, showSignOut: Boolean) {
    val viewModel: GroupsViewModel =
        viewModel(
            factory =
            viewModelFactory {
                initializer { GroupsViewModel(repository) }
            }
        )
    val state by viewModel.state.collectAsStateWithLifecycle()

    LaunchedEffect(Unit) {
        viewModel.refresh()
    }

    GroupsScreen(
        state = state,
        onQueryChange = viewModel::onQueryChange,
        onStatusFilterChange = viewModel::onStatusFilterChange,
        onRefresh = viewModel::refresh,
        onSignOut = onSignOut,
        showSignOut = showSignOut
    )
}
